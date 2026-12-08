//go:build linux && amd64

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"unicode/utf8"
)

type download struct {
	data       []byte
	mime, name string
}

const csp = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func canonicalOrigin(s string) string {
	u, e := url.Parse(s)
	if e != nil || u.User != nil || u.Opaque != "" || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = choose(u.Scheme == "https", "80", "443")
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}
func allowedRequest(r *http.Request, allowed map[string]bool) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	o := canonicalOrigin(origin)
	if o == "" {
		return false
	}
	if allowed[o] {
		return true
	}
	scheme := choose(r.TLS != nil, "http", "https")
	return o == canonicalOrigin(scheme+"://"+r.Host) && r.Header.Get("Sec-Fetch-Site") != "cross-site"
}
func jsonResponse(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func recoverHTTP(w http.ResponseWriter) {
	if v := recover(); v != nil {
		if p, ok := v.(problem); ok {
			jsonResponse(w, p.status, Object{"detail": p.message})
			return
		}
		log.Printf("request failed: %v", v)
		jsonResponse(w, 500, Object{"detail": "Внутренняя ошибка сервера"})
	}
}
func newHandler(s *store, origins string) http.Handler {
	allowed := map[string]bool{}
	for _, o := range strings.Split(origins, ",") {
		if k := canonicalOrigin(strings.TrimSpace(o)); k != "" {
			allowed[k] = true
		}
	}
	mux := http.NewServeMux()
	slots := make(chan struct{}, 4)
	for _, rt := range routes {
		mux.HandleFunc(rt.method+" "+rt.path, func(w http.ResponseWriter, r *http.Request) {
			defer recoverHTTP(w)
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				jsonResponse(w, 503, Object{"detail": "Сервис занят, повторите запрос"})
				return
			}
			var raw []byte
			b := Object{}
			write := r.Method != "GET" && r.Method != "HEAD"
			if write {
				if !allowedRequest(r, allowed) {
					jsonResponse(w, 403, Object{"detail": "Недопустимый Origin"})
					return
				}
				if rt.body == "json" || rt.body == "raw" {
					ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
					if (rt.body == "json" && ct != "application/json") || (rt.body == "raw" && (ct == "" || ct == "text/plain" || ct == "multipart/form-data" || ct == "application/x-www-form-urlencoded")) {
						jsonResponse(w, 415, Object{"detail": "Недопустимый Content-Type"})
						return
					}
					var e error
					raw, e = io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
					if e != nil {
						var lim *http.MaxBytesError
						if errors.As(e, &lim) {
							jsonResponse(w, 413, Object{"detail": "Слишком большой запрос"})
							return
						}
						reject("Не удалось прочитать тело запроса")
					}
					if rt.body == "json" && len(raw) > 0 {
						if !utf8.Valid(raw) {
							reject("Некорректная кодировка JSON")
						}
						b = decodeObject(raw)
					}
				}
			}
			if write {
				s.mu.Lock()
				defer s.mu.Unlock()
			} else {
				s.mu.RLock()
				defer s.mu.RUnlock()
			}
			res := s.dispatch(r, rt, b, raw)
			if f, ok := res.(download); ok {
				w.Header().Set("Content-Type", f.mime)
				w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.name}))
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write(f.data)
				return
			}
			jsonResponse(w, 200, res)
		})
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 404, Object{"detail": "Метод API не найден"})
	})
	web, _ := fs.Sub(resources, "frontend")
	files := http.FileServerFS(web)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" && r.Method != "HEAD" {
			http.Error(w, "Method not allowed", 405)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if !fs.ValidPath(name) || (name != "index.html" && !strings.HasPrefix(name, "static/")) {
			http.NotFound(w, r)
			return
		}
		if st, e := fs.Stat(web, name); e != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if r.TLS != nil {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		mux.ServeHTTP(w, r)
	})
}
func (s *store) overview(id string) (v Object) {
	v = Object{"id": id, "title": id, "rules": 0, "draft": false, "has_coverage": false, "error": nil}
	defer func() {
		if recover() != nil {
			v["error"] = "Не удалось прочитать проект"
		}
	}()
	p := s.load(id)
	_, v["has_coverage"] = p.files[coverageFile]
	b := benchView(p.bench().Root())
	v["title"] = fallback(field(b, "title"), id)
	v["rules"] = len(rows(b["rules"]))
	v["draft"] = b["status"] == "draft"
	return
}
func (s *store) dispatch(r *http.Request, rt route, b Object, raw []byte) any {
	q := r.URL.Query()
	id, x, y, n := r.PathValue("p"), r.PathValue("x"), r.PathValue("y"), r.PathValue("f")
	en := q.Get("lang") == "en"
	action := rt.action
	switch action {
	case "get_version":
		return Object{"version": version}
	case "get_oval_type_schemas":
		return registry
	case "get_catalog":
		return publicCatalog(q.Get("os"))
	case "get_knowledge":
		return knowledgeView(s.layer())
	case "export_user_knowledge":
		return s.layer()
	case "create_concept", "update_concept", "reset_concept":
		return s.knowledgeEdit(strings.TrimSuffix(action, "_concept"), x, b)
	case "update_synonyms":
		return s.knowledgeEdit("synonyms", "", b)
	case "import_user_knowledge":
		return s.knowledgeEdit("import", "", b)
	case "test_phrase":
		text := strings.TrimSpace(field(b, "text"))
		if text == "" || utf8.RuneCountInString(text) > 2000 {
			reject("Введите один пункт требования, до 2000 символов")
		}
		matcher := newMatcher(knowledgeView(s.layer()))
		m := matcher.match(Object{"number": "—", "text": text, "lang": "ru", "section": ""}, "", "", "")
		c := rows(m["concepts"])
		cand := rows(m["candidates"])
		search := []Object{}
		if len(c) == 0 {
			search = matcher.search(text)
		}
		return Object{"concepts": c[:min(5, len(c))], "candidates": cand[:min(3, len(cand))], "confidence": m["confidence"], "search": search}
	case "list_projects":
		return s.ids()
	case "projects_overview":
		out := []Object{}
		for _, id := range s.ids() {
			out = append(out, s.overview(id))
		}
		return out
	case "create_project":
		in := model("ProjectCreate", b)
		p := s.fresh(field(in, "project_id"))
		p.files[benchmarkFile] = xmlBytes(benchmark(in))
		s.save(p, true)
		return p.view()
	case "import_project":
		p := s.fresh(q.Get("project_id"))
		out := importProfile(p, raw)
		s.save(p, true)
		return out
	case "analyze_document", "draft_from_document":
		var p *project
		if action == "draft_from_document" {
			p = s.fresh(q.Get("project_id"))
		}
		a := analyze(r.Context(), raw, q.Get("filename"), q.Get("os"), q.Get("pack"), knowledgeView(s.layer()))
		if p == nil {
			return a
		}
		out := draft(r.Context(), p, rows(a["matches"]), fallback(q.Get("title"), q.Get("filename")), q.Get("os"), q.Get("min_confidence"), field(a, "lang"))
		s.save(p, true)
		return out
	case "draft_from_analysis":
		p := s.fresh(field(b, "project_id"))
		ms := rows(b["matches"])
		if len(ms) != len(seq(b["matches"])) {
			reject("Повреждены данные разбора")
		}
		out := draft(r.Context(), p, ms, field(b, "title"), field(b, "os"), field(b, "min_confidence"), field(b, "lang"))
		s.save(p, true)
		return out
	case "rename_project":
		dst := field(b, "new_id")
		s.rename(id, dst)
		return Object{"id": dst}
	case "delete_project":
		s.remove(id)
		return Object{"ok": true}
	}
	p := s.load(id)
	switch action {
	case "get_project":
		return p.view()
	case "copy_project":
		dst := s.fresh(field(b, "new_id"))
		dst.files = p.files
		d := dst.bench()
		t := child(d.Root(), "title")
		if t != nil {
			t.SetText(t.Text() + " (копия)")
		}
		dst.files[benchmarkFile] = xmlBytes(d)
		s.save(dst, true)
		return Object{"id": dst.id}
	case "export_project":
		return download{exportProfile(p), "application/zip", id + ".zip"}
	case "validate_project":
		return validate(p, en)
	case "get_rules_summary":
		return summaries(p, en)
	case "get_coverage", "get_coverage_report":
		report := decodeObject(p.bytes(coverageFile))
		if action == "get_coverage" {
			return report
		}
		return download{renderReport(p, report, fallback(q.Get("lang"), field(report, "lang"))), "text/html; charset=utf-8", "coverage-" + id + ".html"}
	case "add_catalog_check":
		ed := newEditor(p, field(b, "filename"))
		v := ed.apply(b)
		ed.flush()
		s.save(p, false)
		return v
	case "list_oval_files":
		out := []Object{}
		for _, n := range p.ovals() {
			out = append(out, ovalView(p.oval(n).Root(), n))
		}
		return out
	case "create_oval_file":
		n = p.newOval(b)
		s.save(p, false)
		return ovalView(p.oval(n).Root(), n)
	case "get_oval_file":
		return ovalView(p.oval(n).Root(), n)
	case "delete_oval_file":
		ovalName(n)
		p.bytes(n)
		delete(p.files, n)
		s.save(p, false)
		return Object{"ok": true}
	}
	if n != "" {
		d := p.oval(n)
		group := strings.Split(rt.path, "/")[6]
		editOval(d.Root(), rt.method, group, x, b)
		p.files[n] = xmlBytes(d)
		s.save(p, false)
		return ovalView(d.Root(), n)
	}
	kind := ""
	switch {
	case strings.Contains(rt.path, "/select"):
		kind = "select"
	case strings.Contains(rt.path, "/profiles"):
		kind = "profiles"
	case strings.Contains(rt.path, "/rules"):
		kind = "rules"
	case path.Base(rt.path) == "benchmark":
		kind = "benchmark"
	default:
		panic(fmt.Errorf("unhandled route %s", rt.path))
	}
	d := p.bench()
	changeBench(d.Root(), rt.method, kind, x, y, b)
	p.files[benchmarkFile] = xmlBytes(d)
	s.save(p, false)
	return benchView(d.Root())
}

// Loopback listeners accept local host names and explicitly configured proxy origins.
func listenerHandler(s *store, host, origins string) http.Handler {
	h := newHandler(s, origins)
	if !net.ParseIP(host).IsLoopback() && !strings.EqualFold(host, "localhost") {
		return h
	}
	trusted := map[string]bool{}
	for _, o := range strings.Split(origins, ",") {
		if origin := canonicalOrigin(strings.TrimSpace(o)); origin != "" {
			u, _ := url.Parse(origin)
			trusted[strings.ToLower(u.Hostname())] = true
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := url.Parse("//" + r.Host)
		if err != nil {
			http.Error(w, "Invalid Host", 400)
			return
		}
		n := strings.ToLower(u.Hostname())
		if n != "localhost" && !net.ParseIP(n).IsLoopback() && !trusted[n] {
			http.Error(w, "Unrecognized Host", 421)
			return
		}
		h.ServeHTTP(w, r)
	})
}
