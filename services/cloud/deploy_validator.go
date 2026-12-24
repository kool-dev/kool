package cloud

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/agnivade/levenshtein"
	yaml "gopkg.in/yaml.v2"
	yaml3 "gopkg.in/yaml.v3"
)

const (
	// ConfigReferenceURL is the kool.cloud.yml reference, for people
	ConfigReferenceURL = "https://kool.dev/docs/kool-cloud/kool-cloud-yml-reference"

	// DeploySkillURL is the kool-cloud-deploy skill, which kool agents install
	// puts where coding agents read it: how to write kool.cloud.yml, the
	// production Dockerfile and .dockerignore, and deploy headless
	DeploySkillURL = "https://kool.dev/skills/kool-cloud-deploy/SKILL.md"
)

// KoolDeployFile holds the config (meta + cloud) for a deploy
type DeployConfig struct {
	// the information about the folder/file parsed
	Meta struct {
		WorkingDir string
		Filename   string
	}

	Cloud *CloudConfig

	// ComposeFiles are the docker-compose files kool cloud deploy sends with
	// kool.cloud.yml (COMPOSE_FILE), relative to Meta.WorkingDir or
	// absolute; none means docker-compose.yml
	ComposeFiles []string

	// UsesBuild is set when the deploy runs the images of a build made
	// before (--use-build): nothing is built for it
	UsesBuild bool

	// Warnings found reading the file locally, before any network call; the
	// file still deploys, Kool.dev Cloud validates it fully
	Warnings []string

	// Watch is the file's watch block: Kool Watch checks the environment
	// once it deploys. nil when the file has none (or `watch: false`).
	Watch *WatchConfig

	// WatchErr lists what is wrong with the watch block; ValidateConfig
	// refuses the deploy with it, before anything is built
	WatchErr error
}

func (c *DeployConfig) GetEnvFiles() []string {
	files := make(map[string]bool)

	for _, srv := range c.Cloud.Services {
		if srv.Env != nil {
			if env, ok := srv.Env.(map[interface{}]interface{}); ok {
				if envFile, okSrc := env["source"].(string); okSrc {
					files[envFile] = true
				}
			}
		}

		if srv.Environment != nil {
			if envFile, ok := srv.Environment.(string); ok {
				files[envFile] = true
			}
		}
	}

	envs := make([]string, 0, len(files))

	for envFile := range files {
		envs = append(envs, filepath.Join(c.Meta.WorkingDir, envFile))
	}

	return envs
}

// CloudConfig is the configuration for a deploy parsed from kool.cloud.yml
type CloudConfig struct {
	// version of the Kool.dev Cloud config file
	Version string `yaml:"version"`

	// services is a map of services to deploy
	Services map[string]*DeployConfigService `yaml:"services"`
}

// DeployConfigService is the configuration for a service to deploy
type DeployConfigService struct {
	Image  *string      `yaml:"image,omitempty"`
	Build  *interface{} `yaml:"build,omitempty"`
	Expose *int         `yaml:"expose,omitempty"`

	// ImageFrom runs the image another service builds or names. Read it
	// with ImageFromService: any YAML value parses, and Kool.dev Cloud is
	// the one to refuse a wrong one.
	ImageFrom interface{} `yaml:"imageFrom,omitempty"`
	// NodeSelector pins the service's pods to nodes with these labels.
	// Read it with NodeSelectorLabel: any YAML value parses, and one that is
	// not a map ("", [], false) is no selector, as Kool.dev Cloud reads it.
	NodeSelector interface{} `yaml:"nodeSelector,omitempty"`

	Public      interface{} `yaml:"public,omitempty"`
	Environment interface{} `yaml:"environment"`
	Env         interface{} `yaml:"env"`

	// Deploy false leaves the service out of the deploy
	Deploy interface{} `yaml:"deploy,omitempty"`
	// Cloud makes the service a managed database, which runs no image
	Cloud interface{} `yaml:"cloud,omitempty"`
}

// ImageFromService is the service whose image this one runs, as named by
// imageFrom; "" when there is none, or imageFrom is not a name
func (s *DeployConfigService) ImageFromService() string {
	name, _ := s.ImageFrom.(string)
	return name
}

// NodeSelectorLabel is the value the service's nodeSelector requires for
// label; "" when it requires none, or nodeSelector is not a map
func (s *DeployConfigService) NodeSelectorLabel(label string) string {
	var value interface{}

	switch selector := s.NodeSelector.(type) {
	case map[interface{}]interface{}:
		value = selector[label]
	case map[string]interface{}:
		value = selector[label]
	}

	if value == nil {
		return ""
	}

	return fmt.Sprint(value)
}

// DeployConfigBuild is the configuration for a service to be built
type DeployConfigBuild struct {
	Context    *string                 `yaml:"context,omitempty"`
	Dockerfile *string                 `yaml:"dockerfile,omitempty"`
	Args       *map[string]interface{} `yaml:"args,omitempty"`
}

func ParseCloudConfig(workingDir string, koolDeployFile string) (deployConfig *DeployConfig, err error) {
	var (
		path    = filepath.Join(workingDir, koolDeployFile)
		content []byte
	)

	if _, err = os.Stat(path); err != nil {
		// fallback to legacy naming convetion
		path = filepath.Join(workingDir, "kool.deploy.yml")

		if _, err = os.Stat(path); err != nil {
			err = fmt.Errorf("could not find required file '%s' on current working directory: %v\nWrite it by hand (reference: %s; for coding agents: %s), or run kool cloud setup (with --yes when there is no terminal)", koolDeployFile, err, ConfigReferenceURL, DeploySkillURL)
			return
		}
	}

	if content, err = os.ReadFile(path); err != nil {
		return
	}

	deployConfig = &DeployConfig{
		Cloud: &CloudConfig{},
	}

	deployConfig.Meta.WorkingDir = workingDir
	deployConfig.Meta.Filename = koolDeployFile

	if err = yaml.Unmarshal(content, deployConfig.Cloud); err != nil {
		err = fmt.Errorf("%s: %v", filepath.Base(path), err)
		return
	}

	deployConfig.Warnings = PrecheckCloudConfig(filepath.Base(path), content)
	deployConfig.Watch, deployConfig.WatchErr = ParseWatchConfig(filepath.Base(path), content)
	return
}

// cloudConfigTopLevelKeys are the top-level keys of kool.cloud.yml
var cloudConfigTopLevelKeys = []string{"services", "version", "watch"}

// PrecheckCloudConfig finds, without any network call, top-level keys of
// kool.cloud.yml that nothing reads, such as a misspelled `services`. They
// are warnings only: the file is fully validated by Kool.dev Cloud before
// anything is built, with the environment's variables at hand.
func PrecheckCloudConfig(filename string, content []byte) (warnings []string) {
	var doc yaml3.Node

	if err := yaml3.Unmarshal(content, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml3.MappingNode {
		return
	}

	root := doc.Content[0]
	hasServices := false

	for i := 0; i+1 < len(root.Content); i += 2 {
		key := root.Content[i]

		if key.Value == "services" {
			hasServices = true
			continue
		}

		// a YAML merge key: the merged mappings' keys count as written here
		if key.Tag == "!!merge" || key.Value == "<<" {
			for _, merged := range mergedKeys(root.Content[i+1]) {
				if merged == "services" {
					hasServices = true
				}
			}
			continue
		}

		if key.Value == "version" || key.Value == "watch" || strings.HasPrefix(key.Value, "x-") {
			continue
		}

		warning := fmt.Sprintf("%s:%d:%d: `%s` is not a %s key and is ignored", filename, key.Line, key.Column, key.Value, filename)

		if suggestion := closestKey(key.Value, cloudConfigTopLevelKeys); suggestion != "" {
			warning += fmt.Sprintf("; did you mean `%s`?", suggestion)
		}

		warnings = append(warnings, warning)
	}

	if !hasServices {
		warnings = append(warnings, fmt.Sprintf("%s has no top-level `services` key", filename))
	}

	return
}

// mergedKeys are the keys a YAML merge (`<<: *anchor` or `<<: [*a, *b]`)
// brings into a mapping
func mergedKeys(value *yaml3.Node) (keys []string) {
	if value == nil {
		return
	}

	switch value.Kind {
	case yaml3.AliasNode:
		return mergedKeys(value.Alias)
	case yaml3.SequenceNode:
		for _, item := range value.Content {
			keys = append(keys, mergedKeys(item)...)
		}
	case yaml3.MappingNode:
		for i := 0; i+1 < len(value.Content); i += 2 {
			keys = append(keys, value.Content[i].Value)
		}
	}

	return
}

// closestKey is the known key a typo most likely meant, or empty
func closestKey(given string, known []string) (closest string) {
	best := -1
	needle := strings.ToLower(given)

	for _, key := range known {
		distance := levenshtein.ComputeDistance(needle, strings.ToLower(key))

		if best == -1 || distance < best {
			best, closest = distance, key
		}
	}

	threshold := 3
	if len(needle) <= 4 {
		threshold = 1
	} else if len(needle) <= 8 {
		threshold = 2
	}

	if best > threshold {
		closest = ""
	}

	return
}

func ValidateConfig(deployConfig *DeployConfig) (err error) {
	// the watch block is checked here, with the rest of the file, so a
	// mistake in it stops the deploy before anything is built
	if deployConfig.WatchErr != nil {
		return deployConfig.WatchErr
	}

	for service, config := range deployConfig.Cloud.Services {
		// validates build file exists if defined
		if config != nil && config.Build != nil {
			// we got something to build! check if it's a string
			if buildStr, buildIsString := (*config.Build).(string); buildIsString {
				// check if file exists
				var buildStat os.FileInfo
				if buildStat, err = os.Stat(filepath.Join(deployConfig.Meta.WorkingDir, buildStr)); err != nil {
					err = fmt.Errorf("service '%s' defines a build directory ('%s') that does not exist (%v)", service, buildStr, err)
					return
				}

				if !buildStat.IsDir() {
					err = fmt.Errorf("service '%s' build entry '%s' is not a directory (check v3 upgrade guide)", service, buildStr)
					return
				}
			}
		}

		// validates only one service can be public, and it must define a port to be exposed
		if config != nil && config.Public != nil {
			// being public, it must define the `expose` entry as well
			if config.Expose == nil {
				err = fmt.Errorf("service (%s) is public, but it does not define the `expose` entry", service)
				return
			}
		}
	}

	return checkServiceImages(deployConfig)
}

// composeBaseFiles are the files Kool.dev Cloud merges kool.cloud.yml over:
// the first of them that the deploy sends
var composeBaseFiles = []string{"docker-compose.yml", "kool.services.yml"}

// readComposeServices are the services of the file kool.cloud.yml is merged
// over, as Kool.dev Cloud reads it from what the deploy sends; ok is false
// when that file is there but can't be read, and nothing can be told about
// what it defines
func readComposeServices(workingDir string, sent []string) (services map[string]map[string]interface{}, ok bool) {
	services = map[string]map[string]interface{}{}

	if len(sent) == 0 {
		sent = []string{"docker-compose.yml"}
	}
	isSent := map[string]bool{}
	for _, file := range sent {
		if filepath.IsAbs(file) {
			rel, err := filepath.Rel(workingDir, file)
			if err != nil {
				continue
			}
			file = rel
		}
		isSent[filepath.ToSlash(filepath.Clean(file))] = true
	}

	for _, name := range composeBaseFiles {
		if !isSent[name] {
			continue
		}

		content, err := os.ReadFile(filepath.Join(workingDir, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, false
		}

		var doc struct {
			Services map[string]map[string]interface{} `yaml:"services"`
		}
		if err = yaml3.Unmarshal(content, &doc); err != nil {
			return nil, false
		}

		for service, config := range doc.Services {
			if config == nil {
				config = map[string]interface{}{}
			}
			services[service] = config
		}
		return services, true
	}

	return services, true
}

// isSet tells whether a build or image value says anything
func isSet(value interface{}) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case map[string]interface{}:
		return len(v) > 0
	case map[interface{}]interface{}:
		return len(v) > 0
	}
	return true
}

// isCloudDatabase tells whether a service's cloud key makes it a managed
// database, which runs no image of its own
func isCloudDatabase(cloud interface{}) bool {
	switch c := cloud.(type) {
	case bool:
		return c
	case map[string]interface{}:
		return isSet(c["type"])
	case map[interface{}]interface{}:
		return isSet(c["type"])
	}
	return false
}

// composeBuildHint is the build key to copy into kool.cloud.yml for a
// docker-compose build, in the form kool.cloud.yml takes
func composeBuildHint(build interface{}) string {
	converted, _, _, err := ComposeBuild(build)
	if err != nil {
		return "build: ."
	}
	if folder, isString := converted.(string); isString {
		return "build: " + folder
	}

	out, err := yaml3.Marshal(map[string]interface{}{"build": converted})
	if err != nil {
		return "build: ."
	}

	var node yaml3.Node
	if yaml3.Unmarshal(out, &node) == nil && len(node.Content) > 0 {
		setFlowStyle(&node)
		if flow, flowErr := yaml3.Marshal(node.Content[0]); flowErr == nil {
			return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(string(flow)), "{"), "}")
		}
	}
	return "build: ."
}

func setFlowStyle(node *yaml3.Node) {
	node.Style |= yaml3.FlowStyle
	for _, child := range node.Content {
		setFlowStyle(child)
	}
}

// checkServiceImages refuses, before anything is built or sent, a deployed
// service with nothing to run. Kool.dev Cloud reads kool.cloud.yml merged
// over docker-compose.yml, while kool cloud deploy builds only the services
// whose build is in kool.cloud.yml: a build only docker-compose.yml has
// passes Kool.dev Cloud's own check, nothing is built for it, and the deploy
// fails minutes later pulling an image nobody pushed.
func checkServiceImages(deployConfig *DeployConfig) error {
	compose, readable := readComposeServices(deployConfig.Meta.WorkingDir, deployConfig.ComposeFiles)
	if !readable {
		// Kool.dev Cloud reports the broken file itself
		return nil
	}

	file := deployConfig.Meta.Filename
	if file == "" {
		file = "kool.cloud.yml"
	}

	names := map[string]bool{}
	for name := range deployConfig.Cloud.Services {
		names[name] = true
	}
	for name := range compose {
		names[name] = true
	}

	var problems []string
	for _, name := range sortedKeys(names) {
		own := deployConfig.Cloud.Services[name]
		base := compose[name]

		deploy, cloud, imageFrom := base["deploy"], base["cloud"], base["imageFrom"]
		if own != nil {
			if own.ImageFrom != nil {
				imageFrom = own.ImageFrom
			}
			if own.Deploy != nil {
				deploy = own.Deploy
			}
			if own.Cloud != nil {
				cloud = own.Cloud
			}
		}
		if deploy == false || isCloudDatabase(cloud) {
			continue
		}

		if imageFrom != nil {
			// Kool.dev Cloud checks the service it names
			continue
		}

		var ownBuild, ownImage bool
		if own != nil {
			ownBuild = own.Build != nil && isSet(*own.Build)
			ownImage = own.Image != nil && isSet(*own.Image)
		}

		switch {
		case ownBuild:
			// kool cloud deploy builds it
		case deployConfig.UsesBuild && isSet(base["build"]):
			// the build's images are deployed: Kool.dev Cloud checks the
			// build holds one for it
		case isSet(base["build"]):
			// merged, docker-compose.yml's build takes precedence over any
			// image, and Kool.dev Cloud waits for an image built for it
			reason := fmt.Sprintf("%s has no `build` for it", file)
			if ownImage {
				reason = fmt.Sprintf("%s only sets `image`, and Kool.dev Cloud merges %s over docker-compose.yml, where a build takes precedence over an image", file, file)
			}
			problems = append(problems, fmt.Sprintf("service '%s' builds its image in docker-compose.yml, but %s, and kool cloud deploy builds only what %s says: nothing would be built, and the deploy would fail pulling an image that was never pushed. Add `%s` to services.%s in %s (or `deploy: false` to leave it out)", name, reason, file, composeBuildHint(base["build"]), name, file))
		case ownImage, isSet(base["image"]):
			// Kool.dev Cloud runs that image
		default:
			problems = append(problems, fmt.Sprintf("service '%s' has no `build` or `image`, so there is nothing to run. Add `build: .` to services.%s in %s to build the project's Dockerfile, or `image: <name>:<tag>` to run a published image (or `deploy: false` to leave it out)", name, name, file))
		}
	}

	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
