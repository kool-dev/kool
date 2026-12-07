package cloud

import (
	"fmt"
	"os"
	"path/filepath"

	yaml "gopkg.in/yaml.v2"
)

// KoolDeployFile holds the config (meta + cloud) for a deploy
type DeployConfig struct {
	// the information about the folder/file parsed
	Meta struct {
		WorkingDir string
		Filename   string
	}

	Cloud *CloudConfig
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
			err = fmt.Errorf("could not find required file '%s' on current working directory: %v", koolDeployFile, err)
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

	err = yaml.Unmarshal(content, deployConfig.Cloud)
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
