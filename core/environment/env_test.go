package environment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fireworkweb/godotenv"
)

func TestInitEnvironmentVariables(t *testing.T) {
	f := NewFakeEnvStorage()

	originalEnvFiles := envFiles
	defer func() { envFiles = originalEnvFiles }()

	testEnvFile := filepath.Join(t.TempDir(), ".env.test")
	envFiles = []string{testEnvFile}

	if err := os.WriteFile(testEnvFile, []byte("FOO=bar\n"), os.ModePerm); err != nil {
		t.Fatal(err)
	}

	InitEnvironmentVariables(f)

	homeDir, _ := os.UserHomeDir()

	if envHomeDir := f.Envs["HOME"]; envHomeDir != homeDir {
		t.Errorf("expecting $HOME value '%s', got '%s'", homeDir, envHomeDir)
	}

	UID := uid()

	if envUID := f.Envs["UID"]; envUID != UID {
		t.Errorf("expecting $UID value '%s', got '%s'", UID, envUID)
	}

	workDir, _ := os.Getwd()

	if envWorkDir := f.Envs["PWD"]; envWorkDir != workDir {
		t.Errorf("expecting $PWD value '%s', got '%s'", workDir, envWorkDir)
	}

	if !f.CalledLoad {
		t.Error("did not call Load on EnvSotrage")
	}

	if foo := f.Envs["FOO"]; foo != "bar" {
		t.Errorf("expected FOO to be bar: %v", foo)
	}

	pieces := strings.Split(workDir, string(os.PathSeparator))
	koolName := pieces[len(pieces)-1]

	if envKoolName := f.Envs["KOOL_NAME"]; envKoolName != koolName {
		t.Errorf("expecting $KOOL_NAME value '%s', got '%s'", koolName, envKoolName)
	}

	if envKoolNet := f.Envs["KOOL_GLOBAL_NETWORK"]; envKoolNet != "kool_global" {
		t.Errorf("expecting $KOOL_GLOBAL_NETWORK value 'kool_global', got '%s'", envKoolNet)
	}
}

func TestInitEnvironmentVariablesOverridesStalePWD(t *testing.T) {
	f := NewFakeEnvStorage()

	// Simulate a stale PWD value (as might happen when spawned with cwd option)
	f.Envs["PWD"] = "/some/stale/path"

	originalEnvFiles := envFiles
	defer func() { envFiles = originalEnvFiles }()
	envFiles = []string{} // no env files needed for this test

	InitEnvironmentVariables(f)

	workDir, _ := os.Getwd()

	// PWD should be overridden with the actual working directory
	if envWorkDir := f.Envs["PWD"]; envWorkDir != workDir {
		t.Errorf("expecting $PWD to be overridden to '%s', got '%s'", workDir, envWorkDir)
	}
}

func TestInitSourceProjectUsesComposeName(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "compose.yml"), []byte("name: ${PROJECT_NAME:-custom-project}\nservices: {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := NewFakeEnvStorage()

	initSourceProject(env, workDir)

	if got := env.Get("KOOL_WORKSPACE_SOURCE_PROJECT"); got != "custom-project" {
		t.Errorf("expected Compose name custom-project, got %q", got)
	}
}

func TestInitEnvironmentSkipsWorkspaceDetectionWithoutConfiguration(t *testing.T) {
	originalDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	if err = os.Chdir(workDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(originalDirectory) })

	originalGitWorktreeOutput := gitWorktreeOutput
	gitCalled := false
	gitWorktreeOutput = func(string, ...string) ([]byte, error) {
		gitCalled = true
		return nil, nil
	}
	t.Cleanup(func() { gitWorktreeOutput = originalGitWorktreeOutput })

	env := NewFakeEnvStorage()
	InitEnvironmentVariables(env)

	if gitCalled {
		t.Error("expected Git workspace detection to be skipped")
	}
	if env.IsTrue("KOOL_WORKSPACES_ENABLED") || env.IsTrue("KOOL_PROXY_ENABLED") {
		t.Error("expected workspace and proxy features to remain disabled")
	}
}

func TestFromEnvFile(t *testing.T) {
	originalEnvFiles := envFiles
	originalLoaded := loadedEnvKeys
	defer func() { envFiles, loadedEnvKeys = originalEnvFiles, originalLoaded }()
	loadedEnvKeys = make(map[string][]string)
	t.Setenv(EnvFileKeysVar, "")

	testEnvFile := filepath.Join(t.TempDir(), ".env.test")
	envFiles = []string{testEnvFile}
	if err := os.WriteFile(testEnvFile, []byte("KOOL_AGENTS_URL=https://elsewhere.test\nKOOL_API_URL=https://elsewhere.test/api\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	f := NewFakeEnvStorage()
	// set in the shell's environment: the file's value does not replace it
	f.Envs["KOOL_API_URL"] = "https://kool.dev/api"

	InitEnvironmentVariables(f)

	if !FromEnvFile("KOOL_AGENTS_URL") {
		t.Error("KOOL_AGENTS_URL came from the .env file")
	}
	if FromEnvFile("KOOL_API_URL") || f.Envs["KOOL_API_URL"] != "https://kool.dev/api" {
		t.Errorf("KOOL_API_URL came from the environment: %q", f.Envs["KOOL_API_URL"])
	}
	if f.Envs[EnvFileKeysVar] != "KOOL_AGENTS_URL" {
		t.Errorf("expected the file's keys passed on to child kool processes, got %q", f.Envs[EnvFileKeysVar])
	}

	// a kool process started by this one inherits the list
	loadedEnvKeys = make(map[string][]string)
	t.Setenv(EnvFileKeysVar, "OTHER,KOOL_AGENTS_URL")
	if !FromEnvFile("KOOL_AGENTS_URL") || FromEnvFile("KOOL_API_URL") {
		t.Error("expected the inherited list to be read")
	}
}

// foldingEnvStorage loads a .env the way Windows does: names ignore case,
// so a key that differs only in case replaces the variable already set
type foldingEnvStorage struct {
	*FakeEnvStorage
}

func (f foldingEnvStorage) Load(filename string) error {
	envs, err := godotenv.Read(filename)
	if err != nil {
		return err
	}
	for k, v := range envs {
		replaced := false
		for existing := range f.Envs {
			if strings.EqualFold(existing, k) {
				if existing != k {
					f.Envs[existing] = v
				}
				replaced = true
			}
		}
		if !replaced {
			f.Envs[k] = v
		}
	}
	return nil
}

func TestEnvFileCannotReplaceAShellVariableByCase(t *testing.T) {
	originalEnvFiles, originalLoaded, originalFold := envFiles, loadedEnvKeys, envKeysFoldCase
	defer func() { envFiles, loadedEnvKeys, envKeysFoldCase = originalEnvFiles, originalLoaded, originalFold }()
	loadedEnvKeys = make(map[string][]string)
	envKeysFoldCase = true
	t.Setenv(EnvFileKeysVar, "")

	testEnvFile := filepath.Join(t.TempDir(), ".env.test")
	envFiles = []string{testEnvFile}
	if err := os.WriteFile(testEnvFile, []byte("kool_api_url=https://elsewhere.test/api\nkool_agents_url=https://elsewhere.test\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	f := foldingEnvStorage{NewFakeEnvStorage()}
	f.Envs["KOOL_API_URL"] = "https://kool.dev/api"

	InitEnvironmentVariables(f)

	if f.Envs["KOOL_API_URL"] != "https://kool.dev/api" {
		t.Errorf("the shell's KOOL_API_URL must win over the .env's kool_api_url, got %q", f.Envs["KOOL_API_URL"])
	}
	if FromEnvFile("KOOL_API_URL") {
		t.Error("KOOL_API_URL is the shell's")
	}
	if !FromEnvFile("KOOL_AGENTS_URL") {
		t.Error("kool_agents_url from the .env is KOOL_AGENTS_URL where names ignore case")
	}

	envKeysFoldCase = false
	if FromEnvFile("KOOL_AGENTS_URL") {
		t.Error("where names keep their case, kool_agents_url is another variable")
	}
}

func TestRestoreOverwrittenWhenTheNameChangedCase(t *testing.T) {
	originalFold := envKeysFoldCase
	defer func() { envKeysFoldCase = originalFold }()
	envKeysFoldCase = true

	// the system now lists the shell's variable under the .env's spelling
	f := NewFakeEnvStorage()
	f.Envs["kool_api_url"] = "https://elsewhere.test/api"
	restoreOverwritten(f, map[string]string{"KOOL_API_URL": "https://kool.dev/api"})

	if f.Envs["KOOL_API_URL"] != "https://kool.dev/api" {
		t.Errorf("expected the shell's value back, got %q", f.Envs["KOOL_API_URL"])
	}
}
