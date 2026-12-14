package setup

import (
	"os"
	"path/filepath"
)

const KoolDeployFile string = "kool.cloud.yml"

type CloudSetupParser interface {
	HasDeployConfig() bool
	ConfigFilePath() string
}

type DefaultCloudSetupParser struct {
	pwd string
}

func NewDefaultCloudSetupParser(pwd string) *DefaultCloudSetupParser {
	return &DefaultCloudSetupParser{pwd}
}

func (s *DefaultCloudSetupParser) ConfigFilePath() string {
	return filepath.Join(s.pwd, KoolDeployFile)
}

func (s *DefaultCloudSetupParser) HasDeployConfig() (has bool) {
	// Lstat: a symbolic link, even a broken one, is a config kool keeps
	_, err := os.Lstat(s.ConfigFilePath())

	return err == nil
}
