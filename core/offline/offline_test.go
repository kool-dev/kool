package offline

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const (
	modulePath  = "kool-dev/kool"
	packagePath = modulePath + "/core/offline"
)

func TestProductionRequestPanicsNamingTheHost(t *testing.T) {
	for _, url := range []string{
		"https://kool.dev/api/deploy/create?token=secret",
		"https://KOOL.dev:443/api/deploy/create",
		"http://get.kool.dev/api/deploy/create",
	} {
		message := func() (message string) {
			defer func() { message = fmt.Sprint(recover()) }()

			response, err := http.DefaultClient.Post(url, "application/json", nil)
			if err == nil {
				_ = response.Body.Close()
			}
			return "no panic"
		}()

		if !strings.Contains(message, "tried to reach production (POST http") ||
			!strings.Contains(strings.ToLower(message), "kool.dev") ||
			!strings.Contains(message, "/api/deploy/create") {
			t.Errorf("%s: unexpected outcome: %s", url, message)
		}
		if strings.Contains(message, "secret") {
			t.Errorf("%s: the query string is in the message: %s", url, message)
		}
	}
}

func TestLocalRequestIsLeftAlone(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusNoContent {
		t.Errorf("unexpected status %d", response.StatusCode)
	}
}

func TestIsProduction(t *testing.T) {
	for host, want := range map[string]bool{
		"kool.dev":         true,
		"kool.dev.":        true,
		"www.kool.dev":     true,
		"notkool.dev":      false,
		"kool.dev.example": false,
		"127.0.0.1":        false,
		"":                 false,
	} {
		if got := isProduction(host); got != want {
			t.Errorf("isProduction(%q) = %v, want %v", host, got, want)
		}
	}
}

// sourcePackage is what a package of this module imports
type sourcePackage struct {
	imports, testImports map[string]bool
	hasTests             bool
}

// TestEveryPackageThatCanMakeRequestsIsGuarded fails when tests are added to
// a package that can make HTTP requests, itself or through another package
// of this module, without importing the guard. It also keeps the guard out
// of the released binary.
func TestEveryPackageThatCanMakeRequestsIsGuarded(t *testing.T) {
	packages := parsePackages(t, filepath.Join("..", ".."))

	if api := packages[modulePath+"/services/cloud/api"]; api == nil || !api.imports["net/http"] {
		t.Fatal("the API client was not found: is this test reading the right directory?")
	}

	for name, pkg := range packages {
		if pkg.imports[packagePath] {
			t.Errorf("%s imports %s outside its tests", name, packagePath)
		}

		if name == packagePath || !pkg.hasTests || pkg.testImports[packagePath] {
			continue
		}

		if reachesHTTP(packages, pkg.imports, map[string]bool{}) || reachesHTTP(packages, pkg.testImports, map[string]bool{}) {
			t.Errorf("the tests of %s can make HTTP requests: add an offline_test.go with import _ %q", name, packagePath)
		}
	}
}

func parsePackages(t *testing.T, root string) map[string]*sourcePackage {
	t.Helper()

	packages := map[string]*sourcePackage{}

	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if file != root && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") {
			return nil
		}

		relative, err := filepath.Rel(root, filepath.Dir(file))
		if err != nil {
			return err
		}

		source, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}

		name := path.Join(modulePath, filepath.ToSlash(relative))
		pkg := packages[name]
		if pkg == nil {
			pkg = &sourcePackage{imports: map[string]bool{}, testImports: map[string]bool{}}
			packages[name] = pkg
		}

		imports := pkg.imports
		if strings.HasSuffix(file, "_test.go") {
			imports, pkg.hasTests = pkg.testImports, true
		}

		for _, spec := range source.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			imports[imported] = true
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return packages
}

func reachesHTTP(packages map[string]*sourcePackage, imports, seen map[string]bool) bool {
	if imports["net/http"] {
		return true
	}

	for imported := range imports {
		if pkg := packages[imported]; pkg != nil && !seen[imported] {
			seen[imported] = true
			if reachesHTTP(packages, pkg.imports, seen) {
				return true
			}
		}
	}

	return false
}
