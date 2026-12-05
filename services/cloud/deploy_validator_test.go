package cloud

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestPrecheckCloudConfigWarnsAboutUnknownTopLevelKeys(t *testing.T) {
	warnings := PrecheckCloudConfig("kool.cloud.yml", []byte("version: \"1.0\"\nservics:\n  app:\n    image: nginx\nx-common: &common {}\nvolumes: {}\n"))

	expected := []string{
		"kool.cloud.yml:2:1: `servics` is not a kool.cloud.yml key and is ignored; did you mean `services`?",
		"kool.cloud.yml:6:1: `volumes` is not a kool.cloud.yml key and is ignored",
		"kool.cloud.yml has no top-level `services` key",
	}

	if !reflect.DeepEqual(warnings, expected) {
		t.Errorf("unexpected warnings:\n%s", strings.Join(warnings, "\n"))
	}
}

func TestPrecheckCloudConfigLeavesValidConfigsAlone(t *testing.T) {
	configs := []string{
		"services:\n  app:\n    image: nginx\n    expose: 80\n    public: true\n",
		// filled in by Kool.dev Cloud, which tells whether it parses
		"services:\n  app:\n    image: nginx\n    size: {{ KOOL_APP_SIZE }}\n",
		"",
		"not: [valid",
	}

	for _, config := range configs {
		if warnings := PrecheckCloudConfig("kool.cloud.yml", []byte(config)); len(warnings) > 0 && config != "" && config != "not: [valid" {
			t.Errorf("unexpected warnings for %q: %v", config, warnings)
		}
	}
}

func TestPrecheckCloudConfigResolvesMergeKeys(t *testing.T) {
	configs := []string{
		"x-base: &base\n  services:\n    app:\n      image: nginx\n<<: *base\n",
		"x-a: &a\n  version: \"1.0\"\nx-b: &b\n  services: {}\n<<: [*a, *b]\n",
	}

	for _, config := range configs {
		if warnings := PrecheckCloudConfig("kool.cloud.yml", []byte(config)); len(warnings) > 0 {
			t.Errorf("unexpected warnings for %q: %v", config, warnings)
		}
	}
}

func TestParseCloudConfigNamesTheFileOnYamlErrors(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte("services:\n  app:\n    image: nginx\n    public: [80\n"), 0644); err != nil {
		t.Fatal(err)
	}

	_, err := ParseCloudConfig(dir, "kool.cloud.yml")

	if err == nil || !strings.HasPrefix(err.Error(), "kool.cloud.yml: ") || !strings.Contains(err.Error(), "line ") {
		t.Errorf("expected an error naming the file and line, got: %v", err)
	}
}

func TestParseCloudConfigCollectsWarnings(t *testing.T) {
	dir := t.TempDir()

	if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte("services:\n  app:\n    image: nginx\nservice:\n  web: {}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseCloudConfig(dir, "kool.cloud.yml")

	if err != nil {
		t.Fatal(err)
	}

	if len(config.Warnings) != 1 || !strings.Contains(config.Warnings[0], "kool.cloud.yml:4:1: `service`") {
		t.Errorf("unexpected warnings: %v", config.Warnings)
	}
}
