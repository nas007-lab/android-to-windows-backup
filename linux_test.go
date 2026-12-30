//go:build linux

package main

import "os"

func freeBytes(string) (int64, bool) { return 1 << 42, true }
func publish(a, b string) error      { return os.Link(a, b) }
func moveLocal(a, b string) error {
	if e := os.Link(a, b); e != nil {
		return e
	}
	return os.Remove(a)
}
