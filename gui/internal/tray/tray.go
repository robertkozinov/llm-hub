// Package tray is the menu bar item (figure 16): gateway status and switch, copy address,
// open window, open in browser, quit. Filled in by task G2.
package tray

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/robertkozinov/llm-hub/gui/internal/coreconn"
)

// KeepsAppAlive: with a menu bar item the app keeps running after its window is closed.
// False until the item exists, or a closed window would leave nothing to quit with.
const KeepsAppAlive = false

type Deps struct {
	Launcher *coreconn.Launcher
	Window   *application.WebviewWindow
	// OpenInBrowser starts the web mode server if it is not running and opens it.
	OpenInBrowser func() error
}

func Setup(app *application.App, deps Deps) {}
