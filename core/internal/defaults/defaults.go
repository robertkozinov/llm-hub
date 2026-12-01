// Package defaults holds every default value of the gateway in one place.
// The database keeps only what the user has set; anything unset falls back to these,
// so a new release can change a default without touching user settings (ADR 11).
package defaults

import "time"

const (
	// How long a provider may take to send the response headers: slow models think before the first byte.
	FirstByteTimeout = 5 * time.Minute
	// How long a response body may stay silent.
	IdleTimeout = 2 * time.Minute

	// Ollama loads the model into memory on the first request, which takes minutes on a weak machine.
	OllamaFirstByteTimeout = 10 * time.Minute
	OllamaIdleTimeout      = 5 * time.Minute

	// How long unfinished requests may run after Ctrl+C.
	ShutdownTimeout = 5 * time.Second

	// GET /models of a provider: for /v1/models and for the key check in keys add.
	ListModelsTimeout = 10 * time.Second

	CatalogDownloadTimeout = 30 * time.Second
	CatalogMaxBytes        = 32 << 20
)
