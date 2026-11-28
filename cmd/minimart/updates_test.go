package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zakijss/minideck/cache"
	"github.com/zakijss/minideck/ui"
)

// TestFindAndApplyUpdates: an app catalogue and a ports list served
// locally; installed items with an older version are listed (MiniMart
// itself last), the rest aren't, the catalogue is read fresh rather than
// from the cache, and an update installs the new version and keeps the
// user's files.
func TestFindAndApplyUpdates(t *testing.T) {
	sd := portCard(t)
	appZip := makeZip(t, map[string]string{
		"App/Rack/config.json": `{"label":"Rack","launch":"launch.sh"}`,
		"App/Rack/launch.sh":   "#!/bin/sh\nnew\n",
		"App/Rack/version.txt": "1.0.1\n",
	})
	selfZip := makeZip(t, map[string]string{"App/MiniMart/config.json": `{"label":"MiniMart","launch":"launch.sh"}`})
	portZ := portZip(t, [2]string{"Roms/PORTS/Games/G/g", "v2"}, [2]string{"Roms/PORTS/Shortcuts/G.port", "GameDir=\"G\"\nGameDataFile=\"g\"\n"})
	var srvURL string
	catalog := func(rackVersion string) []byte {
		b, _ := json.Marshal(map[string]any{"name": "Test", "apps": []map[string]any{
			{"name": "Rack", "folder": "Rack", "zip": srvURL + "/rack.zip", "sha256": sumOf(appZip), "version": rackVersion, "strip": "App/", "size": len(appZip)},
			{"name": "Same", "folder": "Same", "zip": srvURL + "/same.zip", "sha256": strings.Repeat("a", 64), "version": "2.0"},
			{"name": "Ahead", "folder": "Ahead", "zip": srvURL + "/a.zip", "sha256": strings.Repeat("a", 64), "version": "2.0"},
			{"name": "Unknown", "folder": "Unknown", "zip": srvURL + "/u.zip", "sha256": strings.Repeat("a", 64), "version": "2.0"},
			{"name": "NotHere", "folder": "NotHere", "zip": srvURL + "/n.zip", "sha256": strings.Repeat("a", 64), "version": "2.0"},
			{"name": "MiniMart", "folder": "MiniMart", "zip": srvURL + "/self.zip", "sha256": sumOf(selfZip), "version": "1.1.0", "strip": "App/"},
		}})
		return b
	}
	rack := "1.0.0" // what the server lists now
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/catalog.json":
			w.Write(catalog(rack))
		case "/ports.json":
			b, _ := json.Marshal(map[string]any{"ports": []Port{{Name: "G", Repo: "a/g", Version: "2", Zip: srvURL + "/g.zip", SHA256: sumOf(portZ), Root: "Roms/PORTS/",
				Games: []PortGame{{Shortcut: "G", Dir: "G", Data: "g"}}}}})
			w.Write(b)
		case "/rack.zip":
			w.Write(appZip)
		case "/self.zip":
			w.Write(selfZip)
		case "/g.zip":
			w.Write(portZ)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL
	// cached() refreshes in a goroutine that may still write here after the test, so the folder
	// isn't a t.TempDir (whose cleanup fails on a late write); a leftover file is harmless.
	cacheDir, err := os.MkdirTemp("", "minimart-cache")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(cacheDir) })
	f := &fetcher{http: srv.Client(), cache: cache.New(cacheDir)}
	src := []Source{{Name: "Test", Type: "apps", URL: srv.URL + "/catalog.json", Enabled: true}, {Name: "P", Type: "ports", URL: srv.URL + "/ports.json", Enabled: true}}

	inst := func(folder, version string) {
		d := filepath.Join(sd, "App", folder)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "config.json"), []byte("{}"), 0o644)
		if version != "" {
			os.WriteFile(filepath.Join(d, "version.txt"), []byte(version+"\n"), 0o644)
		}
	}
	inst("Rack", "1.0.0")
	os.WriteFile(filepath.Join(sd, "App/Rack/settings.json"), []byte("mine"), 0o644)
	inst("Same", "v2.0")
	inst("Ahead", "2.1") // newer on the card than in the catalogue: no downgrade offered
	inst("Unknown", "")
	inst("MiniMart", "1.0.0")
	savePortRecords(map[string]portRecord{"a/g#G": {Name: "G", Version: "1"}})

	// The first look caches the catalogue with Rack at 1.0.0 (no update).
	ups, errs := f.findUpdates(src)
	if len(errs) != 0 {
		t.Fatal(errs)
	}
	if got := updateNames(ups); got != "Port G 1->2,Community app MiniMart 1.0.0->1.1.0" {
		t.Fatalf("first check: %s", got)
	}
	// A release comes out: the next check reads the catalogue again.
	rack = "1.0.1"
	ups, _ = f.findUpdates(src)
	if got := updateNames(ups); got != "Community app Rack 1.0.0->1.0.1,Port G 1->2,Community app MiniMart 1.0.0->1.1.0" {
		t.Fatalf("after the release: %s", got)
	}
	s := &store{f: f, src: src}
	for _, u := range ups[:2] {
		if v, err := s.apply(u, func(int64, int64) {}); err != nil || v != u.Available {
			t.Fatalf("%s: %q %v", u.Name, v, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(sd, "App/Rack/launch.sh")); string(b) != "#!/bin/sh\nnew\n" {
		t.Fatal("Rack not updated")
	}
	if b, _ := os.ReadFile(filepath.Join(sd, "App/Rack/settings.json")); string(b) != "mine" {
		t.Fatal("update lost the user's settings")
	}
	ups, _ = f.findUpdates(src)
	if got := updateNames(ups); got != "Community app MiniMart 1.0.0->1.1.0" || !ups[0].self() {
		t.Fatalf("after updating: %s", got)
	}
	// Skipped, that version isn't offered again; another one is.
	if err := skip(ups[0]); err != nil {
		t.Fatal(err)
	}
	if ups, _ = f.findUpdates(src); len(ups) != 0 {
		t.Fatalf("after skipping: %s", updateNames(ups))
	}
	os.WriteFile(skippedPath(), []byte(`{"app:MiniMart":"1.0.5"}`), 0o644)
	if ups, _ = f.findUpdates(src); updateNames(ups) != "Community app MiniMart 1.0.0->1.1.0" {
		t.Fatalf("an older skip: %s", updateNames(ups))
	}
}

func updateNames(us []update) string {
	var out []string
	for _, u := range us {
		out = append(out, u.Kind+" "+u.Name+" "+u.Installed+"->"+u.Available)
	}
	return strings.Join(out, ",")
}

func TestSameVersion(t *testing.T) {
	for _, c := range [][2]string{{"1.0", "v1.0"}, {" V2.1 ", "2.1"}} {
		if !sameVersion(c[0], c[1]) {
			t.Errorf("%q vs %q", c[0], c[1])
		}
	}
	if sameVersion("1.0.0", "1.0.1") {
		t.Error("different versions equal")
	}
}

func TestUpdateNote(t *testing.T) {
	sd := portCard(t)
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	if it := updatesItem(loadNote(), now); it.Detail != "" || !strings.HasPrefix(it.Sub, "Check for updates") {
		t.Fatalf("never checked: %+v", it)
	}
	inst := func(folder, v string) {
		d := filepath.Join(sd, "App", folder)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "config.json"), []byte("{}"), 0o644)
		os.WriteFile(filepath.Join(d, "version.txt"), []byte(v+"\n"), 0o644)
	}
	inst("MiniRack", "1.0.0")
	inst("MiniTape", "1.0.0")
	savePortRecords(map[string]portRecord{"a/g#G": {Version: "1"}})
	ups := []update{
		{Kind: "MiniDeck app", Name: "MiniRack", Available: "1.0.1", app: &App{Folder: "MiniRack"}},
		{Kind: "MiniDeck app", Name: "MiniTape", Available: "1.0.1", app: &App{Folder: "MiniTape"}},
		{Kind: "Port", Name: "G", Available: "2", port: &Port{Name: "G", Repo: "a/g"}},
	}
	if err := saveNote(ups, now.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if it := updatesItem(loadNote(), now); it.Detail != "3 new" || it.Sub != "3 updates · checked 3 h ago" {
		t.Fatalf("three: %+v", it)
	}
	// MiniTape updated from its own page: the count drops without a check
	inst("MiniTape", "1.0.1")
	if it := updatesItem(loadNote(), now); it.Detail != "2 new" {
		t.Fatalf("two: %+v", it)
	}
	inst("MiniRack", "v1.0.1")
	savePortRecords(map[string]portRecord{"a/g#G": {Version: "2"}})
	if it := updatesItem(loadNote(), now); it.Detail != "" || it.Sub != "Up to date · checked 3 h ago" {
		t.Fatalf("none: %+v", it)
	}
}

// The background check runs at most once per checkEvery, keeps what it
// found, and keeps nothing when no repository answered.
func TestCheckInBackground(t *testing.T) {
	portCard(t)
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	f := &fetcher{http: srv.Client(), cache: cache.New(t.TempDir())}
	s := &store{f: f, poke: make(chan struct{}, 1), src: []Source{{Name: "T", Type: "apps", URL: srv.URL + "/c.json", Enabled: true}}}
	now := time.Now()
	s.checkInBackground(now)
	waitPoke := func() bool {
		select {
		case <-s.poke:
			return true
		case <-time.After(3 * time.Second):
			return false
		}
	}
	if waitPoke() || !loadNote().Checked.IsZero() {
		t.Fatal("a check that reached nothing was kept")
	}
	// one that worked is kept, and the next start within a day doesn't check
	saveNote(nil, now.Add(-time.Hour))
	s.checkInBackground(now)
	if waitPoke() {
		t.Fatal("checked again within a day")
	}
	saveNote(nil, now.Add(-25*time.Hour))
	s.src = nil // nothing to read: an empty, successful check
	s.checkInBackground(now)
	if !waitPoke() || now.Sub(loadNote().Checked) > time.Minute+time.Since(now) {
		t.Fatal("a day-old check wasn't redone")
	}
}

func TestVersionLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{
		{"1.1.1", "1.2.0", true},
		{"1.2.0", "1.1.1", false},
		{"1.9.2", "1.10.0", true},
		{"v1.2", "1.2.0", false},
		{"1.2.0", "1.2.0", false},
		{"1.0.0-rc11", "1.0.0", true},
		{"1.0.0", "1.0.0-rc11", false},
		{"1.0.0-rc1", "1.0.0-rc2", true},
		{"v1.0.0-rc2", "1.0.0-rc10", true},
		{"1.0.0-rc10", "1.0.0-rc2", false},
		{"1.0.0-rc2", "1.0.0-rc2", false},
		{"1.0.0-alpha", "1.0.0-beta", true},
		{"1.0.0-beta.2", "1.0.0-beta.11", true},
		{"1.0.0-beta", "1.0.0-beta.1", true},
		{"1.0.0-rc2", "1.0.1-rc1", true},
		{"1.0.0+b5", "1.0.0+b6", false},
		{"2.3.0-alpha1", "3.1.0-alpha1", true},
		{"", "0.1", true},
	} {
		if got := versionLess(c.a, c.b); got != c.less {
			t.Errorf("versionLess(%q, %q) = %v, want %v", c.a, c.b, got, c.less)
		}
	}
}

// The home screen's count leaves out an app the card already has a newer
// version of than the last check found.
func TestPendingSkipsDowngrades(t *testing.T) {
	sd := portCard(t)
	for f, v := range map[string]string{"Old": "1.0.0", "Ahead": "2.1"} {
		d := filepath.Join(sd, "App", f)
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "config.json"), []byte("{}"), 0o644)
		os.WriteFile(filepath.Join(d, "version.txt"), []byte(v+"\n"), 0o644)
	}
	n := updateNote{Checked: time.Now(), Items: []noteItem{{Folder: "Old", Available: "1.1.0"}, {Folder: "Ahead", Available: "2.0"}}}
	if c := n.pending(); c != 1 {
		t.Fatalf("pending %d, want 1", c)
	}
}

// SELECT on Updates, confirmed, skips the selected version and takes it
// off the list and the home screen's count.
func TestUpdatesSelectSkips(t *testing.T) {
	scr, _ := lookScreen(t)
	portCard(t)
	ups := []update{
		{Kind: "Community app", Name: "A", Available: "2.0", app: &App{Folder: "A"}},
		{Kind: "Port", Name: "P", Available: "1.1", port: &Port{Name: "P", Repo: "x/p"}},
	}
	s := &store{scr: scr, input: presses(ui.Down, ui.Select, ui.A, ui.B), poke: make(chan struct{}, 1)}
	s.updateList(func() ([]update, []error) { return append([]update(nil), ups...), nil })
	if m := loadSkipped(); len(m) != 1 || m["port:x/p#P"] != "1.1" {
		t.Fatalf("skipped %v", m)
	}
	if n := loadNote(); len(n.Items) != 1 || n.Items[0].Name != "A" {
		t.Fatalf("note %+v", n.Items)
	}
}
