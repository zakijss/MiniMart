package main

import (
	"testing"
	"time"

	"github.com/zakijss/minideck/ui"
)

// Presses made during an install are dropped, not left to act on the
// screen that follows.
func TestProgressDropsPresses(t *testing.T) {
	scr, _ := lookScreen(t)
	in := make(chan ui.Event, 4)
	s := &store{scr: scr, input: in, poke: make(chan struct{}, 1)}
	err := s.progress("Installing", "x", func(func(int64, int64)) error {
		in <- ui.Event{Button: ui.A, Pressed: true}
		in <- ui.Event{Button: ui.X, Pressed: true}
		time.Sleep(50 * time.Millisecond)
		in <- ui.Event{Button: ui.A, Pressed: true} // just as it finishes
		return nil
	})
	if err != nil || len(in) != 0 {
		t.Fatalf("err %v, %d presses left", err, len(in))
	}
	// input that has ended doesn't stop the install
	s.input = presses()
	if err := s.progress("Installing", "x", func(func(int64, int64)) error { time.Sleep(20 * time.Millisecond); return nil }); err != nil {
		t.Fatal(err)
	}
}
