package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/zakijss/minideck/cache"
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

// B stops a download: the progress screen says it was cancelled and
// nothing is left on the card, neither the pack nor the partial file.
func TestProgressCancel(t *testing.T) {
	scr, _ := lookScreen(t)
	sd := t.TempDir()
	t.Setenv("STORE_SDCARD", sd)
	os.MkdirAll(filepath.Join(sd, "Icons"), 0755)
	started := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000000")
		w.Write(make([]byte, 1000))
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done() // the rest never comes
	}))
	defer srv.Close()
	in := make(chan ui.Event, 1)
	s := &store{scr: scr, input: in, poke: make(chan struct{}, 1), f: &fetcher{http: srv.Client(), cache: cache.New(t.TempDir())}}
	go func() { <-started; in <- ui.Event{Button: ui.B, Pressed: true} }()
	it := Item{Base: srv.URL + "/", Name: "Pixel", Icons: true}
	err := s.progress("Installing", it.Title(), func(p func(int64, int64)) error { return s.f.Install(it, p) })
	if err != errCancelled {
		t.Fatalf("err %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(sd, "Icons")); len(ents) != 0 || it.Installed() {
		t.Errorf("left on the card: %v", ents)
	}
	if s.f.job.Load() != nil {
		t.Error("the next download would start cancelled")
	}
}
