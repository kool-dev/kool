package commands

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// defaultBuildPlatform is what deploy images are built for when neither the
// user nor Kool.dev Cloud names a platform: what the shared cloud runs.
const defaultBuildPlatform = "linux/amd64"

// platformArchAliases maps the common spellings of a CPU architecture to the
// name Docker and Kubernetes use for it
var platformArchAliases = map[string]string{
	"amd64":   "amd64",
	"x86_64":  "amd64",
	"x86-64":  "amd64",
	"arm64":   "arm64",
	"aarch64": "arm64",
	"arm":     "arm",
	"386":     "386",
	"ppc64le": "ppc64le",
	"s390x":   "s390x",
	"riscv64": "riscv64",
}

// platformVariant matches a CPU variant of an image platform (v6, v7, v8)
var platformVariant = regexp.MustCompile(`^v[0-9]+$`)

// platformArch returns the CPU architecture of an image platform written
// linux/<arch>[/<variant>] (linux/arm64, linux/arm64/v8), or "" when it is
// not one this knows
func platformArch(platform string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(platform)), "/")

	if len(parts) < 2 || len(parts) > 3 || parts[0] != "linux" {
		return ""
	}

	if len(parts) == 3 && !platformVariant.MatchString(parts[2]) {
		return ""
	}

	return platformArchAliases[parts[1]]
}

// buildsImages tells whether any service of the deploy has an image to build
func (d *KoolDeploy) buildsImages() bool {
	if d.cloudConfig == nil || d.cloudConfig.Cloud == nil {
		return false
	}

	for _, svc := range d.cloudConfig.Cloud.Services {
		if svc != nil && svc.Build != nil {
			return true
		}
	}

	return false
}

// validatePlatformFlag checks a --platform value before anything is created
func validatePlatformFlag(platform string) error {
	if platform = strings.TrimSpace(platform); platform != "" && platformArch(platform) == "" {
		return fmt.Errorf("--platform %q is not an image platform Kool.dev Cloud can run; use linux/<arch>, such as linux/amd64 or linux/arm64", platform)
	}

	return nil
}

// resolveBuildPlatform decides the platform deploy images are built for:
//   - the one asked for with --platform, unless the cluster is known not to
//     run it;
//   - otherwise the one Kool.dev Cloud returns for the cluster;
//   - otherwise (an older Kool.dev Cloud, or a cluster whose architecture is
//     not known yet) linux/amd64, saying so.
//
// The notice tells the user which one it is, and on a cluster mixing
// architectures, how to keep the pods on nodes that can run the image.
func resolveBuildPlatform(requested string, architectures []string, clusterPlatform string) (platform string, notice string, err error) {
	requested = strings.TrimSpace(requested)

	switch {
	case requested != "":
		if arch := platformArch(requested); len(architectures) > 0 && !slices.Contains(architectures, arch) {
			suggested := clusterPlatform
			if suggested == "" {
				suggested = "linux/" + architectures[0]
			}

			err = fmt.Errorf("cannot deploy an image built for %s: this cluster's nodes run %s. Build for %s instead (drop --platform to use the cluster's default)", requested, strings.Join(architectures, ", "), suggested)
			return
		}

		platform = requested
		notice = fmt.Sprintf("Building images for %s (--platform).", platform)

	case clusterPlatform != "":
		platform = clusterPlatform
		notice = fmt.Sprintf("Building images for %s, this cluster's architecture.", platform)

	default:
		platform = defaultBuildPlatform
		notice = fmt.Sprintf("Kool.dev Cloud did not say which CPU architecture this cluster runs; building images for %s. Use --platform to pick another.", platform)
	}

	if len(architectures) > 1 {
		arch := platformArch(platform)
		notice += fmt.Sprintf(" This cluster mixes %s nodes: an image built for %s runs only on its %s nodes, so pin its services there with `nodeSelector: {kubernetes.io/arch: %s}` in kool.cloud.yml.", strings.Join(architectures, " and "), platform, arch, arch)
	}

	return
}
