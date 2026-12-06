// Package cli is the llmhub command line.
package cli

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"
)

// Execute returns the exit code for os.Exit.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop() // restores the default handling: a second Ctrl+C kills the process at once
	}()

	if err := NewRootCmd().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		return 1
	}
	return 0
}

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "llmhub",
		Short:         "LLM Hub, a local gateway to language models",
		SilenceUsage:  true, // a failed serve should not print the help
		SilenceErrors: true, // Execute prints the error itself
	}
	dataDir := &dataDirFlag{}
	def, _ := defaultDataDir()
	root.PersistentFlags().StringVar(&dataDir.value, "data-dir", def, "directory of the database and serve.json")
	dataDir.changed = func() bool { return root.PersistentFlags().Changed("data-dir") }

	root.AddCommand(newServeCmd(dataDir), newStatusCmd(dataDir), newKeysCmd(dataDir), newTokensCmd(dataDir), newModelsCmd(dataDir), newLogCmd(dataDir),
		newMCPCmd(dataDir), newLocalCmd(dataDir), newChatCmd(dataDir), newSettingsCmd(dataDir))
	return root
}
