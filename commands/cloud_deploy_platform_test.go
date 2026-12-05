package commands

import (
	"kool-dev/kool/services/cloud"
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
		"arm64":          "",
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

func TestValidatePlatformFlag(t *testing.T) {
	for _, ok := range []string{"", "linux/amd64", "linux/arm64", " linux/arm64/v8 "} {
		if err := validatePlatformFlag(ok); err != nil {
			t.Errorf("validatePlatformFlag(%q) unexpected error: %v", ok, err)
		}
	}

	if err := validatePlatformFlag("windows/amd64"); err == nil || !strings.Contains(err.Error(), "linux/<arch>") {
		t.Errorf("validatePlatformFlag(windows/amd64) should fail with a hint, got %v", err)
	}
}

func TestResolveBuildPlatformFollowsTheCluster(t *testing.T) {
	platform, notice, err := resolveBuildPlatform("", []string{"arm64"}, "linux/arm64")

	if err != nil || platform != "linux/arm64" {
		t.Fatalf("expected linux/arm64 and no error, got %q, %v", platform, err)
	}

	if !strings.Contains(notice, "this cluster's architecture") {
		t.Errorf("unexpected notice: %q", notice)
	}
}

func TestResolveBuildPlatformFallsBackOnAnOldPanel(t *testing.T) {
	platform, notice, err := resolveBuildPlatform("", nil, "")

	if err != nil || platform != "linux/amd64" {
		t.Fatalf("expected linux/amd64 and no error, got %q, %v", platform, err)
	}

	if !strings.Contains(notice, "did not say which CPU architecture") || !strings.Contains(notice, "--platform") {
		t.Errorf("the fallback must be said: %q", notice)
	}
}

func TestResolveBuildPlatformKeepsAnOverrideTheClusterRuns(t *testing.T) {
	platform, notice, err := resolveBuildPlatform("linux/arm64/v8", []string{"amd64", "arm64"}, "linux/amd64")

	if err != nil || platform != "linux/arm64/v8" {
		t.Fatalf("expected linux/arm64/v8 and no error, got %q, %v", platform, err)
	}

	if !strings.Contains(notice, "(--platform)") || !strings.Contains(notice, "kubernetes.io/arch: arm64") {
		t.Errorf("a mixed cluster must get the nodeSelector tip: %q", notice)
	}
}

func TestResolveBuildPlatformKeepsAnOverrideWhenUnknown(t *testing.T) {
	platform, _, err := resolveBuildPlatform("linux/arm64", nil, "")

	if err != nil || platform != "linux/arm64" {
		t.Fatalf("an unknown cluster refuses nothing, got %q, %v", platform, err)
	}
}

func TestResolveBuildPlatformRefusesAMismatch(t *testing.T) {
	_, _, err := resolveBuildPlatform("linux/arm64", []string{"amd64"}, "linux/amd64")

	if err == nil {
		t.Fatal("expected an error for arm64 on an amd64 cluster")
	}

	for _, part := range []string{"linux/arm64", "nodes run amd64", "Build for linux/amd64"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q should contain %q", err.Error(), part)
		}
	}
}

func TestBuildsImages(t *testing.T) {
	var (
		build interface{} = "."
		d                 = &KoolDeploy{}
	)

	if d.buildsImages() {
		t.Error("no config, nothing to build")
	}

	d.cloudConfig = &cloud.DeployConfig{Cloud: &cloud.CloudConfig{Services: map[string]*cloud.DeployConfigService{
		"app": {Image: strPointer("nginx")},
	}}}

	if d.buildsImages() {
		t.Error("an image-only deploy builds nothing")
	}

	d.cloudConfig.Cloud.Services["web"] = &cloud.DeployConfigService{Build: &build}

	if !d.buildsImages() {
		t.Error("a service with build builds an image")
	}
}

func strPointer(s string) *string {
	return &s
}
