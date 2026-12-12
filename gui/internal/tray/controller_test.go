package tray

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

// fakeLauncher stands in for llmhub serve as a process of the OS.
type fakeLauncher struct {
	mu       sync.Mutex
	port     int
	found    bool
	startErr error
	starts   int
	stops    int
}

func (f *fakeLauncher) Start(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	if f.startErr != nil {
		return f.startErr
	}
	f.port = 4000
	return nil
}

func (f *fakeLauncher) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.port = 0
	return nil
}

func (f *fakeLauncher) Port() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.port
}

func (f *fakeLauncher) Found() bool { return f.found }

// fakeDesktop stands in for what the OS and the window do: clipboard, browser, the page.
type fakeDesktop struct {
	mu      sync.Mutex
	actions []string
	menus   [][]Item
}

func (f *fakeDesktop) record(a string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, a)
}

func (f *fakeDesktop) CopyText(s string) bool { f.record("copy " + s); return true }
func (f *fakeDesktop) ShowWindow()            { f.record("show window") }
func (f *fakeDesktop) OpenInBrowser() error   { f.record("open in browser"); return nil }
func (f *fakeDesktop) ApplyTheme(theme Theme) { f.record("theme " + string(theme)) }
func (f *fakeDesktop) Quit()                  { f.record("quit") }
func (f *fakeDesktop) Render(items []Item) {
	f.mu.Lock()
	f.menus = append(f.menus, items)
	f.mu.Unlock()
}
func (f *fakeDesktop) shownMenu() []Item {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.menus[len(f.menus)-1]
}
func (f *fakeDesktop) did() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.actions)
}
func (f *fakeDesktop) status(t *testing.T) string {
	t.Helper()
	return find(t, f.shownMenu(), ItemStatus).Label
}

func newTestController(t *testing.T, l *fakeLauncher) (*controller, *fakeDesktop) {
	t.Helper()
	d := &fakeDesktop{}
	c := newController(l, d, filepath.Join(t.TempDir(), "gui.json"))
	c.start()
	return c, d
}

func TestTrayGatewaySwitch(t *testing.T) {
	tests := []struct {
		name       string
		launcher   *fakeLauncher
		wantStatus string
		wantStarts int
		wantStops  int
	}{
		{name: "on", launcher: &fakeLauncher{found: true}, wantStatus: "Работает на 127.0.0.1:4000", wantStarts: 1},
		{name: "off", launcher: &fakeLauncher{found: true, port: 4000}, wantStatus: "Остановлен", wantStops: 1},
		{name: "on fails", launcher: &fakeLauncher{found: true, startErr: errors.New("llmhub serve exited")}, wantStatus: "Не удалось запустить", wantStarts: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, d := newTestController(t, tt.launcher)

			c.click(ItemGateway)

			if got := d.status(t); got != tt.wantStatus {
				t.Errorf("status %q, want %q", got, tt.wantStatus)
			}
			if tt.launcher.starts != tt.wantStarts || tt.launcher.stops != tt.wantStops {
				t.Errorf("starts %d, stops %d; want %d, %d", tt.launcher.starts, tt.launcher.stops, tt.wantStarts, tt.wantStops)
			}
		})
	}
}

// The user sees that the switch is busy while serve starts, which takes seconds.
func TestTrayShowsSwitchingWhileStarting(t *testing.T) {
	c, d := newTestController(t, &fakeLauncher{found: true})

	c.click(ItemGateway)

	var during []string
	for _, m := range d.menus {
		during = append(during, find(t, m, ItemStatus).Label)
	}
	if !slices.Contains(during, "Запускается…") {
		t.Fatalf("status went %q, never «Запускается…»", during)
	}
}

// serve started or stopped by someone else (the CLI, the window's switch) shows up in the menu.
func TestTrayRefreshFollowsServe(t *testing.T) {
	l := &fakeLauncher{found: true}
	c, d := newTestController(t, l)
	if got := d.status(t); got != "Остановлен" {
		t.Fatalf("status %q at start", got)
	}

	l.Start(context.Background())
	c.refresh()

	if got := d.status(t); got != "Работает на 127.0.0.1:4000" {
		t.Fatalf("status %q after serve started", got)
	}
}

func TestTrayActions(t *testing.T) {
	tests := []struct {
		item ItemID
		want string
	}{
		{ItemCopyAddress, "copy http://127.0.0.1:4000/v1"},
		{ItemOpenWindow, "show window"},
		{ItemOpenBrowser, "open in browser"},
		{ItemThemeLight, "theme light"},
		{ItemQuit, "quit"},
	}
	for _, tt := range tests {
		t.Run(string(tt.item), func(t *testing.T) {
			c, d := newTestController(t, &fakeLauncher{found: true, port: 4000})

			c.click(tt.item)

			if got := d.did(); got[len(got)-1] != tt.want {
				t.Fatalf("did %q, want last %q", got, tt.want)
			}
		})
	}
}

func TestTrayThemeIsKept(t *testing.T) {
	prefs := filepath.Join(t.TempDir(), "gui.json")
	first := &fakeDesktop{}
	c := newController(&fakeLauncher{found: true}, first, prefs)
	c.start()

	c.click(ItemThemeDark)

	if !find(t, first.shownMenu(), ItemThemeDark).Checked {
		t.Fatal("dark is not checked after the click")
	}
	// The next launch of the app: the menu and the page get the saved choice.
	next := &fakeDesktop{}
	newController(&fakeLauncher{found: true}, next, prefs).start()
	if !find(t, next.shownMenu(), ItemThemeDark).Checked {
		t.Fatal("dark is not checked after a restart")
	}
	if got := next.did(); !slices.Contains(got, "theme dark") {
		t.Fatalf("the page did not get the saved theme: %q", got)
	}
}

func TestTrayThemeDefaultsToSystem(t *testing.T) {
	tests := []struct {
		name  string
		prefs string // file content; "" — no file
	}{
		{name: "no file"},
		{name: "broken file", prefs: "{"},
		{name: "unknown theme", prefs: `{"theme":"sepia"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "gui.json")
			if tt.prefs != "" {
				writeFile(t, path, tt.prefs)
			}
			d := &fakeDesktop{}
			newController(&fakeLauncher{found: true}, d, path).start()

			if !find(t, d.shownMenu(), ItemThemeSystem).Checked {
				t.Fatal("«Как в системе» is not checked")
			}
		})
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Wails ticks a checkbox itself on click; a click the controller refuses must untick it.
func TestTrayRefusedSwitchRedrawsCheckbox(t *testing.T) {
	c, d := newTestController(t, &fakeLauncher{})
	drawn := len(d.menus)

	c.click(ItemGateway)

	if len(d.menus) == drawn {
		t.Fatal("the menu was not redrawn after a refused click")
	}
	if find(t, d.shownMenu(), ItemGateway).Checked {
		t.Fatal("the switch shows on although serve is not running")
	}
}

// The file is replaced whole, with the menu's own permissions, never left half written.
func TestTrayThemeFileIsReplaced(t *testing.T) {
	dir := t.TempDir()
	prefs := filepath.Join(dir, "gui.json")
	writeFile(t, prefs, `{"theme":"light"}`)
	if err := os.Chmod(prefs, 0o644); err != nil {
		t.Fatal(err)
	}
	c := newController(&fakeLauncher{found: true}, &fakeDesktop{}, prefs)
	c.start()

	c.click(ItemThemeDark)

	info, err := os.Stat(prefs)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, want 0600", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("files left in the folder: %v", entries)
	}
}
