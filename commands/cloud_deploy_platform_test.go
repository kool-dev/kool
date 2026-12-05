package commands

import (
	"errors"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"reflect"
	"strings"
	"testing"
)

func TestPlatformArch(t *testing.T) {
	cases := map[string]string{
		"linux/amd64":    "amd64",
		"linux/arm64":    "arm64",
		"linux/arm64/v8": "arm64",
		"LINUX/ARM64":    "arm64",
		"linux/x86_64":   "amd64",
		"arm64":          "arm64",
		"aarch64":        "arm64",
		"x64":            "amd64",
		"armv7":          "arm",
		"i686":           "386",
		"linux/arm64/":   "",
		"linux/arm64/!!": "",
		"windows/amd64":  "",
		"linux/sparc":    "",
		"linux/a/b/c":    "",
		"":               "",
	}

	for platform, expected := range cases {
		if got := platformArch(platform); got != expected {
			t.Errorf("platformArch(%q) = %q, expected %q", platform, got, expected)
		}
	}
}

func TestNormalizePlatformFlag(t *testing.T) {
	cases := map[string]string{
		"":                 "",
		"linux/amd64":      "linux/amd64",
		" linux/arm64/v8 ": "linux/arm64/v8",
		"arm64":            "linux/arm64",
		"aarch64":          "linux/arm64",
		"LINUX/X86_64":     "linux/amd64",
	}

	for flag, expected := range cases {
		if got, err := normalizePlatformFlag(flag); err != nil || got != expected {
			t.Errorf("normalizePlatformFlag(%q) = %q, %v; expected %q", flag, got, err, expected)
		}
	}

	if _, err := normalizePlatformFlag("windows/amd64"); err == nil || !strings.Contains(err.Error(), "linux/<arch>") {
		t.Errorf("windows/amd64 should fail with a hint, got %v", err)
	}

	if _, err := normalizePlatformFlag("linux/amd64,linux/arm64"); err == nil || !strings.Contains(err.Error(), "builds its images for one") {
		t.Errorf("a platform list should fail saying a deploy builds one, got %v", err)
	}
}

func TestPlatformFieldAlwaysSaysWhatIsBuilt(t *testing.T) {
	if got := platformField(""); got != "auto" {
		t.Errorf("no --platform should send auto, got %q", got)
	}

	if got := platformField("linux/arm64"); got != "linux/arm64" {
		t.Errorf("--platform should be sent as is, got %q", got)
	}
}

func TestResolveBuildPlatform(t *testing.T) {
	cases := []struct {
		name, requested, clusterPlatform, expected, notice string
		architectures                                      []string
	}{
		{"follows the cluster", "", "linux/arm64", "linux/arm64", "this cluster's architecture", []string{"arm64"}},
		{"falls back on an old panel", "", "", "linux/amd64", "did not say which CPU architecture", nil},
		{"keeps an override", "linux/arm64/v8", "linux/amd64", "linux/arm64/v8", "(--platform)", []string{"amd64", "arm64"}},
		// the panel governs: it refused already, or its checks are off
		{"leaves refusing to the panel", "linux/arm64", "linux/amd64", "linux/arm64", "(--platform)", []string{"amd64"}},
	}

	for _, c := range cases {
		platform, notice := resolveBuildPlatform(c.requested, c.architectures, c.clusterPlatform)

		if platform != c.expected || !strings.Contains(notice, c.notice) {
			t.Errorf("%s: got %q / %q, expected %q / ...%q...", c.name, platform, notice, c.expected, c.notice)
		}
	}
}

func TestMixedClusterTip(t *testing.T) {
	if tip := mixedClusterTip([]string{"amd64"}, "linux/amd64", []string{"app"}); tip != "" {
		t.Errorf("a single-architecture cluster needs no tip, got %q", tip)
	}

	if tip := mixedClusterTip([]string{"amd64", "arm64"}, "linux/arm64", nil); tip != "" {
		t.Errorf("every service pinned needs no tip, got %q", tip)
	}

	tip := mixedClusterTip([]string{"amd64", "arm64"}, "linux/arm64", []string{"app", "worker"})
	if !strings.Contains(tip, "Pin app, worker") || !strings.Contains(tip, "kubernetes.io/arch: arm64") {
		t.Errorf("unexpected tip: %q", tip)
	}
}

func deployWithServices(services map[string]*cloud.DeployConfigService) *KoolDeploy {
	d := fakeKoolDeploy("")
	d.cloudConfig = &cloud.DeployConfig{Cloud: &cloud.CloudConfig{Services: services}}

	return d
}

func strPointer(s string) *string {
	return &s
}

func TestBuildingAndUnpinnedServices(t *testing.T) {
	var build interface{} = "."

	if (&KoolDeploy{}).buildsImages() {
		t.Error("no config, nothing to build")
	}

	d := deployWithServices(map[string]*cloud.DeployConfigService{
		"nginx": {Image: strPointer("nginx")},
	})

	if d.buildsImages() {
		t.Error("an image-only deploy builds nothing")
	}

	d = deployWithServices(map[string]*cloud.DeployConfigService{
		"app":    {Build: &build, NodeSelector: map[string]interface{}{"kubernetes.io/arch": "arm64"}},
		"web":    {Build: &build},
		"worker": {ImageFrom: strPointer("app")},
		"nginx":  {Image: strPointer("nginx")},
	})

	if got := d.buildingServices(); !reflect.DeepEqual(got, []string{"app", "web"}) {
		t.Errorf("unexpected building services: %v", got)
	}

	if got := d.unpinnedServices("arm64"); !reflect.DeepEqual(got, []string{"web", "worker"}) {
		t.Errorf("unexpected unpinned services: %v", got)
	}
}

func TestBuildImagesUsesTheResolvedPlatform(t *testing.T) {
	var build interface{} = "."

	defer func(original func(string, *cloud.DeployConfigService, *api.DeployCreateResponse, string) error) {
		buildPushImage = original
	}(buildPushImage)

	built := map[string]string{}
	buildPushImage = func(service string, _ *cloud.DeployConfigService, _ *api.DeployCreateResponse, platform string) error {
		built[service] = platform
		return nil
	}

	d := deployWithServices(map[string]*cloud.DeployConfigService{
		"app":   {Build: &build},
		"nginx": {Image: strPointer("nginx")},
	})

	reported := false
	if err := d.buildImages(&api.DeployCreateResponse{}, "linux/arm64", func(error) error { reported = true; return nil }); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !reflect.DeepEqual(built, map[string]string{"app": "linux/arm64"}) {
		t.Errorf("expected only app built for linux/arm64, got %v", built)
	}

	if reported {
		t.Error("nothing failed, nothing should be reported")
	}
}

func TestBuildImagesReportsAFailedBuild(t *testing.T) {
	var build interface{} = "."

	defer func(original func(string, *cloud.DeployConfigService, *api.DeployCreateResponse, string) error) {
		buildPushImage = original
	}(buildPushImage)

	buildErr := errors.New("exec format error")
	buildPushImage = func(string, *cloud.DeployConfigService, *api.DeployCreateResponse, string) error {
		return buildErr
	}

	d := deployWithServices(map[string]*cloud.DeployConfigService{"app": {Build: &build}})

	var reported error
	err := d.buildImages(&api.DeployCreateResponse{}, "linux/amd64", func(e error) error { reported = e; return nil })

	if !errors.Is(err, buildErr) || !errors.Is(reported, buildErr) {
		t.Errorf("expected the build error returned and reported to the deploy, got %v / %v", err, reported)
	}
}
