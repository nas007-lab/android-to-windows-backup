package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Options struct{ Photos, Videos, Documents bool }

func (o Options) wants(t string) bool {
	return t == "Photos" && o.Photos || t == "Videos" && o.Videos || t == "Documents" && o.Documents
}

var formats = map[string]string{}

func init() {
	for k, list := range map[string]string{
		"Photos":    "jpg jpeg jpe jfif png webp heic heif avif gif bmp dng tif tiff raw cr2 cr3 nef arw rw2 raf orf jxl mpo hif",
		"Videos":    "mov mp4 m4v mkv 3gp 3gpp 3g2 avi webm flv mts m2ts mpg mpeg vob wmv ogv ts",
		"Documents": "pdf doc docx xls xlsx ppt pptx odt ods odp rtf txt md csv epub mobi pages numbers key"} {
		for _, e := range strings.Fields(list) {
			formats["."+e] = k
		}
	}
}
func kind(name string) string { return formats[strings.ToLower(path.Ext(name))] }
func group(p string) string {
	p = "/" + strings.ToLower(p)
	switch {
	case strings.Contains(p, "screenshot") || strings.Contains(p, "screen_record") || strings.Contains(p, "screenrecord") || strings.Contains(p, "screen recording"):
		return "Screenshots"
	case strings.Contains(p, "/download/") || strings.Contains(p, "/downloads/"):
		return "Downloads"
	case strings.Contains(p, "whatsapp") || strings.Contains(p, "telegram") || strings.Contains(p, "messenger") || strings.Contains(p, "signal/"):
		return "Messaging"
	case strings.Contains(p, "/dcim/") || strings.Contains(p, "/camera/"):
		return "Camera"
	}
	return "Other folders"
}

var dateRE = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2})[-_]?([01][0-9])[-_]?([0-3][0-9])(?:[0-2][0-9][0-5][0-9][0-5][0-9])?(?:[^0-9]|$)`)

func mediaDate(name, stamp string) string {
	if m := dateRE.FindStringSubmatch(path.Base(name)); m != nil {
		d := m[1] + "-" + m[2] + "-" + m[3]
		if _, e := time.Parse(time.DateOnly, d); e == nil {
			return d
		}
	}
	if len(stamp) >= 10 {
		if _, e := time.Parse(time.DateOnly, stamp[:10]); e == nil {
			return stamp[:10]
		}
	}
	return "Undated"
}

var reserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³])($|\.)`)

func safe(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"/\|?*`, r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return '_'
		}
		return r
	}, s)
	s = strings.Trim(s, " .")
	if s == "" || reserved.MatchString(s) {
		s = "_" + s
	}
	if r := []rune(s); len(r) > 95 {
		ext := path.Ext(s)
		if len(ext) > 12 {
			ext = ""
		}
		s = string(r[:80]) + fmt.Sprintf("-%x", sha256.Sum256([]byte(s)))[:9] + ext
	}
	return s
}

type Source struct {
	ID, Path, Stamp string
	Size            int64
}
type Phone interface {
	Scan(context.Context, Options, func(string), func(error)) ([]Source, error)
	Open(Source) (io.ReadCloser, error)
}
type Entry struct {
	File, Original, Hash, Date, Type, Group string
	Size, Modified                          int64
}
type Receipt struct {
	Hash, Stamp string
	Size        int64
}
type Catalog struct {
	Items []Entry
	Seen  map[string]Receipt
	Last  string
}
type Progress struct {
	Removed, PhoneRemoved                           int
	Phase, Current                                  string
	Found, Done, Added, Skipped, Duplicates, Failed int
	Bytes, Total, NewBytes                          int64
	Issues                                          []string
}

func (p *Progress) issue(e error) {
	p.Failed++
	if len(p.Issues) < 50 {
		p.Issues = append(p.Issues, e.Error())
	}
}
func digest(ctx context.Context, f string, buf []byte) (string, error) {
	r, e := os.Open(f)
	if e != nil {
		return "", e
	}
	defer r.Close()
	h := sha256.New()
	if _, e = io.CopyBuffer(h, reader{ctx, r, nil}, buf); e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

type reader struct {
	ctx      context.Context
	r        io.Reader
	progress func(int)
}

func (r reader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	n, e := r.r.Read(b)
	if n > 0 && r.progress != nil {
		r.progress(n)
	}
	return n, e
}
func saveJSON(file string, v any) error {
	f, e := os.CreateTemp(filepath.Dir(file), ".lumen-*.tmp")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	e = json.NewEncoder(f).Encode(v)
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), file)
}
func readJSON(file string, v any) error {
	f, e := os.Open(file)
	if e != nil {
		return e
	}
	defer f.Close()
	return json.NewDecoder(f).Decode(v)
}
func catalog(root string) Catalog {
	c := Catalog{}
	if readJSON(filepath.Join(root, "Lumen-index.json"), &c) != nil {
		c = Catalog{}
	}
	if c.Seen == nil {
		c.Seen = map[string]Receipt{}
	}
	valid := c.Items[:0]
	for _, it := range c.Items {
		if filepath.IsLocal(it.File) && strings.HasPrefix(it.File, "Files/") && path.Clean(it.File) == it.File && !strings.ContainsAny(it.File, "\\:") && kind(it.File) != "" && len(it.Hash) == 64 {
			valid = append(valid, it)
		}
	}
	c.Items = valid
	return c
}
func ensureFolder(dir string) error {
	if e := os.Mkdir(dir, 0755); e != nil && !errors.Is(e, fs.ErrExist) {
		return e
	}
	i, e := os.Lstat(dir)
	if e != nil {
		return e
	}
	if !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Choose a regular folder instead of %s", dir)
	}
	return nil
}
func location(root string, it Entry) (string, error) {
	if !filepath.IsLocal(it.File) || path.Clean(it.File) != it.File || !strings.HasPrefix(it.File, "Files/") || strings.ContainsAny(it.File, "\\:") || kind(it.File) == "" {
		return "", errors.New("Invalid library path")
	}
	f := root
	for _, s := range strings.Split(it.File, "/") {
		f = filepath.Join(f, s)
		i, e := os.Lstat(f)
		if e != nil {
			return "", e
		}
		if i.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("A link replaced a backup item")
		}
	}
	info, e := os.Stat(f)
	if e != nil || !info.Mode().IsRegular() {
		return "", errors.New("File missing. Run Update backup.")
	}
	return f, nil
}

// Reconcile the index with real files. A crash between publishing a file and
// saving its receipt is recovered here, without writing another copy.
func reconcile(ctx context.Context, root string, c *Catalog, full bool, buf []byte, show func(string)) (map[string]bool, error) {
	old := map[string]Entry{}
	for _, it := range c.Items {
		old[it.File] = it
	}
	hashes := map[string]bool{}
	var list []Entry
	e := filepath.WalkDir(filepath.Join(root, "Files"), func(f string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("Linked folder or file inside backup: %s", f)
		}
		if d.IsDir() || kind(d.Name()) == "" {
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, e := filepath.Rel(root, f)
		if e != nil {
			return e
		}
		rel = filepath.ToSlash(rel)
		it, ok := old[rel]
		if full || !ok || it.Modified != info.ModTime().UnixNano() || it.Size != info.Size() {
			show(d.Name())
			h, e := digest(ctx, f, buf)
			if e != nil {
				return e
			}
			if !ok {
				src := strings.SplitN(rel, "/", 3)
				s := src[len(src)-1]
				it = Entry{File: rel, Original: s, Type: kind(s), Group: group(s), Date: mediaDate(s, info.ModTime().Format(time.DateOnly))}
			}
			it.Size = info.Size()
			it.Modified = info.ModTime().UnixNano()
			it.Hash = h
		}
		if !hashes[it.Hash] {
			list = append(list, it)
			hashes[it.Hash] = true
		}
		return nil
	})
	if e != nil {
		return nil, e
	}
	c.Items = list
	for k, r := range c.Seen {
		if !hashes[r.Hash] {
			delete(c.Seen, k)
		}
	}
	return hashes, nil
}
func relative(s Source) (string, string) {
	date := mediaDate(s.Path, s.Stamp)
	yr := date
	if len(date) == 10 {
		yr = date[:4]
	}
	parts := strings.Split(s.Path, "/")
	for i := range parts {
		parts[i] = safe(parts[i])
	}
	if len(parts) > 6 || len(strings.Join(parts, "/")) > 155 {
		parts = []string{safe(group(s.Path)), parts[len(parts)-1]}
	}
	return "Files/" + yr + "/" + strings.Join(parts, "/"), date
}
func transfer(ctx context.Context, phone Phone, s Source, root string, hashes map[string]bool, buf []byte, bump func(int), checking func()) (Entry, bool, error) {
	var zero Entry
	if s.Size < 0 {
		return zero, false, errors.New("phone did not provide a size")
	}
	r, e := phone.Open(s)
	if e != nil {
		return zero, false, e
	}
	defer r.Close()
	f, e := os.CreateTemp(root, ".lumen-*.partial")
	if e != nil {
		return zero, false, e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	n, e := io.CopyBuffer(io.MultiWriter(f, h), reader{ctx, r, bump}, buf)
	if e == nil && n != s.Size {
		e = fmt.Errorf("incomplete transfer (%d of %d bytes)", n, s.Size)
	}
	if e == nil {
		e = f.Sync()
	}
	ce := f.Close()
	if e == nil {
		e = ce
	}
	if e != nil {
		return zero, false, e
	}
	hash := fmt.Sprintf("%x", h.Sum(nil))
	if hashes[hash] {
		return Entry{Hash: hash}, false, nil
	}
	checking()
	check, e := digest(ctx, tmp, buf)
	if e != nil {
		return zero, false, e
	}
	if check != hash {
		return zero, false, errors.New("saved copy failed verification")
	}
	rel, date := relative(s)
	parent := root
	for _, part := range strings.Split(path.Dir(rel), "/") {
		parent = filepath.Join(parent, part)
		if e := ensureFolder(parent); e != nil {
			return zero, false, e
		}
	}
	if t, e := time.ParseInLocation(time.DateTime, s.Stamp, time.Local); e == nil {
		_ = os.Chtimes(tmp, t, t)
	}
	if e = ctx.Err(); e != nil {
		return zero, false, e
	}
	ext := path.Ext(rel)
	base := strings.TrimSuffix(rel, ext)
	for i := 1; ; i++ {
		final := filepath.Join(root, filepath.FromSlash(rel))
		e = publish(tmp, final)
		if errors.Is(e, fs.ErrExist) {
			rel = fmt.Sprintf("%s (%d)%s", base, i+1, ext)
			continue
		}
		if e != nil {
			return zero, false, e
		}
		info, e := os.Stat(final)
		if e != nil {
			return zero, false, e
		}
		return Entry{rel, s.Path, hash, date, kind(s.Path), group(s.Path), n, info.ModTime().UnixNano()}, true, nil
	}
}

var partialName = regexp.MustCompile(`^\.lumen-[0-9]+\.partial$`)
var locked = errors.New("No shared storage visible. Unlock your phone and select File transfer, then try again.")

func backup(ctx context.Context, root, device string, phone Phone, opt Options, full bool, report func(Progress)) (Catalog, Progress, error) {
	c := catalog(root)
	p := Progress{Phase: "Checking local files"}
	var last time.Time
	emit := func() {
		if time.Since(last) > 120*time.Millisecond {
			last = time.Now()
			report(p)
		}
	}
	show := func(file string) { p.Current = file; emit() }
	if e := ensureFolder(root); e != nil {
		return c, p, e
	}
	if e := ensureFolder(filepath.Join(root, "Files")); e != nil {
		return c, p, e
	}
	leftovers, _ := os.ReadDir(root)
	for _, f := range leftovers {
		if !f.IsDir() && partialName.MatchString(f.Name()) {
			_ = os.Remove(filepath.Join(root, f.Name()))
		}
	}
	buf := make([]byte, 1024*1024)
	hashes, e := reconcile(ctx, root, &c, full, buf, show)
	if e != nil {
		return c, p, e
	}
	p.Phase = "Scanning phone"
	report(p)
	files, e := phone.Scan(ctx, opt, func(s string) { p.Found++; show(s) }, p.issue)
	if e != nil {
		return c, p, e
	}
	p.Found = len(files)
	key := func(s Source) string { return device + "\x00" + s.Path }
	pending := make([]Source, 0, len(files))
	for _, s := range files {
		rec, ok := c.Seen[key(s)]
		if !full && ok && s.Stamp != "" && rec.Stamp == s.Stamp && rec.Size == s.Size && hashes[rec.Hash] {
			p.Skipped++
			p.Done++
			continue
		}
		pending = append(pending, s)
		if s.Size > 0 {
			p.Total += s.Size
		}
	}
	var runErr error
	consecutive := 0
	for _, s := range pending {
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		p.Phase = "Copying"
		show(s.Path)
		if space, ok := freeBytes(root); ok && space < s.Size {
			runErr = errors.New("Insufficient free space for " + s.Path + ". Free space and use Update backup.")
			break
		}
		it, added, e := transfer(ctx, phone, s, root, hashes, buf, func(n int) { p.Bytes += int64(n); emit() }, func() { p.Phase = "Verifying"; emit() })
		if ctx.Err() != nil {
			runErr = ctx.Err()
			break
		}
		p.Done++
		if e != nil {
			p.issue(fmt.Errorf("%s — %w", s.Path, e))
			consecutive++
			if consecutive >= 5 {
				runErr = errors.New("Five transfers failed in a row. Check the connection and destination, then update again.")
				break
			}
			continue
		}
		consecutive = 0
		if added {
			c.Items = append(c.Items, it)
			hashes[it.Hash] = true
			p.Added++
			p.NewBytes += it.Size
		} else {
			p.Duplicates++
		}
		c.Seen[key(s)] = Receipt{it.Hash, s.Stamp, s.Size}
	}
	if runErr == nil && p.Failed == 0 {
		c.Last = time.Now().Format("02 Jan 2006 · 15:04")
	}
	order(&c)
	if e := saveJSON(filepath.Join(root, "Lumen-index.json"), c); e != nil {
		return c, p, fmt.Errorf("Could not save index. Completed copies remain on disk. %w", e)
	}
	return c, p, runErr
}
func order(c *Catalog) {
	sort.SliceStable(c.Items, func(i, j int) bool {
		a, b := c.Items[i], c.Items[j]
		if a.Date == b.Date {
			return a.Original > b.Original
		}
		return a.Date != "Undated" && (b.Date == "Undated" || a.Date > b.Date)
	})
}
