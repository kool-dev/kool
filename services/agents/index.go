// Package agents fetches the Kool skills and agent rules that kool.dev
// serves, and installs them where each coding agent reads them.
package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

// DefaultBaseURL is where kool.dev serves the skills index
const DefaultBaseURL = "https://kool.dev"

// IndexSchema is the version of the skills.json contract this CLI reads
const IndexSchema = 1

// maxFileSize caps every download, the index included
const maxFileSize = 1 << 20

var skillName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// File is one file of a skill, as listed in the index
type File struct {
	Path   string `json:"path"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Skill is one skill, as listed in the index
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	URL         string `json:"url"`
	Files       []File `json:"files"`
}

// Rules is the AGENTS.md section, as listed in the index
type Rules struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// Index is kool.dev/skills.json
type Index struct {
	Schema  int     `json:"schema"`
	Version string  `json:"version"`
	Source  string  `json:"source"`
	Skills  []Skill `json:"skills"`
	Agents  Rules   `json:"agents"`
}

// Bundle holds the index and every file it lists, downloaded and verified
type Bundle struct {
	IndexURL string
	Index    Index
	// SkillFiles maps a skill name to its files' paths and contents
	SkillFiles map[string]map[string][]byte
	// Rules is the AGENTS.md section, markers included
	Rules []byte
}

// Fetcher downloads the bundle from kool.dev
type Fetcher struct {
	BaseURL string
	Client  *http.Client
	Header  http.Header
}

// NewFetcher creates a Fetcher for the given base URL
func NewFetcher(baseURL string, header http.Header) *Fetcher {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}

	f := &Fetcher{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Header:  header,
	}

	f.Client = &http.Client{
		Timeout: 30 * time.Second,
		// a redirect must stay on the index's origin too, like every URL
		// the index lists
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			base, err := url.Parse(f.IndexURL())
			if err != nil {
				return err
			}
			return sameOrigin(base, req.URL.String())
		},
	}

	return f
}

// IndexURL is the URL of skills.json
func (f *Fetcher) IndexURL() string {
	return f.BaseURL + "/skills.json"
}

// Fetch downloads the index and every file it lists, checking each
// file's SHA-256 against the index
func (f *Fetcher) Fetch(ctx context.Context) (bundle *Bundle, err error) {
	var (
		raw   []byte
		index Index
		base  *url.URL
	)

	indexURL := f.IndexURL()
	if base, err = url.Parse(indexURL); err != nil {
		return
	}

	if raw, err = f.get(ctx, indexURL); err != nil {
		return
	}

	if err = json.Unmarshal(raw, &index); err != nil {
		err = fmt.Errorf("could not read %s: %v", indexURL, err)
		return
	}

	if err = index.validate(base); err != nil {
		err = fmt.Errorf("unexpected content at %s: %v", indexURL, err)
		return
	}

	bundle = &Bundle{
		IndexURL:   indexURL,
		Index:      index,
		SkillFiles: map[string]map[string][]byte{},
	}

	for _, skill := range index.Skills {
		bundle.SkillFiles[skill.Name] = map[string][]byte{}

		for _, file := range skill.Files {
			var content []byte
			if content, err = f.download(ctx, file.URL, file.SHA256); err != nil {
				return nil, err
			}
			bundle.SkillFiles[skill.Name][file.Path] = content
		}
	}

	if bundle.Rules, err = f.download(ctx, index.Agents.URL, index.Agents.SHA256); err != nil {
		return nil, err
	}

	if !HasMarkers(bundle.Rules) {
		return nil, fmt.Errorf("%s has no %s ... %s markers", index.Agents.URL, beginMarker, endMarker)
	}

	return
}

func (f *Fetcher) download(ctx context.Context, fileURL, sum string) (content []byte, err error) {
	if content, err = f.get(ctx, fileURL); err != nil {
		return
	}

	digest := sha256.Sum256(content)
	if got := hex.EncodeToString(digest[:]); !strings.EqualFold(got, sum) {
		err = fmt.Errorf("%s does not match the checksum in the index (got sha256 %s, expected %s); try again in a minute", fileURL, got, sum)
		content = nil
	}

	return
}

func (f *Fetcher) get(ctx context.Context, target string) (body []byte, err error) {
	var (
		req  *http.Request
		resp *http.Response
	)

	if req, err = http.NewRequestWithContext(ctx, http.MethodGet, target, nil); err != nil {
		return
	}

	for key, values := range f.Header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	if resp, err = f.Client.Do(req); err != nil {
		err = fmt.Errorf("could not reach %s: %v", target, err)
		return
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		err = fmt.Errorf("GET %s: unexpected status %d", target, resp.StatusCode)
		return
	}

	if body, err = io.ReadAll(io.LimitReader(resp.Body, maxFileSize+1)); err != nil {
		return
	}

	if len(body) > maxFileSize {
		err = fmt.Errorf("GET %s: response larger than %d bytes", target, maxFileSize)
		body = nil
	}

	return
}

// validate checks the index before anything is downloaded or written:
// every name and path must be safe to use under a skills directory, and
// every URL must point at the same origin as the index itself
func (i *Index) validate(base *url.URL) (err error) {
	if i.Schema != IndexSchema {
		return fmt.Errorf("schema %d is not supported by this kool version (it reads schema %d); run 'kool self-update'", i.Schema, IndexSchema)
	}

	if len(i.Skills) == 0 {
		return fmt.Errorf("no skills listed")
	}

	seen := map[string]bool{}
	for _, skill := range i.Skills {
		if !skillName.MatchString(skill.Name) || seen[skill.Name] || reservedName(skill.Name) {
			return fmt.Errorf("invalid or repeated skill name %q", skill.Name)
		}
		seen[skill.Name] = true

		hasSkillMD := false
		paths := map[string]string{}
		for _, file := range skill.Files {
			if !SafeRelativePath(file.Path) {
				return fmt.Errorf("unsafe file path %q in skill %s", file.Path, skill.Name)
			}
			// one file per path, also on case-insensitive file systems
			// (macOS, Windows), where SKILL.md and skill.md are one file
			if other, taken := paths[strings.ToLower(file.Path)]; taken {
				return fmt.Errorf("file path %q in skill %s collides with %q", file.Path, skill.Name, other)
			}
			paths[strings.ToLower(file.Path)] = file.Path
			if err = sameOrigin(base, file.URL); err != nil {
				return
			}
			if file.SHA256 == "" {
				return fmt.Errorf("no checksum for %s", file.URL)
			}
			hasSkillMD = hasSkillMD || file.Path == "SKILL.md"
		}

		if !hasSkillMD {
			return fmt.Errorf("skill %s has no SKILL.md", skill.Name)
		}
	}

	if i.Agents.SHA256 == "" {
		return fmt.Errorf("no checksum for the agent rules")
	}

	return sameOrigin(base, i.Agents.URL)
}

func sameOrigin(base *url.URL, target string) error {
	u, err := url.Parse(target)
	if err != nil || u.Scheme != base.Scheme || u.Host != base.Host {
		return fmt.Errorf("%q is not on %s://%s", target, base.Scheme, base.Host)
	}

	return nil
}

// SafeRelativePath tells whether p is a clean, relative, slash-separated
// path that stays inside the directory it is joined to, and that every
// file system can hold: no character Windows refuses, no control
// character, no part ending in a dot or a space, and no part that is a
// Windows device name (CON, aux.md, ...)
func SafeRelativePath(p string) bool {
	if p == "" || strings.ContainsAny(p, `\:*?"<>|`) || path.IsAbs(p) || path.Clean(p) != p {
		return false
	}

	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return false
	}

	for _, part := range strings.Split(p, "/") {
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || reservedName(part) {
			return false
		}
		for _, r := range part {
			if r < 0x20 || r == 0x7f {
				return false
			}
		}
	}

	return true
}

// reservedName tells whether a path part is a Windows device name, which
// Windows reserves with any extension (aux.md is the AUX device too)
func reservedName(part string) bool {
	base, _, _ := strings.Cut(strings.ToUpper(part), ".")
	base = strings.TrimRight(base, " ")

	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return true
	}

	// COM1 to COM9 and LPT1 to LPT9, also with a superscript digit
	if runes := []rune(base); len(runes) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		return strings.ContainsRune("123456789¹²³", runes[3])
	}

	return false
}
