package main

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixture struct {
	t      *testing.T
	s      *store
	h      http.Handler
	called map[string]bool
}

func setup(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	if e := os.CopyFS(dir, os.DirFS("data")); e != nil {
		t.Fatal(e)
	}
	s, e := openStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.close() })
	return &fixture{t, s, newHandler(s, ""), map[string]bool{}}
}
func request(h http.Handler, method, uri, ct string, data []byte, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, uri, bytes.NewReader(data))
	if ct != "" {
		r.Header.Set("Content-Type", ct)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func (f *fixture) hit(method, uri, ct string, b []byte, status int) []byte {
	f.t.Helper()
	r := request(f.h, method, uri, ct, b, nil)
	if r.Code != status {
		f.t.Fatalf("%s %s: got %d, want %d: %.300s", method, uri, r.Code, status, r.Body.Bytes())
	}
	return r.Body.Bytes()
}
func (f *fixture) api(m, uri string, b Object) any {
	f.t.Helper()
	data := f.hit(m, "/api"+uri, "application/json", jsonBytes(b), 200)
	var result any
	if err := json.Unmarshal(data, &result); err != nil {
		f.t.Fatal(err)
	}
	return result
}
func (f *fixture) action(name, uri string, b Object) any {
	f.t.Helper()
	for _, r := range routes {
		if r.action == name {
			f.called[name] = true
			return f.api(r.method, uri, b)
		}
	}
	f.t.Fatalf("unknown action %q", name)
	return nil
}
func zipFiles(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, k := range keys(files) {
		p, e := w.Create(k)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = io.WriteString(p, files[k]); e != nil {
			t.Fatal(e)
		}
	}
	if e := w.Close(); e != nil {
		t.Fatal(e)
	}
	return b.Bytes()
}
func TestLegacyAPI(t *testing.T) {
	f := setup(t)
	file, e := os.Open("testdata/v1.0.0-responses.json.gz")
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	z, e := gzip.NewReader(file)
	if e != nil {
		t.Fatal(e)
	}
	defer z.Close()
	var g Object
	if e = json.NewDecoder(z).Decode(&g); e != nil {
		t.Fatal(e)
	}
	for _, k := range keys(g) {
		t.Run(k, func(t *testing.T) {
			var got any
			if strings.HasPrefix(k, "phrase ") {
				got = f.api("POST", "/knowledge/test", Object{"text": strings.TrimPrefix(k, "phrase ")})
			} else {
				got = f.api("GET", strings.TrimPrefix(k, "/api"), nil)
			}
			if !reflect.DeepEqual(got, g[k]) {
				t.Fatalf("v1.0.0 response differs for %s", k)
			}
		})
	}
}
func TestAllRoutes(t *testing.T) {
	f := setup(t)
	do := f.action
	p := "/projects/test"
	oval := p + "/oval-files/checks-oval.xml"
	proj := Object{"project_id": "test", "benchmark_id": "bench", "title": "Тест", "description": "Профиль"}
	do("get_version", "/version", nil)
	do("get_catalog", "/catalog?os=Ubuntu", nil)
	do("get_oval_type_schemas", "/oval-type-schemas", nil)
	do("get_knowledge", "/knowledge", nil)
	do("list_projects", "/projects", nil)
	do("projects_overview", "/projects/overview", nil)
	do("create_project", "/projects", proj)
	do("get_project", p, nil)
	do("update_benchmark", p+"/benchmark", Object{"title": "Другой"})
	do("add_profile", p+"/profiles", Object{"id": "prof", "title": "Профиль", "description": "Описание"})
	do("update_profile", p+"/profiles/prof", Object{"reference": "DOC"})
	do("create_oval_file", p+"/oval-files", Object{"filename": "checks.xml"})
	do("list_oval_files", p+"/oval-files", nil)
	do("get_oval_file", oval, nil)
	kind := "unix:sysctl_test"
	ids := map[string]string{"object": "oval:custom:obj:1", "state": "oval:custom:ste:1", "test": "oval:custom:tst:1", "variable": "oval:custom:var:1", "definition": "oval:custom:def:1"}
	inputs := map[string]Object{"variable": {"value": "4", "datatype": "int"}, "object": {"test_type": kind, "fields": Object{"name": "kernel.kptr_restrict"}}, "state": {"test_type": kind, "fields": Object{"value": Object{"var_ref": ids["variable"], "datatype": "int"}}}, "test": {"test_type": kind, "object_ref": ids["object"], "state_ref": ids["state"]}, "definition": {"title": "D", "description": "Description", "family": "unix", "platforms": []string{"Linux"}, "criteria": []Object{{"test_ref": ids["test"]}}}}
	for _, k := range []string{"variable", "object", "state", "test", "definition"} {
		body := inputs[k]
		body["id"] = ids[k]
		base := oval + "/" + k + "s"
		do("add_"+k, base, body)
		body["version"] = "2"
		do("update_"+k, base+"/"+ids[k], body)
	}
	rule := Object{"id": "rule", "title": "R", "description": "D", "check_href": "checks-oval.xml", "check_name": ids["definition"], "idents": []Object{{"system": "DOC", "value": "1"}}}
	do("add_rule", p+"/rules", rule)
	do("update_rule", p+"/rules/rule", Object{"title": "R2", "selected": true})
	do("set_select", p+"/profiles/prof/select", Object{"idref": "rule", "selected": true})
	if obj(do("validate_project", p+"/validate", nil))["valid"] != true {
		t.Fatal("valid project rejected")
	}
	if obj(do("get_rules_summary", p+"/rules/summary", nil))["rule"] == "" {
		t.Fatal("missing description")
	}
	do("add_catalog_check", p+"/catalog-checks", Object{"entry_id": "audit.package_installed", "os": "ALT Linux"})
	do("copy_project", p+"/copy", Object{"new_id": "copy"})
	do("rename_project", "/projects/copy/rename", Object{"new_id": "renamed"})
	do("delete_project", "/projects/renamed", nil)
	out := f.hit("GET", "/api"+p+"/export", "", nil, 200)
	f.called["export_project"] = true
	f.hit("POST", "/api/projects/import?project_id=restored", "application/zip", out, 200)
	f.called["import_project"] = true
	if !reflect.DeepEqual(do("get_project", p, nil), do("get_project", "/projects/restored", nil)) {
		t.Fatal("export/import changed project")
	}
	do("delete_select", p+"/profiles/prof/select/rule", nil)
	do("delete_rule", p+"/rules/rule", nil)
	do("delete_profile", p+"/profiles/prof", nil)
	for _, k := range []string{"definition", "test", "object", "state", "variable"} {
		do("delete_"+k, oval+"/"+k+"s/"+ids[k], nil)
	}
	do("delete_oval_file", oval, nil)
	concept := Object{"title": "Сервис проверки", "title_en": "Service check", "en": []string{"delta baseline"}, "checks": []string{"audit.package_installed"}, "hints": []Object{{"family": "DOC", "ref": "1"}}}
	c := obj(do("create_concept", "/knowledge/concepts", concept))
	id := field(c, "id")
	if !strings.HasPrefix(id, "user.") {
		t.Fatal(c)
	}
	concept["ru"] = []string{"проверить базовую конфигурацию"}
	do("update_concept", "/knowledge/concepts/"+id, concept)
	do("test_phrase", "/knowledge/test", Object{"text": "delta baseline"})
	do("update_synonyms", "/knowledge/synonyms", Object{"pairs": []Object{{"variant": "policy word", "canonical": "delta baseline"}}})
	layer := obj(do("export_user_knowledge", "/knowledge/user", nil))
	do("reset_concept", "/knowledge/concepts/"+id, nil)
	do("import_user_knowledge", "/knowledge/user", Object{"data": layer, "mode": "replace"})
	if !reflect.DeepEqual(do("export_user_knowledge", "/knowledge/user", nil), layer) {
		t.Fatal("knowledge round trip")
	}
	text := []byte("1. Security\n1.1 Disable remote root login over SSH.\n1.2 Disable remote root login over SSH.\n1.3 Review the policy.\n1.4 Archive.\n1.5 Miscellaneous.")
	a := f.hit("POST", "/api/documents/analyze?filename=policy.md", "application/octet-stream", text, 200)
	f.called["analyze_document"] = true
	ar := decodeObject(a)
	ms := rows(ar["matches"])
	if len(ms) != 5 {
		t.Fatal("item count")
	}
	ms[0]["decision"] = "audit.package_installed"
	ms[1]["decision"] = "audit.package_installed"
	ms[2]["decision"] = "manual"
	ms[3]["decision"] = "exclude"
	ms[4]["candidates"] = []any{}
	r := obj(do("draft_from_analysis", "/documents/draft-from-analysis", Object{"project_id": "draft", "title": "Requirements", "matches": ms}))
	sum := obj(r["summary"])
	if integer(sum["rules_created"]) != 1 || integer(sum["items_covered"]) != 2 || integer(sum["items_manual"]) != 1 || integer(sum["items_excluded"]) != 1 || integer(sum["items_unmatched"]) != 1 {
		t.Fatal(sum)
	}
	do("get_coverage", "/projects/draft/coverage", nil)
	b := f.hit("GET", "/api/projects/draft/coverage/report?lang=en", "", nil, 200)
	f.called["get_coverage_report"] = true
	if !bytes.Contains(b, []byte("Requirements coverage report")) {
		t.Fatal("wrong report")
	}
	f.hit("POST", "/api/documents/draft?filename=policy.txt&project_id=direct", "application/octet-stream", text, 200)
	f.called["draft_from_document"] = true
	for _, rt := range routes {
		if !f.called[rt.action] {
			t.Errorf("missing successful route %s %s", rt.method, rt.path)
		}
	}
}
func TestConcurrentUpdates(t *testing.T) {
	f := setup(t)
	id := "example_windows_password_policy"
	const n = 8
	var wg sync.WaitGroup
	errs := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			b := Object{"id": fmt.Sprintf("p%d", i), "title": "P", "description": "D"}
			for attempts := 0; attempts < 100; attempts++ {
				r := request(f.h, "POST", "/api/projects/"+id+"/profiles", "application/json", jsonBytes(b), nil)
				if r.Code == 200 {
					return
				}
				if r.Code != 503 {
					errs <- r.Body.String()
					return
				}
				time.Sleep(time.Millisecond)
			}
			errs <- "busy"
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
	if len(rows(obj(obj(f.api("GET", "/projects/"+id, nil))["benchmark"])["profiles"])) != n+1 {
		t.Fatal("concurrent update lost")
	}
}
func TestInvalidInputIsAtomic(t *testing.T) {
	f := setup(t)
	id := "example_astra_linux_baseline"
	dir := filepath.Join(filepath.Join(f.s.root.Name(), "projects"), id)
	before := f.s.load(id).files
	f.hit("POST", "/api/projects", "application/json", jsonBytes(Object{"project_id": id, "benchmark_id": "b", "title": "x", "description": "x"}), 400)
	f.hit("POST", "/api/projects/"+id+"/catalog-checks", "application/json", jsonBytes(Object{"entry_id": "unknown"}), 400)
	f.hit("POST", "/api/projects/"+id+"/oval-files/checks-oval.xml/objects", "application/json", jsonBytes(Object{"id": "new", "test_type": "unix:sysctl_test", "fields": Object{"invalid": "v"}}), 400)
	if !reflect.DeepEqual(before, f.s.load(id).files) {
		t.Fatal("failed operation modified data")
	}
	if e := os.Symlink(filepath.Join(dir, benchmarkFile), filepath.Join(dir, "link.xml")); e != nil {
		t.Fatal(e)
	}
	f.hit("GET", "/api/projects/"+id, "", nil, 400)
	for _, tc := range []struct {
		method, uri, mime string
		data              []byte
		code              int
	}{{"GET", "/api/projects/absent", "", nil, 404}, {"POST", "/api/projects", "text/plain", []byte("x"), 415}, {"POST", "/api/projects", "application/json", []byte("{"), 400}, {"POST", "/api/projects", "application/json", []byte("{}"), 422}, {"POST", "/api/documents/analyze?filename=a.pdf", "application/octet-stream", []byte("x"), 400}, {"POST", "/api/projects/import?project_id=bad", "application/zip", zipFiles(t, map[string]string{"one/two/a.xml": "<a/>"}), 400}} {
		f.hit(tc.method, tc.uri, tc.mime, tc.data, tc.code)
	}
	if f.s.exists(f.s.path("bad")) {
		t.Fatal("partial import")
	}
	for _, h := range []map[string]string{{"Origin": "https://unrelated.example"}, {"Sec-Fetch-Site": "cross-site"}} {
		r := request(f.h, "DELETE", "/api/projects/"+id, "", nil, h)
		if r.Code != 403 {
			t.Fatal(r.Code)
		}
	}
	if _, e := openStore(f.s.root.Name()); e == nil {
		t.Fatal("two writers locked the same data")
	}
}
