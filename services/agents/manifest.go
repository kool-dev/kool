package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// SkillsManifestFile lists, in a skills directory, the files kool agents
// install wrote there and their SHA-256, so a later install can remove the
// ones the new skills no longer have. kool only ever removes a file this
// manifest lists, under a skill directory, and only while its content is
// still what kool wrote.
const SkillsManifestFile = ".kool-skills.json"

const manifestSchema = 1

type skillsManifest struct {
	Schema  int               `json:"schema"`
	About   string            `json:"about"`
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

func sha256Hex(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// readSkillsManifest reads the manifest of a skills directory; an absent,
// linked or unreadable one is no manifest, and entries that are not a file
// under a skill directory are dropped
func readSkillsManifest(base, relDir string) map[string]string {
	rel := path.Join(relDir, SkillsManifestFile)
	if checkNoSymlinks(base, rel) != nil {
		return nil
	}

	raw, err := os.ReadFile(filepath.Join(base, filepath.FromSlash(rel)))
	if err != nil {
		return nil
	}

	var manifest skillsManifest
	if json.Unmarshal(raw, &manifest) != nil || manifest.Schema != manifestSchema {
		return nil
	}

	files := map[string]string{}
	for p, sum := range manifest.Files {
		skill, inside, found := strings.Cut(p, "/")
		if found && skillName.MatchString(skill) && SafeRelativePath(inside) && len(sum) == 64 {
			files[p] = strings.ToLower(sum)
		}
	}
	return files
}

// removeStaleSkills removes the files the previous install listed in the
// manifest that the bundle no longer lists, when they are still as kool
// wrote them; a changed one is kept and reported
func (in *Installer) removeStaleSkills(base, relDir string, listed map[string]bool) (files []FileResult, err error) {
	previous := readSkillsManifest(base, relDir)

	stale := make([]string, 0, len(previous))
	for p := range previous {
		if !listed[p] {
			stale = append(stale, p)
		}
	}
	sort.Strings(stale)

	for _, p := range stale {
		rel := path.Join(relDir, p)
		full := filepath.Join(base, filepath.FromSlash(rel))
		fr := FileResult{Path: in.display(full), Kind: KindSkill, Action: ActionRemove,
			Detail: "no longer part of the Kool skills"}

		if linkErr := checkNoSymlinks(base, rel); linkErr != nil {
			fr.Action, fr.Detail = ActionSkipped, "no longer part of the Kool skills, but "+linkErr.Error()
			files = append(files, fr)
			continue
		}

		info, statErr := os.Lstat(full)
		if statErr != nil || !info.Mode().IsRegular() {
			continue
		}

		// renamed only in case: on a disk that ignores case (macOS, Windows)
		// the old name is the new file, which must stay
		if renamedByCase(base, relDir, p, info, listed) {
			continue
		}

		content, readErr := os.ReadFile(full)
		if readErr != nil {
			err = readErr
			return
		}
		if sha256Hex(content) != previous[p] {
			fr.Action, fr.Detail = ActionSkipped, "no longer part of the Kool skills, but changed since kool installed it: kept"
			files = append(files, fr)
			continue
		}

		if !in.DryRun {
			if err = os.Remove(full); err != nil {
				return
			}
			removeEmptyDirs(filepath.Dir(full), filepath.Join(base, filepath.FromSlash(relDir)))
		}
		files = append(files, fr)
	}

	return
}

// renamedByCase tells whether a stale file is one of the listed files under
// a name that differs only in case, on a disk where both names are the
// same file
func renamedByCase(base, relDir, stale string, info os.FileInfo, listed map[string]bool) bool {
	for p := range listed {
		if p == stale || !strings.EqualFold(p, stale) {
			continue
		}
		other, err := os.Stat(filepath.Join(base, filepath.FromSlash(path.Join(relDir, p))))
		if err == nil && os.SameFile(info, other) {
			return true
		}
	}
	return false
}

// removeEmptyDirs removes dir and its parents while they are empty, up to
// (and without) stop
func removeEmptyDirs(dir, stop string) {
	for dir != stop && strings.HasPrefix(dir, stop+string(filepath.Separator)) {
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// writeSkillsManifest records the files written to a skills directory
func (in *Installer) writeSkillsManifest(base, relDir, version string, installed map[string]string) (fr FileResult, err error) {
	if len(installed) == 0 {
		return
	}

	content, err := json.MarshalIndent(skillsManifest{
		Schema:  manifestSchema,
		About:   "Written by kool agents install: the skill files it installed here, so that it can remove the ones a later version drops. Files you change are never removed.",
		Version: version,
		Files:   installed,
	}, "", "  ")
	if err != nil {
		return
	}
	content = append(content, '\n')

	return in.write(base, path.Join(relDir, SkillsManifestFile), KindManifest, func([]byte, bool) ([]byte, string) { return content, "" })
}
