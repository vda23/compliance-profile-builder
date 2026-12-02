package main

import (
	"errors"
	"testing"
)

func acceptRejection(t *testing.T) {
	if v := recover(); v != nil {
		if _, ok := v.(problem); !ok {
			t.Fatalf("unexpected panic: %v", v)
		}
	}
}
func FuzzXML(f *testing.F) {
	f.Add([]byte("<Benchmark/>"))
	f.Add([]byte("<t xmlns='urn:test'><v>1</v></t>"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<18 {
			t.Skip()
		}
		defer acceptRejection(t)
		d := parseXML(b)
		again := parseXML(xmlBytes(d))
		if d.Root().Tag != again.Root().Tag {
			t.Fatal("root changed")
		}
	})
}
func FuzzArchive(f *testing.F) {
	f.Add([]byte("PK"))
	f.Add(exportProfile(&project{id: "demo", files: map[string][]byte{benchmarkFile: xmlBytes(benchmark(Object{"benchmark_id": "b"})), "checks-oval.xml": xmlBytes(ovalDocument(Object{}))}}))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			t.Skip()
		}
		defer acceptRejection(t)
		p := &project{"sample", map[string][]byte{}}
		importProfile(p, b)
		for n := range p.files {
			if !simpleName(n) {
				t.Fatal("unsafe name")
			}
		}
	})
}
func FuzzRequirements(f *testing.F) {
	f.Add("1.1 Disable remote root login.")
	f.Add("1. Настройка\n1.2 Тема\nпродолжение")
	f.Fuzz(func(t *testing.T, s string) {
		if len(s) > 4096 {
			t.Skip()
		}
		defer acceptRejection(t)
		rows := extractItems(paragraphs([]byte(s), "in.txt"))
		for _, r := range rows {
			if field(r, "number") == "" || field(r, "text") == "" {
				t.Fatal(errors.New("empty requirement"))
			}
		}
	})
}
