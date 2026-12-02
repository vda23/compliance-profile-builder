package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestCatalogExpansion(t *testing.T) {
	s, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for _, osName := range []string{"Ubuntu", "РЕД ОС", "Windows 11"} {
		t.Run(osName, func(t *testing.T) {
			p := s.fresh("catalog")
			d := benchmark(model("ProjectCreate", Object{"project_id": p.id, "benchmark_id": "benchmark", "xml_lang": "en-US", "title": "Test", "description": "Test"}))
			p.files[benchmarkFile] = xmlBytes(d)
			ed := newEditor(p, "")
			n := 0
			for _, e := range entries {
				if !applicable(e, osName) || e["manual"] == true {
					continue
				}
				ed.apply(Object{"entry_id": e["id"], "os": osName})
				n++
			}
			if n == 0 {
				t.Fatal("empty catalog")
			}
			ed.flush()
			v := validate(p, true)
			if v["valid"] != true {
				t.Fatal(v)
			}
			o := s.fresh("restored")
			importProfile(o, exportProfile(p))
			if !reflect.DeepEqual(p.view(), o.view()) {
				t.Fatal("export changed benchmark")
			}
			got := summaries(o, true)
			if len(got) != n {
				t.Fatal(len(got), n)
			}
		})
	}
}
func TestAllCatalogRecords(t *testing.T) {
	p := &project{"catalog", map[string][]byte{benchmarkFile: xmlBytes(benchmark(Object{"benchmark_id": "b", "xml_lang": "ru-RU", "status": "accepted", "title": "t", "description": "d", "version": "1"}))}}
	e := newEditor(p, "")
	technical, manual := 0, 0
	for _, c := range entries {
		if c["manual"] == true {
			manual++
			continue
		}
		e.apply(Object{"entry_id": c["id"]})
		technical++
	}
	e.flush()
	if technical != 87 || manual != 26 {
		t.Fatal(technical, manual)
	}
	if v := validate(p, false); v["valid"] != true {
		t.Fatal(v)
	}
}
func TestWordAndODT(t *testing.T) {
	const wns = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	word := zipFiles(t, map[string]string{"word/numbering.xml": `<w:numbering xmlns:w="` + wns + `"><w:abstractNum w:abstractNumId="a"><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum><w:num w:numId="4"><w:abstractNumId w:val="a"/></w:num></w:numbering>`, "word/styles.xml": `<w:styles xmlns:w="` + wns + `"><w:style w:styleId="policy"><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="4"/></w:numPr></w:pPr></w:style></w:styles>`, "word/document.xml": `<w:document xmlns:w="` + wns + `"><w:body><w:p><w:pPr><w:pStyle w:val="policy"/></w:pPr><w:r><w:t>Disable remote root login.</w:t></w:r></w:p></w:body></w:document>`})
	odt := zipFiles(t, map[string]string{"content.xml": `<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><text:list><text:list-item><text:p>System settings</text:p><text:list><text:list-item><text:p>Disable remote root login.</text:p></text:list-item></text:list></text:list-item></text:list></office:body></office:document-content>`})
	for name, input := range map[string][]byte{"doc.docx": word, "doc.odt": odt, "doc.txt": []byte("1. System settings\n1.1 Disable remote root login."), "doc.md": []byte("1.1 Disable remote root login.")} {
		t.Run(name, func(t *testing.T) {
			a := analyze(context.Background(), input, name, "Ubuntu", "", baseKnowledge)
			m := rows(a["matches"])
			if len(m) != 1 || field(m[0], "number") != "1.1" || len(rows(m[0]["candidates"])) == 0 || a["lang"] != "en" {
				t.Fatal(m)
			}
		})
	}
}
func TestArchiveBoundaries(t *testing.T) {
	f := setup(t)
	id := "example_windows_password_policy"
	p := f.s.load(id)
	good := zipFiles(t, map[string]string{"pack/new-name.xml": string(p.bytes(benchmarkFile)), "pack/checks-oval.xml": string(p.bytes("checks-oval.xml")), "__MACOSX/._a.xml": "metadata"})
	out := f.hit("POST", "/api/projects/import?project_id=wrapped", "application/zip", good, 200)
	if decodeObject(out)["xccdf_source_name"] != "new-name.xml" {
		t.Fatal("source name lost")
	}
	for _, files := range []map[string]string{{"one.xml": `<Benchmark xmlns="http://checklists.nist.gov/xccdf/1.2"/>`}, {"a.xml": "<!DOCTYPE t><t/>"}, {"a.xml": "<a/><b/>"}, {"a.xml": "<a>"}, {"a.xml": strings.Repeat("<a>", 129) + strings.Repeat("</a>", 129)}, {"folder/a.xml": string(p.bytes(benchmarkFile)), "b.xml": "<b/>"}, {"empty.xml": "<a/>"}, {"../x.xml": "<x/>"}} {
		f.hit("POST", "/api/projects/import?project_id=bad", "application/zip", zipFiles(t, files), 400)
		if f.s.exists(f.s.path("bad")) {
			t.Fatal("partial project visible")
		}
	}
}
func TestStorageAndReports(t *testing.T) {
	f := setup(t)
	p := f.s.load("example_astra_linux_baseline")
	d := p.bench()
	r := children(d.Root(), "Rule")[0]
	setAttr(child(child(r, "check"), "check-content-ref"), "name", "missing")
	p.files[benchmarkFile] = xmlBytes(d)
	if v := validate(p, true); v["valid"] != false {
		t.Fatal(v)
	}
	f.s.save(p, false)
	if v := obj(f.api("GET", "/projects/"+p.id+"/validate?lang=en", nil)); v["valid"] != false {
		t.Fatal(v)
	}
	report := Object{"document": "A < B", "summary": Object{}, "applied": []any{Object{"text": "<untrusted>", "number": "2.10"}}, "manual": []any{Object{"number": "2.9"}}}
	html := string(renderReport(p, report, "en"))
	if strings.Contains(html, "<untrusted>") || !strings.Contains(html, "&lt;untrusted&gt;") || strings.Index(html, "2.9") > strings.Index(html, "2.10") {
		t.Fatal("unsafe report or item ordering")
	}
	if e := os.WriteFile(filepath.Join(filepath.Join(f.s.root.Name(), "projects"), p.id, coverageFile), []byte("broken"), 0600); e != nil {
		t.Fatal(e)
	}
	f.hit("GET", "/api/projects/"+p.id+"/coverage", "", nil, 400)
}
func TestTransport(t *testing.T) {
	f := setup(t)
	for _, u := range []string{"/", "/static/js/core.js", "/static/img/profile-builder.png"} {
		r := request(f.h, "GET", u, "", nil, nil)
		if r.Code != 200 || r.Header().Get("Content-Security-Policy") == "" || r.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatal(u, r.Code)
		}
	}
	for _, uri := range []string{"/static/", "/reference/oval.json", "/data/projects", "/api/invalid"} {
		f.hit("GET", uri, "", nil, 404)
	}
	for _, orig := range []string{"null", "https://example.com/path", "ftp://example.com", "https://user@example.com", "https://example.com?q=1"} {
		if canonicalOrigin(orig) != "" {
			t.Fatal(orig)
		}
	}
	req := httptest.NewRequest("POST", "https://localhost/api/projects", nil)
	req.Header.Set("Origin", "https://localhost:443")
	if !allowedRequest(req, nil) {
		t.Fatal("same origin")
	}
	req.Header.Set("Origin", "https://ui.example")
	if !allowedRequest(req, map[string]bool{"https://ui.example:443": true}) {
		t.Fatal("explicit origin")
	}
	for _, args := range [][]string{{"--port", "70000"}, {"--cert", "cert.pem"}, {"--key", "key.pem"}, {"extra"}} {
		if run(context.Background(), args, &bytes.Buffer{}) == nil {
			t.Fatal(args)
		}
	}
	var out bytes.Buffer
	if e := run(context.Background(), []string{"--version"}, &out); e != nil || strings.TrimSpace(out.String()) != version {
		t.Fatal(out.String(), e)
	}
}
func TestKnowledgeEditsAndPersistence(t *testing.T) {
	f := setup(t)
	base := rows(baseKnowledge["concepts"])[0]
	id := field(base, "id")
	desired := Object{"title": "Edited", "title_en": base["title_en"], "ru": []string{"совершенно особая фраза"}, "en": base["en"], "checks": []string{"audit.package_installed"}, "hints": []Object{{"family": "Custom", "ref": "1"}}}
	f.api("PUT", "/knowledge/concepts/"+id, desired)
	s := f.s
	v := listIndex(rows(knowledgeView(s.layer())["concepts"]), id)
	if v["title"] != "Edited" || len(texts(v["hidden_ru"])) == 0 {
		t.Fatal("base patch was lost")
	}
	before := jsonBytes(s.layer())
	f.hit("POST", "/api/knowledge/user", "application/json", []byte(`{"data":{"concepts":{"bad":{"add_links":["unknown"]}}}}`), 400)
	after := jsonBytes(s.layer())
	if !bytes.Equal(before, after) {
		t.Fatal("failed import modified layer")
	}
	f.api("DELETE", "/knowledge/concepts/"+id, nil)
	if listIndex(rows(knowledgeView(s.layer())["concepts"]), id)["user_modified"] == true {
		t.Fatal("reset failed")
	}
	for _, word := range []string{"ssh", "регистрац"} {
		if len(newMatcher(baseKnowledge).search(word)) == 0 {
			t.Fatal("no prefix search results", word)
		}
	}
}
func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	defer func() {
		if recover() != context.Canceled {
			t.Fatal("expected cancellation")
		}
	}()
	analyze(ctx, []byte("1.1 Configure passwords."), "profile.txt", "", "", baseKnowledge)
}
func TestServiceShutdown(t *testing.T) {
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"--port", strconv.Itoa(port), "--data-dir", t.TempDir()}, io.Discard)
	}()
	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(4 * time.Second)
	for {
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%d/api/version", port))
		if err == nil {
			var m Object
			err = json.NewDecoder(resp.Body).Decode(&m)
			resp.Body.Close()
			if err != nil || m["version"] != version {
				t.Fatal(err, m)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestLoopbackHostPolicy(t *testing.T) {
	f := setup(t)
	handler := listenerHandler(f.s, "127.0.0.1", "https://profiles.example")
	for _, tc := range []struct {
		host   string
		status int
	}{{"127.0.0.1:8443", 200}, {"localhost:8443", 200}, {"[::1]:8443", 200}, {"profiles.example", 200}, {"unrelated.example", 421}} {
		req := httptest.NewRequest("GET", "http://localhost/api/version", nil)
		req.Host = tc.host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s: got %d", tc.host, w.Code)
		}
	}
}
func TestRecovery(t *testing.T) {
	dir := t.TempDir()
	stage := filepath.Join(dir, "projects", ".cpb-txn-stale")
	if e := os.MkdirAll(stage, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(stage, "partial"), []byte("partial"), 0600); e != nil {
		t.Fatal(e)
	}
	s, e := openStore(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer s.close()
	if _, e = os.Stat(stage); !os.IsNotExist(e) {
		t.Fatalf("stale staging directory: %v", e)
	}
}
