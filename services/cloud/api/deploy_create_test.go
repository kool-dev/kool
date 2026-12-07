package api

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func runFakeDeployCreate(t *testing.T, body string, platform string) (resp *DeployCreateResponse, sentPlatform string) {
	t.Helper()

	oldHTTPRequester, oldAPIBaseURL := httpRequester, apiBaseURL
	defer func() {
		httpRequester, apiBaseURL = oldHTTPRequester, oldAPIBaseURL
	}()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseMultipartForm(1 << 20); err == nil {
			sentPlatform = r.FormValue("platform")
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer server.Close()

	httpRequester, apiBaseURL = server.Client(), server.URL

	endpoint := newFakeDefaultEndpoint("POST")
	endpoint.env.Set("KOOL_API_TOKEN", "fake token")

	create := &DeployCreate{Endpoint: endpoint}
	create.SetPath("deploy/create")
	_ = create.PostField("is_local", "1")

	if platform != "" {
		_ = create.PostField("platform", platform)
	}

	var err error
	if resp, err = create.Run(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	return
}

func TestDeployCreateReadsTheClusterArchitecture(t *testing.T) {
	resp, sent := runFakeDeployCreate(t, `{"deploy":{"id":1,"cluster":{"region":"r","architectures":["amd64","arm64"],"platform":"linux/amd64"}}}`, "linux/arm64")

	if !reflect.DeepEqual(resp.Deploy.Cluster.Architectures, []string{"amd64", "arm64"}) {
		t.Errorf("unexpected architectures: %v", resp.Deploy.Cluster.Architectures)
	}

	if resp.Deploy.Cluster.Platform != "linux/amd64" {
		t.Errorf("unexpected platform: %q", resp.Deploy.Cluster.Platform)
	}

	if sent != "linux/arm64" {
		t.Errorf("expected the platform to be sent, got %q", sent)
	}
}

func TestDeployCreateFromAnOldPanel(t *testing.T) {
	resp, sent := runFakeDeployCreate(t, `{"deploy":{"id":1,"cluster":{"region":"r","platform":null}}}`, "")

	if len(resp.Deploy.Cluster.Architectures) != 0 || resp.Deploy.Cluster.Platform != "" {
		t.Errorf("an old panel says nothing about architectures, got %v / %q", resp.Deploy.Cluster.Architectures, resp.Deploy.Cluster.Platform)
	}

	if sent != "" {
		t.Errorf("no platform asked for, none sent; got %q", sent)
	}
}

func TestDeployCreateTellsAPanelThatSendsNoWarnings(t *testing.T) {
	// nil only when the panel does not validate kool.cloud.yml: no warnings
	// key, or null; an empty list means it did and found nothing
	cases := map[string]bool{
		`{"deploy":{"id":1}}`:                                     true,
		`{"deploy":{"id":1},"warnings":null}`:                     true,
		`{"deploy":{"id":1},"warnings":[]}`:                       false,
		`{"deploy":{"id":1},"warnings":[{"code":"unknown_key"}]}`: false,
	}

	for body, isNil := range cases {
		resp, _ := runFakeDeployCreate(t, body, "")

		if (resp.Warnings == nil) != isNil {
			t.Errorf("%s: expected nil warnings: %v; got %#v", body, isNil, resp.Warnings)
		}
	}
}
