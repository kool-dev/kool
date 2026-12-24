package cloud

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseWatchConfig(t *testing.T) {
	cases := []struct {
		name    string
		yml     string
		payload map[string]any // nil: no block
		errs    []string       // each must be in the error
	}{
		{name: "no block", yml: "services:\n  app:\n    image: nginx\n"},
		{name: "false is no block", yml: "watch: false\n"},
		{name: "true is every default", yml: "watch: true\n", payload: map[string]any{}},
		{
			name: "every setting",
			yml: "watch:\n  path: /health\n  expect: [200, 301]\n  contains: \"ok\"\n  not_contains: error\n" +
				"  slow_ms: 1500\n  alert_delay_minutes: 2\n  dns: [a, MX, TXT, A]\n",
			payload: map[string]any{
				"path": "/health", "expected": []int{200, 301}, "contains": "ok", "not_contains": "error",
				"slow_ms": 1500, "alert_delay_minutes": 2, "dns": []string{"A", "MX", "TXT"},
			},
		},
		{name: "one status code", yml: "watch:\n  expect: 204\n", payload: map[string]any{"expected": []int{204}}},
		{name: "range edges", yml: "watch:\n  slow_ms: 100\n  alert_delay_minutes: 0\n", payload: map[string]any{"slow_ms": 100, "alert_delay_minutes": 0}},
		{name: "yaml merge", yml: "x-watch: &w\n  path: /up\nwatch:\n  <<: *w\n  slow_ms: 30000\n", payload: map[string]any{"path": "/up", "slow_ms": 30000}},
		{name: "alias", yml: "x-watch: &w\n  path: /up\nwatch: *w\n", payload: map[string]any{"path": "/up"}},

		{name: "a merge of itself", yml: "watch: &w\n  <<: *w\n  path: /up\n", errs: []string{"kool.cloud.yml:2:3:", "`watch` merges itself"}},
		{name: "the same mapping merged twice", yml: "x-w: &w\n  path: /up\nwatch:\n  <<: [*w, *w]\n", payload: map[string]any{"path": "/up"}},
		{name: "empty block", yml: "watch:\n", errs: []string{"kool.cloud.yml:1:1:", "`watch` is empty", "watch: true"}},
		{name: "a string", yml: "watch: yes\n", errs: []string{"must be true or a map", `"yes"`}},
		{name: "a list", yml: "watch: [path]\n", errs: []string{"must be true or a map"}},
		{name: "unknown key with a hint", yml: "watch:\n  slow_msec: 900\n", errs: []string{"kool.cloud.yml:2:3:", "`slow_msec` is not a watch setting; did you mean `slow_ms`?"}},
		{name: "unknown key without a hint", yml: "watch:\n  interval: 30\n", errs: []string{"`interval` is not a watch setting (they are: path, expect"}},
		{name: "expected is the API's name, not the file's", yml: "watch:\n  expected: 200\n", errs: []string{"did you mean `expect`?"}},
		{name: "path without slash", yml: "watch:\n  path: health\n", errs: []string{"watch.path must start with /"}},
		{name: "path with a space", yml: "watch:\n  path: /a b\n", errs: []string{"watch.path must start with /"}},
		{name: "path not a text", yml: "watch:\n  path: 200\n", errs: []string{"watch.path must be a text"}},
		{name: "expect out of range", yml: "watch:\n  expect: [200, 99, 600]\n", errs: []string{`got "99"`, `got "600"`}},
		{name: "expect as text", yml: "watch:\n  expect: \"200\"\n", errs: []string{"watch.expect takes HTTP status codes"}},
		{name: "expect empty", yml: "watch:\n  expect: []\n", errs: []string{"watch.expect is an empty list"}},
		{name: "expect too many", yml: "watch:\n  expect: [200,201,202,203,204,205,206,207,208,226,300,301,302,303,304,305,307,308,400,401,403]\n", errs: []string{"more than 20"}},
		{name: "upper range edges", yml: "watch:\n  slow_ms: 30000\n  alert_delay_minutes: 60\n", payload: map[string]any{"slow_ms": 30000, "alert_delay_minutes": 60}},
		{name: "slow_ms too high", yml: "watch:\n  slow_ms: 30001\n", errs: []string{"watch.slow_ms must be a whole number from 100 to 30000; got \"30001\""}},
		{name: "alert delay negative", yml: "watch:\n  alert_delay_minutes: -1\n", errs: []string{"watch.alert_delay_minutes must be a whole number from 0 to 60; got \"-1\""}},
		{name: "slow_ms too low", yml: "watch:\n  slow_ms: 50\n", errs: []string{"watch.slow_ms must be a whole number from 100 to 30000; got \"50\""}},
		{name: "slow_ms not a number", yml: "watch:\n  slow_ms: fast\n", errs: []string{"watch.slow_ms must be a whole number"}},
		{name: "slow_ms a float", yml: "watch:\n  slow_ms: 1.5\n", errs: []string{"watch.slow_ms must be a whole number"}},
		{name: "alert delay too long", yml: "watch:\n  alert_delay_minutes: 61\n", errs: []string{"from 0 to 60"}},
		{name: "contains empty", yml: "watch:\n  contains: \"\"\n", errs: []string{"watch.contains is empty"}},
		{name: "not_contains a number", yml: "watch:\n  not_contains: 500\n", errs: []string{"watch.not_contains must be a text; quote it"}},
		{name: "dns unknown type", yml: "watch:\n  dns: [A, SRV]\n", errs: []string{`"SRV" is not a DNS record type`, "A, AAAA, CNAME, MX, NS, TXT, CAA"}},
		{name: "dns not a list", yml: "watch:\n  dns: A\n", errs: []string{"watch.dns must be a list", "dns: [A, MX]"}},
		{name: "dns empty", yml: "watch:\n  dns: []\n", errs: []string{"watch.dns is an empty list"}},
		{name: "every problem at once", yml: "watch:\n  path: x\n  slow_ms: 5\n  colour: red\n", errs: []string{"kool.cloud.yml:2:9", "kool.cloud.yml:3:12", "kool.cloud.yml:4:3"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			watch, err := ParseWatchConfig("kool.cloud.yml", []byte(tc.yml))

			if len(tc.errs) > 0 {
				if err == nil {
					t.Fatalf("expected an error, got %+v", watch)
				}
				for _, want := range tc.errs {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("expected %q in the error:\n%v", want, err)
					}
				}
				if !strings.Contains(err.Error(), ConfigReferenceURL+"#watch") {
					t.Errorf("expected the reference link in the error:\n%v", err)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if tc.payload == nil {
				if watch != nil {
					t.Fatalf("expected no block, got %+v", watch)
				}
				return
			}

			if watch == nil {
				t.Fatal("expected a block")
			}
			if got := watch.Payload(); !reflect.DeepEqual(got, tc.payload) {
				t.Errorf("unexpected payload:\n got %#v\nwant %#v", got, tc.payload)
			}
		})
	}
}

func TestParseWatchConfigIgnoresWhatIsNotYAML(t *testing.T) {
	for _, content := range []string{"", "[1, 2]", "services: [\n"} {
		if watch, err := ParseWatchConfig("kool.cloud.yml", []byte(content)); watch != nil || err != nil {
			t.Errorf("%q: expected nothing, got %+v, %v", content, watch, err)
		}
	}
}

func TestValidateConfigRefusesABadWatchBlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte("services:\n  app:\n    image: nginx\n    expose: 80\n    public: true\nwatch:\n  dns: [SRV]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseCloudConfig(dir, "kool.cloud.yml")
	if err != nil {
		t.Fatalf("parsing must not fail on the watch block: %v", err)
	}

	if err = ValidateConfig(config); err == nil || !strings.Contains(err.Error(), "kool.cloud.yml:7:9") {
		t.Errorf("expected the watch block refused with its line, got %v", err)
	}
}

func TestParseCloudConfigReadsTheWatchBlock(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte("services:\n  app:\n    image: nginx\nwatch:\n  path: /health\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	config, err := ParseCloudConfig(dir, "kool.cloud.yml")
	if err != nil {
		t.Fatal(err)
	}

	if config.Watch == nil || config.Watch.Path == nil || *config.Watch.Path != "/health" {
		t.Errorf("expected the watch block read, got %+v", config.Watch)
	}

	if err = ValidateConfig(config); err != nil {
		t.Errorf("unexpected error: %v", err)
	}

	for _, warning := range config.Warnings {
		if strings.Contains(warning, "watch") {
			t.Errorf("watch is a kool.cloud.yml key, got the warning %q", warning)
		}
	}
}

func TestPrecheckSuggestsWatch(t *testing.T) {
	warnings := PrecheckCloudConfig("kool.cloud.yml", []byte("services: {}\nwatchh: true\n"))

	if len(warnings) != 1 || !strings.Contains(warnings[0], "did you mean `watch`?") {
		t.Errorf("expected the watch suggestion, got %v", warnings)
	}
}
