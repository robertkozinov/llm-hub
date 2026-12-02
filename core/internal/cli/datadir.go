package cli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// dataDirFlag is the global --data-dir: the database and serve.json live there.
type dataDirFlag struct {
	value   string
	changed func() bool
}

// resolve returns the directory and whether it is the default one, which is ours alone.
func (f *dataDirFlag) resolve() (dir string, own bool, err error) {
	if f.changed() {
		return f.value, false, nil
	}
	dir, err = defaultDataDir()
	if err != nil {
		return "", false, errors.New("cannot find the default data directory, pass one with --data-dir <path>")
	}
	return dir, true, nil
}

// defaultDataDir is ~/Library/Application Support/LLM Hub on macOS and ~/.config/llmhub on Linux.
func defaultDataDir() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(dir, "LLM Hub"), nil
	}
	return filepath.Join(dir, "llmhub"), nil
}
