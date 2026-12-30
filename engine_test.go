package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	files []Source
	data  map[string][]byte
	reads int
	stop  func()
}

func (f *fake) add(p, s string) {
	f.files = append(f.files, Source{p, p, "2026-03-15 17:08:00", int64(len(s))})
	f.data[p] = []byte(s)
}
func (f *fake) Scan(ctx context.Context, o Options, found func(string), issue func(error)) ([]Source, error) {
	var files []Source
	for _, s := range f.files {
		if o.wants(kind(s.Path)) {
			files = append(files, s)
			found(s.Path)
		}
	}
	return files, nil
}
func (f *fake) Open(s Source) (io.ReadCloser, error) {
	f.reads++
	if f.stop != nil {
		f.stop()
	}
	return io.NopCloser(bytes.NewReader(f.data[s.ID])), nil
}
func run(t *testing.T, dir string, f *fake, o Options, full bool) (Catalog, Progress) {
	t.Helper()
	c, p, e := backup(context.Background(), dir, "phone1", f, o, full, func(Progress) {})
	if e != nil {
		t.Fatal(e)
	}
	parts, _ := filepath.Glob(filepath.Join(dir, "*.partial"))
	if len(parts) != 0 {
		t.Fatal(parts)
	}
	return c, p
}

var media = Options{true, true, false}

func TestRepeatAndDuplicates(t *testing.T) {
	f := &fake{data: map[string][]byte{}}
	f.add("Storage/DCIM/Camera/IMG_20221103_163712.JPG", "same")
	f.add("Storage/Download/download.jpg", "same")
	f.add("Storage/Movies/movie.mp4", "movie")
	f.add("Storage/Documents/notes.pdf", "doc")
	f.add("Storage/Documents/not-a-photo.jpg.exe", "exe")
	root := t.TempDir()
	c, p := run(t, root, f, media, true)
	if p.Failed > 0 || p.Added != 2 || p.Duplicates != 1 || len(c.Items) != 2 || len(c.Seen) != 3 || c.Items[1].Date != "2022-11-03" {
		t.Fatalf("%+v %+v", p, c)
	}
	before := f.reads
	_, p = run(t, root, f, media, false)
	if p.Skipped != 3 || f.reads != before {
		t.Fatal(p)
	}
	c, p = run(t, root, f, Options{false, false, true}, false)
	if p.Added != 1 || len(c.Items) != 3 {
		t.Fatal(c, p)
	}
	f.add("Storage/Pictures/Screenshots/Screenshot_2024-01-19.png", "new")
	c, p = run(t, root, f, media, false)
	if p.Added != 1 || p.Skipped != 3 || len(c.Items) != 4 {
		t.Fatal(p)
	}
	f.files = nil
	c, p = run(t, root, f, media, false)
	if len(c.Items) != 4 {
		t.Fatal("Phone deletions propagated")
	}
}
func TestChangedContentAndRepair(t *testing.T) {
	root := t.TempDir()
	f := &fake{data: map[string][]byte{}}
	name := "Internal shared storage/DCIM/Camera/a.jpg"
	f.add(name, "old")
	c, _ := run(t, root, f, media, true)
	first, _ := location(root, c.Items[0])
	f.data[name] = []byte("new")
	c, p := run(t, root, f, media, true)
	if len(c.Items) != 2 || p.Added != 1 {
		t.Fatal(c, p)
	}
	data, e := os.ReadFile(first)
	if e != nil || string(data) != "old" {
		t.Fatal("overwritten")
	}
	for _, v := range c.Items {
		file, _ := location(root, v)
		if file != first {
			os.Remove(file)
		}
	}
	c, p = run(t, root, f, media, false)
	if p.Added != 1 || len(c.Items) != 2 {
		t.Fatal(c, p)
	}
	f.files[0].Stamp = "2026-03-15 18:08:00"
	f.data[name] = []byte("mod")
	c, p = run(t, root, f, media, false)
	if p.Added != 1 || len(c.Items) != 3 {
		t.Fatal(c, p)
	}
	os.Remove(filepath.Join(root, "Lumen-index.json"))
	c, p = run(t, root, f, media, false)
	if p.Added != 0 || p.Duplicates != 1 || len(c.Items) != 3 {
		t.Fatal(c, p)
	}
}
func TestInterrupted(t *testing.T) {
	root := t.TempDir()
	f := &fake{data: map[string][]byte{}}
	f.add("DCIM/x.mp4", "video")
	f.files[0].Size = 9
	c, p := run(t, root, f, media, false)
	if len(c.Items) != 0 || p.Failed != 1 || len(c.Seen) != 0 {
		t.Fatal(c, p)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.stop = cancel
	_, _, e := backup(ctx, root, "phone1", f, media, false, func(Progress) {})
	if e != context.Canceled {
		t.Fatal(e)
	}
	f.stop = nil
	f.files[0].Size = 5
	os.WriteFile(filepath.Join(root, ".lumen-111.partial"), []byte("abc"), 0600)
	c, p = run(t, root, f, media, false)
	if p.Added != 1 || len(c.Items) != 1 {
		t.Fatal(c, p)
	}
}
func TestNames(t *testing.T) {
	for _, s := range []string{"..", "CON", "com1.png", "Lpt2", "/./", "ab:c", "a\\b", "a*.jpg"} {
		v := safe(s)
		if v == "." || v == ".." || reserved.MatchString(v) || strings.ContainsAny(v, "*/\\:") {
			t.Fatal(v)
		}
	}
	if group("Storage/Download/screens.pdf") != "Downloads" || group("Pictures/Screenshots/test.png") != "Screenshots" || group("Android/media/com.whatsapp/foo.jpg") != "Messaging" || kind("image.png.lnk") != "" {
		t.Fatal("category")
	}
	if mediaDate("IMG_20240230_192743.jpg", "") != "Undated" {
		t.Fatal("date")
	}
}
func TestLargeFileAndUnicode(t *testing.T) {
	root := t.TempDir()
	f := &fake{data: map[string][]byte{}}
	f.add("Shared/Download/عکس 01.mp4", strings.Repeat("data", 1024*1024+53))
	c, p := run(t, root, f, media, false)
	if p.Added != 1 || p.Bytes != 4194516 || len(c.Items) != 1 {
		t.Fatal(p)
	}
	f.files[0].Size = 6 << 30
	_, p = run(t, root, f, media, false)
	if p.Failed != 1 {
		t.Fatal("truncated >4GB input accepted")
	}
}

func TestLibrary(t *testing.T) {
	items := make([]Entry, 0)
	for i := 0; i < 201; i++ {
		items = append(items, Entry{Type: "Photos", Group: "Screenshots", Original: "Storage/Pictures/Screenshots/a.jpg", Date: "2022-01-03", Size: int64(i + 1)})
	}
	items = append(items, Entry{Type: "Videos", Group: "Downloads", Original: "Storage/Download/music.mp4", Date: "2021-01-01", Size: 600})
	q := query(items, Request{Filter: "Screenshots", Folder: "Storage/Pictures/Screenshots", Year: "2022", Offset: 160}, 5)
	if len(q.Rows) != 41 || q.Total != 201 || q.Counts["Videos"] != 1 || q.Rows[0].Index != 160 {
		t.Fatal(q.Total)
	}
	q = query(items, Request{Filter: "Videos", Search: "MusiC", Year: "2021"}, 5)
	if q.Total != 1 || q.Rows[0].Name != "music.mp4" {
		t.Fatal(q.Total)
	}
	q = query(items, Request{Sort: "size"}, 5)
	if q.Rows[0].Size != 600 || len(q.Rows) != 80 {
		t.Fatal(q.Total)
	}
}
func TestLocalCorruption(t *testing.T) {
	root := t.TempDir()
	f := &fake{data: map[string][]byte{}}
	f.add("Storage/DCIM/IMG_20200831.jpg", "original")
	c, _ := run(t, root, f, media, true)
	file, _ := location(root, c.Items[0])
	os.WriteFile(file, []byte("altered file"), 0600)
	c, p := run(t, root, f, media, false)
	if p.Added != 1 || len(c.Items) != 2 {
		t.Fatal(c, p)
	}
}
