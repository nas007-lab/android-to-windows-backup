package main

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"maps"
	"time"
)

func (a *App) changeBegin(phase string) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.state.Busy = true
	a.state.P = Progress{Phase: phase}
	a.state.Recent = nil
	a.plan = Plan{}
	return ctx
}
func (a *App) track(p Progress) {
	a.Lock()
	a.state.P = p
	a.Unlock()
}
func (a *App) changeEnd(bin Bin, mode, device, msg string, p Progress) {
	a.cancel()
	a.cancel = nil
	a.state.Busy = false
	a.bin = bin
	run := Run{time.Now().Format("02 Jan 2006 · 15:04"), mode, msg, device, a.cfg.Root, p}
	a.state.Recent = &run
	a.cfg.History = append([]Run{run}, a.cfg.History...)
	if len(a.cfg.History) > 20 {
		a.cfg.History = a.cfg.History[:20]
	}
	if e := saveJSON(a.config, a.cfg); e != nil {
		a.state.Recent.Message += " · Could not save history"
	}
	a.sync()
}

// Called with the app lock. Release it during disk I/O, keeping the busy flag
// set. Readers see immutable snapshots throughout each operation.
func (a *App) localChange(op string, q Request) (any, error) {
	if a.state.Busy || a.state.Choosing || a.state.BinError != "" || q.Revision != a.state.Revision {
		a.Unlock()
		return nil, errors.New("Library busy or changed. Please reopen the selection.")
	}
	plan := a.plan
	if op == "stage" && (q.Token == "" || plan.Token != q.Token || plan.Revision != q.Revision || plan.Root != a.cfg.Root) {
		a.Unlock()
		return nil, errors.New("Review expired. Select files again.")
	}
	bin := a.bin.clone()
	root := a.cfg.Root
	c := Catalog{Items: append([]Entry(nil), a.items...), Seen: maps.Clone(a.seen), Last: a.state.Last}
	ctx := a.changeBegin("Updating Recently deleted")
	a.Unlock()
	var prog Progress
	var e error
	msg := "Pending phone deletion canceled"
	switch op {
	case "stage":
		prog, e = bin.stage(ctx, &c, plan, q.Approve, a.track)
		msg = fmt.Sprintf("%d moved to Recently deleted", prog.Removed)
	case "restore":
		e = bin.restore(ctx, &c, root, q.Token)
		msg = "Restored on this PC"
	case "cancelRemove":
		e = bin.cancel(root, q.Token)
	}
	a.Lock()
	defer a.Unlock()
	if e != nil {
		msg = e.Error()
	}
	if op != "cancelRemove" {
		a.load(c)
	}
	a.changeEnd(bin, "Local changes", "This PC", msg, prog)
	if op == "stage" && errors.Is(e, context.Canceled) {
		a.lastDelete = plan.Device
	}
	if op == "stage" && e == nil && len(q.Approve) > 0 && bin.count(root, plan.Device) > 0 {
		a.lastDelete = ""
		a.retryDelete = time.Time{}
		if plan.Device != "" && plan.Device == a.state.Selected {
			_ = a.startDelete(plan.Device)
		}
	}
	return msg, e
}
func (a *App) startDelete(key string) error {
	if a.state.Busy || a.state.Choosing || a.state.BinError != "" {
		return errors.New("Cannot start deletions now")
	}
	var d Device
	for _, phone := range a.state.Devices {
		if phone.Key == key && phone.Key == a.state.Selected {
			d = phone
		}
	}
	if d.id == "" || a.bin.count(a.cfg.Root, key) == 0 {
		return errors.New("Connect and select the phone that made this backup.")
	}
	root, bin := a.cfg.Root, a.bin.clone()
	a.lastDelete = key
	ctx := a.changeBegin("Connecting for approved deletions")
	go func() {
		var prog Progress
		err := func() error {
			end, e := apartment(0)
			if e != nil {
				return e
			}
			defer end()
			power := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")
			power.Call(0x80000001)
			defer power.Call(0x80000000)
			phone, e := connect(d, true)
			if e != nil {
				return e
			}
			defer phone.close()
			phone.scope = bin.scope(root, key)
			prog, e = bin.apply(ctx, root, key, phone, a.track)
			return e
		}()
		a.Lock()
		defer a.Unlock()
		msg := fmt.Sprintf("%d phone files deleted", prog.PhoneRemoved)
		if prog.Failed > 0 {
			msg += " · Review Recently deleted"
		}
		if err != nil {
			msg = err.Error()
			if errors.Is(err, context.Canceled) {
				msg = "Stopped. Remaining approvals will run on reconnect unless canceled."
			}
			if errors.Is(err, locked) {
				a.lastDelete = ""
				a.retryDelete = time.Now().Add(25 * time.Second)
			}
		}
		a.changeEnd(bin, "Phone deletions", d.Name, msg, prog)
	}()
	return nil
}
