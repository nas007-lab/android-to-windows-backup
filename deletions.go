package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Authorizations are local to this Windows account. Never trust a removable
// disk's catalog as a queue of approved actions.
const binName = "Recently deleted"

type Target struct{ Path, Stamp, Status, Note string }
type Deletion struct {
	ID, Root, Device, When string
	Item                   Entry
	Targets                []Target
}
type Plan struct {
	Token, Device, Root string
	Revision            int
	Rows                []Deletion
}
type Bin struct {
	Dir  string
	Rows []Deletion
}

func (b Bin) file(d Deletion) string { return filepath.Join(b.Dir, d.ID+".json") }
func (b Bin) save(d Deletion) error  { return saveJSON(b.file(d), d) }
func (b *Bin) read() error {
	b.Rows = nil
	if e := os.MkdirAll(b.Dir, 0700); e != nil {
		return e
	}
	files, e := os.ReadDir(b.Dir)
	if e != nil {
		return e
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".json") {
			continue
		}
		var row Deletion
		if readJSON(filepath.Join(b.Dir, f.Name()), &row) != nil || row.ID == "" || row.ID+".json" != f.Name() || !filepath.IsAbs(row.Root) || kind(row.Item.File) == "" {
			return fmt.Errorf("Cannot read deletion record %s. Automatic deletions paused.", f.Name())
		}
		b.Rows = append(b.Rows, row)
	}
	sort.SliceStable(b.Rows, func(i, j int) bool { return b.Rows[i].When > b.Rows[j].When })
	return nil
}
func (b Bin) clone() Bin {
	c := Bin{Dir: b.Dir, Rows: append([]Deletion(nil), b.Rows...)}
	for i := range c.Rows {
		c.Rows[i].Targets = append([]Target(nil), c.Rows[i].Targets...)
	}
	return c
}
func (d Deletion) name() string      { return d.ID + "-" + safe(path.Base(d.Item.File)) }
func (d Deletion) trashPath() string { return filepath.Join(d.Root, binName, d.name()) }

// Only descend into Android directories needed for the approved paths.
func (b Bin) scope(root, device string) map[string]bool {
	paths := map[string]bool{}
	for _, d := range b.Rows {
		if d.Root != root || d.Device != device {
			continue
		}
		for _, t := range d.Targets {
			if t.Status != "waiting" {
				continue
			}
			for p := t.Path; p != "." && p != "/" && p != ""; p = path.Dir(p) {
				paths[p] = true
			}
		}
	}
	return paths
}
func (b Bin) count(root, dev string) int {
	n := 0
	for _, d := range b.Rows {
		if d.Root == root && (dev == "" || d.Device == dev) {
			for _, t := range d.Targets {
				if t.Status == "waiting" {
					n++
				}
			}
		}
	}
	return n
}
func review(root, device string, c Catalog, ids []int, rev int) (Plan, error) {
	plan := Plan{Token: rand.Text(), Device: device, Root: root, Revision: rev}
	if len(ids) == 0 {
		return plan, errors.New("Select a file first")
	}
	if device == "" {
		// Recover an unambiguous owner from 1.0 receipts when settings are absent.
		for key := range c.Seen {
			dev, _, ok := strings.Cut(key, "\x00")
			if !ok {
				continue
			}
			if device != "" && device != dev {
				device = ""
				break
			}
			device = dev
		}
		plan.Device = device
	}
	pos := map[string]int{}
	for _, i := range ids {
		if i < 0 || i >= len(c.Items) {
			return Plan{}, errors.New("Selection expired")
		}
		x := c.Items[i]
		if _, exists := pos[x.Hash]; exists {
			return Plan{}, errors.New("Repeated item in selection")
		}
		pos[x.Hash] = len(plan.Rows)
		plan.Rows = append(plan.Rows, Deletion{ID: rand.Text(), Root: root, Device: device, When: time.Now().Format(time.DateTime), Item: x})
	}
	for key, r := range c.Seen {
		dev, p, ok := strings.Cut(key, "\x00")
		i, want := pos[r.Hash]
		if !ok || !want || dev != device || dev == "" || kind(p) == "" || p != path.Clean(p) || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "../") || strings.ContainsAny(p, "\\\x00") || r.Size != plan.Rows[i].Item.Size {
			continue
		}
		plan.Rows[i].Targets = append(plan.Rows[i].Targets, Target{p, r.Stamp, "waiting", ""})
	}
	for i := range plan.Rows {
		d := &plan.Rows[i]
		sort.Slice(d.Targets, func(i, j int) bool {
			a, b := d.Targets[i].Path, d.Targets[j].Path
			if a == d.Item.Original {
				return true
			}
			return b != d.Item.Original && a < b
		})
	}
	return plan, nil
}
func verifyLocal(ctx context.Context, file string, x Entry, buf []byte) error {
	i, e := os.Lstat(file)
	if e != nil {
		return e
	}
	if !i.Mode().IsRegular() || i.Size() != x.Size {
		return errors.New("Recovery copy is missing or changed")
	}
	sum, e := digest(ctx, file, buf)
	if e != nil {
		return e
	}
	if sum != x.Hash {
		return errors.New("Local contents changed")
	}
	return nil
}
func (b *Bin) stage(ctx context.Context, c *Catalog, p Plan, approve []string, report func(Progress)) (Progress, error) {
	prog := Progress{Phase: "Moving to Recently deleted", Found: len(p.Rows)}
	if e := ensureFolder(filepath.Join(p.Root, binName)); e != nil {
		return prog, e
	}
	allowed := map[string]bool{}
	for _, k := range approve {
		allowed[k] = true
	}
	moved := map[string]bool{}
	buf := make([]byte, 1024*1024)
	var last time.Time
	for i, d := range p.Rows {
		if ctx.Err() != nil {
			break
		}
		prog.Current = d.Item.Original
		if time.Since(last) > 100*time.Millisecond {
			report(prog)
			last = time.Now()
		}
		for j := range d.Targets {
			if !allowed[fmt.Sprintf("%d/%d", i, j)] {
				d.Targets[j].Status = "kept"
			}
		}
		file, e := location(d.Root, d.Item)
		if e == nil {
			e = verifyLocal(ctx, file, d.Item, buf)
		}
		if ctx.Err() != nil {
			break
		}
		if e == nil {
			// Journal first. A crash before moving cannot authorize a phone deletion
			// because we require the exact verified file in the recovery folder.
			e = b.save(d)
			if e == nil {
				e = moveLocal(file, d.trashPath())
				if e != nil {
					_ = os.Remove(b.file(d))
				}
			}
		}
		if e != nil {
			prog.issue(fmt.Errorf("%s — %w", d.Item.File, e))
		} else {
			b.Rows = append(b.Rows, d)
			moved[d.Item.Hash] = true
			prog.Removed++
		}
		prog.Done++
	}
	list := make([]Entry, 0, len(c.Items))
	for _, x := range c.Items {
		if !moved[x.Hash] {
			list = append(list, x)
		}
	}
	c.Items = list
	for k, r := range c.Seen {
		if moved[r.Hash] {
			delete(c.Seen, k)
		}
	}
	if len(moved) > 0 {
		if e := saveJSON(filepath.Join(p.Root, "Lumen-index.json"), c); e != nil {
			return prog, e
		}
	}
	return prog, ctx.Err()
}
func (b *Bin) cancel(root, id string) error {
	found := false
	for i, d := range b.Rows {
		if d.Root != root || id != "" && d.ID != id {
			continue
		}
		found = true
		for j := range d.Targets {
			if d.Targets[j].Status == "waiting" {
				d.Targets[j].Status = "canceled"
			}
		}
		if e := b.save(d); e != nil {
			return e
		}
		b.Rows[i] = d
	}
	if !found {
		return errors.New("No deletion found")
	}
	return nil
}
func (b *Bin) restore(ctx context.Context, c *Catalog, root, id string) error {
	if id == "" {
		return errors.New("Choose a file to restore")
	}
	if e := b.cancel(root, id); e != nil {
		return e
	}
	for i, d := range b.Rows {
		if d.Root != root || d.ID != id {
			continue
		}
		x := d.Item
		if !filepath.IsLocal(x.File) || !strings.HasPrefix(x.File, "Files/") || strings.ContainsAny(x.File, "\\:") || path.Clean(x.File) != x.File {
			return errors.New("Invalid restore path")
		}
		for _, it := range c.Items {
			if it.Hash == x.Hash {
				return errors.New("Already in your library. Any pending deletion was canceled.")
			}
		}
		if e := ensureFolder(filepath.Join(root, binName)); e != nil {
			return e
		}
		if e := verifyLocal(ctx, d.trashPath(), x, make([]byte, 1024*1024)); e != nil {
			return e
		}
		dir := root
		for _, s := range strings.Split(path.Dir(x.File), "/") {
			dir = filepath.Join(dir, s)
			if e := ensureFolder(dir); e != nil {
				return e
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e := moveLocal(d.trashPath(), filepath.Join(root, filepath.FromSlash(x.File))); e != nil {
			return fmt.Errorf("Pending requests canceled. Restore failed. %w", e)
		}
		c.Items = append(c.Items, x)
		order(c)
		for _, t := range d.Targets {
			key := d.Device + "\x00" + t.Path
			if _, used := c.Seen[key]; !used && (t.Status == "canceled" || t.Status == "kept") {
				c.Seen[key] = Receipt{x.Hash, t.Stamp, x.Size}
			}
		}
		if e := saveJSON(filepath.Join(root, "Lumen-index.json"), c); e != nil {
			return e
		}
		if e := os.Remove(b.file(d)); e != nil {
			return e
		}
		b.Rows = append(b.Rows[:i], b.Rows[i+1:]...)
		return nil
	}
	return errors.New("File no longer in recovery folder")
}

type DeletePhone interface {
	Phone
	DeleteExact(context.Context, Source) error
}

func verifyPhone(ctx context.Context, p Phone, s Source, want string, buf []byte) error {
	r, e := p.Open(s)
	if e != nil {
		return e
	}
	h := sha256.New()
	n, e := io.CopyBuffer(h, reader{ctx, r, nil}, buf)
	closeErr := r.Close()
	if e != nil {
		return e
	}
	if closeErr != nil {
		return closeErr
	}
	if n != s.Size {
		return io.ErrUnexpectedEOF
	}
	if fmt.Sprintf("%x", h.Sum(nil)) != want {
		return changed
	}
	return ctx.Err()
}

var changed = errors.New("Changed on phone. Kept.")

func (b *Bin) apply(ctx context.Context, root, device string, phone DeletePhone, report func(Progress)) (Progress, error) {
	prog := Progress{Phase: "Finding approved phone files"}
	if device == "" || b.count(root, device) == 0 {
		return prog, nil
	}
	report(prog)
	var last time.Time
	emit := func(name string) {
		prog.Current = name
		if time.Since(last) > 120*time.Millisecond {
			last = time.Now()
			report(prog)
		}
	}
	files, e := phone.Scan(ctx, Options{true, true, true}, func(name string) { prog.Found++; emit(name) }, prog.issue)
	if e != nil {
		return prog, e
	}
	if prog.Failed != 0 {
		return prog, errors.New("Phone scan incomplete. No files deleted. Unlock the phone and retry.")
	}
	all := make(map[string][]Source, len(files))
	for _, f := range files {
		all[f.Path] = append(all[f.Path], f)
	}
	prog.Phase = "Checking phone deletions"
	prog.Found = b.count(root, device)
	report(prog)
	buf := make([]byte, 1024*1024)
	if e = ensureFolder(filepath.Join(root, binName)); e != nil {
		return prog, e
	}
	for i := range b.Rows {
		d := &b.Rows[i]
		if d.Root != root || d.Device != device {
			continue
		}
		verified := false
		for j := range d.Targets {
			t := &d.Targets[j]
			if t.Status != "waiting" {
				continue
			}
			if ctx.Err() != nil {
				return prog, ctx.Err()
			}
			emit(t.Path)
			var why error
			list := all[t.Path]
			switch {
			case len(list) == 0:
				why = errors.New("Original path missing. Nothing deleted.")
			case len(list) != 1:
				why = errors.New("Ambiguous phone path. Kept.")
			case list[0].Size != d.Item.Size || t.Stamp != "" && list[0].Stamp != t.Stamp:
				why = changed
			default:
				if !verified {
					why = verifyLocal(ctx, d.trashPath(), d.Item, buf)
					if why == nil {
						if _, e := os.Lstat(filepath.Join(root, filepath.FromSlash(d.Item.File))); !os.IsNotExist(e) {
							why = errors.New("Local path in use. Kept.")
						} else {
							verified = true
						}
					}
				}
				if why == nil {
					why = verifyPhone(ctx, phone, list[0], d.Item.Hash, buf)
					if why != nil && !errors.Is(why, changed) {
						return prog, fmt.Errorf("Verification interrupted. Still queued. %w", why)
					}
				}
			}
			if ctx.Err() != nil {
				return prog, ctx.Err()
			}
			if why == nil {
				if f, e := os.Lstat(d.trashPath()); e != nil || !f.Mode().IsRegular() || f.Size() != d.Item.Size || f.ModTime().UnixNano() != d.Item.Modified {
					why = errors.New("Recovery copy changed or missing. Kept.")
				}
			}
			if why == nil {
				// Disarm durably BEFORE sending a single non-recursive WPD command.
				// An ambiguous result (disconnect or process exit) is never replayed.
				t.Status = "held"
				t.Note = "Outcome uncertain. Check your phone."
				if e = b.save(*d); e != nil {
					return prog, e
				}
				why = phone.DeleteExact(ctx, list[0])
				if why == nil {
					t.Status = "deleted"
					t.Note = ""
					prog.PhoneRemoved++
				}
			}
			if why != nil {
				t.Status = "held"
				t.Note = why.Error()
				prog.issue(fmt.Errorf("%s — %w", t.Path, why))
			}
			if e = b.save(*d); e != nil {
				return prog, e
			}
			prog.Done++
		}
	}
	return prog, nil
}
