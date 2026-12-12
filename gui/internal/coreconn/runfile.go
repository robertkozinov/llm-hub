// Package coreconn finds a running llmhub serve through serve.json and starts or stops it
// (api.md section 1, ADR 1 and 11). The core is not imported: its packages are internal.
package coreconn

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
)

const runfileName = "serve.json"

// ErrNotRunning: there is no serve.json, so serve is not running or stopped cleanly.
var ErrNotRunning = errors.New("llmhub serve is not running")

type Runfile struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"` // the service password, new on every start of serve
}

// ReadRunfile does not check that the port answers: a file left by a killed serve reads fine.
func ReadRunfile(dataDir string) (Runfile, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, runfileName))
	if errors.Is(err, fs.ErrNotExist) {
		return Runfile{}, ErrNotRunning
	}
	if err != nil {
		return Runfile{}, err
	}
	var rf Runfile
	if err := json.Unmarshal(data, &rf); err != nil {
		return Runfile{}, fmt.Errorf("%s: %w", runfileName, err)
	}
	if rf.Port == 0 || rf.Token == "" {
		return Runfile{}, fmt.Errorf("%s: port or token is missing", runfileName)
	}
	return rf, nil
}

// DefaultDataDir is the core's default: ~/Library/Application Support/LLM Hub on macOS,
// ~/.config/llmhub on Linux. Without a config directory it is "", where no serve.json is found.
func DefaultDataDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(dir, "LLM Hub")
	}
	return filepath.Join(dir, "llmhub")
}
