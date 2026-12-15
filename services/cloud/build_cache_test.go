package cloud

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var testTarget = BuildTarget{
	ImagePrefix:     "registry.example.com",
	ImageRepository: "kool-dev/app",
	ImageTag:        "app-1700000000",
	CacheFrom:       map[string]string{"app": "registry.example.com/kool-dev/app:app-app-1690000000"},
}

func TestBuildTargetRefs(t *testing.T) {
	if ref := testTarget.ImageRef("web"); ref != "registry.example.com/kool-dev/app:web-app-1700000000" {
		t.Errorf("unexpected image ref %s", ref)
	}
	if ref := testTarget.CacheRef("web"); ref != "registry.example.com/kool-dev/app:web-buildcache" {
		t.Errorf("unexpected cache ref %s", ref)
	}
}

func TestBuildCommand(t *testing.T) {
	const (
		image    = "registry.example.com/kool-dev/app:app-app-1700000000"
		cacheRef = "registry.example.com/kool-dev/app:app-buildcache"
	)
	previous := testTarget.CacheFrom["app"]

	cases := []struct {
		name    string
		builder BuilderInfo
		noCache bool
		want    []string
	}{
		{
			name:    "legacy docker builds as before",
			builder: BuilderInfo{},
			want:    []string{"build", "-t", image, "--platform", "linux/amd64"},
		},
		{
			name:    "classic image store: inline cache, from the image deployed last",
			builder: BuilderInfo{Buildx: true, Driver: "docker"},
			want: []string{"buildx", "build", "-t", image, "--platform", "linux/amd64", "--metadata-file", "/m.json",
				"--cache-to", "type=inline", "--cache-from", previous},
		},
		{
			name:    "containerd image store: registry cache",
			builder: BuilderInfo{Buildx: true, Driver: "docker", ContainerdStore: true},
			want: []string{"buildx", "build", "-t", image, "--platform", "linux/amd64", "--metadata-file", "/m.json",
				"--cache-from", "type=registry,ref=" + cacheRef,
				"--cache-to", "type=registry,ref=" + cacheRef + ",mode=max,image-manifest=true,oci-mediatypes=true,ignore-error=true",
				"--cache-from", previous},
		},
		{
			name:    "container builder pushes itself",
			builder: BuilderInfo{Buildx: true, Driver: "docker-container"},
			want: []string{"buildx", "build", "-t", image, "--platform", "linux/amd64", "--metadata-file", "/m.json", "--push",
				"--cache-from", "type=registry,ref=" + cacheRef,
				"--cache-to", "type=registry,ref=" + cacheRef + ",mode=max,image-manifest=true,oci-mediatypes=true,ignore-error=true",
				"--cache-from", previous},
		},
		{
			name:    "legacy docker without cache",
			builder: BuilderInfo{},
			noCache: true,
			want:    []string{"build", "-t", image, "--platform", "linux/amd64", "--no-cache"},
		},
		{
			name:    "no cache: nothing imported, the cache is still saved",
			builder: BuilderInfo{Buildx: true, Driver: "docker", ContainerdStore: true},
			noCache: true,
			want: []string{"buildx", "build", "-t", image, "--platform", "linux/amd64", "--metadata-file", "/m.json", "--no-cache",
				"--cache-to", "type=registry,ref=" + cacheRef + ",mode=max,image-manifest=true,oci-mediatypes=true,ignore-error=true"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			metadata := "/m.json"
			if c.builder.Mode() == BuildModeLegacy {
				metadata = ""
			}

			cmd := buildCommand("app", testTarget, BuildOptions{Platform: "linux/amd64", NoCache: c.noCache, Builder: c.builder}, metadata)

			if cmd.Cmd() != "docker" || !reflect.DeepEqual(cmd.Args(), c.want) {
				t.Errorf("unexpected command:\n got %v\nwant %v", cmd.Args(), c.want)
			}
		})
	}
}

func TestCacheArgsOnlyImportOwnImages(t *testing.T) {
	opts := BuildOptions{Builder: BuilderInfo{Buildx: true, Driver: "docker"}}

	for _, from := range []string{
		"evil.example.com/kool-dev/app:app-1",                         // another registry
		"registry.example.com/other/app:app-1",                        // another repository
		"registry.example.com/kool-dev/app:web-app-1",                 // another service
		"registry.example.com/kool-dev/app:app-1,type=local,src=/etc", // smuggled options
		"registry.example.com/kool-dev/app@sha256:" + strings.Repeat("b", 64),
	} {
		target := testTarget
		target.CacheFrom = map[string]string{"app": from}

		args := cacheArgs("app", target, opts)
		if !reflect.DeepEqual(args, []string{"--cache-to", "type=inline"}) {
			t.Errorf("expected %q not imported, got %v", from, args)
		}
	}
}

func TestCacheArgsWithoutRegistry(t *testing.T) {
	// no registry to keep a cache in (nor to push to): no cache flags
	args := cacheArgs("app", BuildTarget{}, BuildOptions{Builder: BuilderInfo{Buildx: true, Driver: "docker", ContainerdStore: true}})
	if len(args) != 0 {
		t.Errorf("expected no cache args, got %v", args)
	}
}

func TestPushedDigest(t *testing.T) {
	const ref = "registry.example.com/kool-dev/app:app-1"
	var (
		pushed = "sha256:" + strings.Repeat("c", 64)
		built  = "sha256:" + strings.Repeat("d", 64)
	)

	metadata := filepath.Join(t.TempDir(), "metadata.json")
	if err := os.WriteFile(metadata, []byte(`{"containerimage.digest":"`+built+`","image.name":"`+ref+`"}`), 0600); err != nil {
		t.Fatal(err)
	}

	imagetools := "buildx imagetools inspect " + ref + " --format {{json .Manifest}}"
	registry := map[string]string{imagetools: `{"mediaType":"application/vnd.oci.image.index.v1+json","digest":"` + pushed + `","size":856}`}

	// a container builder pushed the image: the build metadata has it
	var calls []string
	if got := pushedDigest(fakeDocker(registry, &calls), ref, BuilderInfo{Buildx: true, Driver: "remote"}, metadata); got != built || len(calls) != 0 {
		t.Errorf("expected the metadata digest without asking the registry, got %q after %v", got, calls)
	}

	// docker push: read back from the registry
	if got := pushedDigest(fakeDocker(registry, nil), ref, BuilderInfo{Buildx: true, Driver: "docker"}, metadata); got != pushed {
		t.Errorf("expected the registry digest, got %q", got)
	}

	// the registry does not answer: the containerd store pushed what it built
	if got := pushedDigest(fakeDocker(nil, nil), ref, BuilderInfo{Buildx: true, Driver: "docker", ContainerdStore: true}, metadata); got != built {
		t.Errorf("expected the built digest, got %q", got)
	}

	// classic store: its metadata digest is not the registry's
	if got := pushedDigest(fakeDocker(nil, nil), ref, BuilderInfo{Buildx: true, Driver: "docker"}, metadata); got != "" {
		t.Errorf("expected no digest, got %q", got)
	}

	// legacy docker: RepoDigests
	inspect := map[string]string{"inspect --format {{json .RepoDigests}} " + ref: `["other.example.com/x@sha256:` + strings.Repeat("e", 64) + `","registry.example.com/kool-dev/app@` + pushed + `"]`}
	if got := pushedDigest(fakeDocker(inspect, nil), ref, BuilderInfo{}, ""); got != pushed {
		t.Errorf("expected the repository's digest, got %q", got)
	}
}

func TestParseManifestDigest(t *testing.T) {
	if _, err := parseManifestDigest(`{"digest":"sha256:short"}`); err == nil {
		t.Error("expected a malformed digest refused")
	}
	if _, err := parseManifestDigest(`not json`); err == nil {
		t.Error("expected bad output refused")
	}
	digest := "sha256:" + strings.Repeat("f", 64)
	if got, err := parseManifestDigest(" {\"digest\":\"" + digest + "\"}\n"); err != nil || got != digest {
		t.Errorf("expected %s, got %s (%v)", digest, got, err)
	}
}

func TestRepoDigestWithPort(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	out := `["localhost:5000/app@` + digest + `"]`
	if got := repoDigest(out, "localhost:5000/app:web-1"); got != digest {
		t.Errorf("expected the digest of a registry with a port, got %q", got)
	}
	if got := repoDigest(out, "localhost:5000/other:web-1"); got != "" {
		t.Errorf("expected no digest for another repository, got %q", got)
	}
}
