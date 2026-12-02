//go:build linux && amd64

package main

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"slices"
	"strings"
	"time"
)

func reason(kind string, e Object) Object {
	pair := texts(obj(messages["reasons"])[kind])
	return Object{"reason": fallback(field(e, "notes"), pair[0]), "reason_en": fallback(localized(e, "notes", true), pair[1])}
}
func draft(ctx context.Context, p *project, matches []Object, title, osName, floor, lang string) Object {
	if len(matches) == 0 || len(matches) > 2000 {
		reject("Требуется от 1 до 2000 пунктов")
	}
	if lang != "ru" && lang != "en" {
		lang = docLang(matches)
	}
	en := lang == "en"
	disc := texts(messages["disclaimers"])
	note := choose(en, disc[0], disc[1])
	floor = fallback(floor, "средняя")
	ranks := map[string]int{"нет": 0, "низкая": 1, "средняя": 2, "высокая": 3}
	threshold, ok := ranks[floor]
	if !ok {
		reject("Неизвестный порог уверенности")
	}
	title = clipped(fallback(title, "Загруженный документ"), 200)
	b := model("ProjectCreate", Object{"project_id": p.id, "benchmark_id": "xccdf_custom_benchmark_" + strings.ReplaceAll(p.id, "-", "_"), "xml_lang": choose(en, "ru-RU", "en-US"), "status": "draft", "title": title, "description": title + "\n\n" + note})
	p.files[benchmarkFile] = xmlBytes(benchmark(b))
	ed := newEditor(p, "")
	groups := map[string][]Object{"applied": {}, "manual": {}, "excluded": {}, "skipped": {}}
	rules := map[string]string{}
	for _, m := range matches {
		must(ctx.Err())
		number := clipped(field(m, "number"), 40)
		if number == "" {
			reject("Пункт без номера")
		}
		r := Object{"number": number, "text": clipped(field(m, "text"), 300)}
		decision := fallback(field(m, "decision"), "auto")
		candidates := rows(m["candidates"])
		for _, c := range candidates {
			catalogEntry(field(c, "entry_id"))
		}
		group := ""
		switch decision {
		case "exclude":
			group = "excluded"
		case "manual":
			group = "manual"
			r = merge(r, merge(Object{"entry_id": nil, "title": ""}, reason("org_decision", nil)))
		case "auto":
			if len(candidates) == 0 || ranks[field(m, "confidence")] < threshold {
				group = "skipped"
				r = merge(r, reason("no_match", nil))
			} else {
				decision = field(candidates[0], "entry_id")
			}
		}
		if group == "" {
			entry := catalogEntry(decision)
			r = merge(r, Object{"entry_id": decision, "title": localized(entry, "title", en), "title_ru": entry["title"], "title_en": localized(entry, "title", true)})
			if entry["manual"] == true {
				group = "manual"
				r = merge(r, reason("org_measure", entry))
			} else {
				group = "applied"
				rid, shared := rules[decision]
				if shared {
					rule := withID(ed.bench.Root(), "Rule", rid)
					i := appendChild(rule, "ident")
					setAttr(i, "system", title)
					i.SetText(number)
					rule.RemoveChild(i)
					ck := child(rule, "check")
					rule.InsertChildAt(ck.Index(), i)
				} else {
					result := ed.apply(Object{"entry_id": decision, "os": osName, "ident_system": title, "ident_value": number})
					rid = result["created"].(map[string][]string)["rules"][0]
					rules[decision] = rid
				}
				r["rule_id"] = rid
				r["shared"] = shared
			}
		}
		groups[group] = append(groups[group], r)
	}
	if len(rules) > 0 {
		pid := "xccdf_custom_profile_draft"
		changeBench(ed.bench.Root(), "POST", "profiles", "", "", Object{"id": pid, "title": choose(en, "Черновой профиль: ", "Draft profile: ") + title, "description": note})
		prof := withID(ed.bench.Root(), "Profile", pid)
		for _, r := range children(ed.bench.Root(), "Rule") {
			setSelect(prof, atext(r, "id"), true)
		}
	}
	ed.flush()
	report := Object{"disclaimer": note, "disclaimer_ru": disc[0], "disclaimer_en": disc[1], "lang": lang, "project_id": p.id, "summary": Object{"items_total": len(matches), "items_covered": len(groups["applied"]), "rules_created": len(rules), "items_manual": len(groups["manual"]), "items_unmatched": len(groups["skipped"]), "items_excluded": len(groups["excluded"])}}
	for k, v := range groups {
		report[k] = v
	}
	p.files[coverageFile] = jsonBytes(merge(report, Object{"document": title, "created": time.Now().UTC().Format(time.RFC3339), "format": 1, "min_confidence": floor, "os": osName}))
	return report
}

var reportTemplate = template.Must(template.New("coverage").Parse(`<!doctype html>
<html lang="{{.Lang}}"><meta charset="utf-8"><title>{{.Heading}} — {{.Doc}}</title>
<style>body{font:16px/1.5 system-ui,sans-serif;max-width:1100px;margin:2rem auto;padding:0 1rem;color:#172422}h1{color:#087765}table{border-collapse:collapse;width:100%}th,td{padding:.6rem;text-align:left;border-bottom:1px solid #ccc;vertical-align:top}th{background:#e5f3ef}@media print{thead{display:table-header-group}}</style>
<h1>{{.Heading}}</h1><h2>{{.Doc}}</h2><p>{{.Meta}}</p><p>{{.Disclaimer}}</p><p>{{.Summary}}</p><table><thead><tr>{{range .Columns}}<th>{{.}}</th>{{end}}</tr></thead><tbody>{{range .Rows}}<tr><td>{{.number}}</td><td>{{.text}}</td><td>{{.status}}</td><td>{{.check}}</td></tr>{{end}}</tbody></table><p>{{.Note}}</p></html>`))

func renderReport(p *project, r Object, lang string) []byte {
	en := lang == "en"
	status := map[string]string{"applied": choose(en, "Автоматическая проверка", "Automated check"), "manual": choose(en, "Организационная мера", "Organisational measure"), "excluded": choose(en, "Исключено", "Excluded"), "skipped": choose(en, "Без сопоставления", "Unmatched")}
	items := []Object{}
	for _, g := range []string{"applied", "manual", "skipped", "excluded"} {
		for _, m := range rows(r[g]) {
			ch := fallback(localized(m, "title", en), localized(m, "reason", en))
			if m["shared"] == true {
				ch += choose(en, " (общее правило)", " (shared rule)")
			}
			items = append(items, merge(m, Object{"status": status[g], "check": ch}))
		}
	}
	slices.SortStableFunc(items, func(a, b Object) int { return numberCompare(field(a, "number"), field(b, "number")) })
	s := obj(r["summary"])
	labels := []string{"Пункт", "Требование", "Статус", "Проверка или мера"}
	if en {
		labels = []string{"Item", "Requirement", "Status", "Check or measure"}
	}
	summary := fmt.Sprintf(choose(en, "Пунктов: %d. Покрыто: %d. Правил: %d. Организационных мер: %d. Без сопоставления: %d. Исключено: %d.", "Items: %d. Covered: %d. Rules: %d. Organisational measures: %d. Unmatched: %d. Excluded: %d."), integer(s["items_total"]), integer(s["items_covered"]), integer(s["rules_created"]), integer(s["items_manual"]), integer(s["items_unmatched"]), integer(s["items_excluded"]))
	data := Object{"Lang": lang, "Doc": r["document"], "Heading": choose(en, "Отчёт о покрытии требований", "Requirements coverage report"), "Disclaimer": r["disclaimer_"+lang], "Meta": strings.Join([]string{p.id, field(r, "os"), field(r, "created")}, " · "), "Summary": summary, "Columns": labels, "Rows": items, "Note": choose(en, "Отчёт отражает состояние на момент сборки черновика.", "The report reflects the state when the draft was built.")}
	var b bytes.Buffer
	must(reportTemplate.Execute(&b, data))
	return b.Bytes()
}
