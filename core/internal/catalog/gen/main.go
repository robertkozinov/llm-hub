// Command gen refreshes the embedded model catalog: go generate ./internal/catalog/
// Read the diff before committing it.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/robertkozinov/llm-hub/core/internal/catalog"
)

func main() {
	data, err := catalog.Updater{}.Download(context.Background())
	if err == nil {
		err = os.WriteFile(catalog.FileName, data, 0o644)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}
