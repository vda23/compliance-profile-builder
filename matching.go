//go:build linux && amd64

package main

import (
	"cmp"
	"context"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

var words = regexp.MustCompile(`[A-Za-zА-Яа-яЁё0-9_./-]+`)
var endings = strings.Fields("иями ями ами иях ях ах ов ев ий ие ия ию ых их ым им ом ем ой ей ая яя ую юю ое ее ы и а я о е у ю й ь")

func stem(w string) string {
	w = strings.Trim(strings.ReplaceAll(strings.ToLower(w), "ё", "е"), ".,;:!?()«»\"'")
	n := utf8.RuneCountInString(w)
	if n >= 5 && cyrillic.MatchString(w) {
		for _, e := range endings {
			if strings.HasSuffix(w, e) && n-utf8.RuneCountInString(e) >= 4 {
				return strings.TrimSuffix(w, e)
			}
		}
	}
	return w
}
func stems(s string) []string {
	a := words.FindAllString(s, -1)
	for i := range a {
		a[i] = stem(a[i])
	}
	return a
}

type wordSet map[string]bool

func wordBag(a []string, minLen int) wordSet {
	m := wordSet{}
	for _, s := range a {
		if utf8.RuneCountInString(s) >= minLen {
			m[s] = true
		}
	}
	return m
}
func intersection(a []string, b wordSet) []string {
	out := wordSet{}
	for _, x := range a {
		if b[x] {
			out[x] = true
		}
	}
	return keys(out)
}

var dotword = regexp.MustCompile(`\b[a-z][a-z0-9_]*(?:\.[a-z0-9_]+){1,4}\b`)
var setting = regexp.MustCompile(`\b([a-z][a-z0-9_]*(?:\.[a-z0-9_]+)+)\s*=\s*([A-Za-z0-9,._/-]+)`)
var pathname = regexp.MustCompile(`/[A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.*-]+)*`)
var camel = regexp.MustCompile(`\b[A-Z][a-z]+(?:[A-Z][a-z]+)+\b`)

func tokens(s string) wordSet {
	a := append(dotword.FindAllString(s, -1), camel.FindAllString(s, -1)...)
	for _, m := range setting.FindAllStringSubmatch(s, -1) {
		a = append(a, m[1], m[1]+"="+m[2])
	}
	for _, p := range pathname.FindAllString(s, -1) {
		a = append(a, p, path.Base(p))
	}
	for i := range a {
		a[i] = strings.TrimRight(strings.ToLower(a[i]), ".")
	}
	return wordBag(a, 3)
}

type conceptIndex struct {
	c       Object
	bag     wordSet
	phrases []string
	forms   [][]string
}
type matcher struct {
	concepts []conceptIndex
	freq     map[string]int
	links    map[string][]string
	pairs    [][]string
}

func newMatcher(k Object) *matcher {
	m := &matcher{freq: map[string]int{}, links: map[string][]string{}}
	for _, c := range rows(k["concepts"]) {
		ph := append(texts(c["ru"]), texts(c["en"])...)
		bag := wordBag(stems(strings.Join(append(append(slices.Clone(ph), field(c, "title")), texts(c["themes"])...), " ")), 4)
		idx := conceptIndex{c: c, bag: bag, phrases: ph}
		for _, p := range ph {
			idx.forms = append(idx.forms, stems(p))
		}
		m.concepts = append(m.concepts, idx)
		for w := range bag {
			m.freq[w]++
		}
		for _, id := range append(texts(c["checks"]), texts(c["measures"])...) {
			m.links[id] = append(m.links[id], field(c, "id"))
		}
	}
	for _, p := range rows(k["synonyms"]) {
		m.pairs = append(m.pairs, []string{strings.ReplaceAll(strings.ToLower(field(p, "variant")), "ё", "е"), strings.ToLower(field(p, "canonical"))})
	}
	slices.SortStableFunc(m.pairs, func(a, b []string) int { return utf8.RuneCountInString(b[0]) - utf8.RuneCountInString(a[0]) })
	return m
}
func phraseMatch(phrase, a []string) bool {
	if len(phrase) == 0 {
		return false
	}
	for i := 0; i+len(phrase) <= len(a); i++ {
		if slices.Equal(phrase, a[i:i+len(phrase)]) {
			return true
		}
	}
	return false
}
func (m *matcher) rankConcepts(text string) []Object {
	low := strings.ToLower(text)
	norm := strings.ReplaceAll(low, "ё", "е")
	for _, p := range m.pairs {
		hits := strings.Count(norm, p[0])
		if hits == 0 {
			continue
		}
		if len(norm)+hits*max(0, len(p[1])-len(p[0])) > 128<<10 {
			reject("Слишком длинная формулировка после замен")
		}
		norm = strings.ReplaceAll(norm, p[0], p[1])
	}
	a := stems(norm)
	set := wordBag(a, 4)
	out := []Object{}
	for _, c := range m.concepts {
		hits := wordSet{}
		for i, p := range c.phrases {
			found := false
			if strings.ContainsAny(p, "./") {
				found = strings.Contains(low, strings.ToLower(p))
			} else {
				found = phraseMatch(c.forms[i], a)
			}
			if found {
				hits[p] = true
			}
		}
		shared := intersection(keys(set), c.bag)
		sim := 0.0
		for _, w := range shared {
			sim += 1 + 1/(1+float64(m.freq[w]))
		}
		score := 3 * float64(len(hits))
		if len(c.bag) > 0 {
			sim /= math.Sqrt(float64(len(c.bag)))
			if sim >= 0.45 {
				score += sim
			}
		}
		if score > 0 {
			out = append(out, Object{"concept_id": c.c["id"], "title": c.c["title"], "title_en": c.c["title_en"], "hits": keys(hits), "similar": shared[:min(6, len(shared))], "score": math.RoundToEven(score*100) / 100, "kind": choose(len(hits) == 0, "формулировка", "сходство")})
		}
	}
	slices.SortStableFunc(out, func(a, b Object) int { return cmp.Compare(b["score"].(float64), a["score"].(float64)) })
	return out[:min(6, len(out))]
}
func (m *matcher) match(item Object, osName, pack, detected string) Object {
	text := field(item, "text")
	low := strings.ToLower(text)
	concepts := m.rankConcepts(text)
	if len(concepts) == 0 && field(item, "section") != "" {
		concepts = m.rankConcepts(field(item, "section"))
		for _, c := range concepts {
			c["kind"] = "раздел"
		}
	}
	weights := map[string]float64{}
	if len(concepts) > 0 {
		top := concepts[0]["score"].(float64)
		for _, c := range concepts {
			weights[field(c, "concept_id")] = c["score"].(float64) / top
		}
	}
	terms := tokens(text)
	common := wordBag(stems(text), 1)
	cands := []Object{}
	for _, e := range entries {
		if !applicable(e, osName) || (pack != "" && e["pack"] != pack) {
			continue
		}
		id := field(e, "id")
		exact := intersection(texts(e["signature"]), terms)
		score := 100 * float64(len(exact))
		if pack != "" || (detected != "" && e["pack"] == detected) {
			for _, ref := range rows(e["refs"]) {
				if ref["value"] == item["number"] {
					score += 500
				}
			}
		}
		hits := wordSet{}
		for _, k := range texts(e["keywords"]) {
			k = strings.ToLower(k)
			if utf8.RuneCountInString(k) > 3 && strings.Contains(low, k) {
				hits[k] = true
			}
		}
		score += 8 * float64(len(hits))
		shared := []string{}
		for _, cid := range m.links[id] {
			if x := weights[cid]; x > 0 {
				score += 60 * x
				shared = append(shared, cid)
			}
		}
		if score <= 0 {
			continue
		}
		slices.Sort(shared)
		cands = append(cands, Object{"entry_id": id, "title": e["title"], "title_en": e["title_en"], "manual": e["manual"] == true, "score": int(math.RoundToEven(score)), "matched_tokens": exact, "matched_keywords": keys(hits), "matched_concepts": shared, "overlap": len(intersection(stems(field(e, "title")), common))})
	}
	slices.SortStableFunc(cands, func(a, b Object) int {
		if d := integer(b["score"]) - integer(a["score"]); d != 0 {
			return d
		}
		if a["manual"] != b["manual"] {
			if a["manual"] == true {
				return 1
			}
			return -1
		}
		return integer(b["overlap"]) - integer(a["overlap"])
	})
	cands = cands[:min(5, len(cands))]
	for _, c := range cands {
		delete(c, "overlap")
	}
	conf := "нет"
	if len(cands) > 0 {
		score := integer(cands[0]["score"])
		switch {
		case score >= 500:
			conf = "высокая"
		case score >= 60:
			conf = "средняя"
		case score > 0:
			conf = "низкая"
		}
	}
	return merge(item, Object{"text": clipped(text, 400), "concepts": concepts[:min(4, len(concepts))], "candidates": cands, "confidence": conf})
}
func docLang(items []Object) string {
	n := 0
	for _, i := range items {
		if i["lang"] == "en" {
			n++
		}
	}
	return choose(n*2 > len(items), "ru", "en")
}
func analyze(ctx context.Context, data []byte, name, osName, pack string, k Object) Object {
	ps := paragraphs(data, name)
	items := extractItems(ps)
	if len(items) == 0 {
		reject("В документе не найдено пронумерованных пунктов")
	}
	header := strings.ToLower(strings.Join(strings.Fields(strings.Join(ps[:min(len(ps), 40)], " ")), " "))
	detected := ""
	packs := obj(catalogData["packs"])
	for _, id := range keys(packs) {
		for _, ph := range texts(packs[id]) {
			if strings.Contains(header, strings.ToLower(ph)) {
				detected = id
				break
			}
		}
	}
	matcher := newMatcher(k)
	matches := []Object{}
	for _, i := range items {
		must(ctx.Err())
		matches = append(matches, matcher.match(i, osName, pack, detected))
	}
	disc := texts(messages["disclaimers"])
	var det any
	if detected != "" {
		det = detected
	}
	return Object{"disclaimer": disc[0], "disclaimer_en": disc[1], "filename": name, "items_total": len(items), "lang": docLang(items), "matches": matches, "detected_pack": det}
}

func (m *matcher) search(s string) []Object {
	out := []Object{}
	q := stems(s)
	for _, idx := range m.concepts {
		c := idx.c
		tw := stems(field(c, "title") + " " + field(c, "title_en"))
		other := keys(idx.bag)
		for _, id := range append(texts(c["checks"]), texts(c["measures"])...) {
			other = append(other, stems(field(catalogEntry(id), "title"))...)
		}
		score := 0
		matched := wordSet{}
		inTitle := false
		for _, k := range q {
			n := utf8.RuneCountInString(k)
			if n < 3 || (n == 3 && cyrillic.MatchString(k)) {
				continue
			}
			has := func(a []string) bool {
				for _, v := range a {
					if v == k || (min(n, utf8.RuneCountInString(v)) >= 4 && (strings.HasPrefix(k, v) || strings.HasPrefix(v, k))) {
						return true
					}
				}
				return false
			}
			if has(tw) {
				score += 3
				inTitle = true
				matched[k] = true
			} else if has(other) {
				score++
				matched[k] = true
			}
		}
		if score > 0 {
			out = append(out, Object{"concept_id": c["id"], "title": c["title"], "title_en": c["title_en"], "matched": keys(matched), "in_title": inTitle, "score": score})
		}
	}
	slices.SortStableFunc(out, func(a, b Object) int {
		if delta := integer(b["score"]) - integer(a["score"]); delta != 0 {
			return delta
		}
		return strings.Compare(field(a, "title"), field(b, "title"))
	})
	return out[:min(10, len(out))]
}
