package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrMCPServerNameTaken = errors.New("MCP server name is taken")

// MCP server statuses, as the integrations service reports them.
const (
	MCPRunning = "running"
	MCPStopped = "stopped"
	MCPError   = "error"
)

// Tool permissions.
const (
	PermissionAsk   = "ask"
	PermissionAllow = "allow"
	PermissionDeny  = "deny"
)

// CatalogEntry is a server of the MCP registry. RunConfig is the integrations
// service's own description of how to run it; the core reads only transport and
// command_or_url from it (see RunConfig).
type CatalogEntry struct {
	RegistryName string
	Version      string
	Description  string
	PackageType  string
	RunConfig    json.RawMessage
	Recommended  bool
}

// RunConfig is the part of a catalog entry's run_config the core needs to add a server from it.
type RunConfig struct {
	Transport    string `json:"transport"`
	CommandOrURL string `json:"command_or_url"`
}

type MCPServer struct {
	Name         string
	CatalogEntry string // registry name; empty for a server added by hand
	Transport    string // "stdio" or "http"
	CommandOrURL string
	Enabled      bool
	Status       string
	LastError    string
	Tools        int // available tools
}

type MCPTool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	Permission  string
}

// ReplaceCatalog makes entries the whole catalog. An entry gone from the registry is
// deleted, unless a server was added from it: then it stays so the server keeps its link.
func (d *DB) ReplaceCatalog(ctx context.Context, entries []CatalogEntry) error {
	now := time.Now().UnixMilli()
	return d.inTx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO mcp_catalog_entry (registry_name, version, description, package_type, run_config, is_recommended, fetched_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (registry_name) DO UPDATE SET
				version = excluded.version, description = excluded.description,
				package_type = excluded.package_type, run_config = excluded.run_config,
				is_recommended = excluded.is_recommended, fetched_at = excluded.fetched_at`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, e := range entries {
			_, err := stmt.ExecContext(ctx, e.RegistryName, nullString(e.Version), nullString(e.Description),
				nullString(e.PackageType), nullString(string(e.RunConfig)), e.Recommended, now)
			if err != nil {
				return fmt.Errorf("catalog entry %s: %w", e.RegistryName, err)
			}
		}
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.RegistryName
		}
		keep, err := json.Marshal(names)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM mcp_catalog_entry
			WHERE registry_name NOT IN (SELECT value FROM json_each(?))
				AND id NOT IN (SELECT catalog_entry_id FROM mcp_server WHERE catalog_entry_id IS NOT NULL)`, string(keep))
		return err
	})
}

const catalogColumns = `registry_name, coalesce(version, ''), coalesce(description, ''),
	coalesce(package_type, ''), coalesce(run_config, ''), is_recommended`

func scanCatalogEntry(row interface{ Scan(...any) error }) (CatalogEntry, error) {
	var e CatalogEntry
	var runConfig string
	err := row.Scan(&e.RegistryName, &e.Version, &e.Description, &e.PackageType, &runConfig, &e.Recommended)
	if runConfig != "" {
		e.RunConfig = json.RawMessage(runConfig)
	}
	return e, err
}

// Catalog lists entries whose name or description contains query, ignoring case;
// recommended entries first.
func (d *DB) Catalog(ctx context.Context, query string, recommendedOnly bool) ([]CatalogEntry, error) {
	like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query) + "%"
	rows, err := d.db.QueryContext(ctx, `SELECT `+catalogColumns+` FROM mcp_catalog_entry
		WHERE (registry_name LIKE ?1 ESCAPE '\' OR coalesce(description, '') LIKE ?1 ESCAPE '\')
			AND (?2 = 0 OR is_recommended = 1)
		ORDER BY is_recommended DESC, registry_name`, like, recommendedOnly)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CatalogEntry
	for rows.Next() {
		e, err := scanCatalogEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (d *DB) CatalogEntry(ctx context.Context, registryName string) (CatalogEntry, error) {
	e, err := scanCatalogEntry(d.db.QueryRowContext(ctx,
		`SELECT `+catalogColumns+` FROM mcp_catalog_entry WHERE registry_name = ?`, registryName))
	if errors.Is(err, sql.ErrNoRows) {
		return e, fmt.Errorf("catalog entry %s: %w", registryName, ErrNotFound)
	}
	return e, err
}

// AddMCPServer adds a server. A server of that name that was removed but kept hidden
// for the history comes back with the new settings, its tools and their permissions.
func (d *DB) AddMCPServer(ctx context.Context, s MCPServer) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var catalogID *int64
		if s.CatalogEntry != "" {
			var id int64
			err := tx.QueryRowContext(ctx, `SELECT id FROM mcp_catalog_entry WHERE registry_name = ?`, s.CatalogEntry).Scan(&id)
			if err != nil {
				return fmt.Errorf("catalog entry %s: %w", s.CatalogEntry, notFound(err))
			}
			catalogID = &id
		}
		var hidden bool
		err := tx.QueryRowContext(ctx, `SELECT hidden FROM mcp_server WHERE name = ?`, s.Name).Scan(&hidden)
		switch {
		case err == nil && !hidden:
			return fmt.Errorf("%s: %w", s.Name, ErrMCPServerNameTaken)
		case err == nil:
			_, err = tx.ExecContext(ctx, `UPDATE mcp_server SET catalog_entry_id = ?, transport = ?, command_or_url = ?,
				is_enabled = 1, status = 'stopped', last_error = NULL, hidden = 0 WHERE name = ?`,
				catalogID, s.Transport, s.CommandOrURL, s.Name)
			return err
		case errors.Is(err, sql.ErrNoRows):
			_, err = tx.ExecContext(ctx, `INSERT INTO mcp_server (name, catalog_entry_id, transport, command_or_url)
				VALUES (?, ?, ?, ?)`, s.Name, catalogID, s.Transport, s.CommandOrURL)
			return err
		default:
			return err
		}
	})
}

const mcpServerQuery = `
	SELECT s.name, coalesce(c.registry_name, ''), s.transport, s.command_or_url, s.is_enabled,
		s.status, coalesce(s.last_error, ''),
		(SELECT count(*) FROM mcp_tool t WHERE t.server_id = s.id AND t.available = 1)
	FROM mcp_server s LEFT JOIN mcp_catalog_entry c ON c.id = s.catalog_entry_id
	WHERE s.hidden = 0`

func scanMCPServer(row interface{ Scan(...any) error }) (MCPServer, error) {
	var s MCPServer
	err := row.Scan(&s.Name, &s.CatalogEntry, &s.Transport, &s.CommandOrURL, &s.Enabled,
		&s.Status, &s.LastError, &s.Tools)
	return s, err
}

// MCPServers lists the servers the user has, without hidden ones, by name.
func (d *DB) MCPServers(ctx context.Context) ([]MCPServer, error) {
	rows, err := d.db.QueryContext(ctx, mcpServerQuery+` ORDER BY s.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MCPServer
	for rows.Next() {
		s, err := scanMCPServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// MCPServer returns a server that is not hidden.
func (d *DB) MCPServer(ctx context.Context, name string) (MCPServer, error) {
	s, err := scanMCPServer(d.db.QueryRowContext(ctx, mcpServerQuery+` AND s.name = ?`, name))
	if err != nil {
		return s, fmt.Errorf("MCP server %s: %w", name, notFound(err))
	}
	return s, nil
}

func (d *DB) SetMCPServerEnabled(ctx context.Context, name string, enabled bool) error {
	return d.execOne(ctx, "MCP server "+name,
		`UPDATE mcp_server SET is_enabled = ? WHERE name = ? AND hidden = 0`, enabled, name)
}

// ResetMCPServerStatuses runs when serve starts: statuses and errors of the last run
// describe processes that are gone, and the new integrations service has nothing connected.
func (d *DB) ResetMCPServerStatuses(ctx context.Context) error {
	_, err := d.db.ExecContext(ctx, `UPDATE mcp_server SET status = 'stopped', last_error = NULL
		WHERE status != 'stopped' OR last_error IS NOT NULL`)
	return err
}

// SetMCPServerStatus records what the integrations service says about a server.
// lastError is kept only with the error status.
func (d *DB) SetMCPServerStatus(ctx context.Context, name, status, lastError string) error {
	if status != MCPError {
		lastError = ""
	}
	return d.execOne(ctx, "MCP server "+name,
		`UPDATE mcp_server SET status = ?, last_error = ? WHERE name = ? AND hidden = 0`,
		status, nullString(lastError), name)
}

// RemoveMCPServer deletes the server and its tools, or, when tool_call rows point at
// its tools, hides it and keeps them. hidden says which happened.
func (d *DB) RemoveMCPServer(ctx context.Context, name string) (hidden bool, err error) {
	err = d.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM mcp_server WHERE name = ? AND hidden = 0`, name).Scan(&id); err != nil {
			return fmt.Errorf("MCP server %s: %w", name, notFound(err))
		}
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tool_call c JOIN mcp_tool t ON t.id = c.tool_id
			WHERE t.server_id = ?)`, id).Scan(&hidden)
		if err != nil {
			return err
		}
		if hidden {
			_, err = tx.ExecContext(ctx, `UPDATE mcp_server SET hidden = 1, is_enabled = 0, status = 'stopped',
				last_error = NULL WHERE id = ?`, id)
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM mcp_tool WHERE server_id = ?`, id); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM mcp_server WHERE id = ?`, id)
		return err
	})
	return hidden, err
}

// SyncMCPTools makes tools the server's list (rule 6 of the plan): a tool with the
// same name keeps the user's permission, a new one is "ask", a missing one becomes
// unavailable and stays, because tool_call rows may point at it.
func (d *DB) SyncMCPTools(ctx context.Context, server string, tools []MCPTool) error {
	return d.inTx(ctx, func(tx *sql.Tx) error {
		var id int64
		if err := tx.QueryRowContext(ctx, `SELECT id FROM mcp_server WHERE name = ? AND hidden = 0`, server).Scan(&id); err != nil {
			return fmt.Errorf("MCP server %s: %w", server, notFound(err))
		}
		if _, err := tx.ExecContext(ctx, `UPDATE mcp_tool SET available = 0 WHERE server_id = ?`, id); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `
			INSERT INTO mcp_tool (server_id, name, description, input_schema, available) VALUES (?, ?, ?, ?, 1)
			ON CONFLICT (server_id, name) DO UPDATE SET
				description = excluded.description, input_schema = excluded.input_schema, available = 1`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, t := range tools {
			if _, err := stmt.ExecContext(ctx, id, t.Name, nullString(t.Description), nullString(string(t.InputSchema))); err != nil {
				return fmt.Errorf("tool %s: %w", t.Name, err)
			}
		}
		return nil
	})
}

// MCPTools lists the available tools of a visible server by name.
func (d *DB) MCPTools(ctx context.Context, server string) ([]MCPTool, error) {
	if _, err := d.MCPServer(ctx, server); err != nil {
		return nil, err
	}
	rows, err := d.db.QueryContext(ctx, `
		SELECT t.name, coalesce(t.description, ''), coalesce(t.input_schema, ''), t.permission
		FROM mcp_tool t JOIN mcp_server s ON s.id = t.server_id
		WHERE s.name = ? AND s.hidden = 0 AND t.available = 1
		ORDER BY t.name`, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MCPTool
	for rows.Next() {
		var t MCPTool
		var schema string
		if err := rows.Scan(&t.Name, &t.Description, &schema, &t.Permission); err != nil {
			return nil, err
		}
		if schema != "" {
			t.InputSchema = json.RawMessage(schema)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetToolPermission changes the permission of an available tool of a visible server.
// The caller checks the value; the CHECK constraint is only the last guard.
func (d *DB) SetToolPermission(ctx context.Context, server, tool, permission string) error {
	return d.execOne(ctx, "MCP tool "+server+"/"+tool, `
		UPDATE mcp_tool SET permission = ?
		WHERE name = ? AND available = 1
			AND server_id = (SELECT id FROM mcp_server WHERE name = ? AND hidden = 0)`,
		permission, tool, server)
}

// execOne runs an UPDATE or DELETE that must hit a row; none is ErrNotFound.
func (d *DB) execOne(ctx context.Context, what, query string, args ...any) error {
	res, err := d.db.ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%s: %w", what, ErrNotFound)
	}
	return nil
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
