package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type mockDelete struct {
	*fake
	done       []string
	fail       bool
	incomplete bool
}

func (m *mockDelete) DeleteExact(ctx context.Context, s Source) error {
	m.done = append(m.done, s.Path)
	if m.fail {
		return errors.New("USB disconnected during command")
	}
	return nil
}
func (m *mockDelete) Scan(ctx context.Context, opt Options, found func(string), issue func(error)) ([]Source, error) {
	if m.incomplete {
		issue(errors.New("phone locked"))
	}
	return m.fake.Scan(ctx, opt, found, issue)
}
func quiet(Progress) {}

const shot = "Storage/DCIM/Camera/IMG_20261229.jpg"
const alias = "Storage/Download/shared.jpg"

func fixture(t *testing.T, dup bool) (string, *mockDelete, Catalog, Bin, Plan) {
	t.Helper()
	root := t.TempDir()
	f := &fake{data: map[string][]byte{}}
	f.add(shot, "image")
	if dup {
		f.add(alias, "image")
	}
	f.add("Storage/Movies/movie.mp4", "movie")
	c, _ := run(t, root, f, media, true)
	q := query(c.Items, Request{Filter: "Photos"}, 6)
	plan, e := review(root, "phone1", c, q.Matches, 6)
	if e != nil || len(plan.Rows) != 1 || plan.Rows[0].Targets[0].Path != shot {
		t.Fatal(plan, e)
	}
	b := Bin{Dir: t.TempDir()}
	return root, &mockDelete{fake: f}, c, b, plan
}
func TestQueueReconnect(t *testing.T) {
	root, m, c, b, p := fixture(t, true)
	pr, e := b.stage(t.Context(), &c, p, []string{"0/0"}, quiet)
	if e != nil || pr.Removed != 1 || len(c.Items) != 1 || c.Items[0].Type != "Videos" || b.count(root, "phone1") != 1 {
		t.Fatal(c, pr, b, e)
	}
	if _, e = os.Stat(filepath.Join(root, p.Rows[0].Item.File)); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	b = Bin{Dir: b.Dir}
	if e = b.read(); e != nil {
		t.Fatal(e)
	}
	for _, key := range []string{"wrong", ""} {
		b.apply(t.Context(), root, key, m, quiet)
	}
	b.apply(t.Context(), t.TempDir(), "phone1", m, quiet)
	if len(m.done) != 0 {
		t.Fatal("Wrong device or folder")
	}
	pr, e = b.apply(t.Context(), root, "phone1", m, quiet)
	if e != nil || pr.PhoneRemoved != 1 || len(m.done) != 1 || m.done[0] != shot || b.count(root, "") != 0 {
		t.Fatal(e, pr, m.done)
	}
	b.read()
	b.apply(t.Context(), root, "phone1", m, quiet)
	if len(m.done) != 1 {
		t.Fatal("Replayed")
	}
	if e = b.restore(t.Context(), &c, root, p.Rows[0].ID); e != nil || len(c.Items) != 2 {
		t.Fatal(e, c)
	}
}
func TestQueuedConflicts(t *testing.T) {
	for _, which := range []string{"changed", "timestamp", "size", "missing", "ambiguous", "recovery", "recreated", "local", "interrupted", "uncertain", "incomplete"} {
		t.Run(which, func(t *testing.T) {
			root, m, c, b, p := fixture(t, false)
			if which == "local" {
				os.WriteFile(filepath.Join(root, p.Rows[0].Item.File), []byte("edits"), 0600)
			}
			pr, e := b.stage(t.Context(), &c, p, approveAll(p), quiet)
			if e != nil {
				t.Fatal(e)
			}
			if which == "local" {
				if pr.Failed != 1 || len(b.Rows) != 0 || len(c.Items) != 2 {
					t.Fatal(pr)
				}
				return
			}
			switch which {
			case "changed":
				m.data[shot] = []byte("other")
			case "timestamp":
				m.files[0].Stamp = "2026-03-11 20:10:03"
			case "size":
				m.files[0].Size++
			case "missing":
				m.files = m.files[1:]
			case "ambiguous":
				m.files = append(m.files, m.files[0])
			case "recovery":
				os.WriteFile(b.Rows[0].trashPath(), []byte("other"), 0600)
			case "recreated":
				os.WriteFile(filepath.Join(root, p.Rows[0].Item.File), []byte("other"), 0600)
			case "interrupted":
				m.data[shot] = []byte("im")
			case "uncertain":
				m.fail = true
			case "incomplete":
				m.incomplete = true
			}
			pr, e = b.apply(t.Context(), root, "phone1", m, quiet)
			if which == "interrupted" || which == "incomplete" {
				if e == nil || len(m.done) > 0 || b.count(root, "") != 1 {
					t.Fatal(e, m.done, pr)
				}
				return
			}
			if e != nil || pr.Failed != 1 || pr.PhoneRemoved != 0 || b.count(root, "") != 0 {
				t.Fatal(e, pr, b)
			}
			if e = b.read(); e != nil {
				t.Fatal(e)
			}
			b.apply(t.Context(), root, "phone1", m, quiet)
			want := 0
			if which == "uncertain" {
				want = 1
			}
			if len(m.done) != want {
				t.Fatal(m.done)
			}
		})
	}
}
func TestCancelAndRestore(t *testing.T) {
	root, m, c, b, p := fixture(t, true)
	b.stage(t.Context(), &c, p, approveAll(p), quiet)
	if e := b.cancel(root, ""); e != nil {
		t.Fatal(e)
	}
	b.read()
	b.apply(t.Context(), root, "phone1", m, quiet)
	if len(m.done) > 0 {
		t.Fatal("canceled deletion fired")
	}
	if e := b.restore(t.Context(), &c, root, p.Rows[0].ID); e != nil {
		t.Fatal(e)
	}
	if len(b.Rows) != 0 || len(c.Items) != 2 || len(c.Seen) != 3 {
		t.Fatal(b, c)
	}
	_, pr := run(t, root, m.fake, media, false)
	if pr.Skipped != 3 {
		t.Fatal(pr)
	}
}
func TestManyFiltered(t *testing.T) {
	f := &fake{data: map[string][]byte{}}
	for i := 0; i < 103; i++ {
		f.add(fmt.Sprintf("Phone/Download/image%d.jpg", i), fmt.Sprint(i))
	}
	f.add(shot, "unrelated")
	root := t.TempDir()
	c, _ := run(t, root, f, media, true)
	q := query(c.Items, Request{Filter: "Downloads"}, 1)
	if len(q.Matches) != 103 || len(q.Rows) != 80 {
		t.Fatal(q.Total)
	}
	p, e := review(root, "phone1", c, q.Matches, 1)
	if e != nil {
		t.Fatal(e)
	}
	b := Bin{Dir: t.TempDir()}
	b.stage(t.Context(), &c, p, approveAll(p), quiet)
	m := &mockDelete{fake: f}
	pr, e := b.apply(t.Context(), root, "phone1", m, quiet)
	if e != nil || pr.PhoneRemoved != 103 || len(c.Items) != 1 || c.Items[0].Original != shot {
		t.Fatal(e, pr)
	}
	for _, name := range m.done {
		if name == shot {
			t.Fatal("outside filter")
		}
	}
}

func approveAll(p Plan) []string {
	var out []string
	for i, d := range p.Rows {
		for j := range d.Targets {
			out = append(out, fmt.Sprintf("%d/%d", i, j))
		}
	}
	return out
}
func TestOnlyPositiveApprovals(t *testing.T) {
	root, m, c, b, p := fixture(t, true)
	row := p.Rows[0]
	if len(row.Targets) != 2 {
		t.Fatal(row)
	}
	b.stage(t.Context(), &c, p, nil, quiet)
	if len(b.scope(root, "phone1")) != 0 || b.count(root, "") != 0 {
		t.Fatal("Unapproved deletion")
	}
	b.apply(t.Context(), root, "phone1", m, quiet)
	if len(m.done) != 0 {
		t.Fatal(m.done)
	}
}
func TestScopeAndLegacyOwner(t *testing.T) {
	root, _, c, b, _ := fixture(t, true)
	p, e := review(root, "", c, query(c.Items, Request{Filter: "Photos"}, 3).Matches, 3)
	if e != nil || p.Device != "phone1" {
		t.Fatal(p, e)
	}
	b.stage(t.Context(), &c, p, []string{"0/0"}, quiet)
	paths := b.scope(root, "phone1")
	if !paths[shot] || !paths["Storage"] || !paths["Storage/DCIM"] || !paths["Storage/DCIM/Camera"] || paths["Storage/Download"] || paths[alias] {
		t.Fatal(paths)
	}
}
