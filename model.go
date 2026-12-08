//go:build linux && amd64

package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const version = "1.1.2"

//go:embed frontend reference/*.json
var resources embed.FS

// Object is the extensible JSON object shared by the browser and OVAL type registry.
type Object = map[string]any

type problem struct {
	status  int
	message string
}

func (p problem) Error() string { return p.message }
func reject(format string, args ...any) {
	panic(problem{http.StatusBadRequest, fmt.Sprintf(format, args...)})
}
func missing(format string, args ...any) {
	panic(problem{http.StatusNotFound, fmt.Sprintf(format, args...)})
}
func must(err error) {
	if err != nil {
		panic(err)
	}
}

func obj(v any) Object { a, _ := v.(map[string]any); return a }
func seq(v any) []any {
	switch a := v.(type) {
	case []any:
		return a
	case []Object:
		b := make([]any, len(a))
		for i := range a {
			b[i] = a[i]
		}
		return b
	case []string:
		b := make([]any, len(a))
		for i := range a {
			b[i] = a[i]
		}
		return b
	}
	return []any{}
}
func rows(v any) []Object {
	out := []Object{}
	for _, a := range seq(v) {
		if m := obj(a); m != nil {
			out = append(out, m)
		}
	}
	return out
}
func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	}
	return ""
}
func field(m Object, key string) string { return str(m[key]) }
func fallback(value, other string) string {
	if value != "" {
		return value
	}
	return other
}
func texts(v any) []string {
	out := []string{}
	for _, a := range seq(v) {
		out = append(out, str(a))
	}
	return out
}
func integer(v any) int {
	if a, ok := v.(int); ok {
		return a
	}
	n, _ := strconv.Atoi(str(v))
	return n
}
func clipped(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}
func copyObject(v Object) Object {
	var b Object
	data, err := json.Marshal(v)
	must(err)
	must(json.Unmarshal(data, &b))
	return b
}
func merge(m Object, extra Object) Object { out := maps.Clone(m); maps.Copy(out, extra); return out }
func keys[V any](m map[string]V) []string {
	if len(m) == 0 {
		return []string{}
	}
	return slices.Sorted(maps.Keys(m))
}
func choose(en bool, ru, eng string) string {
	if en {
		return eng
	}
	return ru
}
func listIndex(items []Object, id string) Object {
	for _, e := range items {
		if field(e, "id") == id {
			return e
		}
	}
	return nil
}
func refFile(name string) Object {
	data, err := resources.ReadFile("reference/" + name + ".json")
	must(err)
	var o Object
	must(json.Unmarshal(data, &o))
	return o
}

var registry = refFile("oval")
var registryTypes = obj(registry["types"])
var catalogData = refFile("catalog")
var entries = rows(catalogData["entries"])
var baseKnowledge = refFile("knowledge")
var messages = refFile("messages")
var models = refFile("requests")

func model(name string, in Object) Object {
	out := Object{}
	for _, f := range rows(models[name]) {
		k := field(f, "name")
		v := in[k]
		if v == nil {
			if f["required"] == true {
				panic(problem{422, fmt.Sprintf("Не заполнено обязательное поле %q", k)})
			}
			out[k] = f["default"]
			continue
		}
		valid := true
		switch f["kind"] {
		case "str":
			switch v.(type) {
			case string, json.Number, float64, int:
				v = str(v)
			default:
				valid = false
			}
		case "bool":
			switch x := v.(type) {
			case bool:
			case string:
				if strings.EqualFold(x, "true") || strings.EqualFold(x, "false") {
					v = strings.EqualFold(x, "true")
				} else {
					valid = false
				}
			default:
				valid = false
			}
		case "dict":
			valid = obj(v) != nil
		case "list":
			_, valid = v.([]any)
		}
		if !valid {
			panic(problem{422, fmt.Sprintf("Некорректный тип поля %q", k)})
		}
		out[k] = v
	}
	return out
}
func jsonBytes(v any) []byte { b, e := json.MarshalIndent(v, "", "  "); must(e); return b }
func decodeObject(b []byte) Object {
	var m Object
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if err := d.Decode(&m); err != nil || m == nil {
		reject("Ожидается JSON-объект")
	}
	var extra any
	if !errors.Is(d.Decode(&extra), io.EOF) {
		reject("Лишние данные после JSON")
	}
	return m
}
