package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"golang.org/x/sys/windows"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var user = windows.NewLazySystemDLL("user32.dll")
var gdi = windows.NewLazySystemDLL("gdi32.dll")
var shell = windows.NewLazySystemDLL("shell32.dll")

func alert(msg string) {
	user.NewProc("MessageBoxW").Call(0, uintptr(ptr(wide(msg))), uintptr(ptr(wide("Lumen"))), 0x40)
}
func freeBytes(dir string) (int64, bool) {
	var space uint64
	for {
		if windows.GetDiskFreeSpaceEx(wide(dir), &space, nil, nil) == nil {
			return int64(space), true
		}
		next := filepath.Dir(dir)
		if dir == next {
			return 0, false
		}
		dir = next
	}
}
func publish(from, to string) error {
	e := windows.MoveFile(wide(from), wide(to))
	if e == windows.ERROR_FILE_EXISTS || e == windows.ERROR_ALREADY_EXISTS {
		return os.ErrExist
	}
	return e
}
func pickFolder(hwnd uintptr) (string, error) {
	end, e := apartment(2)
	if e != nil {
		return "", e
	}
	defer end()
	dialog, e := create("dc1c5a9c-e88a-4dde-a5a1-60f82a20aef7", "d57c7288-d4ad-4768-be02-9d969532d960")
	if e != nil {
		return "", e
	}
	defer dialog.release()
	if e = dialog.call(9, 0x20|0x40|0x800|0x2000000); e != nil {
		return "", e
	}
	_ = dialog.call(17, ptr(wide("Choose where to keep the Lumen Backup folder")))
	_ = dialog.call(18, ptr(wide("Use this folder")))
	r, _, _ := syscall.SyscallN(dialog.vt[3], uintptr(ptr(dialog)), hwnd)
	if uint32(r) == 0x800704c7 {
		return "", nil
	}
	if e = hr(r); e != nil {
		return "", e
	}
	var item *com
	if e = dialog.call(20, ptr(&item)); e != nil {
		return "", e
	}
	defer item.release()
	var s *uint16
	if e = item.call(5, 0x80058000, ptr(&s)); e != nil {
		return "", e
	}
	dir := take(s)
	if !filepath.IsAbs(dir) || strings.HasPrefix(dir, "\\\\") {
		return "", errors.New("Choose a local or external drive")
	}
	if !strings.EqualFold(filepath.Base(dir), "Lumen Backup") {
		dir = filepath.Join(dir, "Lumen Backup")
	}
	return dir, nil
}
func launch(hwnd uintptr, file string) error {
	end, e := apartment(2)
	if e != nil {
		return e
	}
	defer end()
	return windows.ShellExecute(windows.Handle(hwnd), wide("open"), wide(file), nil, nil, 1)
}

var shellImage = uuid("bcc18b79-ba16-442f-80c4-8a59c30c463b")

func preview(file string) string {
	end, e := apartment(2)
	if e != nil {
		return ""
	}
	defer end()
	var factory *com
	r, _, _ := shell.NewProc("SHCreateItemFromParsingName").Call(uintptr(ptr(wide(file))), 0, uintptr(ptr(&shellImage)), uintptr(ptr(&factory)))
	if hr(r) != nil || factory == nil {
		return ""
	}
	defer factory.release()
	var bitmap uintptr
	if factory.call(3, uintptr(416<<32|416), 8, ptr(&bitmap)) != nil || bitmap == 0 {
		return ""
	}
	defer gdi.NewProc("DeleteObject").Call(bitmap)
	var bm struct {
		Kind, W, H, Pitch int32
		Planes, Bpp       uint16
		Bits              uintptr
	}
	ok, _, _ := gdi.NewProc("GetObjectW").Call(bitmap, 32, uintptr(ptr(&bm)))
	if ok == 0 || bm.W <= 0 || bm.W > 2048 || bm.H <= 0 || bm.H > 2048 {
		return ""
	}
	dc, _, _ := user.NewProc("GetDC").Call(0)
	if dc == 0 {
		return ""
	}
	defer user.NewProc("ReleaseDC").Call(0, dc)
	header := [11]uint32{40, uint32(bm.W), uint32(-bm.H), 32<<16 | 1}
	im := image.NewRGBA(image.Rect(0, 0, int(bm.W), int(bm.H)))
	n, _, _ := gdi.NewProc("GetDIBits").Call(dc, bitmap, 0, uintptr(bm.H), uintptr(ptr(&im.Pix[0])), uintptr(ptr(&header[0])), 0)
	if n != uintptr(bm.H) {
		return ""
	}
	for i := 0; i < len(im.Pix); i += 4 {
		im.Pix[i], im.Pix[i+2], im.Pix[i+3] = im.Pix[i+2], im.Pix[i], 255
	}
	var out bytes.Buffer
	if jpeg.Encode(&out, im, &jpeg.Options{Quality: 86}) != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(out.Bytes())
}

// Keep an accidental window close from cutting off a transfer. The app's
// Stop button cancels at the next safe block and saves completed receipts.
func (a *App) protectTransfer() {
	subclass := windows.NewLazySystemDLL("comctl32.dll")
	next := subclass.NewProc("DefSubclassProc")
	install := subclass.NewProc("SetWindowSubclass")
	if install.Find() != nil || next.Find() != nil {
		return
	}
	fn := windows.NewCallback(func(hwnd, msg, wp, lp, tag, ref uintptr) uintptr {
		if msg == 0x10 {
			a.Lock()
			working := a.state.Busy
			a.Unlock()
			if working {
				user.NewProc("MessageBoxW").Call(hwnd, uintptr(ptr(wide("A task is running. Use Stop before closing, or minimize Lumen to let it finish."))), uintptr(ptr(wide("Lumen"))), 0x40)
				return 0
			}
		}
		r, _, _ := next.Call(hwnd, msg, wp, lp)
		return r
	})
	install.Call(a.hwnd, fn, 1, 0)
}
func moveLocal(a, b string) error { return publish(a, b) }
