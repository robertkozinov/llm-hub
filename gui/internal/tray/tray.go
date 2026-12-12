// Package tray is the menu bar item (figure 16): gateway status and switch, copy address,
// open the window or the web mode, the theme, quit.
//
// What the menu shows and does is in menu.go and controller.go, tested without Wails; this
// file only draws it with Wails and hands its clicks back.
package tray

import (
	_ "embed"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/robertkozinov/llm-hub/gui/internal/coreconn"
)

// KeepsAppAlive: with a menu bar item the app keeps running after its window is closed.
const KeepsAppAlive = true

// How often the menu checks serve: there is no hook for "the menu is about to open" in Wails,
// and serve can be started or stopped by the CLI.
const pollInterval = 3 * time.Second

// The page listens for this DOM event and calls setTheme of theme.ts.
const themeEvent = "llmhub:theme"

// A template image: macOS tints it for the light and dark menu bar.
//
//go:embed icon.png
var icon []byte

type Deps struct {
	Launcher *coreconn.Launcher
	Window   *application.WebviewWindow
	// OpenInBrowser starts the web mode server if it is not running and opens it.
	OpenInBrowser func() error
}

func Setup(app *application.App, deps Deps) {
	menu := app.NewMenu()
	item := app.SystemTray.New()
	item.SetTemplateIcon(icon)
	item.SetTooltip("LLM Hub")
	item.SetMenu(menu)

	d := &wailsDesktop{app: app, window: deps.Window, menu: menu, openInBrowser: deps.OpenInBrowser}
	// Next to serve's own files: the default data directory is LLM Hub's folder of the user.
	c := newController(deps.Launcher, d, filepath.Join(deps.Launcher.DataDir, "gui.json"))
	d.click = c.click

	// Closing the window hides it: the app stays in the menu bar, «Открыть LLM Hub» shows it again.
	deps.Window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		deps.Window.Hide()
		e.Cancel()
	})
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		d.ShowWindow()
	})
	// Drawing needs the main loop, which runs only after app.Run.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			c.start()
			for range time.Tick(pollInterval) {
				c.refresh()
			}
		}()
	})
}

type wailsDesktop struct {
	app           *application.App
	window        *application.WebviewWindow
	menu          *application.Menu
	openInBrowser func() error
	click         func(ItemID)
}

func (d *wailsDesktop) CopyText(text string) bool { return d.app.Clipboard.SetText(text) }

func (d *wailsDesktop) ShowWindow() { d.window.Show().Focus() }

func (d *wailsDesktop) OpenInBrowser() error { return d.openInBrowser() }

// ApplyTheme reaches the page through a DOM event: the page does not load the Wails runtime
// module, only its script. ExecJS waits for the page if it is still loading.
func (d *wailsDesktop) ApplyTheme(theme Theme) {
	name, _ := json.Marshal(themeEvent)
	detail, _ := json.Marshal(theme)
	d.window.ExecJS("window.dispatchEvent(new CustomEvent(" + string(name) + ", {detail: " + string(detail) + "}))")
}

func (d *wailsDesktop) Quit() { d.app.Quit() }

// Render rebuilds the menu; Clear keeps the ids of the old rows, so a click on a menu that was
// open during the rebuild still arrives.
func (d *wailsDesktop) Render(items []Item) {
	application.InvokeSync(func() {
		d.menu.Clear()
		addItems(d.menu, items, d.click)
		d.menu.Update()
	})
}

func addItems(m *application.Menu, items []Item, click func(ItemID)) {
	for _, it := range items {
		var row *application.MenuItem
		switch it.Kind {
		case Separator:
			m.AddSeparator()
			continue
		case Submenu:
			addItems(m.AddSubmenu(it.Label), it.Items, click)
			continue
		case Checkbox:
			row = m.AddCheckbox(it.Label, it.Checked)
		case Radio:
			row = m.AddRadio(it.Label, it.Checked)
		default:
			row = m.Add(it.Label)
		}
		row.SetEnabled(it.Enabled)
		if it.Accelerator != "" {
			row.SetAccelerator(it.Accelerator)
		}
		if it.Kind != Label {
			id := it.ID
			row.OnClick(func(*application.Context) { click(id) })
		}
	}
}
