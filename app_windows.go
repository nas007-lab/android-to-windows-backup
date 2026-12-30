package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	web "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

//go:embed ui.html
var page string

type Settings struct {
	Root, Paired, Preferred string
	Options
	Auto    bool
	History []Run
}
type Run struct {
	When, Mode, Message, Device, Root string
	Progress
}
type Status struct {
	Pending, Recoverable          int
	BinError                      string
	Root, Last, Selected, Problem string
	Options
	Auto, Armed, Busy, Choosing bool
	Devices                     []Device
	Revision                    int
	P                           Progress
	Recent                      *Run
	Free                        int64
}
type App struct {
	bin         Bin
	seen        map[string]Receipt
	plan        Plan
	lastDelete  string
	retryDelete time.Time
	sync.Mutex
	config string
	hwnd   uintptr
	cfg    Settings
	state  Status
	items  []Entry
	cancel context.CancelFunc
	fired  string
	retry  time.Time
}

func (a *App) sync() {
	a.state.Root = a.cfg.Root
	a.state.Pending = a.bin.count(a.cfg.Root, "")
	a.state.Recoverable = 0
	for _, d := range a.bin.Rows {
		if d.Root == a.cfg.Root {
			a.state.Recoverable++
		}
	}
	a.state.Options = a.cfg.Options
	a.state.Auto = a.cfg.Auto
	a.state.Armed = a.cfg.Paired != "" && a.cfg.Paired == a.state.Selected
}
func (a *App) load(c Catalog) {
	a.items = c.Items
	a.seen = c.Seen
	a.plan = Plan{}
	a.state.Revision++
	a.state.Last = c.Last
	a.sync()
}
func (a *App) refresh() {
	a.Lock()
	root := a.cfg.Root
	busy := a.state.Busy
	a.Unlock()
	space, ok := freeBytes(root)
	if !ok {
		space = -1
	}
	var ds []Device
	var e error
	if !busy {
		ds, e = devices()
	}
	a.Lock()
	defer a.Unlock()
	if root == a.cfg.Root {
		a.state.Free = space
	}
	if busy || a.state.Busy || a.state.Choosing {
		return
	}
	if e != nil {
		a.state.Problem = "Windows could not list USB devices. " + e.Error()
		return
	}
	a.state.Problem = ""
	a.state.Devices = ds
	sel := ""
	for _, d := range ds {
		if d.Key == a.cfg.Preferred {
			sel = d.Key
			break
		}
	}
	if sel == "" && len(ds) == 1 {
		sel = ds[0].Key
	}
	a.state.Selected = sel
	a.sync()
	if a.fired != "" && !slices.ContainsFunc(ds, func(d Device) bool { return d.Key == a.fired }) {
		a.fired = ""
		a.retry = time.Time{}
	}
	if a.lastDelete != "" && !slices.ContainsFunc(ds, func(d Device) bool { return d.Key == a.lastDelete }) {
		a.lastDelete = ""
		a.retryDelete = time.Time{}
	}
	if sel != "" && a.bin.count(root, sel) > 0 {
		if a.state.BinError == "" && a.lastDelete != sel && time.Now().After(a.retryDelete) {
			if _, err := os.Stat(filepath.Join(root, binName)); err == nil {
				_ = a.startDelete(sel)
			} else {
				a.state.Problem = "Connect the backup drive to complete phone deletions."
			}
		}
		return
	}
	if a.cfg.Auto && a.state.Armed && a.fired != sel && time.Now().After(a.retry) {
		if _, err := os.Stat(filepath.Join(a.cfg.Root, "Lumen-index.json")); err == nil {
			_ = a.start("Auto update", sel)
		} else {
			a.state.Problem = "Backup folder unavailable. Check the drive or run a manual backup."
		}
	}
}
func (a *App) start(mode, key string) error {
	if a.state.Busy || a.state.Choosing {
		return errors.New("Another task is running")
	}
	var phone Device
	for _, d := range a.state.Devices {
		if d.Key == key && key == a.state.Selected {
			phone = d
		}
	}
	if phone.id == "" {
		return errors.New("Connect and unlock the phone, then choose File transfer on Android.")
	}
	if a.bin.count(a.cfg.Root, key) > 0 {
		return errors.New("Process or cancel the pending phone deletions in Recently deleted first.")
	}
	if a.cfg.Options == (Options{}) {
		return errors.New("Select a file type first")
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.fired = key
	a.state.Busy = true
	a.state.P = Progress{Phase: "Connecting"}
	a.state.Recent = nil
	root, opt := a.cfg.Root, a.cfg.Options
	go func() {
		var c Catalog
		var p Progress
		var e error
		loaded := false
		func() {
			end, err := apartment(0)
			if err != nil {
				e = err
				return
			}
			defer end()
			// The request expires on this same locked thread, even on failure.
			power := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
			power.Call(0x80000001)
			defer power.Call(0x80000000)
			usb, err := connect(phone, false)
			if err != nil {
				e = err
				return
			}
			defer usb.close()
			c, p, e = backup(ctx, root, phone.Key, usb, opt, mode == "Full backup", func(pr Progress) {
				a.Lock()
				a.state.P = pr
				a.Unlock()
			})
			loaded = true
		}()
		a.Lock()
		defer a.Unlock()
		cancel()
		a.cancel = nil
		a.state.Busy = false
		msg := "Backup complete"
		switch {
		case errors.Is(e, context.Canceled):
			msg = "Stopped. Use Update backup to continue."
		case e != nil:
			msg = e.Error()
		case p.Failed > 0:
			msg = "Some files need attention"
		case p.Found == 0:
			msg = "No matching files found"
		case p.Added == 0:
			msg = "Everything is up to date"
		}
		if e == nil && p.Failed == 0 {
			a.cfg.Paired = key
			a.cfg.Preferred = key
		}
		if mode == "Auto update" && errors.Is(e, locked) {
			a.fired = ""
			a.retry = time.Now().Add(20 * time.Second)
		}
		if loaded {
			a.load(c)
		}
		run := Run{time.Now().Format("02 Jan 2006 · 15:04"), mode, msg, phone.Name, root, p}
		a.state.Recent = &run
		if !errors.Is(e, locked) || mode != "Auto update" {
			a.cfg.History = append([]Run{run}, a.cfg.History...)
			if len(a.cfg.History) > 20 {
				a.cfg.History = a.cfg.History[:20]
			}
			if err := saveJSON(a.config, a.cfg); err != nil {
				a.state.Recent.Message += " · Could not save preferences"
			}
		}
		a.sync()
	}()
	return nil
}

var thumbs = make(chan struct{}, 3)

func (a *App) handle(op string, q Request) (any, error) {
	a.Lock()
	switch op {
	case "stage", "cancelRemove", "restore":
		return a.localChange(op, q)
	case "query":
		items, rev := a.items, a.state.Revision
		a.Unlock()
		return query(items, q, rev), nil
	case "thumb", "open":
		if q.Index < 0 || q.Index >= len(a.items) || q.Revision != a.state.Revision || a.items[q.Index].Hash != q.Hash {
			a.Unlock()
			return nil, errors.New("Library refreshed")
		}
		x, root := a.items[q.Index], a.cfg.Root
		a.Unlock()
		file, e := location(root, x)
		if e != nil {
			return nil, e
		}
		if op == "open" {
			return nil, launch(a.hwnd, file)
		}
		thumbs <- struct{}{}
		defer func() { <-thumbs }()
		return preview(file), nil
	case "folder":
		root := a.cfg.Root
		a.Unlock()
		if e := ensureFolder(root); e != nil {
			return nil, e
		}
		return nil, launch(a.hwnd, root)
	case "choose":
		if a.state.Busy || a.state.Choosing {
			a.Unlock()
			return nil, errors.New("Wait for the current task")
		}
		a.state.Choosing = true
		a.Unlock()
		dir, e := pickFolder(a.hwnd)
		var c Catalog
		if e == nil && dir != "" {
			if e = ensureFolder(dir); e == nil {
				c = catalog(dir)
				order(&c)
			}
		}
		a.Lock()
		defer a.Unlock()
		a.state.Choosing = false
		if e != nil || dir == "" {
			return nil, e
		}
		if !strings.EqualFold(dir, a.cfg.Root) {
			cfg := a.cfg
			cfg.Root = dir
			cfg.Paired = ""
			if e = saveJSON(a.config, cfg); e != nil {
				return nil, e
			}
			a.cfg = cfg
			a.lastDelete = ""
			a.retryDelete = time.Time{}
			a.state.Recent = nil
			a.state.Free = -1
			a.load(c)
		}
		return dir, nil
	}
	defer a.Unlock()
	switch op {
	case "review":
		if a.state.Busy || a.state.Choosing || a.state.Revision != q.Revision || a.state.BinError != "" {
			return nil, errors.New("Library unavailable or refreshed. Select again.")
		}
		device := a.cfg.Paired
		if device == "" {
			device = a.state.Selected
		}
		if device == "" {
			device = a.cfg.Preferred
		}
		plan, e := review(a.cfg.Root, device, Catalog{Items: a.items, Seen: a.seen}, q.IDs, q.Revision)
		if e == nil {
			a.plan = plan
		}
		return plan, e
	case "bin":
		var rows []Deletion
		for _, d := range a.bin.Rows {
			if d.Root == a.cfg.Root {
				rows = append(rows, d)
			}
		}
		return rows, nil
	case "retryDelete":
		return nil, a.startDelete(q.Key)
	case "openBin":
		dir := filepath.Join(a.cfg.Root, binName)
		if e := ensureFolder(dir); e != nil {
			return nil, e
		}
		return nil, launch(a.hwnd, dir)
	case "status":
		return a.state, nil
	case "history":
		return a.cfg.History, nil
	case "stop":
		if a.cancel != nil {
			a.cancel()
		}
		return nil, nil
	case "full":
		return nil, a.start("Full backup", q.Key)
	case "update":
		return nil, a.start("Update backup", q.Key)
	case "settings":
		if a.state.Busy || a.state.Choosing {
			return nil, errors.New("Wait for the current task")
		}
		if q.Options == (Options{}) {
			return nil, errors.New("Keep at least one file type selected.")
		}
		cfg := a.cfg
		cfg.Options = q.Options
		cfg.Auto = q.Auto
		if q.Key != "" && slices.ContainsFunc(a.state.Devices, func(d Device) bool { return d.Key == q.Key }) {
			cfg.Preferred = q.Key
		}
		if e := saveJSON(a.config, cfg); e != nil {
			return nil, e
		}
		a.cfg = cfg
		if q.Key != "" && cfg.Preferred == q.Key {
			a.state.Selected = q.Key
		}
		a.sync()
		return nil, nil
	}
	return nil, errors.New("Unknown action")
}
func main() {
	lock, e := windows.CreateMutex(nil, false, wide(`Local\LumenUSBBackup-v1`))
	if e != nil {
		alert("Lumen may already be open. Check the taskbar.")
		return
	}
	defer windows.CloseHandle(lock)
	data := filepath.Join(os.Getenv("LOCALAPPDATA"), "Lumen")
	if e = os.MkdirAll(data, 0700); e != nil {
		alert(e.Error())
		return
	}
	if ver, e := webviewloader.GetInstalledVersion(); e != nil || ver == "" {
		alert("Lumen needs the Microsoft Edge WebView2 Runtime. Install or repair the Evergreen Runtime from Microsoft, then open Lumen again.")
		return
	}
	a := &App{config: filepath.Join(data, "settings.json")}
	if readJSON(a.config, &a.cfg) != nil || !filepath.IsAbs(a.cfg.Root) {
		a.cfg = Settings{Root: filepath.Join(os.Getenv("USERPROFILE"), "Lumen Backup"), Options: Options{true, true, false}}
	}
	a.bin.Dir = filepath.Join(data, "deletions")
	if e := a.bin.read(); e != nil {
		a.state.BinError = e.Error()
	}
	c := catalog(a.cfg.Root)
	order(&c)
	a.load(c)
	a.state.Free = -1
	metric := user.NewProc("GetSystemMetrics")
	sw, _, _ := metric.Call(0)
	sh, _, _ := metric.Call(1)
	dpi, _, _ := user.NewProc("GetDpiForSystem").Call()
	w := web.NewWithOptions(web.WebViewOptions{DataPath: filepath.Join(data, "WebView"), AutoFocus: true, WindowOptions: web.WindowOptions{Title: "Lumen 1.2  ·  USB Backup", Width: uint(min(sw*93/100, 1260*dpi/96)), Height: uint(min(sh*89/100, 880*dpi/96)), Center: true, IconId: 2}})
	if w == nil {
		alert("Windows could not start WebView2.")
		return
	}
	defer w.Destroy()
	a.hwnd = uintptr(w.Window())
	a.protectTransfer()
	w.SetSize(680, 500, web.HintMin)
	secret := rand.Text()
	e = w.Bind("lumenBridge", func(token string, id int, op string, q Request) {
		if token != secret {
			return
		}
		go func() {
			result, err := a.handle(op, q)
			message := ""
			if err != nil {
				message = err.Error()
			}
			response, _ := json.Marshal([]any{id, result, message})
			w.Dispatch(func() { w.Eval(fmt.Sprintf("window.resolveLumen?.(...%s)", response)) })
		}()
	})
	if e != nil {
		alert(e.Error())
		return
	}
	w.SetHtml(strings.Replace(page, "__SESSION__", secret, 1))
	go func() {
		for {
			a.refresh()
			time.Sleep(4 * time.Second)
		}
	}()
	w.Run()
}
