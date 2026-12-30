package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	// the tests of this package can make HTTP requests: none may reach production
	_ "kool-dev/kool/core/offline"
)

func TestAPIClientCannotReachProduction(t *testing.T) {
	originalRequester, originalURL := httpRequester, apiBaseURL
	t.Cleanup(func() { httpRequester, apiBaseURL = originalRequester, originalURL })
	httpRequester, apiBaseURL = &http.Client{CheckRedirect: keepCredentialsHome}, "https://kool.dev/api"

	defer func() {
		if message := fmt.Sprint(recover()); !strings.Contains(message, "tried to reach production (POST https://kool.dev/api/deploy/create)") {
			t.Errorf("the request was not stopped: %s", message)
		}
	}()

	e := newFakeDefaultEndpoint("POST")
	e.SetPath("deploy/create")
	e.SetToken("fake-token")
	t.Errorf("the request was made: %v", e.DoCall())
}
