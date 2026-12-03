//go:build linux && amd64

package main

import (
	"archive/zip"
	"bytes"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

type archive map[string]*zip.File

func openZIP(raw []byte) archive {
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil {
		reject("Некорректный ZIP")
	}
	if len(z.File) > maxFiles {
		reject("Слишком много записей в ZIP")
	}
	total := uint64(0)
	out := archive{}
	seen := map[string]bool{}
	for _, f := range z.File {
		n := strings.TrimSuffix(f.Name, "/")
		if !fs.ValidPath(n) || n == "." || strings.ContainsAny(n, "\\:\x00\r\n") || f.Mode()&fs.ModeSymlink != 0 || f.Flags&1 != 0 {
			reject("Некорректная запись ZIP")
		}
		if seen[n] {
			reject("Повторяющаяся запись ZIP")
		}
		seen[n] = true
		if f.UncompressedSize64 > maxMember || f.UncompressedSize64 > maxProject-total {
			reject("Превышен предел распаковки ZIP")
		}
		total += f.UncompressedSize64
		if !f.FileInfo().IsDir() {
			if !f.Mode().IsRegular() {
				reject("Неподдерживаемая запись ZIP")
			}
			out[n] = f
		}
	}
	return out
}
func (a archive) read(n string) []byte {
	f := a[n]
	if f == nil {
		reject("Файл %q отсутствует в ZIP", n)
	}
	r, e := f.Open()
	if e != nil {
		reject("Невозможно открыть элемент ZIP")
	}
	defer r.Close()
	b, e := io.ReadAll(io.LimitReader(r, maxMember+1))
	if e != nil || uint64(len(b)) != f.UncompressedSize64 {
		reject("Повреждены данные ZIP")
	}
	return b
}
func importProfile(p *project, raw []byte) Object {
	z := openZIP(raw)
	names := []string{}
	for _, n := range keys(z) {
		parts := strings.Split(n, "/")
		base := path.Base(n)
		if slices.Contains(parts, "__MACOSX") || strings.HasPrefix(base, "._") || slices.Contains([]string{".DS_Store", "Thumbs.db", "desktop.ini"}, base) {
			continue
		}
		names = append(names, n)
	}
	prefix := ""
	if len(names) > 0 {
		first, _, ok := strings.Cut(names[0], "/")
		if ok {
			prefix = first + "/"
		}
	}
	source := ""
	for _, n := range names {
		flat := strings.TrimPrefix(n, prefix)
		if strings.Contains(flat, "/") || (prefix != "" && !strings.HasPrefix(n, prefix)) {
			reject("Ожидается корень ZIP или одна общая папка")
		}
		if !strings.EqualFold(path.Ext(flat), ".xml") {
			continue
		}
		if !simpleName(flat) {
			reject("Недопустимое имя XML")
		}
		b := z.read(n)
		r := parseXML(b).Root()
		switch {
		case r.Tag == "Benchmark" && r.NamespaceURI() == xccdfNS:
			if source != "" {
				reject("Требуется ровно один XCCDF 1.1")
			}
			source = flat
			p.files[benchmarkFile] = b
		case r.Tag == "Benchmark":
			reject("Поддерживается XCCDF 1.1")
		case r.Tag == "oval_definitions" && r.NamespaceURI() == ovalNS:
			ovalName(flat)
			p.files[flat] = b
		case strings.Contains(r.Tag, "data-stream"):
			reject("SCAP DataStream не поддерживается")
		}
	}
	if source == "" || len(p.ovals()) == 0 {
		reject("Нужны один XCCDF 1.1 и хотя бы один OVAL-файл")
	}
	return Object{"project_id": p.id, "xccdf_source_name": source, "oval_files": p.ovals()}
}
func exportProfile(p *project) []byte {
	names := p.ovals()
	if len(names) == 0 {
		reject("В проекте нет OVAL-файлов")
	}
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, n := range append([]string{benchmarkFile}, names...) {
		var b []byte
		if n == benchmarkFile {
			d := p.bench()
			elementOrder(d.Root(), benchOrder)
			b = xmlBytes(d)
		} else {
			d := p.oval(n)
			if sec := child(d.Root(), "states"); sec != nil {
				for _, e := range sec.ChildElements() {
					cfg := obj(registryTypes[ovalType(e)])
					for _, f := range rows(cfg["state_fields"]) {
						v := child(e, field(f, "name"))
						if v == nil || f["is_plain_value"] == true {
							continue
						}
						if attr(v, "operation") == nil {
							setAttr(v, "operation", f["default_operation"])
						}
						if attr(v, "datatype") == nil {
							setAttr(v, "datatype", f["datatype"])
						}
					}
				}
			}
			b = xmlBytes(d)
		}
		part, e := w.Create(n)
		must(e)
		_, e = part.Write(b)
		must(e)
	}
	must(w.Close())
	return buf.Bytes()
}
