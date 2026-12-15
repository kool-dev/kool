package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const amd64Created = `{"deploy":{"id":42,"url":"https://app.example.com","environment":{"name":"app"},` +
	`"cluster":{"region":null,"architectures":["amd64"],"platform":"linux/amd64"}},` +
	`"stuff":{"image_prefix":"registry.example.com","image_repository":"kool-dev/app","image_tag":"app-1"},` +
	`"logs_url":"","warnings":[]}`

func TestDeploySendsTheImagesItBuilt(t *testing.T) {
	sent, built, _, err := deployAgainstPlatformPanel(t, "", amd64Created)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if built["app"] != "linux/amd64" {
		t.Fatalf("expected app built, got %v", built)
	}

	var images api.DeployImages
	if err := json.Unmarshal([]byte(sent["start.images"]), &images); err != nil {
		t.Fatalf("expected the images sent to deploy/start as JSON, got %q (%v)", sent["start.images"], err)
	}

	app := images["app"]
	if app.Ref != "registry.example.com/kool-dev/app:app-app-1" || app.Digest != "sha256:"+strings.Repeat("a", 64) ||
		app.Source != api.ImageSourceBuilt || app.Cache != cloud.CacheRegistry || app.Platform != "linux/amd64" {
		t.Errorf("unexpected image recorded: %+v", app)
	}

	if _, isSent := sent["use_build"]; isSent {
		t.Error("use_build sent without --use-build")
	}
}

// what a Kool.dev Cloud that knows builds answers a --use-build deploy
var usedBuildCreated = strings.TrimSuffix(amd64Created, "}") + `,"build":{"id":7,"image_tag":"app-b7","platform":"linux/amd64",` +
	`"images":{"app":{"ref":"registry.example.com/kool-dev/app:app-app-b7","digest":"sha256:` + strings.Repeat("c", 64) + `","source":"build"}}}}`

func TestDeployUseBuildBuildsNothing(t *testing.T) {
	sent, built, fakeShell, err := deployAgainstPlatformPanel(t, "", usedBuildCreated, func(d *KoolDeploy) {
		d.flags.UseBuild = "7"
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(built) != 0 {
		t.Errorf("expected nothing built with --use-build, got %v", built)
	}

	if sent["use_build"] != "7" {
		t.Errorf("expected use_build=7 sent to deploy/create, got %q", sent["use_build"])
	}

	// the build's images, as Kool.dev Cloud returned them: the same record
	if !strings.Contains(sent["start.images"], `"source":"build"`) {
		t.Errorf("expected the build's images sent on start, got %q", sent["start.images"])
	}

	if sent["hit:/build/7"] == "" || sent["hit:/deploy/create"] == "" {
		t.Errorf("expected the build checked, then the deploy created: %v", sent)
	}

	if !strings.Contains(fmt.Sprint(fakeShell.InfoOutput...), "Deploying the images of build 7") {
		t.Errorf("expected the build named, got %v", fakeShell.InfoOutput)
	}
}

func TestDeployUseBuildOnAnOlderPanel(t *testing.T) {
	// no build route: refused before anything is created on Kool.dev Cloud
	sent, built, _, err := deployAgainstPlatformPanel(t, "", amd64Created, func(d *KoolDeploy) {
		d.flags.UseBuild = "7"
	})
	if err == nil || !strings.Contains(err.Error(), "does not support --use-build") {
		t.Fatalf("expected --use-build refused by an older Kool.dev Cloud, got %v", err)
	}

	if len(built) != 0 {
		t.Errorf("expected nothing built, got %v", built)
	}

	if sent["hit:/deploy/create"] != "" {
		t.Error("expected no deploy created")
	}
}

func TestDeployUseBuildRefusesABuildItCannotDeploy(t *testing.T) {
	sent, _, _, err := deployAgainstPlatformPanel(t, "", usedBuildCreated, func(d *KoolDeploy) {
		d.flags.UseBuild = "8"
	})
	if err == nil || !strings.Contains(err.Error(), "build 8 is expired") || !strings.Contains(err.Error(), "images were deleted") {
		t.Fatalf("expected the expired build refused with why, got %v", err)
	}

	if sent["hit:/deploy/create"] != "" {
		t.Error("expected no deploy created")
	}
}

func TestDeployUseBuildReportsTheBuildsImages(t *testing.T) {
	var d *KoolDeploy
	_, _, _, err := deployAgainstPlatformPanel(t, "", usedBuildCreated, func(deploy *KoolDeploy) {
		deploy.flags.UseBuild = "7"
		d = deploy
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if image := d.images["app"]; image.Source != api.ImageSourceBuild || image.Digest != "sha256:"+strings.Repeat("c", 64) {
		t.Errorf("expected the build's image in the result, got %+v", d.images)
	}
}

func TestDeployUseBuildRefusesPlatform(t *testing.T) {
	_, _, _, err := deployAgainstPlatformPanel(t, "arm64", amd64Created, func(d *KoolDeploy) {
		d.flags.UseBuild = "7"
	})
	if err == nil || !strings.Contains(err.Error(), "--platform cannot be used with --use-build") {
		t.Errorf("expected --platform refused with --use-build, got %v", err)
	}
}

// buildAgainstPanel runs kool cloud build against a fake Kool.dev Cloud,
// telling what build/finish was sent
func buildAgainstPanel(t *testing.T, createStatus int, createBody string, buildErr error) (finished map[string]string, fakeShell *shell.FakeShell, err error) {
	t.Helper()

	finished = map[string]string{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/build/create":
			w.WriteHeader(createStatus)
			_, _ = w.Write([]byte(createBody))
		case "/build/finish":
			if parseErr := r.ParseForm(); parseErr == nil {
				for field, values := range r.PostForm {
					finished[field] = values[0]
				}
			}
			_, _ = w.Write([]byte(`{"id":9,"status":"ready"}`))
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
		if buildErr != nil {
			return api.DeployImage{}, buildErr
		}
		return api.DeployImage{Ref: target.ImageRef(service), Digest: "sha256:" + strings.Repeat("a", 64), Source: api.ImageSourceBuilt, Platform: opts.Platform}, nil
	}

	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte("services:\n  app:\n    build: .\n    expose: 80\n    public: true\n"))
	if writeErr := os.WriteFile(filepath.Join(tmpDir, "docker-compose.yml"), []byte("services:\n  app:\n    image: nginx\n"), os.ModePerm); writeErr != nil {
		t.Fatal(writeErr)
	}

	d := fakeKoolDeploy(tmpDir)
	d.env.Set("PWD", tmpDir)
	d.env.Set("KOOL_DEPLOY_DOMAIN", "app.example.com")
	fakeShell = d.shell.(*shell.FakeShell)
	fakeShell.MockOutStream = io.Discard
	fakeShell.MockIsJSONOutput = true

	err = (&kloudBuild{d}).Execute(nil)
	return
}

func TestCloudBuild(t *testing.T) {
	created := `{"build":{"id":9,"status":"building"},` + strings.TrimPrefix(amd64Created, "{")

	finished, fakeShell, err := buildAgainstPanel(t, http.StatusCreated, created, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if finished["id"] != "9" {
		t.Errorf("expected build 9 finished, got %v", finished)
	}

	var images api.DeployImages
	if err := json.Unmarshal([]byte(finished["images"]), &images); err != nil || images["app"].Ref != "registry.example.com/kool-dev/app:app-app-1" {
		t.Errorf("expected the pushed images sent to build/finish, got %q (%v)", finished["images"], err)
	}

	var result buildResultJSON
	out := fakeShell.OutLines[len(fakeShell.OutLines)-1]
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.BuildID != "9" || result.Status != "ready" || result.Images["app"].Digest == "" {
		t.Errorf("expected the JSON result with the build id, got %q (%v)", out, err)
	}
}

func TestCloudBuildReportsAFailedBuild(t *testing.T) {
	created := `{"build":{"id":9,"status":"building"},` + strings.TrimPrefix(amd64Created, "{")

	finished, _, err := buildAgainstPanel(t, http.StatusCreated, created, errors.New("exec format error"))
	if err == nil || !strings.Contains(err.Error(), "exec format error") {
		t.Errorf("expected the build error, got %v", err)
	}

	if finished["error"] == "" || finished["images"] != "" {
		t.Errorf("expected build/finish told of the failure without images, got %v", finished)
	}
}

func TestCloudBuildOnAnOlderPanel(t *testing.T) {
	_, _, err := buildAgainstPanel(t, http.StatusNotFound, `{"message":"The route api/build/create could not be found."}`, nil)
	if err == nil || !strings.Contains(err.Error(), "does not support kool cloud build yet") {
		t.Errorf("expected a clear message from an older Kool.dev Cloud, got %v", err)
	}
}

func TestNamedImagesAreRecordedByReferenceOnly(t *testing.T) {
	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte("services:\n  db:\n    image: mysql:8.4\n"))

	d := fakeKoolDeploy(tmpDir)
	d.env.Set("PWD", tmpDir)

	cfg, err := cloud.ParseCloudConfig(tmpDir, "kool.cloud.yml")
	if err != nil {
		t.Fatal(err)
	}
	d.cloudConfig = cfg

	images := api.DeployImages{}
	d.resolveNamedImages(images)

	// no registry asked: no digest, only the reference
	if want := (api.DeployImage{Ref: "mysql:8.4", Source: api.ImageSourceImage}); images["db"] != want {
		t.Errorf("expected %+v, got %+v", want, images["db"])
	}
}
