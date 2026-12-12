package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testRules = "<!-- kool:begin (written by kool) -->\n## Kool\nrules v1\n<!-- kool:end -->\n"

func sum(content string) string {
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}

// fakeSite serves a skills.json and its files; mutate tweaks the index
// before it is served
func fakeSite(t *testing.T, files map[string]string, mutate func(srv string, index *Index)) (*httptest.Server, *http.Header) {
	t.Helper()

	// checksums are taken now: changing files afterwards serves content
	// that no longer matches the index
	sums := map[string]string{}
	for k, v := range files {
		sums[k] = sum(v)
	}

	var lastHeader http.Header
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastHeader = r.Header.Clone()
		if r.URL.Path == "/skills.json" {
			index := Index{
				Schema:  1,
				Version: "3.10.0",
				Skills: []Skill{{
					Name: "kool-cloud-deploy",
					URL:  srv.URL + "/skills/kool-cloud-deploy/SKILL.md",
					Files: []File{
						{Path: "SKILL.md", URL: srv.URL + "/skills/kool-cloud-deploy/SKILL.md", SHA256: sums["/skills/kool-cloud-deploy/SKILL.md"]},
						{Path: "references/laravel.md", URL: srv.URL + "/skills/kool-cloud-deploy/references/laravel.md", SHA256: sums["/skills/kool-cloud-deploy/references/laravel.md"]},
					},
				}},
				Agents: Rules{Name: "AGENTS.kool.md", URL: srv.URL + "/agents/AGENTS.kool.md", SHA256: sums["/agents/AGENTS.kool.md"]},
			}
			if mutate != nil {
				mutate(srv.URL, &index)
			}
			_ = json.NewEncoder(w).Encode(index)
			return
		}
		content, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/markdown")
		_, _ = w.Write([]byte(content))
	}))
	t.Cleanup(srv.Close)

	return srv, &lastHeader
}

func defaultFiles() map[string]string {
	return map[string]string{
		"/skills/kool-cloud-deploy/SKILL.md":              "---\nname: kool-cloud-deploy\n---\n# Deploy\n",
		"/skills/kool-cloud-deploy/references/laravel.md": "# Laravel\n",
		"/agents/AGENTS.kool.md":                          testRules,
	}
}

func TestFetchDownloadsAndVerifies(t *testing.T) {
	srv, header := fakeSite(t, defaultFiles(), nil)

	f := NewFetcher(srv.URL+"/", http.Header{"X-Kool-Client": []string{"claude-code"}})
	bundle, err := f.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if bundle.Index.Version != "3.10.0" || bundle.IndexURL != srv.URL+"/skills.json" {
		t.Errorf("unexpected index: %+v", bundle.Index)
	}
	if string(bundle.SkillFiles["kool-cloud-deploy"]["references/laravel.md"]) != "# Laravel\n" {
		t.Errorf("reference not downloaded: %v", bundle.SkillFiles)
	}
	if string(bundle.Rules) != testRules {
		t.Errorf("unexpected rules: %q", bundle.Rules)
	}
	if (*header).Get("x-kool-client") != "claude-code" {
		t.Errorf("client header not sent: %v", *header)
	}
}

func TestFetchRejectsBadContent(t *testing.T) {
	cases := map[string]struct {
		files  func(map[string]string)
		mutate func(string, *Index)
		want   string
	}{
		"checksum mismatch": {
			files: func(f map[string]string) { f["/skills/kool-cloud-deploy/SKILL.md"] = "tampered" },
			want:  "does not match the checksum",
		},
		"unsafe path": {
			mutate: func(_ string, i *Index) { i.Skills[0].Files[1].Path = "../../.bashrc" },
			want:   "unsafe file path",
		},
		"other origin": {
			mutate: func(_ string, i *Index) { i.Skills[0].Files[1].URL = "https://example.com/x.md" },
			want:   "is not on",
		},
		"bad skill name": {
			mutate: func(_ string, i *Index) { i.Skills[0].Name = "../x" },
			want:   "invalid or repeated skill name",
		},
		"newer schema": {
			mutate: func(_ string, i *Index) { i.Schema = 2 },
			want:   "kool self-update",
		},
		"rules without markers": {
			files: func(f map[string]string) { f["/agents/AGENTS.kool.md"] = "no markers" },
			mutate: func(_ string, i *Index) {
				i.Agents.SHA256 = sum("no markers")
			},
			want: "markers",
		},
		"missing file": {
			files: func(f map[string]string) { delete(f, "/skills/kool-cloud-deploy/references/laravel.md") },
			want:  "unexpected status 404",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			files := defaultFiles()
			srv, _ := fakeSite(t, files, tc.mutate)
			if tc.files != nil {
				tc.files(files)
			}

			_, err := NewFetcher(srv.URL, nil).Fetch(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected error with %q, got %v", tc.want, err)
			}
		})
	}
}

func TestSafeRelativePath(t *testing.T) {
	for p, want := range map[string]bool{
		"SKILL.md": true, "references/a.md": true,
		"": false, "/etc/passwd": false, "../x": false, "a/../../x": false, "a//b": false,
		"./a": false, `a\b`: false, "C:/x": false, "..": false, ".": false,
	} {
		if got := SafeRelativePath(p); got != want {
			t.Errorf("SafeRelativePath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestUpsertSection(t *testing.T) {
	section := []byte(testRules)
	block := strings.TrimSuffix(testRules, "\n")

	cases := map[string]struct{ existing, want string }{
		"empty":   {"", block + "\n"},
		"append":  {"# My project\n\nOwn notes.\n\n\n", "# My project\n\nOwn notes.\n\n" + block + "\n"},
		"replace": {"# Top\n<!-- kool:begin old -->\nold rules\n<!-- kool:end -->\n# Bottom\n", "# Top\n" + block + "\n# Bottom\n"},
		"same":    {"# Top\n\n" + block + "\n", "# Top\n\n" + block + "\n"},
		"inline mention": {
			"Kool writes between `<!-- kool:begin -->` and `<!-- kool:end -->`.\n",
			"Kool writes between `<!-- kool:begin -->` and `<!-- kool:end -->`.\n\n" + block + "\n",
		},
		"inline mention above a section": {
			"Quote: <!-- kool:begin --> ... <!-- kool:end -->\n\n  <!-- kool:begin old -->\nold\n<!-- kool:end -->\n",
			"Quote: <!-- kool:begin --> ... <!-- kool:end -->\n\n" + block + "\n",
		},
	}

	for name, tc := range cases {
		if got := string(UpsertSection([]byte(tc.existing), section)); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func testBundle(rules string) *Bundle {
	return &Bundle{
		IndexURL: "https://kool.dev/skills.json",
		Index:    Index{Schema: 1, Version: "3.10.0"},
		SkillFiles: map[string]map[string][]byte{
			"kool-cli":          {"SKILL.md": []byte("cli\n")},
			"kool-cloud-deploy": {"SKILL.md": []byte("deploy\n"), "references/node.md": []byte("node\n")},
		},
		Rules: []byte(rules),
	}
}

func targetsByID(t *testing.T, ids ...string) (targets []Target) {
	for _, id := range ids {
		target, ok := Find(id)
		if !ok {
			t.Fatalf("no target %s", id)
		}
		targets = append(targets, target)
	}
	return
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestInstallProjectIsIdempotent(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	in := &Installer{Root: root}
	results, err := in.Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "codex", "copilot", "agents"))
	if err != nil {
		t.Fatal(err)
	}

	expected := map[string]string{
		".claude/skills/kool-cloud-deploy/references/node.md": "node\n",
		".claude/skills/kool-cli/SKILL.md":                    "cli\n",
		".cursor/skills/kool-cli/SKILL.md":                    "cli\n",
		".agents/skills/kool-cloud-deploy/SKILL.md":           "deploy\n",
		".github/skills/kool-cli/SKILL.md":                    "cli\n",
		"CLAUDE.md":                                           testRules,
		"AGENTS.md":                                           "# Mine\n\n" + testRules,
		".github/copilot-instructions.md":                     testRules,
	}
	for rel, want := range expected {
		if got := readFile(t, filepath.Join(root, rel)); got != want {
			t.Errorf("%s: got %q, want %q", rel, got, want)
		}
	}

	mdc := readFile(t, filepath.Join(root, ".cursor/rules/kool.mdc"))
	if !strings.HasPrefix(mdc, "---\ndescription: ") || !strings.Contains(mdc, "alwaysApply: true\n---\n") || !strings.Contains(mdc, "rules v1") {
		t.Errorf("unexpected cursor rule: %q", mdc)
	}

	// codex and agents share AGENTS.md and .agents/skills: same action for both
	if results[2].Files[len(results[2].Files)-1] != results[4].Files[len(results[4].Files)-1] {
		t.Errorf("shared AGENTS.md reported differently: %+v / %+v", results[2].Files, results[4].Files)
	}
	if got := results[2].Files[len(results[2].Files)-1]; got.Path != "AGENTS.md" || got.Action != ActionUpdate || got.Kind != KindRules {
		t.Errorf("unexpected AGENTS.md result: %+v", got)
	}
	if got := results[0].Files[0]; got.Action != ActionCreate || got.Kind != KindSkill || got.Path != ".claude/skills/kool-cli/SKILL.md" {
		t.Errorf("unexpected first result: %+v", got)
	}

	// a second run changes nothing
	results, err = (&Installer{Root: root}).Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "codex", "copilot", "agents"))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		for _, f := range r.Files {
			if f.Action != ActionUnchanged {
				t.Errorf("second run: %s is %s", f.Path, f.Action)
			}
		}
	}

	// new rules replace the section in place
	newRules := strings.Replace(testRules, "rules v1", "rules v2", 1)
	if _, err = (&Installer{Root: root}).Install(testBundle(newRules), targetsByID(t, "codex")); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(root, "AGENTS.md")); got != "# Mine\n\n"+newRules {
		t.Errorf("AGENTS.md not updated in place: %q", got)
	}
}

func TestInstallRefusesBrokenSection(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Mine\n<!-- kool:begin -->\nhalf\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := (&Installer{Root: root}).Install(testBundle(testRules), targetsByID(t, "agents"))
	if err == nil || !strings.Contains(err.Error(), "AGENTS.md has a <!-- kool:begin marker without") {
		t.Errorf("expected a broken section error, got %v", err)
	}
	if got := readFile(t, filepath.Join(root, "AGENTS.md")); got != "# Mine\n<!-- kool:begin -->\nhalf\n" {
		t.Errorf("AGENTS.md changed: %q", got)
	}
}

func TestInstallDryRunWritesNothing(t *testing.T) {
	root := t.TempDir()

	results, err := (&Installer{Root: root, DryRun: true}).Install(testBundle(testRules), targetsByID(t, "claude"))
	if err != nil {
		t.Fatal(err)
	}
	if len(results[0].Files) != 4 || results[0].Files[3].Action != ActionCreate {
		t.Errorf("unexpected dry run result: %+v", results)
	}

	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Errorf("dry run wrote files: %v", entries)
	}
}

func TestInstallGlobal(t *testing.T) {
	home := t.TempDir()
	codexHome := filepath.Join(t.TempDir(), "codex")
	getenv := func(key string) string {
		if key == "CODEX_HOME" {
			return codexHome
		}
		return ""
	}

	results, err := (&Installer{Root: home, Global: true, Getenv: getenv}).Install(testBundle(testRules), targetsByID(t, "claude", "cursor", "codex", "copilot", "agents"))
	if err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{".claude/skills/kool-cli/SKILL.md", ".claude/CLAUDE.md", ".cursor/skills/kool-cli/SKILL.md", ".agents/skills/kool-cli/SKILL.md", ".copilot/skills/kool-cli/SKILL.md", ".copilot/copilot-instructions.md"} {
		if _, err := os.Stat(filepath.Join(home, rel)); err != nil {
			t.Errorf("expected %s: %v", rel, err)
		}
	}
	if got := readFile(t, filepath.Join(codexHome, "AGENTS.md")); got != testRules {
		t.Errorf("unexpected codex AGENTS.md: %q", got)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); err == nil {
		t.Error("CODEX_HOME is set: nothing goes to ~/.codex")
	}
	if _, err := os.Stat(filepath.Join(home, ".cursor/rules")); err == nil {
		t.Error("global install must not write a Cursor rule file")
	}
	if len(results[1].Notes) != 1 || len(results[3].Notes) != 0 || len(results[4].Notes) != 1 {
		t.Errorf("expected notes for cursor and the generic target only: %+v", results)
	}
	if !filepath.IsAbs(results[0].Files[0].Path) {
		t.Errorf("global paths should be absolute: %s", results[0].Files[0].Path)
	}
}

func TestInstallGlobalCopilotHome(t *testing.T) {
	home := t.TempDir()
	copilotHome := filepath.Join(t.TempDir(), "copilot")
	getenv := func(key string) string {
		if key == "COPILOT_HOME" {
			return copilotHome
		}
		return ""
	}

	if _, err := (&Installer{Root: home, Global: true, Getenv: getenv}).Install(testBundle(testRules), targetsByID(t, "copilot")); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"skills/kool-cli/SKILL.md", "copilot-instructions.md"} {
		if _, err := os.Stat(filepath.Join(copilotHome, rel)); err != nil {
			t.Errorf("expected %s under COPILOT_HOME: %v", rel, err)
		}
	}
}

func TestInstallRefusesSymlinks(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret")
	if err := os.WriteFile(secret, []byte("do not copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// a symlinked rules file is neither read nor replaced
	root := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(root, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	_, err := (&Installer{Root: root}).Install(testBundle(testRules), targetsByID(t, "agents"))
	if err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
		t.Errorf("expected a symlink error for AGENTS.md, got %v", err)
	}

	// a symlinked directory on the way is not followed
	root = t.TempDir()
	if err = os.MkdirAll(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(outside, filepath.Join(root, ".claude/skills")); err != nil {
		t.Fatal(err)
	}
	_, err = (&Installer{Root: root}).Install(testBundle(testRules), targetsByID(t, "claude"))
	if err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
		t.Errorf("expected a symlink error for .claude/skills, got %v", err)
	}

	entries, _ := os.ReadDir(outside)
	if len(entries) != 1 || readFile(t, secret) != "do not copy\n" {
		t.Errorf("files outside the root changed: %v", entries)
	}

	// the root itself may be a link
	linked := filepath.Join(t.TempDir(), "project")
	if err = os.Symlink(t.TempDir(), linked); err != nil {
		t.Fatal(err)
	}
	if _, err = (&Installer{Root: linked}).Install(testBundle(testRules), targetsByID(t, "claude")); err != nil {
		t.Errorf("a symlinked root must work: %v", err)
	}
}

func TestFetchRefusesRedirectToAnotherOrigin(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{}"))
	}))
	t.Cleanup(other.Close)

	srv := httptest.NewServer(http.RedirectHandler(other.URL+"/skills.json", http.StatusFound))
	t.Cleanup(srv.Close)

	_, err := NewFetcher(srv.URL, nil).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "is not on") {
		t.Errorf("expected a cross-origin redirect error, got %v", err)
	}
}

func TestDetect(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{".claude", ".github/instructions"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var ids []string
	for _, target := range Detect(root, false, nil) {
		ids = append(ids, target.ID)
	}
	if strings.Join(ids, ",") != "claude,copilot,agents" {
		t.Errorf("unexpected detection: %v", ids)
	}

	// globally, a relocated Codex home counts, and ~/.codex is not needed
	home, codexHome := t.TempDir(), t.TempDir()
	found := Detect(home, true, func(key string) string {
		if key == "CODEX_HOME" {
			return codexHome
		}
		return ""
	})
	if len(found) != 1 || found[0].ID != "codex" {
		t.Errorf("expected codex found through CODEX_HOME, got %v", found)
	}
}

// TestRepositorySources checks the files kool.dev publishes from this
// repository: the rules keep their markers, and each skill's name matches
// its folder (Cursor requires it) and has a description
func TestRepositorySources(t *testing.T) {
	if !HasMarkers([]byte(readFile(t, "../../templates/agents/AGENTS.kool.md"))) {
		t.Error("templates/agents/AGENTS.kool.md lost its kool:begin/kool:end markers")
	}

	dirs, err := os.ReadDir("../../skills")
	if err != nil {
		t.Fatal(err)
	}

	for _, dir := range dirs {
		skill := readFile(t, filepath.Join("../../skills", dir.Name(), "SKILL.md"))
		if !skillName.MatchString(dir.Name()) {
			t.Errorf("skill folder %q is not a valid skill name", dir.Name())
		}
		if !strings.HasPrefix(skill, "---\nname: "+dir.Name()+"\n") || !strings.Contains(skill, "\ndescription: ") {
			t.Errorf("skills/%s/SKILL.md must start with name: %s and have a description", dir.Name(), dir.Name())
		}
	}
}

// TestDeploySkillContract keeps what kool agents install publishes for the
// deploy skill whole: the skill exists, every reference it links exists and
// every reference is linked, the rules and the kool-cli skill point at it,
// and each file fits the download cap and each description the 1024
// characters agents accept (counted in bytes, which is stricter).
func TestDeploySkillContract(t *testing.T) {
	const (
		deploySkillURL = "https://kool.dev/skills/kool-cloud-deploy/SKILL.md"
		cliSkillURL    = "https://kool.dev/skills/kool-cli/SKILL.md"
	)

	deploy := readFile(t, "../../skills/kool-cloud-deploy/SKILL.md")
	if !strings.Contains(readFile(t, "../../templates/agents/AGENTS.kool.md"), deploySkillURL) {
		t.Error("templates/agents/AGENTS.kool.md must link the kool-cloud-deploy skill")
	}
	if !strings.Contains(readFile(t, "../../skills/kool-cli/SKILL.md"), deploySkillURL) {
		t.Error("the kool-cli skill must point at the kool-cloud-deploy skill")
	}
	if !strings.Contains(deploy, cliSkillURL) {
		t.Error("the kool-cloud-deploy skill must point at the kool-cli skill")
	}

	link := regexp.MustCompile(`\]\(([^)#:]+\.md)(#[^)]*)?\)`)

	err := filepath.WalkDir("../../skills", func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		content := readFile(t, path)
		if len(content) > maxFileSize {
			t.Errorf("%s is over the %d-byte download cap", path, maxFileSize)
		}
		if entry.Name() == "SKILL.md" {
			for _, line := range strings.Split(content, "\n") {
				if description, ok := strings.CutPrefix(line, "description: "); ok && len(description) > 1024 {
					t.Errorf("%s: the description has %d bytes; agents accept 1024 characters", path, len(description))
				}
			}
		}

		for _, match := range link.FindAllStringSubmatch(content, -1) {
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), match[1])); err != nil {
				t.Errorf("%s links %s, which does not exist", path, match[1])
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	references, err := os.ReadDir("../../skills/kool-cloud-deploy/references")
	if err != nil {
		t.Fatal(err)
	}
	for _, reference := range references {
		if !strings.Contains(deploy, "](references/"+reference.Name()+")") {
			t.Errorf("references/%s is not linked from the kool-cloud-deploy SKILL.md", reference.Name())
		}
	}
}
