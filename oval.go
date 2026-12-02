//go:build linux && amd64

package main

import (
	"fmt"
	"github.com/beevik/etree"
	"slices"
	"strings"
	"time"
)

var ovalGroups = []string{"definitions", "tests", "objects", "states", "variables"}
var kindNames = map[string]string{"definitions": "Definition", "tests": "Test", "objects": "Object", "states": "State", "variables": "Variable"}

func ovalDocument(b Object) *etree.Document {
	d := newXML("oval_definitions", ovalNS)
	r := d.Root()
	setAttr(r, "xmlns:oval", commonNS)
	g := appendChild(r, "generator")
	for _, k := range []string{"product_name", "product_version", "schema_version", "timestamp"} {
		v := field(b, k)
		if k == "timestamp" {
			v = time.Now().UTC().Format(time.RFC3339)
		}
		g.CreateElement("oval:" + k).SetText(v)
	}
	for _, k := range ovalGroups {
		appendChild(r, k)
	}
	return d
}
func familyPrefix(r *element, family string) string {
	ns := ovalNS + "#" + family
	prefix := family
	if family == "independent" {
		prefix = "ind"
	}
	for _, a := range r.Attr {
		if a.Space == "xmlns" && a.Value == ns {
			return a.Key
		}
	}
	for i := 1; r.SelectAttr("xmlns:"+prefix) != nil; i++ {
		prefix = fmt.Sprintf("cpb%d", i)
	}
	setAttr(r, "xmlns:"+prefix, ns)
	return prefix
}
func ovalType(e *element) string {
	f, ok := strings.CutPrefix(e.NamespaceURI(), ovalNS+"#")
	if !ok {
		return ""
	}
	if f == "independent" {
		f = "ind"
	}
	i := strings.LastIndexByte(e.Tag, '_')
	if i <= 0 {
		return ""
	}
	name := f + ":" + e.Tag[:i] + "_test"
	if registryTypes[name] == nil {
		return ""
	}
	return name
}
func itemID(section *element, id string) *element {
	for _, c := range section.ChildElements() {
		if atext(c, "id") == id {
			return c
		}
	}
	return nil
}
func ovalFields(e *element, defs []Object) Object {
	result := Object{}
	for _, f := range defs {
		k := field(f, "name")
		v := child(e, k)
		if v == nil {
			continue
		}
		if f["is_plain_value"] == true {
			result[k] = textOf(v)
			continue
		}
		m := Object{"operation": attr(v, "operation"), "datatype": attr(v, "datatype")}
		if a := attr(v, "var_ref"); a != nil {
			m["var_ref"] = a
		} else {
			m["value"] = textOf(v)
		}
		result[k] = m
	}
	return result
}
func putFields(e *element, defs []Object, vals Object) {
	known := map[string]bool{}
	for _, f := range defs {
		k := field(f, "name")
		known[k] = true
		raw := vals[k]
		if raw == nil || raw == "" {
			raw = f["default"]
			if raw == nil {
				continue
			}
		}
		v := appendChild(e, k)
		if f["is_plain_value"] == true {
			for a, x := range obj(f["attrs"]) {
				setAttr(v, a, x)
			}
			if str(raw) == "" && raw != "" {
				reject("Поле %q должно содержать значение", k)
			}
			v.SetText(str(raw))
			continue
		}
		m := obj(raw)
		setAttr(v, "operation", fallback(field(m, "operation"), field(f, "default_operation")))
		setAttr(v, "datatype", fallback(field(m, "datatype"), field(f, "datatype")))
		if ref := field(m, "var_ref"); ref != "" {
			setAttr(v, "var_ref", ref)
		} else if m != nil {
			v.SetText(field(m, "value"))
		} else {
			v.SetText(str(raw))
		}
	}
	for k := range vals {
		if !known[k] {
			reject("Неизвестное поле OVAL %q", k)
		}
	}
}
func definitionFields(e *element, b Object) {
	setAttr(e, "class", b["class"])
	meta := ensure(e, "metadata")
	writeText(meta, "title", b["title"])
	writeText(meta, "description", b["description"])
	if b["family"] != nil || b["platforms"] != nil {
		af := child(meta, "affected")
		if field(b, "family") != "" || af != nil {
			af = ensure(meta, "affected")
			setAttr(af, "family", b["family"])
			if b["platforms"] != nil {
				erase(af, "platform")
				for _, p := range texts(b["platforms"]) {
					appendChild(af, "platform").SetText(p)
				}
			}
		}
	}
	elementOrder(meta, strings.Fields("title affected reference description oval_repository"))
	if b["criteria"] != nil {
		erase(e, "criteria")
		cs := appendChild(e, "criteria")
		for _, c := range seq(b["criteria"]) {
			m := obj(c)
			if field(m, "test_ref") == "" {
				reject("Для критерия нужен test_ref")
			}
			x := appendChild(cs, "criterion")
			setAttr(x, "test_ref", m["test_ref"])
			setAttr(x, "comment", m["comment"])
		}
	}
}
func editOval(r *element, method, group, id string, in Object) {
	kind := kindNames[group]
	if kind == "" {
		missing("Неизвестная группа OVAL")
	}
	sec := ensure(r, group)
	var old *element
	if method != "POST" {
		old = itemID(sec, id)
		if old == nil {
			missing("Элемент OVAL %q не найден", id)
		}
	}
	if method == "DELETE" {
		sec.RemoveChild(old)
		return
	}
	m := kind + "Create"
	if group == "definitions" && method == "PUT" {
		m = "DefinitionUpdate"
	}
	b := model(m, in)
	if method == "POST" {
		id = field(b, "id")
		if id == "" || itemID(sec, id) != nil {
			reject("Пустой или повторяющийся ID OVAL %q", id)
		}
	}
	if group == "definitions" && old != nil {
		setAttr(old, "version", b["version"])
		definitionFields(old, b)
		return
	}
	tag := qualified(r.Space, "definition")
	tt := field(b, "test_type")
	cfg := obj(registryTypes[tt])
	switch group {
	case "variables":
		tag = qualified(r.Space, "constant_variable")
	case "tests", "objects", "states":
		if cfg == nil {
			reject("Недопустимый тип теста %q", tt)
		}
		tag = qualified(familyPrefix(r, field(cfg, "family")), field(cfg, "tag")+"_"+strings.ToLower(kind))
	}
	e := etree.NewElement(tag)
	if old != nil {
		sec.InsertChildAt(old.Index(), e)
		sec.RemoveChild(old)
	} else {
		sec.AddChild(e)
	}
	setAttr(e, "id", id)
	setAttr(e, "version", b["version"])
	setAttr(e, "comment", b["comment"])
	switch group {
	case "definitions":
		definitionFields(e, b)
	case "variables":
		setAttr(e, "datatype", b["datatype"])
		setAttr(e, "comment", fallback(field(b, "comment"), "Эталонное значение "+id))
		appendChild(e, "value").SetText(field(b, "value"))
	case "tests":
		setAttr(e, "check", b["check"])
		setAttr(e, "check_existence", b["check_existence"])
		setAttr(e, "comment", fallback(field(b, "comment"), "Проверка: "+tt+" ("+id+")"))
		setAttr(appendChild(e, "object"), "object_ref", b["object_ref"])
		if field(b, "state_ref") != "" {
			if len(seq(cfg["state_fields"])) == 0 {
				reject("Тип не поддерживает state")
			}
			setAttr(appendChild(e, "state"), "state_ref", b["state_ref"])
		}
	case "objects", "states":
		defs := rows(cfg[strings.ToLower(kind)+"_fields"])
		if group == "states" && len(defs) == 0 {
			reject("Тип не поддерживает state")
		}
		putFields(e, defs, obj(b["fields"]))
	}
}
func ovalView(root *element, name string) Object {
	g := Object{}
	if gen := child(root, "generator"); gen != nil {
		for _, k := range []string{"product_name", "product_version", "schema_version", "timestamp"} {
			g[k] = nil
			for _, c := range gen.ChildElements() {
				if c.Tag == k && c.NamespaceURI() == commonNS {
					g[k] = textOf(c)
				}
			}
		}
	}
	o := Object{"filename": name, "generator": g}
	for _, group := range ovalGroups {
		items := []Object{}
		sec := child(root, group)
		if sec != nil {
			for _, e := range sec.ChildElements() {
				x := Object{"id": attr(e, "id"), "version": attr(e, "version")}
				switch group {
				case "definitions":
					meta := child(e, "metadata")
					af := child(meta, "affected")
					platforms := []string{}
					for _, v := range children(af, "platform") {
						platforms = append(platforms, v.Text())
					}
					crit := []Object{}
					for _, v := range children(child(e, "criteria"), "criterion") {
						crit = append(crit, Object{"test_ref": attr(v, "test_ref"), "comment": attr(v, "comment")})
					}
					x = merge(x, Object{"class": attr(e, "class"), "title": textOf(child(meta, "title")), "description": textOf(child(meta, "description")), "family": attr(af, "family"), "platforms": platforms, "criteria": crit})
				case "variables":
					x = merge(x, Object{"datatype": attr(e, "datatype"), "comment": attr(e, "comment"), "value": textOf(child(e, "value"))})
				default:
					t := ovalType(e)
					x["type"] = nil
					if t != "" {
						x["type"] = t
					}
					x["comment"] = attr(e, "comment")
					if group == "tests" {
						x = merge(x, Object{"check": attr(e, "check"), "check_existence": attr(e, "check_existence"), "object_ref": attr(child(e, "object"), "object_ref"), "state_ref": attr(child(e, "state"), "state_ref")})
					} else {
						x["fields"] = ovalFields(e, rows(obj(registryTypes[t])[strings.ToLower(kindNames[group])+"_fields"]))
					}
				}
				items = append(items, x)
			}
		}
		o[group] = items
	}
	return o
}
func (p *project) bench() *etree.Document {
	d := parseXML(p.bytes(benchmarkFile))
	if d.Root().Tag != "Benchmark" || d.Root().NamespaceURI() != xccdfNS {
		reject("Ожидается XCCDF 1.1 Benchmark")
	}
	return d
}
func (p *project) oval(name string) *etree.Document {
	ovalName(name)
	d := parseXML(p.bytes(name))
	if d.Root().Tag != "oval_definitions" || d.Root().NamespaceURI() != ovalNS {
		reject("Ожидается OVAL 5 oval_definitions")
	}
	return d
}
func (p *project) view() Object {
	_, coverage := p.files[coverageFile]
	return Object{"benchmark": benchView(p.bench().Root()), "oval_files": p.ovals(), "has_coverage": coverage}
}
func (p *project) newOval(in Object) string {
	b := model("OvalFileCreate", in)
	n := newOvalName(field(b, "filename"))
	if slices.Contains(p.ovals(), n) {
		reject("Файл уже существует")
	}
	p.files[n] = xmlBytes(ovalDocument(b))
	return n
}
