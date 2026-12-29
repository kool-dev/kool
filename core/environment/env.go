package environment

import (
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/workspace"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

var envFiles = []string{".env.local", ".env"}
var loadedEnvKeys = make(map[string][]string)

// EnvFileKeysVar lists, for kool processes started from this one (a kool.yml
// script running kool), the variables kool loaded from .env files: they are
// in the child's process environment, but still came from a project file
const EnvFileKeysVar = "KOOL_ENV_FILE_KEYS"

// InitEnvironmentVariables handles the reading of .env files and
// setting up important environment variables necessary for kool
// to operate as expected.
func InitEnvironmentVariables(envStorage EnvStorage) {
	var (
		homeDir, workDir string
		err              error
	)

	homeDir, err = os.UserHomeDir()
	if err != nil {
		log.Fatal("Could not evaluate HOME directory - ", err)
	}
	if envStorage.Get("HOME") == "" {
		envStorage.Set("HOME", homeDir)
	}

	initUid(envStorage)

	// Always use os.Getwd() to determine the working directory rather than
	// trusting the PWD environment variable. PWD may be stale if a parent
	// process spawned kool with a different cwd without updating PWD.
	workDir, err = os.Getwd()
	if err != nil {
		log.Fatal("Could not evaluate working directory - ", err)
	}
	envStorage.Set("PWD", workDir)
	if envStorage.Get("KOOL_WORKSPACE_PROVIDER") == "" && envStorage.Get("KOOL_DIRECTORY_INITIALIZED") == "" {
		envStorage.Set("KOOL_DIRECTORY_INITIALIZED", "true")
		for _, key := range []string{"COMPOSE_FILE", "COMPOSE_PROJECT_NAME", "KOOL_GLOBAL_NETWORK", "KOOL_NAME"} {
			envStorage.Set("KOOL_ORIGINAL_"+key, envStorage.Get(key))
		}
	}
	envDirectory := canonicalDirectory(workDir)
	loadedEnvKeys[envDirectory] = nil

	for _, envFile := range envFiles {
		if _, err = os.Stat(envFile); os.IsNotExist(err) {
			continue
		}

		before := envValues(envStorage.All())
		err = envStorage.Load(envFile)
		if err != nil {
			log.Fatal("Failure loading environment file ", envFile, " error: '", err, "'")
		}
		restoreOverwritten(envStorage, before)
		for key := range envKeySet(envStorage.All()) {
			if _, existed := before[key]; !existed {
				loadedEnvKeys[envDirectory] = append(loadedEnvKeys[envDirectory], key)
			}
		}
	}

	if keys := loadedEnvKeys[envDirectory]; len(keys) > 0 {
		inherited := envStorage.Get(EnvFileKeysVar)
		for _, key := range keys {
			if !slices.Contains(strings.Split(inherited, ","), key) {
				inherited = strings.TrimPrefix(inherited+","+key, ",")
			}
		}
		envStorage.Set(EnvFileKeysVar, inherited)
	}

	config := loadKoolConfig(workDir)
	source, workspaceErr := workspace.Source(envDirectory)
	if workspaceErr != nil {
		envStorage.Set("KOOL_WORKSPACE_ERROR", workspaceErr.Error())
	}
	if config != nil && len(config.Workspaces.Services) > 0 {
		envStorage.Set("KOOL_WORKSPACES_ENABLED", "true")
		if source != "" {
			if envStorage.Get("KOOL_WORKSPACE_PATH") != envDirectory || envStorage.Get("KOOL_WORKSPACE_PROVIDER") != "kool" {
				name := filepath.Base(envDirectory)
				initWorkspaceContext(envStorage, workDir, source, envDirectory, "kool", true, name != workspaceHostName(name))
			}
		} else {
			initRift(envStorage, workDir)
			initGitWorktree(envStorage, workDir)
		}
		InitSourceProject(envStorage, workDir)
	}
	if config != nil && config.Proxy != nil {
		envStorage.Set("KOOL_PROXY_ENABLED", "true")
		InitSourceProject(envStorage, workDir)
		initProxy(envStorage, config)
	}

	// Now that we loaded up the files, we will check for
	// missing variables that we need to fix
	if envStorage.Get("KOOL_NAME") == "" {
		pieces := strings.Split(envStorage.Get("PWD"), string(os.PathSeparator))
		envStorage.Set("KOOL_NAME", pieces[len(pieces)-1])
	}

	if envStorage.Get("KOOL_GLOBAL_NETWORK") == "" {
		envStorage.Set("KOOL_GLOBAL_NETWORK", "kool_global")
	}

	initAsuser(envStorage)
}

// FromEnvFile tells whether key's value came from a .env or .env.local file
// (of any directory kool loaded, or of the kool process that started this
// one) instead of the environment of the shell that runs kool. Variables
// that send kool's requests elsewhere are only trusted from the latter: a
// repository's committed .env must not redirect them.
func FromEnvFile(key string) bool {
	for _, keys := range loadedEnvKeys {
		if containsEnvKey(keys, key, envKeysFoldCase) {
			return true
		}
	}

	return containsEnvKey(strings.Split(os.Getenv(EnvFileKeysVar), ","), key, envKeysFoldCase)
}

// envKeysFoldCase is whether variable names ignore case, as on Windows,
// where a .env's kool_api_url is the shell's KOOL_API_URL
var envKeysFoldCase = runtime.GOOS == "windows"

func containsEnvKey(keys []string, key string, foldCase bool) bool {
	for _, k := range keys {
		if k == key || (foldCase && strings.EqualFold(k, key)) {
			return true
		}
	}
	return false
}

// restoreOverwritten puts back the variables a .env file changed. Loading
// a .env never overrides a variable already set, but the check is by exact
// name: on Windows, kool_api_url in a .env replaces the shell's
// KOOL_API_URL. The shell's value wins there too.
func restoreOverwritten(envStorage EnvStorage, before map[string]string) {
	after := envValues(envStorage.All())
	for key, value := range before {
		if now, ok := after[key]; ok {
			if now != value {
				envStorage.Set(key, value)
			}
			continue
		}

		// the name is listed in the .env's case now: it is the same
		// variable where names ignore case
		if !envKeysFoldCase {
			continue
		}
		for other, now := range after {
			if strings.EqualFold(other, key) && now != value {
				envStorage.Set(key, value)
				break
			}
		}
	}
}

func envValues(entries []string) map[string]string {
	values := make(map[string]string, len(entries))
	for _, entry := range entries {
		// Windows lists per-drive entries such as "=C:=C:\\": no name
		if key, value, _ := strings.Cut(entry, "="); key != "" {
			values[key] = value
		}
	}
	return values
}

// LoadedEnvKeys returns variables introduced from a directory's environment files.
func LoadedEnvKeys(directory string) []string {
	return append([]string(nil), loadedEnvKeys[canonicalDirectory(directory)]...)
}

func canonicalDirectory(directory string) string {
	canonical, err := filepath.EvalSymlinks(directory)
	if err == nil {
		return canonical
	}
	canonical, err = filepath.Abs(directory)
	if err == nil {
		return canonical
	}
	return directory
}

func envKeySet(entries []string) map[string]bool {
	keys := make(map[string]bool, len(entries))
	for _, entry := range entries {
		keys[strings.SplitN(entry, "=", 2)[0]] = true
	}
	return keys
}

// loadKoolConfig decodes the kool config file for the given directory, or
// returns nil when there is none - or when it cannot be decoded, since
// environment setup runs before we have any means of reporting the failure.
func loadKoolConfig(workDir string) *parser.KoolYaml {
	config, err := parser.LoadKoolYaml(workDir)
	if err != nil {
		return nil
	}
	return config
}

// InitSourceProject resolves Compose's project name for project-scoped operations.
func InitSourceProject(envStorage EnvStorage, workDir string) {
	if envStorage.Get("KOOL_WORKSPACE_SOURCE_PROJECT") != "" {
		return
	}
	project := envStorage.Get("COMPOSE_PROJECT_NAME")
	if project == "" {
		project = composeSourceProject(envStorage, workDir)
	}
	if project == "" {
		project = composeProjectName(filepath.Base(workDir))
	}
	envStorage.Set("KOOL_WORKSPACE_SOURCE_PROJECT", project)
}
