//go:build linux && amd64

package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

const benchmarkFile = "benchmark-xccdf.xml"
const coverageFile = "coverage.json"
const maxBody = 50 << 20
const maxMember = 64 << 20
const maxProject = 256 << 20
const maxFiles = 2000

var slug = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

type store struct {
	root             *os.Root
	lock, projectDir *os.File
	mu               sync.RWMutex
}

func (s *store) close() {
	if s.projectDir != nil {
		_ = s.projectDir.Close()
	}
	if s.lock != nil {
		_ = s.lock.Close()
	}
	if s.root != nil {
		_ = s.root.Close()
	}
}

type project struct {
	id    string
	files map[string][]byte
}

func openStore(data string) (*store, error) {
	if data == "" {
		return nil, errors.New("каталог данных не задан")
	}
	abs, err := filepath.Abs(data)
	if err != nil {
		return nil, err
	}
	// This directory is configured by the administrator at startup. All request paths use os.Root.
	if err = os.MkdirAll(abs, 0700); err != nil {
		return nil, err
	} // #nosec G703 -- operator-supplied data root, never an HTTP parameter.
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, err
	}
	s := &store{root: root}
	ready := false
	defer func() {
		if !ready {
			s.close()
		}
	}()
	s.lock, err = root.Open(".")
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(s.lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return nil, fmt.Errorf("каталог данных занят: %w", err)
	}
	for _, name := range []string{"projects", "knowledge"} {
		if err = root.MkdirAll(name, 0700); err != nil {
			return nil, err
		}
		st, e := root.Lstat(name)
		if e != nil {
			return nil, e
		}
		if !st.IsDir() {
			return nil, fmt.Errorf("ожидается каталог %s", name)
		}
	}
	s.projectDir, err = root.Open("projects")
	if err != nil {
		return nil, err
	}
	ds, err := fs.ReadDir(root.FS(), "projects")
	if err != nil {
		return nil, err
	}
	for _, d := range ds {
		if strings.HasPrefix(d.Name(), ".cpb-txn-") && d.IsDir() {
			if err = root.RemoveAll(filepath.Join("projects", d.Name())); err != nil {
				return nil, err
			}
		}
	}
	ready = true
	return s, nil
}
func validID(id string) {
	if !slug.MatchString(id) || id == "overview" || id == "import" {
		reject("Недопустимый идентификатор проекта")
	}
}
func fileName(n string) bool {
	return n != "" && len(n) <= 255 && n != "." && n != ".." && !strings.ContainsAny(n, "/\\:\x00\r\n") && fs.ValidPath(n)
}
func simpleName(n string) bool { return fileName(n) && !strings.HasPrefix(n, ".") }
func ovalName(n string) {
	if !simpleName(n) || !strings.EqualFold(filepath.Ext(n), ".xml") || strings.EqualFold(n, benchmarkFile) {
		reject("Недопустимое имя OVAL-файла")
	}
}
func newOvalName(n string) string {
	n = strings.Join(strings.Fields(n), "-")
	if n == "" {
		n = "checks"
	}
	if strings.HasSuffix(strings.ToLower(n), ".xml") {
		n = n[:len(n)-4]
	}
	if strings.HasSuffix(strings.ToLower(n), "-oval") {
		n = n[:len(n)-5]
	}
	n += "-oval.xml"
	ovalName(n)
	return n
}
func (s *store) path(id string) string { validID(id); return filepath.Join("projects", id) }
func (s *store) exists(path string) bool {
	_, e := s.root.Lstat(path)
	if errors.Is(e, fs.ErrNotExist) {
		return false
	}
	must(e)
	return true
}
func (s *store) fresh(id string) *project {
	if s.exists(s.path(id)) {
		reject("Проект %q уже существует", id)
	}
	return &project{id, map[string][]byte{}}
}
func (s *store) ids() []string {
	ds, e := fs.ReadDir(s.root.FS(), "projects")
	must(e)
	out := []string{}
	for _, d := range ds {
		if d.IsDir() && slug.MatchString(d.Name()) {
			out = append(out, d.Name())
		}
	}
	return out
}
func readBounded(r io.Reader, limit int64) []byte {
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	must(e)
	if int64(len(b)) > limit {
		reject("Превышен допустимый размер данных")
	}
	return b
}
func (s *store) readRegular(dir, name string, limit int64) []byte {
	f, e := s.root.OpenFile(filepath.Join(dir, name), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	must(e)
	defer f.Close()
	st, e := f.Stat()
	must(e)
	if !st.Mode().IsRegular() {
		reject("Ожидается обычный файл")
	}
	if st.Size() > limit {
		reject("Файл слишком велик")
	}
	return readBounded(f, limit)
}
func (s *store) load(id string) *project {
	dir := s.path(id)
	st, e := s.root.Lstat(dir)
	if errors.Is(e, fs.ErrNotExist) {
		missing("Проект %q не найден", id)
	}
	must(e)
	if !st.IsDir() {
		reject("Некорректный каталог проекта")
	}
	ds, e := fs.ReadDir(s.root.FS(), dir)
	must(e)
	if len(ds) > maxFiles {
		reject("Слишком много файлов проекта")
	}
	p := &project{id, map[string][]byte{}}
	remain := int64(maxProject)
	for _, d := range ds {
		if !fileName(d.Name()) || !d.Type().IsRegular() {
			reject("Посторонний объект в каталоге проекта")
		}
		b := s.readRegular(dir, d.Name(), min(int64(maxMember), remain))
		p.files[d.Name()] = b
		remain -= int64(len(b))
	}
	return p
}
func (p *project) ovals() []string {
	names := []string{}
	for name := range p.files {
		if simpleName(name) && name != benchmarkFile && strings.EqualFold(filepath.Ext(name), ".xml") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
func (p *project) bytes(n string) []byte {
	b, ok := p.files[n]
	if !ok {
		missing("В проекте %q нет файла %q", p.id, n)
	}
	return b
}
func (s *store) syncDir(name string) error {
	f, e := s.root.Open(name)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func (s *store) writeFile(name string, b []byte) error {
	f, e := s.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}

// Publish a complete directory with one atomic rename. The old or staged tree is private
// and is removed on return or during recovery on next startup.
func (s *store) staging() string {
	dir := filepath.Join("projects", ".cpb-txn-"+rand.Text())
	must(s.root.Mkdir(dir, 0700))
	return dir
}
func (s *store) save(p *project, create bool) {
	validID(p.id)
	dir := s.staging()
	defer s.root.RemoveAll(dir)
	n := 0
	if len(p.files) > maxFiles {
		reject("Слишком много файлов проекта")
	}
	for name, b := range p.files {
		n += len(b)
		if !fileName(name) || len(b) > maxMember || n > maxProject {
			reject("Недопустимый файл или размер проекта")
		}
		must(s.writeFile(filepath.Join(dir, name), b))
	}
	must(s.syncDir(dir))
	flag := uint(unix.RENAME_EXCHANGE)
	if create {
		flag = unix.RENAME_NOREPLACE
	}
	fd := int(s.projectDir.Fd())
	e := unix.Renameat2(fd, filepath.Base(dir), fd, p.id, flag)
	if errors.Is(e, fs.ErrExist) {
		reject("Проект уже существует")
	}
	must(e)
	must(s.projectDir.Sync())
}
func (s *store) rename(id, newID string) {
	validID(id)
	validID(newID)
	s.load(id)
	fd := int(s.projectDir.Fd())
	e := unix.Renameat2(fd, id, fd, newID, unix.RENAME_NOREPLACE)
	if errors.Is(e, fs.ErrExist) {
		reject("Проект уже существует")
	}
	must(e)
	must(s.projectDir.Sync())
}
func (s *store) remove(id string) {
	name := s.path(id)
	if !s.exists(name) {
		missing("Проект не найден")
	}
	dir := s.staging()
	defer s.root.RemoveAll(dir)
	must(s.root.Rename(name, filepath.Join(dir, "removed")))
	must(s.projectDir.Sync())
}
func (s *store) saveLayer(m Object) {
	b := jsonBytes(m)
	if len(b) > maxBody {
		reject("Слой правок слишком велик")
	}
	tmp := filepath.Join("knowledge", ".user-"+rand.Text())
	must(s.writeFile(tmp, b))
	defer s.root.Remove(tmp)
	must(s.root.Rename(tmp, "knowledge/user-knowledge.json"))
	must(s.syncDir("knowledge"))
}
