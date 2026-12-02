// Package runfile is serve.json: how CLI, GUI and the integrations service find
// a running llmhub serve (ADR 11).
package runfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const Name = "serve.json"

type Info struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port"`
	Token string `json:"token"` // the service password, new on every start
}

// Write replaces the file atomically: a reader never sees half a file. The file is
// created 0600 whatever the directory's mode, because it holds the service password.
func Write(dir string, info Info) error {
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, Name+".tmp*") // CreateTemp makes the file 0600
	if err != nil {
		return fmt.Errorf("write %s: %w", Name, err)
	}
	defer os.Remove(tmp.Name()) // after a successful rename there is nothing to remove
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write %s: %w", Name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", Name, err)
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, Name)); err != nil {
		return fmt.Errorf("write %s: %w", Name, err)
	}
	return nil
}

// Read returns an error wrapping fs.ErrNotExist when serve is not running or stopped cleanly.
// A file left by a killed serve reads fine: the caller checks that the port answers.
func Read(dir string) (Info, error) {
	data, err := os.ReadFile(filepath.Join(dir, Name))
	if err != nil {
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(data, &info); err != nil {
		return Info{}, fmt.Errorf("%s: %w", Name, err)
	}
	if info.Port == 0 || info.Token == "" {
		return Info{}, fmt.Errorf("%s: port or token is missing", Name)
	}
	return info, nil
}

func Remove(dir string) error {
	err := os.Remove(filepath.Join(dir, Name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
