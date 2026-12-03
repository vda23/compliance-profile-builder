//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/xml"
	"github.com/beevik/etree"
	"io"
	"slices"
	"strings"
)

const xccdfNS = "http://checklists.nist.gov/xccdf/1.1"
const ovalNS = "http://oval.mitre.org/XMLSchema/oval-definitions-5"
const commonNS = "http://oval.mitre.org/XMLSchema/oval-common-5"

type element = etree.Element

// Parse once with the streaming decoder to bound tree allocation before building a DOM.
// DTDs, processing instructions other than the XML declaration and multiple roots are rejected.
func parseXML(data []byte) *etree.Document {
	if len(data) > maxMember {
		reject("Слишком большой XML")
	}
	d := xml.NewDecoder(bytes.NewReader(data)) // #nosec G709 -- bounded token stream, no DTD or entity resolver.
	depth, n, roots := 0, 0, 0
	for {
		t, e := d.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			reject("Некорректный XML: %v", e)
		}
		n++
		switch t := t.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
			if len(t.Attr) > 256 {
				reject("Слишком много атрибутов XML")
			}
		case xml.EndElement:
			depth--
		case xml.Directive:
			reject("Директивы XML и DTD запрещены")
		case xml.ProcInst:
			if t.Target != "xml" || n != 1 {
				reject("Недопустимая инструкция XML")
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(t)) > 0 {
				reject("Текст за пределами корня XML")
			}
		}
		if depth > 128 || n > 400000 || roots > 1 {
			reject("Превышены ограничения структуры XML")
		}
	}
	if roots != 1 {
		reject("Нет корневого элемента XML")
	}
	doc := etree.NewDocument()
	if e := doc.ReadFromBytes(data); e != nil {
		reject("Некорректный XML: %v", e)
	}
	return doc
}
func newXML(tag, ns string) *etree.Document {
	d := etree.NewDocument()
	d.CreateProcInst("xml", `version="1.0" encoding="UTF-8"`)
	d.CreateCharData("\n")
	d.CreateElement(tag).CreateAttr("xmlns", ns)
	return d
}
func xmlBytes(d *etree.Document) []byte { b, e := d.WriteToBytes(); must(e); return b }
func attr(e *element, k string) any {
	if e != nil {
		if a := e.SelectAttr(k); a != nil {
			return a.Value
		}
	}
	return nil
}
func atext(e *element, k string) string { return str(attr(e, k)) }
func setAttr(e *element, k string, v any) {
	if v != nil {
		e.CreateAttr(k, str(v))
	}
}
func child(e *element, k string) *element {
	if e != nil {
		for _, c := range e.ChildElements() {
			if c.Tag == k && c.NamespaceURI() == e.NamespaceURI() {
				return c
			}
		}
	}
	return nil
}
func children(e *element, k string) []*element {
	out := []*element{}
	if e != nil {
		for _, c := range e.ChildElements() {
			if c.Tag == k && c.NamespaceURI() == e.NamespaceURI() {
				out = append(out, c)
			}
		}
	}
	return out
}
func textOf(e *element) any {
	if e == nil {
		return nil
	}
	return e.Text()
}
func qualified(pre, tag string) string {
	if pre != "" {
		return pre + ":" + tag
	}
	return tag
}
func appendChild(e *element, k string) *element { return e.CreateElement(qualified(e.Space, k)) }
func ensure(e *element, k string) *element {
	if c := child(e, k); c != nil {
		return c
	}
	return appendChild(e, k)
}
func writeText(e *element, k string, v any) {
	if v != nil {
		ensure(e, k).SetText(str(v))
	}
}
func erase(e *element, k string) {
	for _, c := range children(e, k) {
		e.RemoveChild(c)
	}
}
func findAttr(e *element, k, key, value string) *element {
	for _, c := range children(e, k) {
		if atext(c, key) == value {
			return c
		}
	}
	return nil
}
func withID(e *element, tag, id string) *element {
	c := findAttr(e, tag, "id", id)
	if c == nil {
		missing("%s %q не найден", tag, id)
	}
	return c
}
func elementOrder(e *element, order []string) {
	rank := func(el *element) int {
		n := slices.Index(order, el.Tag)
		if n < 0 {
			return len(order)
		}
		return n
	}
	els := e.ChildElements()
	if slices.IsSortedFunc(els, func(a, b *element) int { return rank(a) - rank(b) }) {
		return
	}
	slices.SortStableFunc(els, func(a, b *element) int { return rank(a) - rank(b) })
	for _, c := range els {
		e.RemoveChild(c)
		e.AddChild(c)
	}
}

var benchOrder = strings.Fields("status dc-status title description notice front-matter rear-matter reference plain-text platform version metadata model Profile Value Group Rule TestResult signature")

func benchmark(b Object) *etree.Document {
	d := newXML("Benchmark", xccdfNS)
	r := d.Root()
	setAttr(r, "id", b["benchmark_id"])
	setAttr(r, "xml:lang", b["xml_lang"])
	setAttr(r, "resolved", "0")
	setAttr(r, "style", "SCAP_1.1")
	for _, k := range []string{"status", "title", "description", "version"} {
		writeText(r, k, b[k])
		if k == "title" || k == "description" {
			setAttr(child(r, k), "xml:lang", b["xml_lang"])
		}
	}
	return d
}
func benchView(r *element) Object {
	out := Object{"id": attr(r, "id"), "xml_lang": attr(r, "xml:lang")}
	for _, k := range []string{"status", "title", "description", "version"} {
		out[k] = textOf(child(r, k))
	}
	for _, k := range []string{"title", "description"} {
		out[k+"_lang"] = attr(child(r, k), "xml:lang")
	}
	profiles, rules := []Object{}, []Object{}
	for _, p := range children(r, "Profile") {
		sel := []Object{}
		for _, c := range children(p, "select") {
			sel = append(sel, Object{"idref": attr(c, "idref"), "selected": atext(c, "selected") == "true"})
		}
		profiles = append(profiles, Object{"id": attr(p, "id"), "title": textOf(child(p, "title")), "description": textOf(child(p, "description")), "reference": textOf(child(p, "reference")), "selects": sel})
	}
	for _, p := range children(r, "Rule") {
		ids := []Object{}
		for _, c := range children(p, "ident") {
			ids = append(ids, Object{"system": attr(c, "system"), "value": textOf(c)})
		}
		check := child(p, "check")
		ref := child(check, "check-content-ref")
		rules = append(rules, Object{"id": attr(p, "id"), "title": textOf(child(p, "title")), "description": textOf(child(p, "description")), "selected": atext(p, "selected") == "true", "idents": ids, "check_href": attr(ref, "href"), "check_name": attr(ref, "name"), "check_system": attr(check, "system")})
	}
	out["rules"] = rules
	out["profiles"] = profiles
	return out
}
func setSelect(prof *element, id string, selected bool) {
	c := findAttr(prof, "select", "idref", id)
	if c == nil {
		c = appendChild(prof, "select")
		setAttr(c, "idref", id)
	}
	setAttr(c, "selected", selected)
}
func changeBench(r *element, method, kind, id, selectID string, b Object) {
	if kind == "benchmark" {
		b = model("BenchmarkUpdate", b)
		for _, k := range []string{"status", "title", "description", "version"} {
			writeText(r, k, b[k])
		}
		return
	}
	if kind == "select" {
		p := withID(r, "Profile", id)
		if method == "DELETE" {
			sel := findAttr(p, "select", "idref", selectID)
			if sel == nil {
				missing("select не найден")
			}
			p.RemoveChild(sel)
		} else {
			b = model("SelectSet", b)
			setSelect(p, field(b, "idref"), b["selected"] == true)
		}
		return
	}
	tag := "Rule"
	if kind == "profiles" {
		tag = "Profile"
	}
	var e *element
	switch method {
	case "POST":
		b = model(tag+"Create", b)
		id = field(b, "id")
		if id == "" || findAttr(r, tag, "id", id) != nil {
			reject("Пустой или повторяющийся ID %s", tag)
		}
		e = appendChild(r, tag)
		setAttr(e, "id", id)
		elementOrder(r, benchOrder)
	case "PUT":
		b = model(tag+"Update", b)
		e = withID(r, tag, id)
	case "DELETE":
		e = withID(r, tag, id)
		r.RemoveChild(e)
		return
	}
	for _, k := range []string{"title", "description"} {
		writeText(e, k, b[k])
		if method == "POST" {
			setAttr(child(e, k), "xml:lang", attr(r, "xml:lang"))
		}
	}
	if tag == "Profile" {
		if b["reference"] != nil {
			writeText(e, "reference", b["reference"])
			elementOrder(e, strings.Fields("title description reference select"))
		}
		return
	}
	setAttr(e, "selected", b["selected"])
	if b["idents"] != nil {
		erase(e, "ident")
		for _, v := range seq(b["idents"]) {
			i := obj(v)
			if i["system"] == nil || i["value"] == nil {
				reject("Для ident нужны system и value")
			}
			el := appendChild(e, "ident")
			setAttr(el, "system", i["system"])
			el.SetText(field(i, "value"))
		}
	}
	if b["check_href"] != nil || b["check_name"] != nil {
		ck := ensure(e, "check")
		setAttr(ck, "system", ovalNS)
		ref := ensure(ck, "check-content-ref")
		setAttr(ref, "href", b["check_href"])
		setAttr(ref, "name", b["check_name"])
	}
	elementOrder(e, strings.Fields("title description warning question reference rationale platform requires conflicts ident impact-metric profile-note fixtext fix check complex-check"))
}
