// LLM Hub desktop app: the interface in a Wails window, or in a browser with --web.
// Either way the page talks only to this process, which forwards /api to llmhub serve with its
// service password and answers /app itself. /v1 is not forwarded: other programs use serve
// directly with their own gateway password.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/robertkozinov/llm-hub/gui/internal/appapi"
	"github.com/robertkozinov/llm-hub/gui/internal/coreconn"
	"github.com/robertkozinov/llm-hub/gui/internal/proxy"
	"github.com/robertkozinov/llm-hub/gui/internal/sysmem"
	"github.com/robertkozinov/llm-hub/gui/internal/tray"
	"github.com/robertkozinov/llm-hub/gui/internal/webserver"
)

//go:embed all:frontend/dist
var embedded embed.FS

const defaultWebAddr = "127.0.0.1:4001"

// Window size in points, as on the mockups (1920×1212 px at 2x).
const (
	windowWidth  = 960
	windowHeight = 606
)

func main() {
	web := flag.Bool("web", false, "serve the interface on --addr for a browser instead of opening a window")
	addr := flag.String("addr", defaultWebAddr, "address of the web mode, loopback only")
	dataDir := flag.String("data-dir", coreconn.DefaultDataDir(), "data directory of llmhub serve (where serve.json is)")
	flag.Parse()

	assets, err := fs.Sub(embedded, "frontend/dist")
	if err != nil {
		log.Fatal(err)
	}
	launcher := &coreconn.Launcher{Bin: findLLMHub(), DataDir: *dataDir}

	if *web {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		ln, err := webserver.Listen(*addr)
		if err != nil {
			log.Fatal(err)
		}
		srv := webserver.New(assets, apiHandler(appapi.ModeWeb, launcher), ln.Addr().(*net.TCPAddr).Port)
		// A one-time link: only stdout gets it, the log does not.
		fmt.Println("Open LLM Hub:", srv.NewLink())
		if err := webserver.Serve(ctx, ln, srv); err != nil {
			log.Fatal(err)
		}
		return
	}
	runDesktop(assets, launcher, *addr)
}

func runDesktop(assets fs.FS, launcher *coreconn.Launcher, webAddr string) {
	// The window needs no session: only its own page reaches the asset server. The header is
	// required anyway, so the page behaves the same in both modes.
	guarded := webserver.RequireGUIHeader(apiHandler(appapi.ModeDesktop, launcher))
	app := application.New(application.Options{
		Name:        "LLM Hub",
		Description: "Local gateway to cloud and local models",
		Assets: application.AssetOptions{
			Handler: assetHandler(assets),
			Middleware: func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if webserver.IsAPI(r.URL.Path) {
						guarded.ServeHTTP(w, r)
						return
					}
					next.ServeHTTP(w, r)
				})
			},
		},
		Mac: application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: !tray.KeepsAppAlive},
	})
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "LLM Hub",
		Width:     windowWidth,
		Height:    windowHeight,
		MinWidth:  720,
		MinHeight: 460,
		Mac: application.MacWindow{
			// The page draws its own 44 pt title bar under the traffic lights and marks it
			// draggable with --wails-draggable.
			TitleBar: application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(0x0B, 0x0E, 0x14),
		URL:              "/",
	})

	// ADR 1: the app starts serve if it is not running and leaves it running on exit.
	go func() {
		if !launcher.Found() || launcher.Running() {
			return
		}
		if err := launcher.Start(context.Background()); err != nil {
			log.Printf("start llmhub serve: %v", err)
		}
	}()

	tray.Setup(app, tray.Deps{
		Launcher:      launcher,
		Window:        window,
		OpenInBrowser: webMode(app, assets, launcher, webAddr),
	})
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// assetHandler serves the built interface with the page's CSP. Under `wails3 dev` the same
// handler proxies the Vite dev server, whose inline React Refresh preamble the policy would block.
func assetHandler(assets fs.FS) http.Handler {
	files := application.AssetFileServerFS(assets)
	if os.Getenv("FRONTEND_DEVSERVER_URL") != "" {
		return files
	}
	return webserver.WithCSP(files)
}

// webMode returns the menu action "Open in browser": the web server is started inside this
// process on first use and lives until the app quits; every click opens a new one-time link.
// A failed start (port taken) is tried again on the next click.
func webMode(app *application.App, assets fs.FS, launcher *coreconn.Launcher, addr string) func() error {
	var (
		mu  sync.Mutex
		srv *webserver.Server
	)
	return func() error {
		mu.Lock()
		defer mu.Unlock()
		if srv == nil {
			ln, err := webserver.Listen(addr)
			if err != nil {
				return err
			}
			srv = webserver.New(assets, apiHandler(appapi.ModeWeb, launcher), ln.Addr().(*net.TCPAddr).Port)
			go func(srv http.Handler) {
				if err := webserver.Serve(context.Background(), ln, srv); err != nil {
					log.Printf("web mode: %v", err)
				}
			}(srv)
		}
		return app.Browser.OpenURL(srv.NewLink())
	}
}

func apiHandler(mode string, launcher *coreconn.Launcher) http.Handler {
	// BrowserManager needs no running app (it calls `open`), so the --web mode without a
	// Wails app opens links the same way.
	app := appapi.Handler(appapi.Deps{Mode: mode, Launcher: launcher, MemoryBytes: sysmem.Total, Browser: &application.BrowserManager{}})
	core := proxy.New(func() (coreconn.Runfile, error) { return coreconn.ReadRunfile(launcher.DataDir) })
	mux := http.NewServeMux()
	mux.Handle("/app/", app)
	mux.Handle("/api/", core)
	return mux
}

// findLLMHub returns "" when llmhub is not installed: the interface then shows how to install it.
func findLLMHub() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	bin, err := coreconn.FindLLMHub(filepath.Dir(exe), lookPath)
	if errors.Is(err, coreconn.ErrLLMHubNotFound) {
		return ""
	}
	return bin
}

// lookPath also checks the usual install folders: an app opened from Finder gets a PATH of
// system folders only, without ~/.local/bin where scripts/dev-setup.sh puts llmhub.
func lookPath(name string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Join(home, ".local", "bin"), "/opt/homebrew/bin", "/usr/local/bin"} {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", exec.ErrNotFound
}
