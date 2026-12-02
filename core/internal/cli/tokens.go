package cli

import (
	"fmt"
	"net/http"
	"net/url"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

func newTokensCmd(dataDir *dataDirFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "tokens",
		Short: "Manage gateway passwords for your programs (OpenAI SDK, Cursor, scripts)",
	}
	cmd.AddCommand(newTokensAddCmd(dataDir), newTokensListCmd(dataDir), newTokensRemoveCmd(dataDir))
	return cmd
}

func newTokensAddCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "add <name>",
		Short: "Create a gateway password; it is shown once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Token string `json:"token"`
			}
			if err := c.do(cmd.Context(), http.MethodPost, "/api/tokens", map[string]string{"name": args[0]}, &res); err != nil {
				return err
			}
			// The password alone on the first line, so that a script can take it.
			fmt.Fprintln(cmd.OutOrStdout(), res.Token)
			fmt.Fprintf(cmd.OutOrStdout(), "Password %q created. Save it now: it will not be shown again.\n", args[0])
			return nil
		},
	}
}

func newTokensListCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List gateway passwords; only their beginnings are shown",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []struct {
					Name      string    `json:"name"`
					Prefix    string    `json:"prefix"`
					CreatedAt time.Time `json:"created_at"`
				} `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/tokens", nil, &res); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tPASSWORD\tCREATED")
			for _, t := range res.Data {
				fmt.Fprintf(tw, "%s\t%s…\t%s\n", t.Name, t.Prefix, t.CreatedAt.Local().Format("2006-01-02 15:04"))
			}
			return tw.Flush()
		},
	}
}

func newTokensRemoveCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a gateway password; programs using it get 401 at once",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			if err := c.do(cmd.Context(), http.MethodDelete, "/api/tokens/"+url.PathEscape(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed the password %q\n", args[0])
			return nil
		},
	}
}
