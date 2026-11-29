package main

import (
	"os"

	"github.com/robertkozinov/llm-hub/core/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
