//go:build linux && amd64

package main

import (
	"fmt"
	"github.com/beevik/etree"
	"regexp"
	"strconv"
	"strings"
)

func applicable(e Object, osName string) bool {
	oses := texts(obj(e["platforms"])["os"])
	low := strings.ToLower(osName)
	if low == "" || len(oses) == 0 {
		return true
	}
	for _, o := range oses {
		o = strings.ToLower(o)
		if strings.Contains(low, o) || strings.Contains(o, low) {
			return true
		}
	}
	return false
}
func publicCatalog(osName string) Object {
	out := []Object{}
	for _, e := range entries {
		if applicable(e, osName) {
			out = append(out, obj(e["public"]))
		}
	}
	return Object{"categories": catalogData["categories"], "categories_en": catalogData["categories_en"], "entries": out}
}

var placeholder = regexp.MustCompile(`\{\{(\w+)\}\}`)

func substitute(v any, params Object) string {
	return placeholder.ReplaceAllStringFunc(str(v), func(s string) string {
		k := s[2 : len(s)-2]
		if params[k] == nil {
			reject("Неизвестный параметр %q", k)
		}
		return str(params[k])
	})
}
func platformFamily(osName string) string {
	low := strings.ToLower(osName)
	for _, term := range []string{"ред ос", "red os", "redos", "alt", "альт", "sberlinux", "slo"} {
		if strings.Contains(low, term) {
			return "rpm"
		}
	}
	return "deb"
}
func paramValues(entry, overrides Object, osName string) Object {
	out := Object{}
	for _, p := range rows(entry["params"]) {
		v := p["default"]
		if v == nil {
			v = ""
		}
		if by := obj(p["default_by_family"]); osName != "" && by[platformFamily(osName)] != nil {
			v = by[platformFamily(osName)]
		}
		out[field(p, "name")] = v
	}
	for k, v := range overrides {
		if v != nil && str(v) != "" {
			out[k] = v
		}
	}
	return out
}
func localized(e Object, k string, en bool) string {
	if en && field(e, k+"_en") != "" {
		return field(e, k+"_en")
	}
	return field(e, k)
}
func catalogEntry(id string) Object {
	e := listIndex(entries, id)
	if e == nil {
		reject("В каталоге нет проверки %q", id)
	}
	return e
}

type editor struct {
	p           *project
	name        string
	bench, oval *etree.Document
	ns          string
	next        map[string]int
	ruleNum     int
}

var ovalID = regexp.MustCompile(`^oval:([A-Za-z0-9_.-]+):(def|tst|obj|ste|var):([0-9]+)$`)

func newEditor(p *project, name string) *editor {
	if name == "" {
		if files := p.ovals(); len(files) > 0 {
			name = files[0]
		} else {
			name = p.newOval(Object{"filename": "checks"})
		}
	}
	e := &editor{p: p, name: name, bench: p.bench(), oval: p.oval(name), next: map[string]int{}, ns: "custom"}
	for _, g := range ovalGroups {
		sec := child(e.oval.Root(), g)
		if sec == nil {
			continue
		}
		for _, x := range sec.ChildElements() {
			if m := ovalID.FindStringSubmatch(atext(x, "id")); m != nil {
				e.ns = m[1]
				goto found
			}
		}
	}
found:
	for _, file := range p.ovals() {
		doc := e.oval
		if file != name {
			doc = p.oval(file)
		}
		for _, g := range ovalGroups {
			sec := child(doc.Root(), g)
			if sec == nil {
				continue
			}
			for _, x := range sec.ChildElements() {
				if m := ovalID.FindStringSubmatch(atext(x, "id")); m != nil && m[1] == e.ns {
					n, err := strconv.Atoi(m[3])
					if err != nil || n > 1_000_000_000 {
						reject("Слишком большое числовое значение ID")
					}
					e.next[m[2]] = max(e.next[m[2]], n)
				}
			}
		}
	}
	for _, r := range children(e.bench.Root(), "Rule") {
		if n, err := strconv.Atoi(strings.TrimPrefix(atext(r, "id"), "xccdf_custom_rule_")); err == nil {
			e.ruleNum = max(e.ruleNum, n)
		}
	}
	return e
}
func (e *editor) flush() {
	e.p.files[benchmarkFile] = xmlBytes(e.bench)
	e.p.files[e.name] = xmlBytes(e.oval)
}
func (e *editor) apply(in Object) Object {
	entry := catalogEntry(field(in, "entry_id"))
	if entry["manual"] == true {
		reject("Для организационной меры правило OVAL не создаётся")
	}
	en := strings.HasPrefix(strings.ToLower(atext(e.bench.Root(), "xml:lang")), "en")
	title := localized(entry, "title", en)
	osName := field(in, "os")
	params := paramValues(entry, obj(in["params"]), osName)
	created := map[string][]string{}
	for _, g := range append([]string{"rules"}, ovalGroups...) {
		created[g] = []string{}
	}
	add := func(g, k string, m Object) string {
		e.next[k]++
		id := fmt.Sprintf("oval:%s:%s:%d", e.ns, k, e.next[k])
		m["id"] = id
		editOval(e.oval.Root(), "POST", g, "", m)
		created[g] = append(created[g], id)
		return id
	}
	specs := rows(entry["checks"])
	if len(specs) == 0 {
		specs = []Object{obj(entry["check"])}
	}
	criteria := []any{}
	for _, spec := range specs {
		kind := field(spec, "type")
		object := Object{}
		for k, v := range obj(spec["object"]) {
			if k == "name" && kind == "pkg" && obj(v) != nil {
				v = obj(v)[platformFamily(osName)]
			}
			object[k] = substitute(v, params)
		}
		if kind == "pkg" {
			kind = "linux:dpkginfo_test"
			if platformFamily(osName) == "rpm" {
				kind = "linux:rpminfo_test"
			}
		}
		id := add("objects", "obj", Object{"test_type": kind, "fields": object, "comment": title})
		stateFields := Object{}
		values := obj(spec["state"])
		for _, k := range keys(values) {
			v := values[k]
			m := obj(v)
			if m == nil {
				m = Object{"value": v}
			}
			typ := fallback(field(m, "datatype"), "string")
			op := fallback(field(m, "operation"), "equals")
			vid := add("variables", "var", Object{"datatype": typ, "value": substitute(m["value"], params), "comment": choose(en, "Ожидаемое значение: ", "Expected value: ") + title})
			stateFields[k] = Object{"var_ref": vid, "datatype": typ, "operation": op}
		}
		test := Object{"test_type": kind, "object_ref": id, "check": spec["check"], "check_existence": spec["check_existence"], "comment": choose(en, "Проверка: ", "Check: ") + title}
		if len(stateFields) > 0 {
			test["state_ref"] = add("states", "ste", Object{"test_type": kind, "fields": stateFields, "comment": choose(en, "Ожидаемое значение: ", "Expected value: ") + title})
		}
		tid := add("tests", "tst", test)
		criteria = append(criteria, Object{"test_ref": tid, "comment": test["comment"]})
	}
	platform := obj(entry["platforms"])
	oses := seq(platform["os"])
	if osName != "" {
		oses = []any{osName}
	}
	did := add("definitions", "def", Object{"title": title, "description": localized(entry, "description", en), "family": fallback(field(platform, "family"), "unix"), "platforms": oses, "criteria": criteria})
	idents := seq(entry["refs"])
	if field(in, "ident_system") != "" && field(in, "ident_value") != "" {
		idents = []any{Object{"system": in["ident_system"], "value": in["ident_value"]}}
	}
	e.ruleNum++
	rid := fmt.Sprintf("xccdf_custom_rule_%d", e.ruleNum)
	changeBench(e.bench.Root(), "POST", "rules", "", "", Object{"id": rid, "title": title, "description": fallback(localized(entry, "rationale", en), localized(entry, "description", en)), "idents": idents, "check_href": e.name, "check_name": did})
	if in["add_to_profiles"] != false {
		for _, p := range children(e.bench.Root(), "Profile") {
			setSelect(p, rid, true)
		}
	}
	created["rules"] = append(created["rules"], rid)
	return Object{"entry_id": entry["id"], "manual": false, "created": created, "filename": e.name}
}
