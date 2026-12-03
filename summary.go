//go:build linux && amd64

package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type language bool

func (l language) msg(k string, args ...any) string {
	pair := texts(obj(messages["descriptions"])[k])
	if len(pair) != 2 {
		return k
	}
	s := choose(bool(l), pair[0], pair[1])
	if len(args) > 0 {
		return fmt.Sprintf(s, args...)
	}
	return s
}
func (l language) label(cfg Object, k string) string {
	for _, g := range []string{"object_fields", "state_fields"} {
		for _, f := range rows(cfg[g]) {
			if field(f, "name") == k {
				return localized(f, "label", bool(l))
			}
		}
	}
	return k
}

var literalGroup = regexp.MustCompile(`\(([^()]*)\)`)
var patternWord = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_.]{2,}`)
var exactPattern = regexp.MustCompile(`^\^([A-Za-z0-9_./:-]+)\$$`)

func (l language) describe(t, d Object) string {
	kind := field(t, "type")
	cfg := obj(registryTypes[kind])
	label := fallback(localized(cfg, "label", bool(l)), kind)
	o := obj(listIndex(rows(d["objects"]), field(t, "object_ref"))["fields"])
	s := obj(listIndex(rows(d["states"]), field(t, "state_ref"))["fields"])
	absent := field(t, "check_existence") == "none_exist"
	vals, details := []string{}, []string{}
	for _, f := range rows(cfg["state_fields"]) {
		k := field(f, "name")
		m := obj(s[k])
		if m == nil {
			continue
		}
		value := field(m, "value")
		if ref := field(m, "var_ref"); ref != "" {
			value = field(listIndex(rows(d["variables"]), ref), "value")
		}
		op := field(m, "operation")
		sym := fallback(field(obj(messages["ops"]), op), op)
		if op == "pattern match" {
			sym = l.msg("pattern")
			if a := exactPattern.FindStringSubmatch(value); a != nil {
				value = a[1]
				sym = "="
			}
		}
		v := strings.TrimSpace(sym + " " + value)
		vals = append(vals, v)
		detail := l.label(cfg, k) + " " + v
		if kind == "unix:file_test" {
			if perm := texts(obj(messages["permissions"])[k]); len(perm) == 2 {
				msg := "allowed"
				if strings.EqualFold(value, "false") || value == "0" {
					msg = "denied"
				}
				detail = l.msg(msg, choose(bool(l), perm[0], perm[1]))
			} else if k == "user_id" {
				detail = l.msg("owner", value)
			} else if k == "group_id" {
				detail = l.msg("group", value)
			}
		}
		details = append(details, detail)
	}
	first := ""
	if len(vals) > 0 {
		first = " " + vals[0]
	}
	path := strings.TrimRight(field(o, "path"), "/") + "/" + field(o, "filename")
	switch kind {
	case "ind:textfilecontent54_test":
		pat := field(o, "pattern")
		literal := ""
		if g := literalGroup.FindStringSubmatch(pat); g != nil {
			escaped := false
			ok := true
			for _, c := range g[1] {
				if escaped {
					escaped = false
					continue
				}
				if c == '\\' {
					escaped = true
				} else if strings.ContainsRune("[]*+?{}|^$.", c) {
					ok = false
				}
			}
			if ok {
				literal = strings.ReplaceAll(g[1], "\\", "")
			}
		}
		if literal != "" {
			if path == "/proc/cmdline" {
				return l.msg("boot_param", literal, l.msg(choose(absent, "set", "not_set")))
			}
			return l.msg("line", path, l.msg(choose(absent, "has", "has_no")), literal)
		}
		param := ""
		for _, w := range patternWord.FindAllString(pat, -1) {
			if !slices.Contains(strings.Fields("space alnum alpha digit upper lower punct blank"), strings.ToLower(w)) {
				param = w
				break
			}
		}
		what := l.msg("by_pattern", pat)
		if param != "" {
			what = l.msg("param", param)
		}
		if absent {
			if param != "" {
				return l.msg("must_not_value", path, what)
			}
			return l.msg("must_not_lines", path, pat)
		}
		if first != "" {
			return l.msg("file_value", path, what, strings.TrimSpace(first))
		}
		return l.msg("file_set", path, what)
	case "unix:sysctl_test":
		return l.msg("kernel", field(o, "name"), fallback(first, " "+l.msg("set")))
	case "unix:file_test":
		if len(details) == 0 {
			return l.msg(choose(absent, "file_exists", "file_absent"), path)
		}
		return l.msg("file_attrs", path, strings.Join(details, ", "))
	case "linux:dpkginfo_test", "linux:rpminfo_test":
		if absent {
			return l.msg("pkg_absent", field(o, "name"))
		}
		extra := ""
		if len(details) > 0 {
			extra = ", " + strings.Join(details, ", ")
		}
		return l.msg("pkg_present", field(o, "name"), extra)
	case "linux:systemdunitproperty_test":
		return l.msg("service", field(o, "unit"), field(o, "property"), first)
	case "linux:inetlisteningservers_test":
		return l.msg(choose(absent, "port_open", "port_closed"), field(o, "local_port")+"/"+fallback(field(o, "protocol"), "tcp"))
	case "windows:registry_test":
		return l.msg("registry", field(o, "hive")+"\\"+field(o, "key")+"\\"+field(o, "name"), first)
	case "windows:passwordpolicy_test", "windows:lockoutpolicy_test", "windows:auditeventpolicysubcategories_test":
		return label + ": " + fallback(strings.Join(details, ", "), l.msg("policy_set"))
	}
	parts := []string{}
	for _, f := range rows(cfg["object_fields"]) {
		k := field(f, "name")
		if v := field(o, k); v != "" {
			parts = append(parts, l.label(cfg, k)+": "+v)
		}
	}
	if len(parts) > 0 {
		label += " (" + strings.Join(parts, ", ") + ")"
	}
	if absent {
		label += l.msg("must_not_exist")
	}
	if len(details) > 0 {
		label += ": " + strings.Join(details, ", ")
	}
	return label
}
func summaries(p *project, en bool) Object {
	out := Object{}
	l := language(en)
	cache := map[string]Object{}
	for _, n := range p.ovals() {
		cache[n] = ovalView(p.oval(n).Root(), n)
	}
	for _, r := range rows(benchView(p.bench().Root())["rules"]) {
		id, name := field(r, "id"), field(r, "check_href")
		d := cache[name]
		if d == nil {
			out[id] = l.msg("no_file", fallback(name, "—"))
			continue
		}
		def := listIndex(rows(d["definitions"]), field(r, "check_name"))
		if def == nil {
			out[id] = l.msg("no_def", name)
			continue
		}
		parts := []string{}
		for _, c := range rows(def["criteria"]) {
			if t := listIndex(rows(d["tests"]), field(c, "test_ref")); t != nil {
				parts = append(parts, l.describe(t, d))
			}
		}
		out[id] = fallback(strings.Join(parts, "; "), l.msg("no_tests"))
	}
	return out
}
