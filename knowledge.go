//go:build linux && amd64

package main

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

func emptyLayer() Object {
	return Object{"format": 1, "concepts": Object{}, "synonyms": Object{"add": []any{}, "hide": []any{}}}
}
func (s *store) layer() Object {
	dir := "knowledge"
	const name = "user-knowledge.json"
	if !s.exists(filepath.Join(dir, name)) {
		return emptyLayer()
	}
	m := decodeObject(s.readRegular(dir, name, maxBody))
	validateLayer(m)
	return m
}
func stringList(v any, maxItems, maxLen int) []string {
	out := []string{}
	if v == nil {
		return out
	}
	switch v.(type) {
	case []any, []string:
	default:
		reject("Ожидается список строк")
	}
	if len(seq(v)) > maxItems {
		reject("Список слишком велик")
	}
	for _, x := range seq(v) {
		s, ok := x.(string)
		if !ok || utf8.RuneCountInString(s) > maxLen {
			reject("Недопустимое значение списка")
		}
		s = strings.Join(strings.Fields(s), " ")
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}
func diff(a, b []string) []string {
	out := []string{}
	for _, s := range a {
		if !slices.Contains(b, s) {
			out = append(out, s)
		}
	}
	return out
}
func combined(base, hide, add []string) []string {
	a := diff(base, hide)
	return append(a, diff(add, a)...)
}
func hintKey(h Object) string { return field(h, "family") + "\x00" + field(h, "ref") }
func hintsDiff(a, b []Object) []Object {
	keys := map[string]bool{}
	for _, h := range b {
		keys[hintKey(h)] = true
	}
	out := []Object{}
	for _, h := range a {
		if !keys[hintKey(h)] {
			out = append(out, h)
			keys[hintKey(h)] = true
		}
	}
	return out
}
func cleanHints(v any) []Object {
	out := []Object{}
	if len(seq(v)) > 512 {
		reject("Слишком много ссылок")
	}
	for _, x := range seq(v) {
		h := obj(x)
		family := strings.TrimSpace(field(h, "family"))
		ref := strings.TrimSpace(field(h, "ref"))
		if family == "" || utf8.RuneCountInString(family) > 200 || utf8.RuneCountInString(ref) > 200 {
			reject("Некорректная ссылка на документ")
		}
		out = append(out, Object{"family": family, "ref": ref})
	}
	return hintsDiff(out, nil)
}
func pairList(v any) [][]string {
	out := [][]string{}
	seen := map[string]bool{}
	if len(seq(v)) > 512 {
		reject("Слишком много синонимов")
	}
	for _, x := range seq(v) {
		pair := texts(x)
		if len(pair) != 2 {
			reject("Ожидается пара синонимов")
		}
		a, b := strings.TrimSpace(pair[0]), strings.TrimSpace(pair[1])
		if a == "" || b == "" || strings.EqualFold(a, b) || utf8.RuneCountInString(a) > 120 || utf8.RuneCountInString(b) > 120 {
			reject("Некорректная пара синонимов")
		}
		key := strings.ToLower(a + "\x00" + b)
		if !seen[key] {
			out = append(out, []string{a, b})
			seen[key] = true
		}
	}
	return out
}
func pairMap(pairs [][]string) map[string]bool {
	m := map[string]bool{}
	for _, p := range pairs {
		m[strings.ToLower(strings.Join(p, "\x00"))] = true
	}
	return m
}
func basePairs() [][]string {
	out := [][]string{}
	for _, p := range rows(baseKnowledge["synonyms"]) {
		out = append(out, []string{field(p, "variant"), field(p, "canonical")})
	}
	return out
}
func pairDiff(a, b [][]string) []any {
	seen := pairMap(b)
	out := []any{}
	for _, p := range a {
		if !seen[strings.ToLower(strings.Join(p, "\x00"))] {
			out = append(out, p)
		}
	}
	return out
}
func validateLayer(m Object) {
	if m == nil || obj(m["concepts"]) == nil {
		reject("Некорректный формат правок базы знаний")
	}
	cs := obj(m["concepts"])
	if len(cs) > 1024 {
		reject("Слишком много тем")
	}
	for id, x := range cs {
		p := obj(x)
		if p == nil || id == "" || len(id) > 200 {
			reject("Некорректная тема")
		}
		for _, k := range []string{"add_links", "hide_links"} {
			for _, eid := range stringList(p[k], 256, 120) {
				catalogEntry(eid)
			}
		}
		for _, k := range []string{"add_ru", "add_en", "hide_ru", "hide_en"} {
			stringList(p[k], 128, 120)
		}
		for _, k := range []string{"add_hints", "hide_hints"} {
			cleanHints(p[k])
		}
		for _, k := range []string{"title", "title_en"} {
			if utf8.RuneCountInString(field(p, k)) > 200 {
				reject("Длинное название темы")
			}
		}
	}
	syn := obj(m["synonyms"])
	for _, k := range []string{"add", "hide"} {
		pairList(syn[k])
	}
}
func knowledgeView(layer Object) Object {
	patches := obj(layer["concepts"])
	base := rows(baseKnowledge["concepts"])
	concepts := make([]Object, 0, len(base))
	items := slices.Clone(base)
	for _, id := range keys(patches) {
		p := obj(patches[id])
		if p["new"] == true && listIndex(base, id) == nil {
			items = append(items, Object{"id": id, "themes": []string{"Пользовательские темы"}, "title": id, "user_created": true})
		}
	}
	for _, c := range items {
		p := obj(patches[field(c, "id")])
		if len(p) == 0 {
			concepts = append(concepts, c)
			continue
		}
		m := merge(c, Object{"user_modified": true})
		for _, k := range []string{"title", "title_en", "themes"} {
			if p[k] != nil && p[k] != "" {
				m[k] = p[k]
			}
		}
		for _, k := range []string{"ru", "en"} {
			base := texts(c[k])
			add, hide := texts(p["add_"+k]), texts(p["hide_"+k])
			m[k] = combined(base, hide, add)
			m["user_"+k] = diff(add, base)
			m["hidden_"+k] = diff(base, diff(base, hide))
		}
		hints := hintsDiff(rows(c["doc_hints"]), rows(p["hide_hints"]))
		for _, h := range hintsDiff(rows(p["add_hints"]), hints) {
			h = merge(h, Object{"user": true, "verify": false, "ref_en": h["ref"], "family_en": h["family"]})
			hints = append(hints, h)
		}
		m["doc_hints"] = hints
		ids := combined(append(texts(c["checks"]), texts(c["measures"])...), texts(p["hide_links"]), texts(p["add_links"]))
		checks, measures := []string{}, []string{}
		for _, id := range ids {
			if catalogEntry(id)["manual"] == true {
				measures = append(measures, id)
			} else {
				checks = append(checks, id)
			}
		}
		m["checks"] = checks
		m["measures"] = measures
		concepts = append(concepts, m)
	}
	syn := obj(layer["synonyms"])
	shown := []Object{}
	for _, p := range pairDiff(basePairs(), pairList(syn["hide"])) {
		v := texts(p)
		shown = append(shown, Object{"variant": v[0], "canonical": v[1], "user": false})
	}
	for _, v := range pairList(syn["add"]) {
		shown = append(shown, Object{"variant": v[0], "canonical": v[1], "user": true})
	}
	families := map[string]int{}
	themes := map[string]bool{}
	for _, c := range concepts {
		seen := map[string]bool{}
		for _, h := range rows(c["doc_hints"]) {
			seen[field(h, "family")] = true
		}
		for f := range seen {
			families[f]++
		}
		for _, t := range texts(c["themes"]) {
			themes[t] = true
		}
	}
	famEN := Object{}
	for f := range families {
		famEN[f] = fallback(field(obj(baseKnowledge["families_en"]), f), f)
	}
	themeEN := Object{}
	for t := range themes {
		themeEN[t] = fallback(field(obj(baseKnowledge["themes_en"]), t), t)
	}
	return Object{"families": families, "families_en": famEN, "themes_en": themeEN, "concepts": concepts, "synonyms": shown}
}

var slugChars = regexp.MustCompile(`[^a-z0-9]+`)

func conceptID(title string) string {
	ru := []rune("абвгдеёжзийклмнопрстуфхцчшщъыьэюя")
	latin := strings.Split("a b v g d e e zh z i y k l m n o p r s t u f h ts ch sh shch _ y _ e yu ya", " ")
	var out strings.Builder
	for _, r := range strings.ToLower(title) {
		n := slices.Index(ru, r)
		if n >= 0 {
			out.WriteString(latin[n])
		} else {
			out.WriteRune(r)
		}
	}
	return "user." + fallback(strings.Trim(clipped(slugChars.ReplaceAllString(out.String(), "_"), 40), "_"), "topic")
}
func setConcept(layer Object, id string, b Object, create bool) string {
	patches := obj(layer["concepts"])
	title := strings.TrimSpace(fallback(field(b, "title"), field(b, "title_en")))
	en := strings.TrimSpace(field(b, "title_en"))
	if title == "" || utf8.RuneCountInString(title) > 200 || utf8.RuneCountInString(en) > 200 {
		reject("Некорректное название темы")
	}
	if create {
		base := conceptID(title)
		id = base
		for i := 2; patches[id] != nil; i++ {
			id = base + "_" + strconv.Itoa(i)
		}
	}
	c := listIndex(rows(baseKnowledge["concepts"]), id)
	isNew := c == nil
	if isNew && !create && obj(patches[id])["new"] != true {
		missing("Тема не найдена")
	}
	patch := Object{}
	if isNew {
		patch["new"] = true
		patch["themes"] = []string{"Пользовательские темы"}
	}
	if title != field(c, "title") {
		patch["title"] = title
	}
	if en != "" && en != field(c, "title_en") {
		patch["title_en"] = en
	}
	count := 0
	for _, k := range []string{"ru", "en", "links"} {
		src := k
		base := texts(c[k])
		if k == "links" {
			src = "checks"
			base = append(texts(c["checks"]), texts(c["measures"])...)
		}
		v := stringList(b[src], 128, 120)
		if k == "links" {
			for _, eid := range v {
				catalogEntry(eid)
			}
		} else {
			count += len(v)
		}
		if d := diff(v, base); len(d) > 0 {
			patch["add_"+k] = d
		}
		if d := diff(base, v); len(d) > 0 {
			patch["hide_"+k] = d
		}
	}
	if count == 0 {
		reject("Нужна хотя бы одна формулировка")
	}
	h, base := cleanHints(b["hints"]), rows(c["doc_hints"])
	if d := hintsDiff(h, base); len(d) > 0 {
		patch["add_hints"] = d
	}
	if d := hintsDiff(base, h); len(d) > 0 {
		patch["hide_hints"] = d
	}
	if len(patch) == 0 {
		delete(patches, id)
	} else {
		patches[id] = patch
	}
	return id
}
func (s *store) knowledgeEdit(action, id string, b Object) any {
	layer := s.layer()
	ps := obj(layer["concepts"])
	var result any
	switch action {
	case "create", "update":
		id = setConcept(layer, id, b, action == "create")
		result = listIndex(rows(knowledgeView(layer)["concepts"]), id)
	case "reset":
		p := obj(ps[id])
		if p == nil {
			reject("У темы нет правок")
		}
		delete(ps, id)
		result = Object{"id": id, "deleted": p["new"] == true, "reset": p["new"] != true}
	case "synonyms":
		a := []any{}
		for _, p := range rows(b["pairs"]) {
			a = append(a, []string{field(p, "variant"), field(p, "canonical")})
		}
		want := pairList(a)
		base := basePairs()
		layer["synonyms"] = Object{"add": pairDiff(want, base), "hide": pairDiff(base, want)}
		result = Object{"synonyms": knowledgeView(layer)["synonyms"]}
	case "import":
		incoming := obj(b["data"])
		validateLayer(incoming)
		mode := fallback(field(b, "mode"), "merge")
		if mode == "replace" {
			layer = emptyLayer()
		} else if mode != "merge" {
			reject("Некорректный режим импорта")
		}
		for k, v := range obj(incoming["concepts"]) {
			obj(layer["concepts"])[k] = v
		}
		syn := obj(layer["synonyms"])
		for _, k := range []string{"add", "hide"} {
			syn[k] = append(seq(syn[k]), pairDiff(pairList(obj(incoming["synonyms"])[k]), pairList(syn[k]))...)
		}
		result = Object{"concepts": len(obj(incoming["concepts"])), "mode": mode}
	}
	validateLayer(layer)
	s.saveLayer(layer)
	return result
}
