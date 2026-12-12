package cli

import (
	"net/http"
	"strings"
	"testing"
)

const fakeMCPServer = `{"name":"fs","catalog_entry":null,"transport":"stdio","command_or_url":"npx fs","enabled":true,"status":"running","last_error":null,"tools":2}`

func TestMCPAndLocal(t *testing.T) {
	f := newFakeServe(t)
	f.answer("GET /api/mcp/servers", http.StatusOK, `{"data":[`+fakeMCPServer+`,
		{"name":"gh","catalog_entry":"io.github/gh","transport":"http","command_or_url":"https://gh.example","enabled":false,"status":"error","last_error":"bad token","tools":0}]}`)
	f.answer("POST /api/mcp/servers", http.StatusCreated, fakeMCPServer)
	f.answer("PATCH /api/mcp/servers/{name}", http.StatusOK, fakeMCPServer)
	f.answer("DELETE /api/mcp/servers/{name}", http.StatusNoContent, "")
	f.answer("POST /api/mcp/servers/{name}/sync", http.StatusOK, fakeMCPServer)
	f.answer("GET /api/mcp/servers/{name}/tools", http.StatusOK,
		`{"data":[{"name":"read_file","description":"Read a file","input_schema":null,"permission":"ask"}]}`)
	f.answer("PATCH /api/mcp/servers/{name}/tools/{tool}", http.StatusOK, `{}`)
	f.answer("GET /api/mcp/catalog", http.StatusOK,
		`{"data":[{"registry_name":"io.github/gh","version":"1.0.0","description":"GitHub","package_type":"npm","is_recommended":true}]}`)
	f.answer("POST /api/mcp/catalog/refresh", http.StatusAccepted, "")
	f.answer("GET /api/local-models", http.StatusOK, `{"data":[{"id":3,"hf_repo":"org/llama-GGUF","quantization":"Q4_K_M",
		"model":"ollama/hf.co/org/llama-GGUF:Q4_K_M","status":"downloading","progress":0.42,"size_bytes":2147483648,"error":null}]}`)
	f.answer("GET /api/local-models/search", http.StatusOK,
		`{"data":[{"hf_repo":"org/llama-GGUF","quantizations":["Q4_K_M","Q8_0"],"size_bytes":null,"downloads":1200}]}`)
	f.answer("POST /api/local-models", http.StatusAccepted, "")
	f.answer("DELETE /api/local-models/{id}", http.StatusNoContent, "")

	tests := []struct {
		args    []string
		request string // prefix of the request serve must get
		out     []string
	}{
		{[]string{"mcp", "servers"}, "GET /api/mcp/servers", []string{"NAME", "fs", "stdio", "running", "gh", "bad token"}},
		{[]string{"mcp", "add", "fs", "--stdio", "npx fs", "--env", "A=1", "--env", "B=x=y"},
			`POST /api/mcp/servers {"command_or_url":"npx fs","env":{"A":"1","B":"x=y"},"name":"fs","transport":"stdio"}`, []string{`"fs"`, "background"}},
		{[]string{"mcp", "add", "gh", "--catalog", "io.github/gh"}, `POST /api/mcp/servers {"catalog_entry":"io.github/gh","name":"gh"}`, nil},
		{[]string{"mcp", "add", "web", "--http", "https://x.example/mcp"},
			`POST /api/mcp/servers {"command_or_url":"https://x.example/mcp","name":"web","transport":"http"}`, nil},
		{[]string{"mcp", "remove", "fs"}, "DELETE /api/mcp/servers/fs", []string{"Removed"}},
		{[]string{"mcp", "enable", "fs"}, `PATCH /api/mcp/servers/fs {"enabled":true}`, []string{"Enabled"}},
		{[]string{"mcp", "disable", "fs"}, `PATCH /api/mcp/servers/fs {"enabled":false}`, []string{"Disabled"}},
		{[]string{"mcp", "sync", "fs"}, "POST /api/mcp/servers/fs/sync", []string{"running", "2 tools"}},
		{[]string{"mcp", "tools", "fs"}, "GET /api/mcp/servers/fs/tools", []string{"TOOL", "read_file", "ask"}},
		{[]string{"mcp", "allow", "fs", "read_file"}, `PATCH /api/mcp/servers/fs/tools/read_file {"permission":"allow"}`, []string{"fs/read_file: allow"}},
		{[]string{"mcp", "ask", "fs", "read_file"}, `PATCH /api/mcp/servers/fs/tools/read_file {"permission":"ask"}`, nil},
		{[]string{"mcp", "deny", "fs", "read_file"}, `PATCH /api/mcp/servers/fs/tools/read_file {"permission":"deny"}`, nil},
		{[]string{"mcp", "catalog", "--query", "git hub", "--recommended"}, "GET /api/mcp/catalog?query=git+hub&recommended=true",
			[]string{"io.github/gh", "1.0.0", "yes"}},
		{[]string{"mcp", "catalog", "refresh"}, "POST /api/mcp/catalog/refresh", []string{"background"}},
		{[]string{"local", "list"}, "GET /api/local-models", []string{"ollama/hf.co/org/llama-GGUF:Q4_K_M", "2.0 GB", "downloading 42%"}},
		{[]string{"local", "search", "llama 3"}, "GET /api/local-models/search?query=llama+3", []string{"org/llama-GGUF", "1200", "Q4_K_M, Q8_0"}},
		{[]string{"local", "pull", "org/llama-GGUF", "--quant", "Q8_0"},
			`POST /api/local-models {"hf_repo":"org/llama-GGUF","quantization":"Q8_0"}`, []string{"llmhub local list"}},
		{[]string{"local", "remove", "3"}, "DELETE /api/local-models/3", []string{"Removed"}},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			out, err := llmhub(t, f.dir, "", tt.args...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !f.requested(tt.request) {
				t.Errorf("serve did not get %s; got:\n%s", tt.request, strings.Join(f.requests(), "\n"))
			}
			for _, want := range tt.out {
				if !strings.Contains(out, want) {
					t.Errorf("output has no %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestMCPAndLocal_BadInput(t *testing.T) {
	f := newFakeServe(t)
	f.answer("DELETE /api/mcp/servers/{name}", http.StatusNotFound, `{"error":{"message":"no MCP server named \"nope\""}}`)
	tests := []struct {
		args []string
		err  string
	}{
		{[]string{"mcp", "add", "x"}, "catalog"},
		{[]string{"mcp", "add", "x", "--stdio", "a", "--http", "http://b"}, "none of the others"},
		{[]string{"mcp", "add", "x", "--stdio", "a", "--env", "NOEQUALS"}, "KEY=VALUE"},
		{[]string{"mcp", "remove", "nope"}, `no MCP server named "nope"`},
		{[]string{"local", "remove", "abc"}, "not a model id"},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.args, " "), func(t *testing.T) {
			if _, err := llmhub(t, f.dir, "", tt.args...); err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("err = %v, want one with %q", err, tt.err)
			}
		})
	}
}
