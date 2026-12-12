package tray

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The longest the switch waits for serve; the launcher has its own, shorter, limits.
const switchTimeout = 30 * time.Second

// launcher is llmhub serve as a process: coreconn.Launcher in the app, a fake in tests.
type launcher interface {
	Start(ctx context.Context) error
	Stop() error
	Port() int // 0 when serve is not running
	Found() bool
}

// desktop is what the menu acts on: the OS and the window; Wails in the app, a fake in tests.
type desktop interface {
	CopyText(text string) bool
	ShowWindow()
	OpenInBrowser() error
	// ApplyTheme tells the page in the window to switch the theme and remember it.
	ApplyTheme(theme Theme)
	Quit()
	Render(items []Item)
}

// controller keeps the menu in step with serve and carries out its clicks.
type controller struct {
	launcher launcher
	desktop  desktop
	prefs    string // file of the menu's own settings: the theme

	mu       sync.Mutex
	state    State
	rendered bool
}

func newController(l launcher, d desktop, prefs string) *controller {
	return &controller{launcher: l, desktop: d, prefs: prefs, state: State{Found: l.Found(), Theme: loadTheme(prefs)}}
}

// start shows the menu and gives the window's page the saved theme: the page keeps its own copy
// in localStorage, which may be older (a cleared WebView cache). A browser tab of the web mode
// gets no theme from the menu: the menu reaches only the window.
func (c *controller) start() {
	c.desktop.ApplyTheme(c.snapshot().Theme)
	c.refresh()
}

// refresh reads serve's state; serve may be started or stopped by the CLI or the window.
func (c *controller) refresh() {
	port := c.launcher.Port()
	c.update(func(s *State) {
		if s.Switching {
			return // the click that switches refreshes when it is done
		}
		s.Running, s.Port = port != 0, port
		if s.Running {
			s.Failed = false
		}
	})
}

func (c *controller) click(id ItemID) {
	if theme, ok := themeOf(id); ok {
		c.setTheme(theme)
		return
	}
	switch id {
	case ItemGateway:
		c.switchGateway()
	case ItemCopyAddress:
		if port := c.snapshot().Port; port != 0 {
			c.desktop.CopyText(Address(port))
		}
	case ItemOpenWindow:
		c.desktop.ShowWindow()
	case ItemOpenBrowser:
		if err := c.desktop.OpenInBrowser(); err != nil {
			log.Printf("open in browser: %v", err)
		}
	case ItemQuit:
		c.desktop.Quit()
	}
}

func (c *controller) switchGateway() {
	var on bool
	busy := false
	c.update(func(s *State) {
		if s.Switching || !s.Found {
			busy = true
			return
		}
		on = !s.Running
		s.Switching, s.Failed = true, false
	})
	if busy {
		// Wails has already ticked or unticked the checkbox on the click; draw the truth back.
		c.redraw()
		return
	}
	var err error
	if on {
		ctx, cancel := context.WithTimeout(context.Background(), switchTimeout)
		err = c.launcher.Start(ctx)
		cancel()
	} else {
		err = c.launcher.Stop()
	}
	if err != nil {
		log.Printf("gateway switch: %v", err)
	}
	c.update(func(s *State) {
		s.Switching = false
		s.Failed = on && err != nil
	})
	c.refresh()
}

func (c *controller) setTheme(theme Theme) {
	if err := saveTheme(c.prefs, theme); err != nil {
		log.Printf("save theme: %v", err)
	}
	c.update(func(s *State) { s.Theme = theme })
	c.desktop.ApplyTheme(theme)
}

func (c *controller) snapshot() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// update changes the state and redraws the menu when it changed. Drawing is under the lock,
// so two updates never draw out of order.
func (c *controller) update(change func(*State)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	before := c.state
	change(&c.state)
	if c.state == before && c.rendered {
		return
	}
	c.desktop.Render(Items(c.state))
	c.rendered = true
}

func (c *controller) redraw() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.desktop.Render(Items(c.state))
	c.rendered = true
}

type prefsFile struct {
	Theme Theme `json:"theme"`
}

// loadTheme: a missing or broken file is the default, not an error worth stopping the app for.
func loadTheme(path string) Theme {
	data, err := os.ReadFile(path)
	if err != nil {
		return ThemeSystem
	}
	var p prefsFile
	if json.Unmarshal(data, &p) != nil || !validTheme(p.Theme) {
		return ThemeSystem
	}
	return p.Theme
}

// saveTheme writes a temporary file and renames it over the old one: a crash leaves either the
// old file or the new one, and the file gets 0600 even if an older one had other permissions.
func saveTheme(path string, theme Theme) error {
	data, err := json.Marshal(prefsFile{Theme: theme})
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gui-*.json") // CreateTemp makes it 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op after the rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
