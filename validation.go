//go:build linux && amd64

package main

import (
	"fmt"
	"strings"
)

type validation struct {
	en     bool
	issues []Object
	valid  bool
}

func (v *validation) add(level, path, ru, en string, args ...any) {
	v.issues = append(v.issues, Object{"level": level, "path": path, "message": fmt.Sprintf(choose(v.en, ru, en), args...)})
	if level == "error" {
		v.valid = false
	}
}
func (v *validation) required(m Object, where string, fields ...string) {
	for _, k := range fields {
		if field(m, k) == "" {
			v.add("error", where, "Не заполнено поле %s.", "Missing field %s.", k)
		}
	}
}
func validate(p *project, en bool) Object {
	v := validation{en, []Object{}, true}
	if p.files[benchmarkFile] == nil {
		v.add("error", "archive", "Отсутствует benchmark-xccdf.xml.", "Missing benchmark-xccdf.xml.")
		return Object{"valid": false, "issues": v.issues}
	}
	b := benchView(p.bench().Root())
	v.required(b, "benchmark", "id", "xml_lang", "status", "title", "description", "version")
	files := p.ovals()
	if len(files) == 0 {
		v.add("error", "archive", "В проекте нет OVAL-файлов.", "No OVAL files in the project.")
	}
	defs := map[string]map[string]bool{}
	all := map[string]bool{}
	for _, f := range files {
		d := ovalView(p.oval(f).Root(), f)
		defs[f] = map[string]bool{}
		idx := map[string]map[string]Object{}
		for _, g := range ovalGroups {
			idx[g] = map[string]Object{}
			for _, o := range rows(d[g]) {
				id := field(o, "id")
				idx[g][id] = o
				if !ovalID.MatchString(id) {
					v.add("error", f, "Некорректный идентификатор OVAL %q.", "Invalid OVAL identifier %q.", id)
				}
				if all[id] {
					v.add("error", f, "Повторяется идентификатор %q.", "Duplicate identifier %q.", id)
				}
				all[id] = true
			}
		}
		for _, o := range rows(d["definitions"]) {
			id := field(o, "id")
			defs[f][id] = true
			where := f + "#definition:" + id
			v.required(o, where, "title", "description")
			if o["family"] == nil {
				v.add("warning", where, "Не указано семейство ОС.", "Missing affected OS family.")
			}
			if len(seq(o["criteria"])) == 0 {
				v.add("error", where, "Нет критериев определения.", "Definition contains no criteria.")
			}
			for _, c := range rows(o["criteria"]) {
				ref := field(c, "test_ref")
				if idx["tests"][ref] == nil {
					v.add("error", where, "Не найден тест %q.", "Test %q does not exist.", ref)
				}
			}
		}
		for _, o := range rows(d["tests"]) {
			where := f + "#test:" + field(o, "id")
			kind := field(o, "type")
			if registryTypes[kind] == nil {
				v.add("error", where, "Неизвестный тип теста.", "Unrecognized test type.")
			}
			for _, g := range []string{"objects", "states"} {
				k := strings.TrimSuffix(g, "s") + "_ref"
				ref := field(o, k)
				if ref == "" && g == "states" {
					continue
				}
				target := idx[g][ref]
				if target == nil || field(target, "type") != kind {
					v.add("error", where, "Ссылка %s=%q отсутствует или ведёт к несовместимому типу.", "Unresolved or incompatible reference %s=%q.", k, ref)
				}
			}
		}
		for _, o := range rows(d["states"]) {
			for _, fval := range obj(o["fields"]) {
				ref := field(obj(fval), "var_ref")
				if ref != "" && idx["variables"][ref] == nil {
					v.add("error", f+"#state:"+field(o, "id"), "Не найдена переменная %q.", "Variable %q does not exist.", ref)
				}
			}
		}
	}
	ruleIDs := map[string]bool{}
	for _, group := range []string{"rules", "profiles"} {
		items := rows(b[group])
		if len(items) == 0 {
			v.add("warning", "benchmark", "Раздел %s пуст.", "Empty %s section.", group)
		}
		seen := map[string]bool{}
		for _, o := range items {
			id := field(o, "id")
			where := strings.TrimSuffix(group, "s") + ":" + id
			v.required(o, where, "id", "title", "description")
			if seen[id] {
				v.add("error", where, "Повторяется ID %q.", "Duplicate ID %q.", id)
			}
			seen[id] = true
			if group == "rules" {
				ruleIDs[id] = true
				if len(seq(o["idents"])) == 0 {
					v.add("warning", where, "Правило без ident.", "Rule has no ident.")
				}
				fn, did := field(o, "check_href"), field(o, "check_name")
				if !defs[fn][did] {
					v.add("error", where, "Не найдена ссылка на OVAL %s#%s.", "OVAL reference %s#%s does not exist.", fn, did)
				}
			} else {
				if len(seq(o["selects"])) == 0 {
					v.add("warning", where, "В профиле нет select.", "Profile contains no selects.")
				}
				for _, sel := range rows(o["selects"]) {
					rid := field(sel, "idref")
					if !ruleIDs[rid] {
						v.add("error", where, "Не найдено правило %q.", "Rule %q does not exist.", rid)
					}
				}
			}
		}
	}
	return Object{"valid": v.valid, "issues": v.issues}
}
