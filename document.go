//go:build linux && amd64

package main

import (
	"github.com/beevik/etree"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var typedNumber = regexp.MustCompile(`^\s*\d{1,3}(\.\d{1,3})*\.?\s`)
var numbered = regexp.MustCompile(`^\s*(\d{1,2}(?:\.\d{1,2}){1,3})\.?\s+(.+)$`)
var singleNumber = regexp.MustCompile(`^\s*(\d{1,3})\.\s+(.+)$`)
var heading = regexp.MustCompile(`^\s*(?:\d{1,2}\.?|[IVXLC]{1,6}\.)\s+(.+)$`)
var cyrillic = regexp.MustCompile(`[А-Яа-яЁё]`)

func flatText(e *element) string {
	var b strings.Builder
	var walk func(*element)
	walk = func(x *element) {
		for _, n := range x.Child {
			switch v := n.(type) {
			case *etree.CharData:
				b.WriteString(v.Data)
			case *element:
				walk(v)
			}
		}
	}
	walk(e)
	return b.String()
}
func visit(e *element, tag string, fn func(*element)) {
	if e.Tag == tag {
		fn(e)
	}
	for _, c := range e.ChildElements() {
		visit(c, tag, fn)
	}
}
func attribute(e *element, k string) string {
	if e != nil {
		for _, a := range e.Attr {
			if a.Key == k {
				return a.Value
			}
		}
	}
	return ""
}
func levelNum(s string) int {
	n, e := strconv.Atoi(s)
	if e != nil || n < 0 || n >= 9 {
		return 0
	}
	return n
}
func counted(c []int, l, start int) string {
	if c[l] == 0 {
		c[l] = max(1, start)
	} else {
		c[l]++
	}
	clear(c[l+1:])
	p := make([]string, l+1)
	for i := range p {
		p[i] = strconv.Itoa(max(c[i], 1))
	}
	return strings.Join(p, ".") + ". "
}
func docxParagraphs(z archive) []string {
	nums := map[string]string{}
	levels := map[string]map[int]*element{}
	styles := map[string]*element{}
	if z["word/numbering.xml"] != nil {
		r := parseXML(z.read("word/numbering.xml")).Root()
		visit(r, "abstractNum", func(n *element) {
			lv := map[int]*element{}
			for _, l := range children(n, "lvl") {
				lv[levelNum(attribute(l, "ilvl"))] = l
			}
			levels[attribute(n, "abstractNumId")] = lv
		})
		visit(r, "num", func(n *element) { nums[attribute(n, "numId")] = attribute(child(n, "abstractNumId"), "val") })
	}
	if z["word/styles.xml"] != nil {
		visit(parseXML(z.read("word/styles.xml")).Root(), "style", func(e *element) { styles[attribute(e, "styleId")] = child(child(e, "pPr"), "numPr") })
	}
	counters := map[string][]int{}
	out := []string{}
	visit(parseXML(z.read("word/document.xml")).Root(), "p", func(p *element) {
		var b strings.Builder
		visit(p, "t", func(t *element) { b.WriteString(t.Text()) })
		s := strings.TrimSpace(b.String())
		if s == "" {
			return
		}
		props := child(p, "pPr")
		num := child(props, "numPr")
		if num == nil {
			num = styles[attribute(child(props, "pStyle"), "val")]
		}
		id := attribute(child(num, "numId"), "val")
		abstract, ok := nums[id]
		if ok && id != "0" && !typedNumber.MatchString(s) {
			l := levelNum(attribute(child(num, "ilvl"), "val"))
			v := levels[abstract][l]
			format := attribute(child(v, "numFmt"), "val")
			if format != "bullet" && format != "none" {
				start, _ := strconv.Atoi(attribute(child(v, "start"), "val"))
				if counters[abstract] == nil {
					counters[abstract] = make([]int, 9)
				}
				s = counted(counters[abstract], l, start) + s
			}
		}
		out = append(out, s)
	})
	return out
}
func odtParagraphs(z archive) []string {
	root := parseXML(z.read("content.xml")).Root()
	styles := map[string]map[int]bool{}
	learn := func(r *element) {
		visit(r, "list-style", func(e *element) {
			levels := map[int]bool{}
			for _, c := range e.ChildElements() {
				l, _ := strconv.Atoi(attribute(c, "level"))
				levels[l] = c.Tag == "list-level-style-number"
			}
			styles[attribute(e, "name")] = levels
		})
	}
	if z["styles.xml"] != nil {
		learn(parseXML(z.read("styles.xml")).Root())
	}
	learn(root)
	out := []string{}
	var walk func(*element, int, []int, string)
	walk = func(n *element, depth int, c []int, style string) {
		switch n.Tag {
		case "list":
			if s := attribute(n, "style-name"); s != "" {
				style = s
			}
			if depth >= len(c) {
				reject("Вложенность списка превышает 9")
			}
			for _, it := range n.ChildElements() {
				if it.Tag != "list-item" {
					continue
				}
				prefix := counted(c, depth, 1)
				first := true
				for _, el := range it.ChildElements() {
					switch el.Tag {
					case "p", "h":
						t := strings.TrimSpace(flatText(el))
						if t != "" {
							isNum, known := styles[style][depth+1]
							if first && (!known || isNum) && !typedNumber.MatchString(t) {
								t = prefix + t
							}
							out = append(out, t)
							first = false
						}
					case "list":
						walk(el, depth+1, c, style)
					}
				}
			}
		case "p", "h":
			if t := strings.TrimSpace(flatText(n)); t != "" {
				out = append(out, t)
			}
		default:
			for _, el := range n.ChildElements() {
				walk(el, depth, c, style)
			}
		}
	}
	walk(root, 0, make([]int, 9), "")
	return out
}
func paragraphs(data []byte, name string) []string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".md":
		if !utf8.Valid(data) {
			reject("Ожидается текст UTF-8")
		}
		return strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	case ".docx":
		return docxParagraphs(openZIP(data))
	case ".odt":
		return odtParagraphs(openZIP(data))
	default:
		reject("Поддерживаются DOCX, ODT, TXT и MD")
	}
	return nil
}
func numberCompare(a, b string) int {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < min(len(x), len(y)); i++ {
		u, _ := strconv.Atoi(x[i])
		v, _ := strconv.Atoi(y[i])
		if u != v {
			return u - v
		}
	}
	return len(x) - len(y)
}
func extractItems(lines []string) []Object {
	items := []Object{}
	section := ""
	closed := false
	total := 0
	for _, line := range lines {
		s := strings.Join(strings.Fields(line), " ")
		if s == "" {
			continue
		}
		total += len(s)
		if total > 4<<20 {
			reject("Слишком много текста для анализа")
		}
		m := numbered.FindStringSubmatch(s)
		if m == nil {
			if one := singleNumber.FindStringSubmatch(s); one != nil && (utf8.RuneCountInString(one[2]) > 90 || strings.ContainsAny(one[2][len(one[2])-1:], ".;:")) {
				m = one
			}
		}
		if m != nil {
			if len(items) >= 2000 {
				reject("Слишком много пунктов документа")
			}
			items = append(items, Object{"number": m[1], "text": m[2], "section": section})
			closed = false
			continue
		}
		if h := heading.FindStringSubmatch(s); h != nil && utf8.RuneCountInString(s) <= 160 {
			section = h[1]
			closed = true
			continue
		}
		if len(items) > 0 && !closed {
			p := items[len(items)-1]
			if len(field(p, "text"))+len(s) > 32768 {
				reject("Слишком длинный пункт")
			}
			p["text"] = field(p, "text") + " " + s
		}
	}
	best := map[string]Object{}
	for _, i := range items {
		k := field(i, "number")
		if len(field(i, "text")) > len(field(best[k], "text")) {
			best[k] = i
		}
	}
	nums := keys(best)
	slices.SortFunc(nums, numberCompare)
	out := []Object{}
	for i, n := range nums {
		p := best[n]
		text := field(p, "text")
		if strings.HasSuffix(text, ":") && i+1 < len(nums) && strings.HasPrefix(nums[i+1], n+".") {
			for j := i + 1; j < len(nums) && strings.HasPrefix(nums[j], n+"."); j++ {
				best[nums[j]]["section"] = clipped(text, 120)
			}
			continue
		}
		p["lang"] = choose(!cyrillic.MatchString(text), "ru", "en")
		out = append(out, p)
	}
	return out
}
