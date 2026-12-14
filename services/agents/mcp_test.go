package agents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testMCPURL = "https://kool.dev/mcp"

func TestMergeMCPServer(t *testing.T) {
	claude := MCPConfig{ServersKey: "mcpServers", Type: "http"}

	cases := []struct {
		name     string
		cfg      MCPConfig
		existing string
		want     string
		err      string
	}{
		{
			name: "new file",
			cfg:  claude,
			want: "{\n  \"mcpServers\": {\n    \"kool\": {\n      \"type\": \"http\",\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n",
		},
		{
			name:     "blank file",
			cfg:      claude,
			existing: " \n",
			want:     "{\n  \"mcpServers\": {\n    \"kool\": {\n      \"type\": \"http\",\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n",
		},
		{
			name:     "a one-line file stays on one line, every byte kept",
			cfg:      MCPConfig{ServersKey: "mcpServers"},
			existing: `{"z": 1, "mcpServers": {"b": {"command": "npx", "args": ["x"]}, "a": {"url": "https://a.example/mcp"}}, "a": "<b>"}`,
			want:     `{"z": 1, "mcpServers": {"b": {"command": "npx", "args": ["x"]}, "a": {"url": "https://a.example/mcp"}, "kool": {"url": "https://kool.dev/mcp"}}, "a": "<b>"}`,
		},
		{
			name:     "a tight one-line file stays tight",
			cfg:      claude,
			existing: `{"mcpServers":{"a":{"url":"https://a.example/mcp"}}}`,
			want:     `{"mcpServers":{"a":{"url":"https://a.example/mcp"},"kool":{"type":"http","url":"https://kool.dev/mcp"}}}`,
		},
		{
			name:     "a tight one-line file gets a tight servers key",
			cfg:      claude,
			existing: `{"servers":{}}`,
			want:     `{"servers":{},"mcpServers":{"kool":{"type":"http","url":"https://kool.dev/mcp"}}}`,
		},
		{
			name:     "adds the servers key when missing, keeping CRLF",
			cfg:      claude,
			existing: "{\r\n  \"inputs\": []\r\n}\r\n",
			want:     "{\r\n  \"inputs\": [],\r\n  \"mcpServers\": {\r\n    \"kool\": {\r\n      \"type\": \"http\",\r\n      \"url\": \"https://kool.dev/mcp\"\r\n    }\r\n  }\r\n}\r\n",
		},
		{
			name:     "keys are kept as written",
			cfg:      MCPConfig{ServersKey: "mcpServers"},
			existing: "{\n  \"caf\\u00e9\": \"<b>\",\n  \"ação\": 1,\n  \"mcpServers\": {}\n}\n",
			want:     "{\n  \"caf\\u00e9\": \"<b>\",\n  \"ação\": 1,\n  \"mcpServers\": {\n    \"kool\": {\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n",
		},
		{
			name:     "tabs are kept",
			cfg:      claude,
			existing: "{\n\t\"mcpServers\": {\n\t\t\"github\": {\"type\": \"http\", \"url\": \"https://api.githubcopilot.com/mcp/\"}\n\t}\n}\n",
			want:     "{\n\t\"mcpServers\": {\n\t\t\"github\": {\"type\": \"http\", \"url\": \"https://api.githubcopilot.com/mcp/\"},\n\t\t\"kool\": {\n\t\t\t\"type\": \"http\",\n\t\t\t\"url\": \"https://kool.dev/mcp\"\n\t\t}\n\t}\n}\n",
		},
		{
			name:     "four spaces are kept",
			cfg:      MCPConfig{ServersKey: "mcpServers"},
			existing: "{\n    \"mcpServers\": {\n        \"a\": {\n            \"command\": \"x\"\n        }\n    },\n    \"z\": true\n}",
			want:     "{\n    \"mcpServers\": {\n        \"a\": {\n            \"command\": \"x\"\n        },\n        \"kool\": {\n            \"url\": \"https://kool.dev/mcp\"\n        }\n    },\n    \"z\": true\n}",
		},
		{
			name:     "an empty object",
			cfg:      MCPConfig{ServersKey: "mcpServers"},
			existing: "{}\n",
			want:     "{\n  \"mcpServers\": {\n    \"kool\": {\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n",
		},
		{
			name:     "Copilot's bare format gets kool at the top level",
			cfg:      MCPConfig{ServersKey: "mcpServers", Type: "http", AllowBare: true},
			existing: "{\n  \"github\": {\n    \"type\": \"http\",\n    \"url\": \"https://api.githubcopilot.com/mcp/\"\n  }\n}\n",
			want:     "{\n  \"github\": {\n    \"type\": \"http\",\n    \"url\": \"https://api.githubcopilot.com/mcp/\"\n  },\n  \"kool\": {\n    \"type\": \"http\",\n    \"url\": \"https://kool.dev/mcp\"\n  }\n}\n",
		},
		{
			name:     "the bare format with kool in it already",
			cfg:      MCPConfig{ServersKey: "mcpServers", Type: "http", AllowBare: true},
			existing: `{"kool": {"type": "http", "url": "https://kool.dev/mcp"}}`,
		},
		{
			name:     "the bare format, for an agent that doesn't read it",
			cfg:      claude,
			existing: `{"github": {"type": "http", "url": "https://api.githubcopilot.com/mcp/"}}`,
			err:      "bare",
		},
		{
			name:     "a url-only kool server is fine where no type is needed",
			cfg:      MCPConfig{ServersKey: "mcpServers"},
			existing: `{"mcpServers": {"kool": {"url": "https://kool.dev/mcp"}}}`,
		},
		{
			name:     "streamable-http is the same type",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": {"type": "streamable-http", "url": "https://kool.dev/mcp"}}}`,
		},
		{
			name:     "a kool server without the type the agent needs",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": {"url": "https://kool.dev/mcp"}}}`,
			err:      "type",
		},
		{
			name:     "a stdio kool server",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": {"type": "stdio", "url": "https://kool.dev/mcp", "command": "x"}}}`,
			err:      "type",
		},
		{
			name:     "of duplicate kool servers the last counts",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": {"type": "http", "url": "https://kool.dev/mcp"}, "kool": {"type": "http", "url": "https://example.com/mcp"}}}`,
			err:      "conflict",
		},
		{name: "byte-order mark", cfg: claude, existing: "\xef\xbb\xbf{}", err: "byte-order mark"},
		{
			name:     "same URL, whatever else is set, is left alone",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": {"type": "http", "url": "https://kool.dev/mcp/", "headers": {"x": "y"}}}}`,
		},
		{
			name:     "another kool server",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": {"type": "http", "url": "https://example.com/mcp"}}}`,
			err:      "conflict",
		},
		{
			name:     "a kool server that is not an object",
			cfg:      claude,
			existing: `{"mcpServers": {"kool": "x"}}`,
			err:      "conflict",
		},
		{name: "comments", cfg: claude, existing: "{\n  // mine\n  \"mcpServers\": {}\n}", err: "invalid character"},
		{name: "not an object", cfg: claude, existing: `[]`, err: "not a JSON object"},
		{name: "servers not an object", cfg: claude, existing: `{"mcpServers": []}`, err: "not a JSON object"},
		{name: "trailing content", cfg: claude, existing: `{} {}`, err: "after the JSON object"},
		{name: "truncated", cfg: claude, existing: `{"mcpServers": {`, err: "EOF"},
		{name: "null servers", cfg: claude, existing: `{"mcpServers": null}`, err: "not a JSON object"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := mergeMCPServer([]byte(c.existing), c.cfg, testMCPURL)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("expected error %q, got %v (%q)", c.err, err, got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}

	if _, err := mergeMCPServer([]byte(`{"mcpServers": {"kool": {"url": "x"}}}`), claude, testMCPURL); !errors.Is(err, errMCPConflict) {
		t.Errorf("expected errMCPConflict, got %v", err)
	}
}

func mcpByAgent(results []Result) map[string]*MCPResult {
	byAgent := map[string]*MCPResult{}
	for _, r := range results {
		byAgent[r.Agent] = r.MCP
	}
	return byAgent
}

func TestInstallRegistersMCPServer(t *testing.T) {
	root := t.TempDir()
	in := &Installer{Root: root, MCPURL: testMCPURL}

	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "codex", "copilot", "agents"))
	if err != nil {
		t.Fatal(err)
	}

	mcp := mcpByAgent(results)
	for id, want := range map[string]struct{ path, action, command string }{
		"claude": {".mcp.json", ActionCreate, ""},
		"cursor": {".cursor/mcp.json", ActionCreate, ""},
		// claude wrote the shared .mcp.json first: the same in a dry run
		"copilot": {".mcp.json", ActionUnchanged, ""},
		"codex":   {"", ActionManual, "codex mcp add kool --url https://kool.dev/mcp"},
		"agents":  {"", ActionManual, ""},
	} {
		got := mcp[id]
		if got == nil || got.Server != "kool" || got.URL != testMCPURL || got.Path != want.path || got.Action != want.action || got.Command != want.command {
			t.Errorf("%s: unexpected MCP result %+v", id, got)
		}
	}
	if !strings.Contains(mcp["agents"].Reason, testMCPURL) {
		t.Errorf("agents: the reason should name the URL: %q", mcp["agents"].Reason)
	}
	if !strings.Contains(mcp["codex"].SignIn, "codex mcp login kool") {
		t.Errorf("codex: unexpected sign-in hint %q", mcp["codex"].SignIn)
	}

	if got := readFile(t, filepath.Join(root, ".mcp.json")); got != "{\n  \"mcpServers\": {\n    \"kool\": {\n      \"type\": \"http\",\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n" {
		t.Errorf("unexpected .mcp.json:\n%s", got)
	}
	if got := readFile(t, filepath.Join(root, ".cursor/mcp.json")); got != "{\n  \"mcpServers\": {\n    \"kool\": {\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n" {
		t.Errorf("unexpected .cursor/mcp.json:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".github/mcp.json")); err == nil {
		t.Error("copilot shares the project's .mcp.json, which it reads first: .github/mcp.json should not be written")
	}

	for _, f := range []string{".mcp.json", ".cursor/mcp.json"} {
		if content := readFile(t, filepath.Join(root, f)); strings.Contains(strings.ToLower(content), "token") || strings.Contains(strings.ToLower(content), "authorization") {
			t.Errorf("%s must hold no credentials:\n%s", f, content)
		}
	}

	results, err = in.Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "copilot"))
	if err != nil {
		t.Fatal(err)
	}
	for id, got := range mcpByAgent(results) {
		if got.Action != ActionUnchanged {
			t.Errorf("%s: second run should be unchanged, got %+v", id, got)
		}
	}
}

func TestInstallMergesExistingMCPConfig(t *testing.T) {
	root := t.TempDir()
	existing := `{"mcpServers": {"github": {"type": "http", "url": "https://api.githubcopilot.com/mcp/"}}}`
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}

	in := &Installer{Root: root, MCPURL: testMCPURL}
	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude"))
	if err != nil {
		t.Fatal(err)
	}

	if got := results[0].MCP; got.Action != ActionUpdate || got.Path != ".mcp.json" {
		t.Errorf("unexpected result %+v", got)
	}
	got := readFile(t, filepath.Join(root, ".mcp.json"))
	if !strings.Contains(got, `"github"`) || !strings.Contains(got, `"kool"`) || strings.Index(got, `"github"`) > strings.Index(got, `"kool"`) {
		t.Errorf("the github server should be kept, before kool:\n%s", got)
	}
	if info, _ := os.Stat(filepath.Join(root, ".mcp.json")); info.Mode().Perm() != 0o600 {
		t.Errorf("the file mode should be kept, got %v", info.Mode().Perm())
	}
}

func TestInstallLeavesUnsafeMCPConfigAlone(t *testing.T) {
	cases := map[string]string{
		"comments": "{\n  // mine\n  \"mcpServers\": {}\n}\n",
		"conflict": `{"mcpServers": {"kool": {"type": "http", "url": "https://example.com/mcp"}}}`,
	}

	for name, existing := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for _, f := range []string{".mcp.json", ".cursor/mcp.json"} {
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, f)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, f), []byte(existing), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			in := &Installer{Root: root, MCPURL: testMCPURL}
			results, err := in.Install(testBundle(testRules), targetsByID(t, "claude", "cursor"))
			if err != nil {
				t.Fatal(err)
			}

			mcp := mcpByAgent(results)
			if got := mcp["claude"]; got.Action != ActionSkipped || got.Command != "claude mcp add --transport http kool https://kool.dev/mcp" || got.Reason == "" {
				t.Errorf("claude: unexpected result %+v", got)
			}
			if got := mcp["cursor"]; got.Action != ActionSkipped || got.Command != "" || !strings.Contains(got.Reason, `"kool": {"url": "https://kool.dev/mcp"}`) {
				t.Errorf("cursor: unexpected result %+v", got)
			}
			for _, f := range []string{".mcp.json", ".cursor/mcp.json"} {
				if got := readFile(t, filepath.Join(root, f)); got != existing {
					t.Errorf("%s was changed:\n%s", f, got)
				}
			}
		})
	}
}

func TestInstallMCPDryRunAndNoMCP(t *testing.T) {
	root := t.TempDir()

	in := &Installer{Root: root, MCPURL: testMCPURL, DryRun: true}
	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if got := results[0].MCP; got.Action != ActionCreate {
		t.Errorf("dry run: unexpected result %+v", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".mcp.json")); err == nil {
		t.Error("dry run wrote .mcp.json")
	}

	in = &Installer{Root: root}
	if results, err = in.Install(testBundle(testRules), targetsByID(t, "claude")); err != nil {
		t.Fatal(err)
	}
	if results[0].MCP != nil {
		t.Errorf("without an MCP URL nothing is registered: %+v", results[0].MCP)
	}
	if _, err := os.Stat(filepath.Join(root, ".mcp.json")); err == nil {
		t.Error("wrote .mcp.json without an MCP URL")
	}
}

func TestInstallMCPSkipsSymlinks(t *testing.T) {
	for _, global := range []bool{false, true} {
		root := t.TempDir()
		outside := filepath.Join(t.TempDir(), "mcp.json")
		if err := os.WriteFile(outside, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}

		// a dotfiles-style link: ~/.cursor/mcp.json, or the project's .mcp.json
		link := filepath.Join(root, ".mcp.json")
		if global {
			link = filepath.Join(root, ".cursor", "mcp.json")
			if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(outside, link); err != nil {
			t.Skip("symlinks not supported:", err)
		}

		in := &Installer{Root: root, Global: global, MCPURL: testMCPURL}
		results, err := in.Install(testBundle(testRules), targetsByID(t, "cursor", "claude"))
		if err != nil {
			t.Fatalf("global=%v: a linked MCP config must not fail the install: %v", global, err)
		}
		if len(results) != 2 {
			t.Fatalf("global=%v: both agents should be installed, got %d", global, len(results))
		}

		mcp := mcpByAgent(results)
		linked := mcp["claude"]
		if global {
			linked = mcp["cursor"]
		}
		if linked.Action != ActionSkipped || !strings.Contains(linked.Reason, "symbolic link") {
			t.Errorf("global=%v: unexpected result %+v", global, linked)
		}
		if !global && linked.Command != "claude mcp add --transport http kool https://kool.dev/mcp" {
			t.Errorf("unexpected fallback command %q", linked.Command)
		}
		if got := readFile(t, outside); got != "{}" {
			t.Errorf("global=%v: wrote through the link: %s", global, got)
		}
	}
}

func TestInstallMCPCopilotFile(t *testing.T) {
	root := t.TempDir()
	in := &Installer{Root: root, MCPURL: testMCPURL}

	results, err := in.Install(testBundle(testRules), targetsByID(t, "copilot"))
	if err != nil {
		t.Fatal(err)
	}
	if got := results[0].MCP; got.Path != ".github/mcp.json" || got.Action != ActionCreate {
		t.Errorf("without a .mcp.json, copilot gets .github/mcp.json: %+v", got)
	}
	if got := readFile(t, filepath.Join(root, ".github/mcp.json")); got != "{\n  \"mcpServers\": {\n    \"kool\": {\n      \"type\": \"http\",\n      \"url\": \"https://kool.dev/mcp\"\n    }\n  }\n}\n" {
		t.Errorf("unexpected .github/mcp.json:\n%s", got)
	}

	root = t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(`{"mcpServers": {"other": {"type": "http", "url": "https://a.example/mcp"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	in = &Installer{Root: root, MCPURL: testMCPURL}
	if results, err = in.Install(testBundle(testRules), targetsByID(t, "copilot")); err != nil {
		t.Fatal(err)
	}
	if got := results[0].MCP; got.Path != ".mcp.json" || got.Action != ActionUpdate {
		t.Errorf("with a .mcp.json, copilot merges into it: %+v", got)
	}
	if got := readFile(t, filepath.Join(root, ".mcp.json")); !strings.Contains(got, `"other"`) || !strings.Contains(got, `"kool"`) {
		t.Errorf("unexpected .mcp.json:\n%s", got)
	}
}

func TestInstallMCPSharedSkipKeepsReason(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte("{ // mine\n}"), 0o644); err != nil {
		t.Fatal(err)
	}

	in := &Installer{Root: root, MCPURL: testMCPURL}
	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude", "copilot"))
	if err != nil {
		t.Fatal(err)
	}

	mcp := mcpByAgent(results)
	if got := mcp["copilot"]; got.Action != ActionSkipped || got.Reason == "" || got.Command != "copilot mcp add --transport http kool https://kool.dev/mcp" {
		t.Errorf("the second agent on a skipped file should get its reason and its own command: %+v", got)
	}
}

func TestInstallMCPQuotesURLInCommands(t *testing.T) {
	in := &Installer{Root: t.TempDir(), MCPURL: "http://localhost:8080/x y/mcp"}
	results, err := in.Install(testBundle(testRules), targetsByID(t, "codex"))
	if err != nil {
		t.Fatal(err)
	}
	if got := results[0].MCP.Command; got != "codex mcp add kool --url 'http://localhost:8080/x y/mcp'" {
		t.Errorf("unexpected command %q", got)
	}
	if got := shellQuote("it's"); got != `'it'"'"'s'` {
		t.Errorf("unexpected quoting %q", got)
	}
}

func TestInstallMCPGlobal(t *testing.T) {
	home := t.TempDir()
	copilotHome := t.TempDir()

	in := &Installer{
		Root:   home,
		Global: true,
		MCPURL: testMCPURL,
		Getenv: func(name string) string {
			if name == "COPILOT_HOME" {
				return copilotHome
			}
			return ""
		},
	}
	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "codex", "copilot", "agents"))
	if err != nil {
		t.Fatal(err)
	}

	mcp := mcpByAgent(results)
	for id, want := range map[string]struct{ action, command string }{
		"claude":  {ActionManual, "claude mcp add --transport http --scope user kool https://kool.dev/mcp"},
		"cursor":  {ActionCreate, ""},
		"codex":   {ActionManual, "codex mcp add kool --url https://kool.dev/mcp"},
		"copilot": {ActionManual, "copilot mcp add --transport http kool https://kool.dev/mcp"},
		"agents":  {ActionManual, ""},
	} {
		if got := mcp[id]; got.Action != want.action || got.Command != want.command {
			t.Errorf("%s: unexpected result %+v", id, got)
		}
	}

	if got := mcp["cursor"].Path; got != filepath.Join(home, ".cursor", "mcp.json") {
		t.Errorf("cursor: unexpected path %s", got)
	}
	if got := readFile(t, filepath.Join(home, ".cursor", "mcp.json")); !strings.Contains(got, `"url": "https://kool.dev/mcp"`) {
		t.Errorf("unexpected ~/.cursor/mcp.json:\n%s", got)
	}
	for _, f := range []string{".claude.json", ".claude/mcp.json", ".codex/config.toml"} {
		if _, err := os.Stat(filepath.Join(home, f)); err == nil {
			t.Errorf("a global install must not write %s", f)
		}
	}
	if _, err := os.Stat(filepath.Join(copilotHome, "mcp-config.json")); err == nil {
		t.Error("copilot mcp add owns COPILOT_HOME/mcp-config.json: kool must not write it")
	}
}

func TestTargetsMCPConfig(t *testing.T) {
	for _, target := range Targets {
		cfg := target.MCP
		if (cfg.File != "" || cfg.GlobalFile != "") && cfg.ServersKey == "" {
			t.Errorf("%s: a file needs a ServersKey", target.ID)
		}
		for _, command := range []string{cfg.Command, cfg.GlobalCommand} {
			if command != "" && strings.Count(command, "%s") != 1 {
				t.Errorf("%s: command %q should take the URL once", target.ID, command)
			}
		}
		if cfg.File == "" && cfg.Command == "" && target.ID != "agents" {
			t.Errorf("%s: no project file and no command", target.ID)
		}
	}
}

func TestInstallMCPSignInNamesTheSite(t *testing.T) {
	in := &Installer{Root: t.TempDir(), MCPURL: "https://staging.example.com/mcp", DryRun: true}

	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "codex", "copilot"))
	if err != nil {
		t.Fatal(err)
	}

	for id, got := range mcpByAgent(results) {
		if strings.Contains(got.SignIn, "sign in to kool.dev") || !strings.Contains(got.SignIn, "staging.example.com") {
			t.Errorf("%s: the sign-in hint must name the server's site: %q", id, got.SignIn)
		}
	}
}
