package cloud

import (
	"fmt"
	"os"
	"path/filepath"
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

	// Warnings found reading the file locally, before any network call; the
	// file still deploys, Kool.dev Cloud validates it fully
	Warnings []string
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
	return
}

// cloudConfigTopLevelKeys are the top-level keys of kool.cloud.yml
var cloudConfigTopLevelKeys = []string{"services", "version"}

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

		if key.Value == "version" || strings.HasPrefix(key.Value, "x-") {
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
	for service, config := range deployConfig.Cloud.Services {
		// validates build file exists if defined
		if config.Build != nil {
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
		if config.Public != nil {
			// being public, it must define the `expose` entry as well
			if config.Expose == nil {
				err = fmt.Errorf("service (%s) is public, but it does not define the `expose` entry", service)
				return
			}
		}
	}

	return
}
