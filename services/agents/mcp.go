package agents

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MCPServerName is the name the Kool MCP server is registered under
const MCPServerName = "kool"

// ActionManual is reported when the agent's MCP config is not a file kool
// writes: the result then carries the command to run instead. An MCP
// config kool leaves alone (not plain JSON, or another kool server in it)
// is ActionSkipped, with the command too.
const ActionManual = "manual"

// MCPConfig is where and how an agent registers a remote MCP server.
// File and GlobalFile are JSON files kool merges the server into (empty
// when kool does not write the agent's config: Command or GlobalCommand is
// printed instead). The commands are format strings taking the server URL.
type MCPConfig struct {
	File string
	// SharedFile, when it exists in the project, is used instead of File:
	// the Copilot CLI reads the project's .mcp.json before .github/mcp.json
	SharedFile string
	GlobalFile string
	// ServersKey is the object that holds the servers (mcpServers)
	ServersKey string
	// AllowBare accepts a config whose top-level keys are the servers
	// themselves, without ServersKey (Copilot)
	AllowBare bool
	// Type is the entry's "type" field ("http"), or empty when the agent
	// tells a remote server by its url alone
	Type string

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
// a kool server pointing at another URL, and errMCPType when it has one
// with the right URL but a type the agent won't read as a remote server
var (
	errMCPConflict = errors.New("conflict")
	errMCPType     = errors.New("type")
	// errMCPBare: the config keeps its servers at the top level, and the
	// agent reads them under its servers key only
	errMCPBare = errors.New("bare")
)

// remoteTypes are the "type" values an agent reads as a streamable HTTP
// server (Claude Code accepts streamable-http as an alias)
var remoteTypes = map[string]bool{"http": true, "streamable-http": true}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9@%+=:,./_~-]+$`)

// shellQuote quotes s for a POSIX shell when it needs it
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// installMCP registers the Kool MCP server for one target. A config kool
// can't safely change (a symbolic link, unreadable, not plain JSON, or
// another kool server in it) is skipped, never fatal: the result then
// tells what to run or add instead.
func (in *Installer) installMCP(t Target) (result *MCPResult, err error) {
	file, command := t.MCP.File, t.MCP.Command
	if in.Global {
		file, command = t.MCP.GlobalFile, t.MCP.GlobalCommand
	} else if t.MCP.SharedFile != "" {
		// the shared file wins when the project has it, or when another
		// agent of this install writes it: planned up front, so a dry run
		// picks the same file as the real run
		if _, statErr := os.Lstat(filepath.Join(in.Root, filepath.FromSlash(t.MCP.SharedFile))); statErr == nil || in.mcpPlanned[t.MCP.SharedFile] {
			file = t.MCP.SharedFile
		}
	}
	if command != "" {
		command = fmt.Sprintf(command, shellQuote(in.MCPURL))
	}

	result = &MCPResult{Server: MCPServerName, URL: in.MCPURL, SignIn: strings.ReplaceAll(t.MCP.SignIn, "{site}", siteHost(in.MCPURL))}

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

	skip := func(reason string) (*MCPResult, error) {
		result.Action = ActionSkipped
		result.Reason = reason
		result.Command = command
		if command == "" {
			result.Reason += fmt.Sprintf(": add %s under %q yourself", mcpEntryNamed(t.MCP, in.MCPURL), t.MCP.ServersKey)
		}
		return result, nil
	}

	if linkErr := checkNoSymlinks(base, rel); linkErr != nil {
		return skip(linkErr.Error())
	}

	// a file another agent of this install already merged into is read as
	// it will be, so a dry run reports what the real run does
	existing, planned := in.mcpPlannedContent[full]
	var readErr error
	if !planned {
		existing, readErr = os.ReadFile(full)
	}
	switch {
	case planned && existing == nil, !planned && os.IsNotExist(readErr):
		result.Action = ActionCreate
		existing = nil
	case readErr != nil:
		return skip(fmt.Sprintf("%s can't be read (%v)", result.Path, readErr))
	default:
		result.Action = ActionUpdate
	}

	if info, statErr := os.Stat(full); statErr == nil && info.Mode().Perm()&0o200 == 0 {
		return skip(fmt.Sprintf("%s is read-only; kool left it as it is", result.Path))
	}

	content, mergeErr := mergeMCPServer(existing, t.MCP, in.MCPURL)
	switch {
	case errors.Is(mergeErr, errMCPConflict):
		return skip(fmt.Sprintf("%s already has a %q server with another URL; kool left it as it is", result.Path, MCPServerName))
	case errors.Is(mergeErr, errMCPBare):
		return skip(fmt.Sprintf("%s keeps its servers at the top level (the format some Copilot configs use), where %s doesn't read them; kool left it as it is", result.Path, t.Name))
	case errors.Is(mergeErr, errMCPType):
		return skip(fmt.Sprintf("%s has a %q server without \"type\": %q, which the agent won't read as a remote server; kool left it as it is", result.Path, MCPServerName, t.MCP.Type))
	case mergeErr != nil:
		return skip(fmt.Sprintf("%s is not plain JSON (%v); kool left it as it is", result.Path, mergeErr))
	case content == nil:
		result.Action = ActionUnchanged
		return
	}

	in.mcpPlannedContent[full] = content

	if in.DryRun {
		return
	}

	if err = os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return
	}

	err = writeFile(full, content)
	return
}

// siteHost is the host of the MCP server, as the user signs in to it
func siteHost(serverURL string) string {
	if u, err := url.Parse(serverURL); err == nil && u.Host != "" {
		return u.Host
	}
	return serverURL
}

// mcpEntryNamed is the entry with its name, as a user adds it by hand
func mcpEntryNamed(cfg MCPConfig, url string) string {
	return fmt.Sprintf("%s: %s", jsonString(MCPServerName), mcpEntry(cfg, url))
}

// mcpEntry is the JSON entry for the Kool server
func mcpEntry(cfg MCPConfig, url string) []byte {
	return []byte(mcpEntryWith(cfg, url, ": ", ", "))
}

// mcpEntryWith is the Kool server's entry on one line, with the given
// separators after keys and between members
func mcpEntryWith(cfg MCPConfig, url, colon, comma string) string {
	var b strings.Builder
	b.WriteString("{")
	if cfg.Type != "" {
		b.WriteString(`"type"` + colon + jsonString(cfg.Type) + comma)
	}
	b.WriteString(`"url"` + colon + jsonString(url))
	b.WriteString("}")
	return b.String()
}

// mergeMCPServer adds the Kool server to the JSON config in existing, and
// returns the new content, or nil when the config already has it (a kool
// server with the same URL, whatever else the user set on it). The entry
// is inserted into the file as it is: every other byte is kept (keys,
// values, their order, comments-free formatting), and the new lines take
// the file's indentation (spaces or tabs, and their width) and line
// endings (CRLF in a CRLF file). A file whose servers are its top-level
// keys (the bare format some Copilot configs use, cfg.AllowBare) gets
// "kool" at the top level, not a competing servers key.
//
// It fails with errMCPConflict when a kool server points elsewhere,
// errMCPType when the agent needs a type the kool server lacks, and with a
// parse error when existing is not a JSON object (comments included: kool
// does not rewrite JSONC). Of duplicate keys, the last counts, as JSON
// readers do.
func mergeMCPServer(existing []byte, cfg MCPConfig, url string) (content []byte, err error) {
	if bytes.HasPrefix(existing, []byte("\xef\xbb\xbf")) {
		return nil, errors.New("it starts with a byte-order mark")
	}

	if len(bytes.TrimSpace(existing)) == 0 {
		return freshMCPConfig(cfg, url), nil
	}

	var top *jsonObject
	if top, err = parseObject(existing, 0); err != nil {
		return
	}

	style := detectStyle(existing, top)

	servers := top
	serversAt := top.find(cfg.ServersKey)
	switch {
	case serversAt >= 0:
		if servers, err = parseObject(existing[top.members[serversAt].valueStart:top.members[serversAt].valueEnd], top.members[serversAt].valueStart); err != nil {
			return nil, fmt.Errorf("%q: %w", cfg.ServersKey, err)
		}
	case isBareServers(top):
		if !cfg.AllowBare {
			return nil, errMCPBare
		}
	default:
		servers = nil
	}

	if servers != nil {
		if at := servers.find(MCPServerName); at >= 0 {
			var current struct {
				Type string `json:"type"`
				URL  string `json:"url"`
			}
			value := servers.members[at].value
			if json.Unmarshal(value, &current) != nil || strings.TrimRight(current.URL, "/") != strings.TrimRight(url, "/") {
				return nil, errMCPConflict
			}
			if cfg.Type != "" && !remoteTypes[current.Type] {
				return nil, errMCPType
			}
			return nil, nil
		}

		depth := 1
		if servers != top {
			depth = 2
		}
		return insertMember(existing, servers, style, depth, jsonString(MCPServerName), mcpEntryIndented(cfg, url, style, depth)), nil
	}

	// no servers key: add one with the kool server in it
	nested := "{" + style.newline + strings.Repeat(style.unit, 2) + jsonString(MCPServerName) + ": " + mcpEntryIndented(cfg, url, style, 2) + style.newline + style.unit + "}"
	if style.compact {
		nested = "{" + jsonString(MCPServerName) + style.colon + mcpEntryIndented(cfg, url, style, 2) + "}"
	}
	return insertMember(existing, top, style, 1, jsonString(cfg.ServersKey), nested), nil
}

// freshMCPConfig is a new config file holding only the Kool server
func freshMCPConfig(cfg MCPConfig, url string) []byte {
	style := jsonStyle{unit: "  ", newline: "\n"}
	return []byte("{\n  " + jsonString(cfg.ServersKey) + ": {\n    " + jsonString(MCPServerName) + ": " + mcpEntryIndented(cfg, url, style, 2) + "\n  }\n}\n")
}

// mcpEntryIndented is the Kool server's entry as a member value at depth
func mcpEntryIndented(cfg MCPConfig, url string, style jsonStyle, depth int) string {
	if style.compact {
		return mcpEntryWith(cfg, url, style.colon, style.comma)
	}

	inner := strings.Repeat(style.unit, depth+1)
	var fields []string
	if cfg.Type != "" {
		fields = append(fields, inner+`"type": `+jsonString(cfg.Type))
	}
	fields = append(fields, inner+`"url": `+jsonString(url))

	return "{" + style.newline + strings.Join(fields, ","+style.newline) + style.newline + strings.Repeat(style.unit, depth) + "}"
}

// isBareServers tells whether a config's top-level keys are servers: every
// value an object with a url, a command or a type
func isBareServers(top *jsonObject) bool {
	if len(top.members) == 0 {
		return false
	}

	for _, m := range top.members {
		var server map[string]json.RawMessage
		if json.Unmarshal(m.value, &server) != nil {
			return false
		}
		_, hasURL := server["url"]
		_, hasCommand := server["command"]
		_, hasType := server["type"]
		if !hasURL && !hasCommand && !hasType {
			return false
		}
	}
	return true
}

// jsonStyle is how a JSON file is laid out: its indentation unit and line
// ending, or compact (all on one line), with the separators a compact file
// uses after keys and between members (": " and ", ", or ":" and ",")
type jsonStyle struct {
	unit    string
	newline string
	compact bool
	colon   string
	comma   string
}

// detectStyle reads the layout of a config from its top-level members
func detectStyle(data []byte, top *jsonObject) jsonStyle {
	style := jsonStyle{unit: "  ", newline: "\n", colon: ": ", comma: ", "}
	if usesCRLF(data) {
		style.newline = "\r\n"
	}

	if len(top.members) == 0 {
		return style
	}

	first := top.members[0]
	indent, onOwnLine := lineIndent(data, first.keyStart)
	if !onOwnLine {
		style.compact = true
		// {"a":1,"b":2} stays tight: no space after the colon (and, with a
		// second member, none after the comma either)
		if between := data[first.keyStart:first.valueStart]; !bytes.ContainsAny(between[bytes.LastIndexByte(between, ':'):], " \t") {
			style.colon = ":"
			style.comma = ","
		}
		if len(top.members) > 1 {
			second := top.members[1]
			if bytes.ContainsAny(data[first.valueEnd:second.keyStart], " \t") {
				style.comma = ", "
			} else {
				style.comma = ","
			}
		}
		return style
	}
	if indent != "" {
		style.unit = indent
	}
	return style
}

// lineIndent is the whitespace before offset on its line, and whether only
// whitespace precedes it there (the member starts its own line)
func lineIndent(data []byte, offset int) (indent string, onOwnLine bool) {
	lineStart := bytes.LastIndexByte(data[:offset], '\n') + 1
	prefix := data[lineStart:offset]
	if len(bytes.Trim(prefix, " \t")) != 0 {
		return "", false
	}
	return string(prefix), true
}

// insertMember adds key: value as the last member of obj, at depth, laid
// out like the file; everything else is kept byte for byte
func insertMember(data []byte, obj *jsonObject, style jsonStyle, depth int, key, value string) []byte {
	var (
		at     int
		insert string
	)

	switch {
	case len(obj.members) == 0:
		// an empty object: open it up between its braces
		at = obj.openAt + 1
		closeIndent := strings.Repeat(style.unit, depth-1)
		if indent, onOwnLine := lineIndent(data, obj.openAt); onOwnLine && depth == 1 {
			closeIndent = indent
		}
		insert = style.newline + strings.Repeat(style.unit, depth) + key + ": " + value + style.newline + closeIndent
		if style.compact {
			insert = key + style.colon + value
		}
		// drop what was between the braces (blank space only)
		return append(append(append([]byte{}, data[:at]...), insert...), data[obj.closeAt:]...)
	default:
		last := obj.members[len(obj.members)-1]
		at = last.valueEnd
		memberIndent, onOwnLine := lineIndent(data, last.keyStart)
		if style.compact {
			insert = style.comma + key + style.colon + value
		} else if !onOwnLine {
			insert = ", " + key + ": " + value
		} else {
			insert = "," + style.newline + memberIndent + key + ": " + value
		}
	}

	out := make([]byte, 0, len(data)+len(insert))
	out = append(out, data[:at]...)
	out = append(out, insert...)
	return append(out, data[at:]...)
}

// jsonObject is a parsed JSON object: its members in order, with where
// each key and value sits in the file, and where its braces are
type jsonObject struct {
	members []member
	openAt  int
	closeAt int
}

// find is the index of the last member named key, or -1
func (o *jsonObject) find(key string) int {
	for i := len(o.members) - 1; i >= 0; i-- {
		if o.members[i].key == key {
			return i
		}
	}
	return -1
}

// member is one key of a JSON object, its value kept as raw JSON, with
// offsets in the whole file
type member struct {
	key        string
	value      json.RawMessage
	keyStart   int
	valueStart int
	valueEnd   int
}

// parseObject reads a JSON object and keeps its keys in order; offset is
// where data starts in the whole file
func parseObject(data []byte, offset int) (obj *jsonObject, err error) {
	dec := json.NewDecoder(bytes.NewReader(data))

	var tok json.Token
	if tok, err = dec.Token(); err != nil {
		return
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("not a JSON object")
	}

	obj = &jsonObject{openAt: offset + int(dec.InputOffset()) - 1}
	for dec.More() {
		before := int(dec.InputOffset())
		if tok, err = dec.Token(); err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		keyStart := before + bytes.IndexByte(data[before:], '"')

		var value json.RawMessage
		if err = dec.Decode(&value); err != nil {
			return nil, err
		}
		end := int(dec.InputOffset())
		obj.members = append(obj.members, member{
			key:        key,
			value:      value,
			keyStart:   offset + keyStart,
			valueStart: offset + end - len(value),
			valueEnd:   offset + end,
		})
	}

	if _, err = dec.Token(); err != nil {
		return nil, err
	}
	obj.closeAt = offset + int(dec.InputOffset()) - 1

	if _, err = dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected content after the JSON object")
	}

	return obj, nil
}

func jsonString(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimRight(b.String(), "\n")
}
