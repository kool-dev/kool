package agents

import (
	"context"
	"strings"
	"testing"
)

func TestSafeRelativePathOnEveryFileSystem(t *testing.T) {
	for p, want := range map[string]bool{
		// Windows device names, with or without an extension, in any part
		"CON": false, "con.md": false, "references/Aux.md": false, "NUL.txt": false,
		"com1": false, "LPT9.md": false, "COM¹.md": false, "conin$": false,
		"console.md": true, "com10.md": true, "auxiliary/a.md": true, "COM0.md": true,
		// characters Windows refuses, and control characters
		"a?.md": false, "a*.md": false, "a<b": false, `a"b`: false, "a|b": false, "a\x01b": false,
		// parts Windows silently renames
		"dir./a.md": false, "trailing ": false, "a.md.": false,
		// traversal stays refused
		"../x": false, "a/../../x": false, "references/../SKILL.md": false,
	} {
		if got := SafeRelativePath(p); got != want {
			t.Errorf("SafeRelativePath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestFetchRejectsCollidingPaths(t *testing.T) {
	cases := map[string]struct {
		mutate func(string, *Index)
		want   string
	}{
		"duplicate path": {
			mutate: func(_ string, i *Index) { i.Skills[0].Files[1].Path = i.Skills[0].Files[0].Path },
			want:   "collides with",
		},
		"case-only collision": {
			mutate: func(_ string, i *Index) { i.Skills[0].Files[1].Path = "skill.md" },
			want:   "collides with",
		},
		"windows device name": {
			mutate: func(_ string, i *Index) { i.Skills[0].Files[1].Path = "references/aux.md" },
			want:   "unsafe file path",
		},
		"windows device skill name": {
			mutate: func(_ string, i *Index) { i.Skills[0].Name = "con" },
			want:   "invalid or repeated skill name",
		},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv, _ := fakeSite(t, defaultFiles(), tc.mutate)

			_, err := NewFetcher(srv.URL, nil).Fetch(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected error with %q, got %v", tc.want, err)
			}
		})
	}
}
