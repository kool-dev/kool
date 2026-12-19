package commands

import (
	"fmt"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"regexp"
	"sort"
	"strings"
	"time"
)

// defaultBuildPlatform is what deploy images are built for when neither the
// user nor Kool.dev Cloud names a platform: what the shared cloud runs.
const defaultBuildPlatform = "linux/amd64"

// platformAuto is sent to Kool.dev Cloud when no --platform is given: the
// build follows the platform it returns for the cluster
const platformAuto = "auto"

// platformArchAliases maps the common spellings of a CPU architecture to the
// name Docker and Kubernetes use for it (the same list Kool.dev Cloud reads)
var platformArchAliases = map[string]string{
	"x86_64":  "amd64",
	"x86-64":  "amd64",
	"x64":     "amd64",
	"amd64":   "amd64",
	"aarch64": "arm64",
	"arm64":   "arm64",
	"armv8":   "arm64",
	"armv8l":  "arm",
	"armv7l":  "arm",
	"armv7":   "arm",
	"armv6l":  "arm",
	"arm":     "arm",
	"i386":    "386",
	"i686":    "386",
	"386":     "386",
	"ppc64le": "ppc64le",
	"s390x":   "s390x",
	"riscv64": "riscv64",
}

// platformVariant matches a CPU variant of an image platform (v6, v7, v8)
var platformVariant = regexp.MustCompile(`^v[0-9]+$`)

// buildPushImage builds and pushes one service image; a variable so tests
// can see what it is called with
var buildPushImage = cloud.BuildPushImage

// detectBuilder reads what the local Docker build can do; a variable so
// tests can choose
var detectBuilder = func() cloud.BuilderInfo {
	return cloud.DetectBuilder(detectBuilderTimeout)
}

// detectBuilderTimeout bounds each docker command that reads what the
// local build can do
const detectBuilderTimeout = 10 * time.Second

// platformArch returns the CPU architecture of an image platform written
// linux/<arch>[/<variant>] (linux/arm64, linux/arm64/v8) or as a bare known
// architecture (arm64, which docker reads as linux/arm64), or "" when it is
// not one this knows
func platformArch(platform string) string {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(platform)), "/")

	switch {
	case len(parts) == 1:
		return platformArchAliases[parts[0]]
	case len(parts) > 3 || parts[0] != "linux":
		return ""
	case len(parts) == 3 && !platformVariant.MatchString(parts[2]):
		return ""
	default:
		return platformArchAliases[parts[1]]
	}
}

// isMultiPlatform tells whether a --platform value lists several platforms
// (linux/amd64,linux/arm64), from which docker builds one multi-platform image
func isMultiPlatform(platform string) bool {
	return strings.Contains(platform, ",")
}

// normalizePlatformFlag checks a --platform value before anything is created
// and writes it linux/<arch>[/<variant>] (arm64 becomes linux/arm64); "" when
// no platform was asked for. A list of platforms is left as it is, for
// docker to build a multi-platform image of, as it always was.
func normalizePlatformFlag(platform string) (normalized string, err error) {
	if platform = strings.TrimSpace(platform); platform == "" {
		return
	}

	if isMultiPlatform(platform) {
		normalized = platform
		return
	}

	arch := platformArch(platform)
	if arch == "" {
		err = fmt.Errorf("--platform %q is not an image platform Kool.dev Cloud can run; use linux/<arch>, such as linux/amd64 or linux/arm64", platform)
		return
	}

	normalized = "linux/" + arch
	if parts := strings.Split(strings.ToLower(platform), "/"); len(parts) == 3 {
		normalized += "/" + parts[2]
	}

	return
}

// platformField is what deploy/create is told about the build platform: the
// one asked for, or "auto" when the build follows the cluster's. A
// multi-platform build is not told at all (""), so nothing is checked
// against the cluster, as before Kool.dev Cloud checked platforms.
func platformField(requested string) string {
	switch {
	case requested == "":
		return platformAuto
	case isMultiPlatform(requested):
		return ""
	}

	return requested
}

// resolveBuildPlatform decides the platform deploy images are built for:
//   - the list asked for with --platform, for a multi-platform build that
//     nothing checks against the cluster;
//   - the one asked for with --platform (Kool.dev Cloud has already refused
//     it if the cluster cannot run it, unless its checks are off);
//   - otherwise the one Kool.dev Cloud returns for the cluster;
//   - otherwise (an older Kool.dev Cloud, or a cluster whose architecture is
//     not known yet) linux/amd64, saying so.
func resolveBuildPlatform(requested string, architectures []string, clusterPlatform string) (platform string, notice string) {
	switch {
	case isMultiPlatform(requested):
		platform = requested
		notice = fmt.Sprintf("Building multi-platform images for %s (--platform); a multi-platform build is not checked against the cluster.", platform)

	case requested != "":
		platform = requested
		notice = fmt.Sprintf("Building images for %s (--platform).", platform)

	case clusterPlatform != "":
		platform = clusterPlatform
		notice = fmt.Sprintf("Building images for %s, this cluster's architecture.", platform)

	default:
		platform = defaultBuildPlatform
		notice = fmt.Sprintf("Kool.dev Cloud did not say which CPU architecture this cluster runs; building images for %s. Use --platform to pick another.", platform)
	}

	return
}

// buildPlatform decides the platform deploy images are built for, and says
// which. Kool.dev Cloud has already refused a platform the cluster cannot run.
func (d *KoolDeploy) buildPlatform(requested string, deployCreated *api.DeployCreateResponse) (platform string) {
	if !d.buildsImages() || d.flags.UseBuild != "" {
		// nothing is built: with --use-build the deploy runs a build's
		// images, built for the platform that build chose
		return
	}

	cluster := deployCreated.Deploy.Cluster

	var notice string
	platform, notice = resolveBuildPlatform(requested, cluster.Architectures, cluster.Platform)
	d.Shell().Info(notice)

	// a Kool.dev Cloud that validates kool.cloud.yml (it sends warnings, if
	// only an empty list) warns itself about services not pinned to the
	// nodes that can run their image, minding the cluster's own nodeSelector,
	// which the CLI cannot see; the CLI only tips for an older one. A
	// multi-platform image runs on either kind of node.
	if deployCreated.Warnings != nil || isMultiPlatform(platform) {
		return
	}

	if tip := mixedClusterTip(cluster.Architectures, platform, d.unpinnedServices(platformArch(platform))); tip != "" {
		d.Shell().Warning(tip)
	}

	return
}

// usedBuildTip tips, for a --use-build deploy to a cluster mixing
// architectures, which services running the build's images are not pinned
// to the nodes that can run them: for the platform the build's images were
// recorded with, never the cluster's default. As in buildPlatform, only for
// a Kool.dev Cloud that does not warn about it itself.
func (d *KoolDeploy) usedBuildTip(deployCreated *api.DeployCreateResponse, build *api.BuildShowResponse) {
	if deployCreated.Warnings != nil {
		return
	}

	var images api.DeployImages
	if deployCreated.UsedBuild != nil {
		images = deployCreated.UsedBuild.Images
	}
	if len(images) == 0 && build != nil {
		images = build.Images
	}

	platform, built := recordedPlatform(images)
	if platform == "" {
		return
	}

	// the services the build holds images for, which may build in
	// docker-compose.yml only: a --use-build deploy runs them all the same
	if tip := mixedClusterTip(deployCreated.Deploy.Cluster.Architectures, platform, d.unpinnedAmong(built, platformArch(platform))); tip != "" {
		d.Shell().Warning(tip)
	}
}

// recordedPlatform is the one platform the built images of a build were
// recorded with, and the services they are for, sorted; "" when they name
// none, or more than one. The build's own platform field is not enough: a
// multi-platform build is recorded with the cluster's default there, and
// with no platform on its images.
func recordedPlatform(images api.DeployImages) (platform string, services []string) {
	for service, image := range images {
		recorded := strings.TrimSpace(image.Platform)
		if recorded == "" {
			continue
		}

		if isMultiPlatform(recorded) || platformArch(recorded) == "" || (platform != "" && platform != recorded) {
			return "", nil
		}

		platform = recorded
		services = append(services, service)
	}

	sort.Strings(services)
	return
}

// mixedClusterTip tells, on a cluster mixing architectures, which services
// running the built image are not pinned to the nodes that can run it; ""
// when the cluster is not mixed or every one is pinned
func mixedClusterTip(architectures []string, platform string, unpinned []string) string {
	if len(architectures) < 2 || len(unpinned) == 0 {
		return ""
	}

	arch := platformArch(platform)

	return fmt.Sprintf("This cluster mixes %s nodes, and images built for %s run only on its %s nodes. Pin %s there with `nodeSelector: {kubernetes.io/arch: %s}` in kool.cloud.yml, or their pods may land on nodes that cannot run them.", strings.Join(architectures, " and "), platform, arch, strings.Join(unpinned, ", "), arch)
}

// buildsImages tells whether any service of the deploy has an image to build
func (d *KoolDeploy) buildsImages() bool {
	return len(d.buildingServices()) > 0
}

// buildingServices lists the services with an image to build, sorted
func (d *KoolDeploy) buildingServices() (names []string) {
	if d.cloudConfig == nil || d.cloudConfig.Cloud == nil {
		return
	}

	for name, svc := range d.cloudConfig.Cloud.Services {
		if svc != nil && svc.Build != nil {
			names = append(names, name)
		}
	}

	sort.Strings(names)
	return
}

// unpinnedServices lists the services running a built image (the building
// ones and those taking their image from one with imageFrom) whose own
// nodeSelector does not pin kubernetes.io/arch to arch. A selector set on the
// cluster is not visible from here; Kool.dev Cloud warns with it in mind.
func (d *KoolDeploy) unpinnedServices(arch string) (names []string) {
	return d.unpinnedAmong(d.buildingServices(), arch)
}

// unpinnedAmong lists the deployed services running a built image (the
// built ones, and those taking their image from one with imageFrom) whose
// nodeSelector in kool.cloud.yml does not pin kubernetes.io/arch to arch; a
// built service kool.cloud.yml does not name pins nothing. A service with
// deploy: false runs nowhere, though its image may serve one that runs.
func (d *KoolDeploy) unpinnedAmong(built []string, arch string) (names []string) {
	if len(built) == 0 {
		return
	}

	var services map[string]*cloud.DeployConfigService
	if d.cloudConfig != nil && d.cloudConfig.Cloud != nil {
		services = d.cloudConfig.Cloud.Services
	}

	isBuilt := make(map[string]bool, len(built))
	unpinned := map[string]bool{}
	for _, name := range built {
		isBuilt[name] = true
		if svc := services[name]; svc == nil || (svc.Deploy != false && svc.NodeSelectorLabel("kubernetes.io/arch") != arch) {
			unpinned[name] = true
		}
	}

	for name, svc := range services {
		if svc != nil && svc.Deploy != false && !isBuilt[name] && isBuilt[svc.ImageFromService()] && svc.NodeSelectorLabel("kubernetes.io/arch") != arch {
			unpinned[name] = true
		}
	}

	for name := range unpinned {
		names = append(names, name)
	}

	sort.Strings(names)
	return
}

// buildImages builds and pushes the image of every service that has one to
// build, for platform. A failure is reported to the deploy with reportError
// and returned.
func (d *KoolDeploy) buildImages(target cloud.BuildTarget, platform string, reportError func(error) error) (images api.DeployImages, err error) {
	images = api.DeployImages{}

	services := d.buildingServices()
	if len(services) == 0 {
		return
	}

	d.Shell().Info("Building images...")

	opts := cloud.BuildOptions{
		Platform: platform,
		NoCache:  d.flags.NoCache,
		Builder:  detectBuilder(),
	}

	d.Shell().Info("  > Build cache: ", buildCacheLine(opts.Builder))

	for _, svcName := range services {
		svc := d.cloudConfig.Cloud.Services[svcName]

		d.Shell().Info("  > Build deploy image for service '", svcName, "'")

		var image api.DeployImage
		if image, err = buildPushImage(svcName, svc, target, opts); err != nil {
			if reportErr := reportError(err); reportErr != nil {
				d.Shell().Error(fmt.Errorf("error reporting build error: %v", reportErr))
			}

			return
		}

		images[svcName] = image

		d.Shell().Info("  > Image for service '", svcName, "' built & pushed successfully", digestSuffix(image.Digest), ".")
	}

	return
}

// buildCacheLine tells which build cache the build uses
func buildCacheLine(info cloud.BuilderInfo) string {
	switch info.Cache() {
	case cloud.CacheRegistry:
		return "registry (every build stage's layers are kept next to the images and reused by the next build, on any machine)"
	case cloud.CacheInline:
		return "inline (the final stage's layers are reused from the image deployed last; a builder with the containerd image store or 'docker buildx create' keeps every stage)"
	default:
		return "none (docker buildx not found: only this machine's own layer cache applies)"
	}
}

// digestSuffix is " (sha256:0123456789ab)" for a known digest
func digestSuffix(digest string) string {
	if len(digest) < len("sha256:")+12 {
		return ""
	}

	return " (" + digest[:len("sha256:")+12] + ")"
}

// resolveNamedImages records, for each service that runs an image it names
// (image:), that reference. Its digest is not read: asking a registry for it
// on every deploy spends pull quotas (Docker Hub's anonymous limit is shared
// by CI runners), and the digest the cluster pulls is its own to report.
func (d *KoolDeploy) resolveNamedImages(images api.DeployImages) {
	if d.cloudConfig == nil || d.cloudConfig.Cloud == nil {
		return
	}

	for name, svc := range d.cloudConfig.Cloud.Services {
		if svc == nil || svc.Build != nil || svc.Image == nil || strings.TrimSpace(*svc.Image) == "" {
			continue
		}

		images[name] = api.DeployImage{Ref: strings.TrimSpace(*svc.Image), Source: api.ImageSourceImage}
	}
}
