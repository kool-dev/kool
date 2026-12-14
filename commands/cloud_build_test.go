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
var usedBuildCreated = strings.TrimSuffix(amd64Created, "}") + `,"build":{"id":7,"image_tag":"app-b7","platform":"linux/amd64"}}`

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

	if _, isSent := sent["start.images"]; isSent {
		t.Error("expected no images sent on start: Kool.dev Cloud has the build's")
	}

	if !strings.Contains(fmt.Sprint(fakeShell.InfoOutput...), "Deploying the images of build 7") {
		t.Errorf("expected the build named, got %v", fakeShell.InfoOutput)
	}
}

func TestDeployUseBuildOnAnOlderPanel(t *testing.T) {
	// it ignored use_build and waits for this deploy's own images
	sent, built, _, err := deployAgainstPlatformPanel(t, "", amd64Created, func(d *KoolDeploy) {
		d.flags.UseBuild = "7"
	})
	if err == nil || !strings.Contains(err.Error(), "does not support --use-build") {
		t.Fatalf("expected --use-build refused by an older Kool.dev Cloud, got %v", err)
	}

	if len(built) != 0 {
		t.Errorf("expected nothing built, got %v", built)
	}

	if _, started := sent["start.id"]; started {
		t.Error("expected the deploy not started: its images were never pushed")
	}

	if sent["error.id"] != "42" {
		t.Errorf("expected the deploy reported failed, got %v", sent)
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
