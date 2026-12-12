package cli

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

func newMCPCmd(dataDir *dataDirFlag) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mcp",
		Short: "Manage MCP servers whose tools models can call in chats",
	}
	cmd.AddCommand(newMCPServersCmd(dataDir), newMCPAddCmd(dataDir), newMCPRemoveCmd(dataDir), newMCPSyncCmd(dataDir),
		newMCPToolsCmd(dataDir), newMCPCatalogCmd(dataDir))
	for _, on := range []bool{true, false} {
		cmd.AddCommand(newMCPEnableCmd(dataDir, on))
	}
	for _, p := range []struct{ name, short string }{
		{"allow", "Let models call the tool without asking"},
		{"ask", "Ask before each call of the tool (the default)"},
		{"deny", "Never let models call the tool"},
	} {
		cmd.AddCommand(newMCPPermissionCmd(dataDir, p.name, p.short))
	}
	return cmd
}

type mcpServer struct {
	Name         string  `json:"name"`
	CatalogEntry *string `json:"catalog_entry"`
	Transport    string  `json:"transport"`
	CommandOrURL string  `json:"command_or_url"`
	Enabled      bool    `json:"enabled"`
	Status       string  `json:"status"`
	LastError    *string `json:"last_error"`
	Tools        int     `json:"tools"`
}

func mcpServerPath(name string) string { return "/api/mcp/servers/" + url.PathEscape(name) }

func newMCPServersCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "servers",
		Short: "List MCP servers",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []mcpServer `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/mcp/servers", nil, &res); err != nil {
				return err
			}
			if len(res.Data) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No MCP servers yet: add one with llmhub mcp add")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tTRANSPORT\tCOMMAND OR URL\tENABLED\tSTATUS\tTOOLS\t")
			for _, m := range res.Data {
				note := ""
				if m.LastError != nil {
					note = shorten(*m.LastError, 60)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%s\n", m.Name, m.Transport, shorten(m.CommandOrURL, 40),
					yesNo(m.Enabled), m.Status, m.Tools, note)
			}
			return tw.Flush()
		},
	}
}

func newMCPAddCmd(dataDir *dataDirFlag) *cobra.Command {
	var catalogEntry, stdio, httpURL string
	var env []string
	cmd := &cobra.Command{
		Use:   "add <name> (--catalog <registry_name> | --stdio <command> | --http <url>)",
		Short: "Add an MCP server; it connects in the background",
		Example: "  llmhub mcp add fs --stdio \"npx -y @modelcontextprotocol/server-filesystem /tmp\"\n" +
			"  llmhub mcp add github --catalog io.github.github/github-mcp-server --env GITHUB_TOKEN=...",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			req := map[string]any{"name": args[0]}
			switch {
			case catalogEntry != "":
				req["catalog_entry"] = catalogEntry
			case stdio != "":
				req["transport"], req["command_or_url"] = "stdio", stdio
			case httpURL != "":
				req["transport"], req["command_or_url"] = "http", httpURL
			}
			if len(env) > 0 {
				vars := map[string]string{}
				for _, kv := range env {
					k, v, ok := strings.Cut(kv, "=")
					if !ok || k == "" {
						return fmt.Errorf("--env %q: use KEY=VALUE", kv)
					}
					vars[k] = v
				}
				req["env"] = vars
			}
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var m mcpServer
			if err := c.do(cmd.Context(), http.MethodPost, "/api/mcp/servers", req, &m); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added the MCP server %q (%s: %s). It connects in the background: see llmhub mcp servers\n",
				m.Name, m.Transport, m.CommandOrURL)
			return nil
		},
	}
	cmd.Flags().StringVar(&catalogEntry, "catalog", "", "registry name of a catalog entry (see llmhub mcp catalog)")
	cmd.Flags().StringVar(&stdio, "stdio", "", "command that starts a local server")
	cmd.Flags().StringVar(&httpURL, "http", "", "URL of a remote server")
	cmd.Flags().StringArrayVar(&env, "env", nil, "KEY=VALUE for the server, kept in the keychain; repeat for more")
	cmd.MarkFlagsMutuallyExclusive("catalog", "stdio", "http")
	cmd.MarkFlagsOneRequired("catalog", "stdio", "http")
	return cmd
}

func newMCPRemoveCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove an MCP server and its keychain variables",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			if err := c.do(cmd.Context(), http.MethodDelete, mcpServerPath(args[0]), nil, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed the MCP server %q\n", args[0])
			return nil
		},
	}
}

func newMCPEnableCmd(dataDir *dataDirFlag, on bool) *cobra.Command {
	use, short, done := "enable", "Turn an MCP server on; it connects in the background", "Enabled"
	if !on {
		use, short, done = "disable", "Turn an MCP server off; models stop seeing its tools", "Disabled"
	}
	return &cobra.Command{
		Use:   use + " <name>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			if err := c.do(cmd.Context(), http.MethodPatch, mcpServerPath(args[0]), map[string]bool{"enabled": on}, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s the MCP server %q\n", done, args[0])
			return nil
		},
	}
}

func newMCPSyncCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "sync <name>",
		Short: "Reconnect an MCP server now and refresh its tools",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var m mcpServer
			if err := c.do(cmd.Context(), http.MethodPost, mcpServerPath(args[0])+"/sync", nil, &m); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s: %s, %s\n", m.Name, m.Status, plural(m.Tools, "tool"))
			return nil
		},
	}
}

func newMCPToolsCmd(dataDir *dataDirFlag) *cobra.Command {
	return &cobra.Command{
		Use:   "tools <name>",
		Short: "List the tools of an MCP server and their permissions",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			var res struct {
				Data []struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					Permission  string `json:"permission"`
				} `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, mcpServerPath(args[0])+"/tools", nil, &res); err != nil {
				return err
			}
			if len(res.Data) == 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "%q has no tools yet: see its status in llmhub mcp servers\n", args[0])
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "TOOL\tPERMISSION\tDESCRIPTION")
			for _, t := range res.Data {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", t.Name, t.Permission, shorten(t.Description, 70))
			}
			return tw.Flush()
		},
	}
}

func newMCPPermissionCmd(dataDir *dataDirFlag, permission, short string) *cobra.Command {
	return &cobra.Command{
		Use:   permission + " <server> <tool>",
		Short: short,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			path := mcpServerPath(args[0]) + "/tools/" + url.PathEscape(args[1])
			if err := c.do(cmd.Context(), http.MethodPatch, path, map[string]string{"permission": permission}, nil); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s/%s: %s\n", args[0], args[1], permission)
			return nil
		},
	}
}

func newMCPCatalogCmd(dataDir *dataDirFlag) *cobra.Command {
	var query string
	var recommended bool
	cmd := &cobra.Command{
		Use:     "catalog",
		Short:   "Search the MCP registry catalog",
		Example: "  llmhub mcp catalog --query github\n  llmhub mcp catalog --recommended\n  llmhub mcp catalog refresh",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			q := url.Values{}
			if query != "" {
				q.Set("query", query)
			}
			if recommended {
				q.Set("recommended", "true")
			}
			var res struct {
				Data []struct {
					RegistryName  string `json:"registry_name"`
					Version       string `json:"version"`
					Description   string `json:"description"`
					PackageType   string `json:"package_type"`
					IsRecommended bool   `json:"is_recommended"`
				} `json:"data"`
			}
			if err := c.do(cmd.Context(), http.MethodGet, "/api/mcp/catalog?"+q.Encode(), nil, &res); err != nil {
				return err
			}
			if len(res.Data) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "Nothing found: the catalog may be empty, fill it with llmhub mcp catalog refresh")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tVERSION\tTYPE\tRECOMMENDED\tDESCRIPTION")
			for _, e := range res.Data {
				rec := ""
				if e.IsRecommended {
					rec = "yes"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", e.RegistryName, e.Version, e.PackageType, rec, shorten(e.Description, 60))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&query, "query", "", "only entries whose name or description has this text")
	cmd.Flags().BoolVar(&recommended, "recommended", false, "only the recommended entries")
	cmd.AddCommand(&cobra.Command{
		Use:   "refresh",
		Short: "Ask the integrations service to fetch the MCP registry again",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c, err := dataDir.client()
			if err != nil {
				return err
			}
			if err := c.do(cmd.Context(), http.MethodPost, "/api/mcp/catalog/refresh", nil, nil); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Refreshing the catalog in the background: run llmhub mcp catalog in a minute")
			return nil
		},
	})
	return cmd
}

// shorten cuts s to n runes on one line, for table cells.
func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
