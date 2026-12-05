package api

import (
	"errors"
	"testing"
)

func TestNewDeployErrorReportsBuildStep(t *testing.T) {
	created := &DeployCreateResponse{}
	created.Deploy.ID = 42

	// an older report: the error only
	report := NewDeployError(created, errors.New("exit status 1"))
	body := report.Body()

	if body.Get("id") != "42" || body.Get("err") != "exit status 1" {
		t.Errorf("unexpected report body: %v", body)
	}

	for _, field := range []string{"step", "service", "exit_code", "cancelled"} {
		if body.Has(field) {
			t.Errorf("unexpected %s in a report without a build step: %v", field, body)
		}
	}

	// where the build failed, and that it was interrupted
	report = NewDeployError(created, errors.New("signal: interrupt"))
	report.SetBuildStep("build", "app", 130, true)
	body = report.Body()

	if body.Get("step") != "build" || body.Get("service") != "app" || body.Get("exit_code") != "130" || body.Get("cancelled") != "1" {
		t.Errorf("unexpected build step in report body: %v", body)
	}

	// an unknown exit code is left out, as is a failure that was not a cancel
	report = NewDeployError(created, errors.New("docker login failed"))
	report.SetBuildStep("login", "app", 0, false)
	body = report.Body()

	if body.Get("step") != "login" || body.Has("exit_code") || body.Has("cancelled") {
		t.Errorf("unexpected build step in report body: %v", body)
	}
}

func TestDeployErrorResponseOptionalFields(t *testing.T) {
	created := &DeployCreateResponse{}
	created.Deploy.ID = 42

	// a panel that classifies failures answers with a code and its page
	report := NewDeployError(created, errors.New("exit status 1"))
	report.Endpoint.(*DefaultEndpoint).Fake()
	report.Endpoint.(*DefaultEndpoint).MockResp(map[string]interface{}{
		"id": 42, "status": "failed", "code": "build-failed", "docs_url": "https://kool.dev/errors/build-failed",
	})

	resp, err := report.Run()
	if err != nil || resp.Code != "build-failed" || resp.DocsURL != "https://kool.dev/errors/build-failed" {
		t.Errorf("unexpected response: %+v (%v)", resp, err)
	}

	// an older panel answers id and status only
	report = NewDeployError(created, errors.New("exit status 1"))
	report.Endpoint.(*DefaultEndpoint).Fake()
	report.Endpoint.(*DefaultEndpoint).MockResp(map[string]interface{}{"id": 42, "status": "failed"})

	resp, err = report.Run()
	if err != nil || resp.Status != "failed" || resp.Code != "" || resp.DocsURL != "" {
		t.Errorf("unexpected response from an older panel: %+v (%v)", resp, err)
	}
}
