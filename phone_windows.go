package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"math"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// All calls on a portable device, including IStream reads and Release, run in
// one MTA on a locked thread. Vtable indices include the IUnknown prefix.
type ptr = unsafe.Pointer
type guid = windows.GUID
type com struct{ vt *[64]uintptr }

var ole = windows.NewLazySystemDLL("ole32.dll")
var createInstance = ole.NewProc("CoCreateInstance")
var clearVariant = ole.NewProc("PropVariantClear")

func wide(s string) *uint16 { v, _ := windows.UTF16PtrFromString(s); return v }
func uuid(s string) guid {
	g, e := windows.GUIDFromString("{" + s + "}")
	if e != nil {
		panic(e)
	}
	return g
}
func hr(r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("Windows error 0x%08X", uint32(r))
	}
	return nil
}
func apartment(mode uintptr) (func(), error) {
	runtime.LockOSThread()
	r, _, _ := ole.NewProc("CoInitializeEx").Call(0, mode)
	if e := hr(r); e != nil {
		runtime.UnlockOSThread()
		return nil, e
	}
	return func() { windows.CoUninitialize(); runtime.UnlockOSThread() }, nil
}
func create(class, iface string) (*com, error) {
	cls, iid := uuid(class), uuid(iface)
	var out *com
	r, _, _ := createInstance.Call(uintptr(ptr(&cls)), 0, 1, uintptr(ptr(&iid)), uintptr(ptr(&out)))
	return out, hr(r)
}
func (c *com) call(slot int, args ...any) error {
	if c == nil {
		return errors.New("Windows interface unavailable")
	}
	// Keep all input and output buffers stable across the native method.
	var pins runtime.Pinner
	defer pins.Unpin()
	for _, a := range args {
		if p, ok := a.(ptr); ok && p != nil {
			pins.Pin(p)
		}
	}
	argv := make([]uintptr, 1, len(args)+1)
	argv[0] = uintptr(ptr(c))
	for _, a := range args {
		switch v := a.(type) {
		case int:
			argv = append(argv, uintptr(v))
		case uintptr:
			argv = append(argv, v)
		case ptr:
			argv = append(argv, uintptr(v))
		default:
			panic("bad COM argument")
		}
	}
	r, _, _ := syscall.SyscallN(c.vt[slot], argv...)
	runtime.KeepAlive(args)
	runtime.KeepAlive(c)
	return hr(r)
}
func (c *com) release() {
	if c != nil {
		_ = c.call(2)
	}
}
func take(p *uint16) string {
	if p == nil {
		return ""
	}
	defer windows.CoTaskMemFree(ptr(p))
	return windows.UTF16PtrToString(p)
}

type Device struct {
	Key, Name string
	id        string
}

func devices() ([]Device, error) {
	end, e := apartment(0)
	if e != nil {
		return nil, e
	}
	defer end()
	m, e := create("0af10cec-2ecd-4b92-9581-34f6ae0637f3", "a1567595-4c2f-4574-a6fa-ecef917b9a40")
	if e != nil {
		return nil, e
	}
	defer m.release()
	var n uint32
	if e = m.call(3, 0, ptr(&n)); e != nil || n == 0 {
		return nil, e
	}
	ids := make([]*uint16, n)
	e = m.call(3, ptr(&ids[0]), ptr(&n))
	var list []Device
	for _, p := range ids {
		id := take(p)
		lower := strings.ToLower(id)
		if !strings.Contains(lower, "usb#") && !strings.Contains(lower, "usb\\vid_") && !strings.Contains(lower, "usb%23vid_") {
			continue
		}
		var name string
		for _, slot := range []int{5, 6} {
			buf := make([]uint16, 1024)
			size := uint32(len(buf))
			if m.call(slot, ptr(wide(id)), ptr(&buf[0]), ptr(&size)) == nil {
				name = windows.UTF16ToString(buf)
			}
			if name != "" {
				break
			}
		}
		if name == "" {
			name = "USB phone"
		}
		list = append(list, Device{fmt.Sprintf("%x", sha256.Sum256([]byte(id))), name, id})
	}
	return list, e
}

type property struct {
	Set guid
	ID  uint32
}

var objectSet = uuid("ef6b490d-5cd8-437a-affc-da8b60ee4a3c")
var clientSet = uuid("204d9f0c-2292-4080-9f42-40664e70f859")
var defaultResource = property{uuid("e81e79be-34f0-41bf-b53f-f1a06ae87842"), 0}
var containerKind = uuid("99ed0160-17ff-4c44-9d98-1d7a6f941921")
var folderKind = uuid("27e2e392-a111-48e0-ab0c-e17705a05f85")

type usbPhone struct {
	dev, content, props, resources, keys *com
	scope                                map[string]bool
}

func (p *usbPhone) close() {
	p.keys.release()
	p.resources.release()
	p.props.release()
	p.content.release()
	if p.dev != nil {
		_ = p.dev.call(8)
		p.dev.release()
	}
}
func connect(d Device, write bool) (*usbPhone, error) {
	access := 0x80000000
	if write {
		access |= 0x40000000
	}
	p := new(usbPhone)
	success := false
	defer func() {
		if !success {
			p.close()
		}
	}()
	v, e := create("0c15d503-d017-47ce-9016-7b3f978721cc", "6848f6f2-3155-4f86-b6f5-263eeeab3143")
	if e != nil {
		return nil, e
	}
	defer v.release()
	if e = v.call(7, ptr(&property{clientSet, 2}), ptr(wide("Lumen"))); e != nil {
		return nil, e
	}
	for _, pair := range [][2]int{{3, 1}, {4, 0}, {5, 0}, {8, 0x20000}, {9, access}} {
		if e = v.call(9, ptr(&property{clientSet, uint32(pair[0])}), pair[1]); e != nil {
			return nil, e
		}
	}
	p.dev, e = create("f7c0039a-4762-488a-b4b3-760ef9a1ba9b", "625e2df8-6392-4cf0-9ad1-3cfa5f17775c")
	if e != nil {
		return nil, e
	}
	if e = p.dev.call(3, ptr(wide(d.id)), ptr(v)); e != nil {
		return nil, fmt.Errorf("%w (%v)", locked, e)
	}
	if e = p.dev.call(5, ptr(&p.content)); e != nil {
		return nil, e
	}
	if e = p.content.call(4, ptr(&p.props)); e != nil {
		return nil, e
	}
	if e = p.content.call(5, ptr(&p.resources)); e != nil {
		return nil, e
	}
	p.keys, e = create("de2d022d-2480-43be-97f0-d1fa2cf98f4f", "dada2357-e0ad-492e-98db-dd61c53ba353")
	if e != nil {
		return nil, e
	}
	for _, pid := range []uint32{3, 4, 7, 11, 12, 18, 19} {
		if e = p.keys.call(5, ptr(&property{objectSet, pid})); e != nil {
			return nil, e
		}
	}
	success = true
	return p, nil
}
func value(v *com, k uint32) string {
	var p *uint16
	if v.call(8, ptr(&property{objectSet, k}), ptr(&p)) != nil {
		return ""
	}
	return take(p)
}
func timestamp(v *com, k uint32) string {
	var a struct {
		Typ         uint16
		Pad         [3]uint16
		Data, Extra uint64
	}
	if v.call(6, ptr(&property{objectSet, k}), ptr(&a)) != nil {
		return ""
	}
	defer clearVariant.Call(uintptr(ptr(&a)))
	var t time.Time
	switch a.Typ {
	case 7: // OLE DATE, local
		days := math.Float64frombits(a.Data)
		if !(days > 0 && days < 200000) {
			return ""
		}
		t = time.Unix(int64(math.Round((days-25569)*86400)), 0).UTC()
	case 64:
		t = time.Unix(int64(a.Data/10000000)-11644473600, 0).Local()
	default:
		return ""
	}
	if t.Year() < 1970 || t.Year() > 2200 {
		return ""
	}
	return t.Format(time.DateTime)
}
func (p *usbPhone) describe(id string) (Source, bool, error) {
	s := Source{ID: id, Size: -1}
	var v *com
	if e := p.props.call(5, ptr(wide(id)), ptr(p.keys), ptr(&v)); e != nil {
		// Some portable device drivers accept only a request for all properties.
		if err := p.props.call(5, ptr(wide(id)), 0, ptr(&v)); err != nil {
			return s, false, err
		}
	}
	defer v.release()
	s.Path = value(v, 12)
	if s.Path == "" {
		s.Path = value(v, 4)
	}
	if s.Path == "" || strings.ContainsAny(s.Path, "/\\") || s.Path == "." || s.Path == ".." {
		return s, false, errors.New("Unusable file or folder name")
	}
	var typ guid
	if e := v.call(28, ptr(&property{objectSet, 7}), ptr(&typ)); e != nil {
		return s, false, e
	}
	if typ == folderKind || typ == containerKind {
		return s, true, nil
	}
	if kind(s.Path) == "" {
		return s, false, nil
	}
	if v.call(14, ptr(&property{objectSet, 11}), ptr(&s.Size)) != nil {
		s.Size = -1
		var small uint32
		if v.call(10, ptr(&property{objectSet, 11}), ptr(&small)) == nil {
			s.Size = int64(small)
		}
	}
	s.Stamp = timestamp(v, 19)
	if s.Stamp == "" {
		s.Stamp = timestamp(v, 18)
	}
	return s, false, nil
}
func (p *usbPhone) children(ctx context.Context, id string, visit func(string)) error {
	var en *com
	if e := p.content.call(3, 0, ptr(wide(id)), 0, ptr(&en)); e != nil {
		return e
	}
	defer en.release()
	for {
		var rows [64]*uint16
		var n uint32
		e := en.call(3, len(rows), ptr(&rows[0]), ptr(&n))
		for _, obj := range rows {
			if obj != nil {
				v := take(obj)
				if ctx.Err() == nil {
					visit(v)
				}
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if e != nil || n == 0 {
			return e
		}
	}
}
func (p *usbPhone) Scan(ctx context.Context, opt Options, found func(string), issue func(error)) ([]Source, error) {
	type node struct{ id, folder string }
	queue := []node{{"DEVICE", ""}}
	seen := map[string]bool{"DEVICE": true}
	var files []Source
	visible := false
	failed := false
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		err := p.children(ctx, parent.id, func(id string) {
			if seen[id] {
				return
			}
			seen[id] = true
			s, folder, e := p.describe(id)
			if e != nil {
				failed = true
				issue(fmt.Errorf("%s (metadata) — %w", parent.folder, e))
				return
			}
			if parent.id != "DEVICE" {
				visible = true
			}
			if parent.folder != "" {
				s.Path = parent.folder + "/" + s.Path
			}
			if p.scope != nil && !p.scope[s.Path] {
				return
			}
			if folder {
				lower := strings.ToLower(s.Path) + "/"
				for _, omit := range []string{"/android/data/", "/android/obb/", "/.thumbnails/", "/.trash/", "/.trashed/"} {
					if strings.Contains("/"+lower, omit) {
						return
					}
				}
				queue = append(queue, node{id, s.Path})
				return
			}
			if opt.wants(kind(s.Path)) {
				files = append(files, s)
				found(s.Path)
			}
		})
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if parent.id == "DEVICE" {
				return nil, err
			}
			failed = true
			issue(fmt.Errorf("%s — %w", parent.folder, err))
		}
	}
	if !visible && !failed {
		return nil, locked
	}
	return files, nil
}

type stream struct {
	obj   *com
	block int
}

func (s *stream) Close() error { s.obj.release(); return nil }
func (s *stream) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	var n uint32
	e := s.obj.call(3, ptr(&b[0]), min(len(b), s.block), ptr(&n))
	if e != nil {
		return 0, e
	}
	if n == 0 {
		return 0, io.EOF
	}
	return int(n), nil
}
func (p *usbPhone) Open(f Source) (io.ReadCloser, error) {
	var obj *com
	var size uint32
	e := p.resources.call(5, ptr(wide(f.ID)), ptr(&defaultResource), 0, ptr(&size), ptr(&obj))
	if e != nil {
		return nil, e
	}
	if size == 0 {
		size = 256 * 1024
	}
	return &stream{obj, int(size)}, nil
}

// Resolve the parent chain again after hashing. An approval never contains
// an MTP object ID, since those IDs can be reassigned across sessions.
func (p *usbPhone) DeleteExact(ctx context.Context, s Source) error {
	if s.ID == "" || s.ID == "DEVICE" || kind(s.Path) == "" {
		return changed
	}
	id := s.ID
	parts := strings.Split(s.Path, "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if id == "" || id == "DEVICE" {
			return changed
		}
		x, folder, e := p.describe(id)
		if e != nil {
			return e
		}
		leaf := i == len(parts)-1
		if x.Path != parts[i] || folder == leaf || leaf && (x.Stamp != s.Stamp || x.Size != s.Size) {
			return changed
		}
		var v *com
		if e = p.props.call(5, ptr(wide(id)), ptr(p.keys), ptr(&v)); e != nil {
			return e
		}
		id = value(v, 3)
		v.release()
	}
	if id != "DEVICE" {
		return changed
	}
	ids, e := create("08a99e2f-6d6d-4b80-af5a-baf2bcbe4cb9", "89b2e422-4f1b-4316-bcef-a44afea83eb3")
	if e != nil {
		return e
	}
	defer ids.release()
	// VT_LPWSTR. Add makes its own copy of this string.
	raw := wide(s.ID)
	var pin runtime.Pinner
	pin.Pin(raw)
	defer pin.Unpin()
	v := struct {
		Vt    uint16
		Pad   [3]uint16
		Text  *uint16
		Extra uint64
	}{Vt: 31, Text: raw}
	if e = ids.call(5, ptr(&v)); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// IPortableDeviceContent::Delete, PORTABLE_DEVICE_DELETE_NO_RECURSION.
	// A single item gives an unambiguous S_OK. S_FALSE is a failure.
	r, _, _ := syscall.SyscallN(p.content.vt[8], uintptr(ptr(p.content)), 0, uintptr(ptr(ids)), 0)
	runtime.KeepAlive(ids)
	runtime.KeepAlive(p)
	if uint32(r) != 0 {
		return fmt.Errorf("Phone did not confirm deletion (0x%08X). Check your phone.", uint32(r))
	}
	return nil
}
