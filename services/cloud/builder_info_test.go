package cloud

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeDocker answers docker commands by their joined args
func fakeDocker(answers map[string]string, calls *[]string) dockerRunner {
	return func(args ...string) (string, error) {
		joined := strings.Join(args, " ")
		if calls != nil {
			*calls = append(*calls, joined)
		}

		if out, ok := answers[joined]; ok {
			return out, nil
		}

		return "", errors.New("unknown command: docker " + joined)
	}
}

func TestDetectBuilder(t *testing.T) {
	const status = "{{json .DriverStatus}}"

	cases := []struct {
		name    string
		answers map[string]string
		want    BuilderInfo
		mode    string
		cache   string
	}{
		{
			name:    "no buildx",
			answers: map[string]string{},
			want:    BuilderInfo{},
			mode:    BuildModeLegacy,
			cache:   CacheNone,
		},
		{
			name: "docker driver, classic image store",
			answers: map[string]string{
				"buildx inspect":          "Name:   default\nDriver: docker\n\nNodes:\nName:   default\n",
				"info --format " + status: `[["Backing Filesystem","extfs"],["Supports d_type","true"]]`,
			},
			want:  BuilderInfo{Buildx: true, Driver: "docker"},
			mode:  BuildModeDaemon,
			cache: CacheInline,
		},
		{
			name: "docker driver, containerd image store",
			answers: map[string]string{
				"buildx inspect":          "Name:          desktop-linux\nDriver:        docker\n",
				"info --format " + status: `[["driver-type","io.containerd.snapshotter.v1"]]`,
			},
			want:  BuilderInfo{Buildx: true, Driver: "docker", ContainerdStore: true},
			mode:  BuildModeDaemon,
			cache: CacheRegistry,
		},
		{
			name: "docker-container driver",
			answers: map[string]string{
				"buildx inspect": "Name:          builder\nDriver:        docker-container\nLast Activity: 2026-12-14\n\nNodes:\nName:      builder0\nDriver:    other\n",
			},
			want:  BuilderInfo{Buildx: true, Driver: "docker-container"},
			mode:  BuildModeContainer,
			cache: CacheRegistry,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := detectBuilder(fakeDocker(c.answers, nil))

			if got != c.want {
				t.Errorf("expected %+v, got %+v", c.want, got)
			}
			if got.Mode() != c.mode {
				t.Errorf("expected mode %s, got %s", c.mode, got.Mode())
			}
			if got.Cache() != c.cache {
				t.Errorf("expected cache %s, got %s", c.cache, got.Cache())
			}
		})
	}
}

func TestDockerExecStopsAtItsTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as docker")
	}

	// a docker whose child (as a buildx plugin) outlives it, holding the
	// output open
	dir := t.TempDir()
	script := "#!/bin/sh\n(sleep 5; echo late) &\nsleep 5\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	start := time.Now()
	_, err := dockerExec(300*time.Millisecond)("buildx", "inspect")

	if err == nil {
		t.Error("expected the timed-out command to fail")
	}

	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Errorf("expected to return shortly after the timeout, took %v", elapsed)
	}
}
