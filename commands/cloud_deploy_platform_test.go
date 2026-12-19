package commands

import (
	"encoding/json"
	"errors"
	"io"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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

	// a list goes to docker as it is, for a multi-platform build
	for _, list := range []string{"linux/amd64,linux/arm64", " linux/amd64,linux/arm64/v8 ", "linux/amd64,windows/amd64"} {
		if got, err := normalizePlatformFlag(list); err != nil || got != strings.TrimSpace(list) {
			t.Errorf("normalizePlatformFlag(%q) = %q, %v; expected the list unchanged", list, got, err)
		}
	}
}

func TestPlatformFieldAlwaysSaysWhatIsBuilt(t *testing.T) {
	if got := platformField(""); got != "auto" {
		t.Errorf("no --platform should send auto, got %q", got)
	}

	if got := platformField("linux/arm64"); got != "linux/arm64" {
		t.Errorf("--platform should be sent as is, got %q", got)
	}

	// a multi-platform build is not sent, so nothing is checked
	if got := platformField("linux/amd64,linux/arm64"); got != "" {
		t.Errorf("a platform list should not be sent, got %q", got)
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
		{"builds a list as it is", "linux/amd64,linux/arm64", "linux/amd64", "linux/amd64,linux/arm64", "a multi-platform build is not checked against the cluster", []string{"amd64"}},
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
		"app":    {Build: &build, NodeSelector: map[interface{}]interface{}{"kubernetes.io/arch": "arm64"}},
		"web":    {Build: &build},
		"worker": {ImageFrom: "app"},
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

	defer stubBuilder(t)()

	built := map[string]string{}
	buildPushImage = func(service string, _ *cloud.DeployConfigService, _ cloud.BuildTarget, opts cloud.BuildOptions) (api.DeployImage, error) {
		built[service] = opts.Platform
		return api.DeployImage{Ref: "r/" + service, Source: api.ImageSourceBuilt}, nil
	}

	d := deployWithServices(map[string]*cloud.DeployConfigService{
		"app":   {Build: &build},
		"nginx": {Image: strPointer("nginx")},
	})

	reported := false
	images, err := d.buildImages(cloud.BuildTarget{}, "linux/arm64", func(error) error { reported = true; return nil })
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !reflect.DeepEqual(images, api.DeployImages{"app": {Ref: "r/app", Source: api.ImageSourceBuilt}}) {
		t.Errorf("expected the built image recorded, got %v", images)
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

	defer stubBuilder(t)()

	buildErr := errors.New("exec format error")
	buildPushImage = func(string, *cloud.DeployConfigService, cloud.BuildTarget, cloud.BuildOptions) (api.DeployImage, error) {
		return api.DeployImage{}, buildErr
	}

	d := deployWithServices(map[string]*cloud.DeployConfigService{"app": {Build: &build}})

	var reported error
	_, err := d.buildImages(cloud.BuildTarget{}, "linux/amd64", func(e error) error { reported = e; return nil })

	if !errors.Is(err, buildErr) || !errors.Is(reported, buildErr) {
		t.Errorf("expected the build error returned and reported to the deploy, got %v / %v", err, reported)
	}
}

func TestUnpinnedServicesWithAnyNodeSelectorShape(t *testing.T) {
	// what YAML gives for nodeSelector and imageFrom values that are not a
	// map or a name: no selector, and no image taken from another service
	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte(`services:
  app:
    build: .
    nodeSelector: ""
  web:
    build: .
    nodeSelector: []
  api:
    build: .
    nodeSelector: false
  jobs:
    build: .
    nodeSelector: {}
  pinned:
    build: .
    nodeSelector:
      kubernetes.io/arch: amd64
  worker:
    imageFrom: [app]
  cron:
    imageFrom: 1
  daemon:
    imageFrom: app
`))

	config, err := cloud.ParseCloudConfig(tmpDir, "kool.cloud.yml")
	if err != nil {
		t.Fatalf("a nodeSelector or imageFrom of any shape must parse, got %v", err)
	}

	d := fakeKoolDeploy(tmpDir)
	d.cloudConfig = config

	if got := d.unpinnedServices("amd64"); !reflect.DeepEqual(got, []string{"api", "app", "daemon", "jobs", "web"}) {
		t.Errorf("unexpected unpinned services: %v", got)
	}
}

func TestBuildPlatformTipsOnlyForOlderPanels(t *testing.T) {
	var build interface{} = "."

	mixed := func(warnings []api.ConfigIssue) *api.DeployCreateResponse {
		created := &api.DeployCreateResponse{Warnings: warnings}
		created.Deploy.Cluster.Architectures = []string{"amd64", "arm64"}
		created.Deploy.Cluster.Platform = "linux/amd64"
		return created
	}

	cases := []struct {
		name      string
		requested string
		warnings  []api.ConfigIssue
		tip       bool
	}{
		// an older Kool.dev Cloud sends no warnings: the CLI tips
		{"older panel", "", nil, true},
		// one that validates kool.cloud.yml warns itself, minding the
		// cluster's own nodeSelector: no tip, even when it found nothing
		{"panel found nothing", "", []api.ConfigIssue{}, false},
		{"panel warned", "", []api.ConfigIssue{{Severity: "warning", Path: "services.app", Code: "platform_not_pinned"}}, false},
		// a multi-platform image runs on every node
		{"multi-platform", "linux/amd64,linux/arm64", nil, false},
	}

	for _, c := range cases {
		d := deployWithServices(map[string]*cloud.DeployConfigService{"app": {Build: &build}})

		platform := d.buildPlatform(c.requested, mixed(c.warnings))
		fakeShell := d.shell.(*shell.FakeShell)

		expectedPlatform := "linux/amd64"
		if c.requested != "" {
			expectedPlatform = c.requested
		}

		if platform != expectedPlatform {
			t.Errorf("%s: expected images built for %q, got %q", c.name, expectedPlatform, platform)
		}

		if fakeShell.CalledWarning != c.tip {
			t.Errorf("%s: expected the mixed-cluster tip: %v; got %v", c.name, c.tip, fakeShell.WarningOutput)
		}
	}

	// nothing to build: nothing to say
	d := deployWithServices(map[string]*cloud.DeployConfigService{"nginx": {Image: strPointer("nginx")}})
	if platform := d.buildPlatform("", mixed(nil)); platform != "" || d.shell.(*shell.FakeShell).CalledInfo {
		t.Errorf("an image-only deploy should build nothing and say nothing, got %q", platform)
	}
}

// deployAgainstPlatformPanel runs kool cloud deploy with --platform against
// a fake Kool.dev Cloud whose cluster is created, telling what deploy/create
// was sent and what the images were built for
func deployAgainstPlatformPanel(t *testing.T, platformFlag string, created string, configure ...func(*KoolDeploy)) (sentFields map[string]string, built map[string]string, fakeShell *shell.FakeShell, err error) {
	t.Helper()

	sentFields, built = map[string]string{}, map[string]string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		sentFields["hit:"+r.URL.Path] = "1"

		switch r.URL.Path {
		case "/build/7":
			// a Kool.dev Cloud that knows builds (it answers deploy/create
			// with the build) has build 7 ready; an older one has no route
			if strings.Contains(created, `"build":`) {
				_, _ = w.Write([]byte(`{"id":7,"status":"ready","image_tag":"app-b7","images":{"app":{"ref":"registry.example.com/kool-dev/app:app-app-b7","digest":"sha256:` + strings.Repeat("c", 64) + `","source":"build"}}}`))
			} else {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"message":"The route api/build/7 could not be found."}`))
			}
		case "/build/8":
			_, _ = w.Write([]byte(`{"id":8,"status":"expired","error":"No deploy ran it within 7 days: its images were deleted."}`))
		case "/deploy/create":
			if parseErr := r.ParseMultipartForm(1 << 20); parseErr == nil {
				for field, values := range r.MultipartForm.Value {
					sentFields[field] = values[0]
				}
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(created))
		case "/deploy/start":
			if parseErr := r.ParseForm(); parseErr == nil {
				for field, values := range r.PostForm {
					sentFields["start."+field] = values[0]
				}
			}
			_, _ = w.Write([]byte(`{"id":42,"status":"deploying"}`))
		case "/deploy/error":
			if parseErr := r.ParseForm(); parseErr == nil {
				for field, values := range r.PostForm {
					sentFields["error."+field] = values[0]
				}
			}
			_, _ = w.Write([]byte(`{"id":42,"status":"failed"}`))
		case "/deploy/42/status":
			_, _ = w.Write([]byte(`{"id":42,"status":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer server.Close()

	api.SetBaseURL(server.URL)
	defer api.SetBaseURL("https://kool.dev/api")
	t.Setenv("KOOL_API_TOKEN", "fake-token")

	defer stubBuilder(t)()

	buildPushImage = func(service string, _ *cloud.DeployConfigService, target cloud.BuildTarget, opts cloud.BuildOptions) (api.DeployImage, error) {
		built[service] = opts.Platform
		return api.DeployImage{Ref: target.ImageRef(service), Digest: "sha256:" + strings.Repeat("a", 64), Source: api.ImageSourceBuilt, Platform: opts.Platform, Cache: opts.Builder.Cache()}, nil
	}

	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte("services:\n  app:\n    build: .\n    expose: 80\n    public: true\n"))
	if writeErr := os.WriteFile(filepath.Join(tmpDir, "docker-compose.yml"), []byte("services:\n  app:\n    image: nginx\n"), os.ModePerm); writeErr != nil {
		t.Fatal(writeErr)
	}

	d := fakeKoolDeploy(tmpDir)
	d.env.Set("PWD", tmpDir)
	d.flags.Platform = platformFlag
	for _, c := range configure {
		c(d)
	}
	fakeShell = d.shell.(*shell.FakeShell)
	fakeShell.MockOutStream = io.Discard

	err = d.Execute(nil)

	return
}

func TestDeployPlatformAgainstPanel(t *testing.T) {
	const arm64Cluster = `{"deploy":{"id":42,"url":"https://app.example.com","environment":{"name":"app"},` +
		`"cluster":{"region":null,"architectures":["arm64"],"platform":"linux/arm64"}},"logs_url":"","warnings":[]}`

	cases := []struct {
		name, flag, sentPlatform, built string
	}{
		// a list goes to docker unchanged and is not sent: nothing checks it
		{"multi-platform", "linux/amd64,linux/arm64", "", "linux/amd64,linux/arm64"},
		// a single platform is sent, for Kool.dev Cloud to check
		{"single platform", "arm64", "linux/arm64", "linux/arm64"},
		// none: the build follows the cluster
		{"no platform", "", "auto", "linux/arm64"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			sent, built, fakeShell, err := deployAgainstPlatformPanel(t, c.flag, arm64Cluster)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if platform, isSent := sent["platform"]; platform != c.sentPlatform || isSent != (c.sentPlatform != "") {
				t.Errorf("expected platform %q sent to deploy/create, got %q (sent: %v)", c.sentPlatform, platform, isSent)
			}

			if built["app"] != c.built {
				t.Errorf("expected app built for %q, got %q", c.built, built["app"])
			}

			if fakeShell.CalledWarning {
				t.Errorf("unexpected warning: %v", fakeShell.WarningOutput)
			}
		})
	}
}

// stubBuilder makes the build use a fixed builder and no real docker; the
// returned func restores the originals
func stubBuilder(t *testing.T) func() {
	t.Helper()

	originalBuild, originalDetect := buildPushImage, detectBuilder

	detectBuilder = func() cloud.BuilderInfo {
		return cloud.BuilderInfo{Buildx: true, Driver: "docker", ContainerdStore: true}
	}

	return func() {
		buildPushImage, detectBuilder = originalBuild, originalDetect
	}
}

func TestUsedBuildTipFollowsTheBuildsPlatform(t *testing.T) {
	var build interface{} = "."

	// a --use-build deploy to a cluster mixing architectures whose default
	// is linux/amd64, from a Kool.dev Cloud that does not warn itself
	created := func(t *testing.T, usedBuild string) *api.DeployCreateResponse {
		t.Helper()

		created := &api.DeployCreateResponse{}
		if err := json.Unmarshal([]byte(`{"deploy":{"cluster":{"architectures":["amd64","arm64"],"platform":"linux/amd64"}},"build":`+usedBuild+`}`), created); err != nil {
			t.Fatal(err)
		}
		return created
	}

	cases := []struct {
		name      string
		usedBuild string
		shown     *api.BuildShowResponse
		warnings  []api.ConfigIssue
		services  map[string]*cloud.DeployConfigService
		tip       string
	}{
		{
			name:      "build for arm64: the tip names arm64, not the cluster's default",
			usedBuild: `{"id":7,"platform":"linux/arm64","images":{"app":{"ref":"r/app:b7","source":"build","platform":"linux/arm64"}}}`,
			tip:       "images built for linux/arm64 run only on its arm64 nodes. Pin app, worker there with `nodeSelector: {kubernetes.io/arch: arm64}`",
		},
		{
			name:      "images from build/{id} when deploy/create sends none",
			usedBuild: `{"id":7,"platform":"linux/arm64"}`,
			shown:     &api.BuildShowResponse{Images: api.DeployImages{"app": {Ref: "r/app:b7", Source: "build", Platform: "linux/arm64"}}},
			tip:       "kubernetes.io/arch: arm64",
		},
		{
			name:      "a Kool.dev Cloud that validates kool.cloud.yml warns itself",
			usedBuild: `{"id":7,"platform":"linux/arm64","images":{"app":{"ref":"r/app:b7","source":"build","platform":"linux/arm64"}}}`,
			warnings:  []api.ConfigIssue{},
		},
		{
			// recorded with the cluster's default, and no platform on its
			// images: nothing tells what it was built for
			name:      "multi-platform build",
			usedBuild: `{"id":7,"platform":"linux/amd64","images":{"app":{"ref":"r/app:b7","source":"build"}}}`,
		},
		{
			// --use-build deploys a service whose build is in
			// docker-compose.yml only: the build holds its image
			name:      "a service building in docker-compose.yml only",
			usedBuild: `{"id":7,"images":{"web":{"ref":"r/web:b7","source":"build","platform":"linux/arm64"}}}`,
			tip:       "Pin web there",
		},
		{
			// a service left out of the deploy runs nowhere, but one taking
			// its image from it does
			name:      "a built service with deploy: false",
			usedBuild: `{"id":7,"images":{"base":{"ref":"r/base:b7","source":"build","platform":"linux/arm64"}}}`,
			services: map[string]*cloud.DeployConfigService{
				"base": {Build: &build, Deploy: false},
				"app":  {ImageFrom: "base"},
			},
			tip: "Pin app there",
		},
		{
			name:      "images of several platforms",
			usedBuild: `{"id":7,"images":{"app":{"ref":"r/app:b7","source":"build","platform":"linux/arm64"},"worker":{"ref":"r/worker:b7","source":"build","platform":"linux/amd64"}}}`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			services := c.services
			if services == nil {
				services = map[string]*cloud.DeployConfigService{
					"app":    {Build: &build},
					"worker": {ImageFrom: "app"},
					"nginx":  {Image: strPointer("nginx")},
				}
			}
			d := deployWithServices(services)

			deploy := created(t, c.usedBuild)
			deploy.Warnings = c.warnings
			d.usedBuildTip(deploy, c.shown)

			fakeShell := d.shell.(*shell.FakeShell)
			got := strings.Join(fakeShell.WarningLines, "\n")

			if c.tip == "" && got != "" {
				t.Errorf("expected no tip, got %q", got)
			}
			if c.tip != "" && !strings.Contains(got, c.tip) {
				t.Errorf("expected a tip with %q, got %q", c.tip, got)
			}
		})
	}
}
