package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// MCPServerName is the name the Kool MCP server is registered under
const MCPServerName = "kool"

// ActionManual is reported when the agent's MCP config is not a file kool
// writes: the result then carries the command to run instead. An MCP
// config kool leaves alone (not plain JSON, or another kool server in it)
// is ActionSkipped, with the command too.
const ActionManual = "manual"

// KindMCP is the kind reported for an agent's MCP config file
const KindMCP = "mcp"

// MCPConfig is where and how an agent registers a remote MCP server.
// File and GlobalFile are JSON files kool merges the server into (empty
// when kool does not write the agent's config: Command or GlobalCommand is
// printed instead). The commands are format strings taking the server URL.
type MCPConfig struct {
	File       string
	GlobalFile string
	// ServersKey is the object that holds the servers (mcpServers)
	ServersKey string
	// Type is the entry's "type" field ("http"), or empty when the agent
	// tells a remote server by its url alone
	Type string
	// Tools adds "tools": ["*"], which GitHub Copilot expects
	Tools bool

	// Command is the fallback for a project install: printed when File is
	// empty, or when kool leaves File alone
	Command string
	// GlobalCommand is the same for a --global install
	GlobalCommand string
	// SignIn tells how to sign in once the server is registered
	SignIn string
}

// MCPResult is what happened, or would happen, to an agent's MCP config
type MCPResult struct {
	Server  string `json:"server"`
	URL     string `json:"url"`
	Path    string `json:"path,omitempty"`
	Action  string `json:"action"`
	Command string `json:"command,omitempty"`
	Reason  string `json:"reason,omitempty"`
	SignIn  string `json:"sign_in,omitempty"`
}

// errMCPConflict is returned by mergeMCPServer when the config already has
// a kool server pointing at another URL
var errMCPConflict = errors.New("conflict")

// installMCP registers the Kool MCP server for one target
func (in *Installer) installMCP(t Target) (result *MCPResult, err error) {
	file, command := t.MCP.File, t.MCP.Command
	if in.Global {
		file, command = t.MCP.GlobalFile, t.MCP.GlobalCommand
	}
	if command != "" {
		command = fmt.Sprintf(command, in.MCPURL)
	}

	result = &MCPResult{Server: MCPServerName, URL: in.MCPURL, SignIn: t.MCP.SignIn}

	if file == "" {
		result.Action = ActionManual
		result.Command = command
		if command == "" {
			result.Reason = fmt.Sprintf("add the MCP server %s (streamable HTTP, OAuth sign-in) in your agent's MCP settings", in.MCPURL)
		}
		return
	}

	base, rel := in.resolve(t, file)
	full := filepath.Join(base, filepath.FromSlash(rel))
	result.Path = in.display(full)

	if action, ok := in.done[full]; ok {
		result.Action = action
		return
	}

	if err = checkNoSymlinks(base, rel); err != nil {
		return
	}

	existing, readErr := os.ReadFile(full)
	switch {
	case os.IsNotExist(readErr):
		result.Action = ActionCreate
		existing = nil
	case readErr != nil:
		err = readErr
		return
	default:
		result.Action = ActionUpdate
	}

	content, mergeErr := mergeMCPServer(existing, t.MCP, in.MCPURL)
	switch {
	case errors.Is(mergeErr, errMCPConflict):
		result.Action = ActionSkipped
		result.Reason = fmt.Sprintf("%s already has a %q server with another URL; kool left it as it is", result.Path, MCPServerName)
	case mergeErr != nil:
		result.Action = ActionSkipped
		result.Reason = fmt.Sprintf("%s is not plain JSON (%v); kool left it as it is", result.Path, mergeErr)
	case content == nil:
		result.Action = ActionUnchanged
	}

	if result.Action == ActionSkipped {
		result.Command = command
		if command == "" {
			result.Reason += fmt.Sprintf(": add %s under %q yourself", mcpEntryNamed(t.MCP, in.MCPURL), t.MCP.ServersKey)
		}
		in.done[full] = ActionSkipped
		return
	}

	in.done[full] = result.Action

	if in.DryRun || result.Action == ActionUnchanged {
		return
	}

	if err = os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return
	}

	err = writeFile(full, content)
	return
}

// mcpEntryNamed is the entry with its name, as a user adds it by hand
func mcpEntryNamed(cfg MCPConfig, url string) string {
	return fmt.Sprintf("%s: %s", jsonString(MCPServerName), mcpEntry(cfg, url))
}

// mcpEntry is the JSON entry for the Kool server
func mcpEntry(cfg MCPConfig, url string) []byte {
	var b strings.Builder
	b.WriteString("{")
	if cfg.Type != "" {
		fmt.Fprintf(&b, `"type": %s, `, jsonString(cfg.Type))
	}
	fmt.Fprintf(&b, `"url": %s`, jsonString(url))
	if cfg.Tools {
		b.WriteString(`, "tools": ["*"]`)
	}
	b.WriteString("}")
	return []byte(b.String())
}

// mergeMCPServer adds the Kool server to the JSON config in existing, and
// returns the new content, or nil when the config already has it (a kool
// server with the same URL, whatever else the user set on it). Every other
// key and server is kept, in its order. It fails with errMCPConflict when
// a kool server points elsewhere, and with a parse error when existing is
// not a JSON object (comments included: kool does not rewrite JSONC).
func mergeMCPServer(existing []byte, cfg MCPConfig, url string) (content []byte, err error) {
	var top []member
	if len(bytes.TrimSpace(existing)) > 0 {
		if top, err = parseObject(existing); err != nil {
			return
		}
	}

	serversAt := -1
	for i, m := range top {
		if m.key == cfg.ServersKey {
			serversAt = i
		}
	}

	var servers []member
	if serversAt >= 0 {
		if servers, err = parseObject(top[serversAt].value); err != nil {
			return nil, fmt.Errorf("%q: %w", cfg.ServersKey, err)
		}
	}

	for _, m := range servers {
		if m.key != MCPServerName {
			continue
		}

		var current struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(m.value, &current) != nil || strings.TrimRight(current.URL, "/") != strings.TrimRight(url, "/") {
			return nil, errMCPConflict
		}
		return nil, nil
	}

	servers = append(servers, member{MCPServerName, mcpEntry(cfg, url)})
	rendered := renderObject(servers, "  ")

	if serversAt >= 0 {
		top[serversAt].value = rendered
	} else {
		top = append(top, member{cfg.ServersKey, rendered})
	}

	return append(renderObject(top, ""), '\n'), nil
}

// member is one key of a JSON object, its value kept as raw JSON
type member struct {
	key   string
	value json.RawMessage
}

// parseObject reads a JSON object and keeps its keys in order
func parseObject(data []byte) (members []member, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))

	var tok json.Token
	if tok, err = dec.Token(); err != nil {
		return
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("not a JSON object")
	}

	members = []member{}
	for dec.More() {
		if tok, err = dec.Token(); err != nil {
			return
		}
		key, _ := tok.(string)

		var value json.RawMessage
		if err = dec.Decode(&value); err != nil {
			return
		}
		members = append(members, member{key, value})
	}

	if _, err = dec.Token(); err != nil {
		return
	}

	if _, err = dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected content after the JSON object")
	}

	return members, nil
}

// renderObject writes members as an indented JSON object, the nested
// values re-indented by two spaces under prefix
func renderObject(members []member, prefix string) []byte {
	if len(members) == 0 {
		return []byte("{}")
	}

	var b bytes.Buffer
	b.WriteString("{\n")
	for i, m := range members {
		var value bytes.Buffer
		if json.Indent(&value, m.value, prefix+"  ", "  ") != nil {
			value.Reset()
			value.Write(m.value)
		}

		b.WriteString(prefix + "  " + jsonString(m.key) + ": ")
		b.Write(value.Bytes())
		if i < len(members)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString(prefix + "}")
	return b.Bytes()
}

func jsonString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}
