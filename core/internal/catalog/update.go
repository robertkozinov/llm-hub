package catalog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
)

// Updater downloads a fresh catalog. Zero fields mean http.DefaultClient, URL and
// the values from package defaults.
type Updater struct {
	Client   *http.Client
	URL      string
	MaxBytes int64
}

// Download returns the trimmed catalog. A download that is cut, too large, not JSON
// or empty is an error, so that it never replaces a working copy.
func (u Updater) Download(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, defaults.CatalogDownloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cmp.Or(u.URL, URL), nil)
	if err != nil {
		return nil, err
	}
	client := u.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download the model catalog: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download the model catalog: %s", resp.Status)
	}

	limit := cmp.Or(u.MaxBytes, defaults.CatalogMaxBytes)
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("download the model catalog: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("the model catalog is larger than %d bytes", limit)
	}
	trimmed, err := Trim(data)
	if err != nil {
		return nil, err
	}
	if c, err := Parse(trimmed); err != nil || len(c.providers) == 0 {
		return nil, errors.New("the downloaded model catalog is empty")
	}
	return trimmed, nil
}

// Update replaces the copy in dataDir atomically: a reader sees the old file or the new one.
func (u Updater) Update(ctx context.Context, dataDir string) error {
	data, err := u.Download(ctx)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dataDir, FileName+".tmp*") // 0600, like every file of ours
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dataDir, FileName))
}
