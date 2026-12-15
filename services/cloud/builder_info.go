package cloud

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// Build modes, from what the local Docker can do
const (
	// BuildModeLegacy is a Docker without buildx: a plain docker build, then
	// docker push, and no build cache shared between machines
	BuildModeLegacy = "legacy"
	// BuildModeDaemon is buildx with the docker driver: the image lands in
	// the local Docker, then docker push sends it
	BuildModeDaemon = "daemon"
	// BuildModeContainer is buildx with another driver (docker-container,
	// remote, kubernetes): the build pushes the image itself
	BuildModeContainer = "container"
)

// Build caches
const (
	// CacheRegistry keeps every stage's layers in the registry, next to the
	// image (mode=max)
	CacheRegistry = "registry"
	// CacheInline keeps the final stage's cache in the image itself, read
	// back from the image the environment runs
	CacheInline = "inline"
	// CacheNone is no cache import (legacy Docker)
	CacheNone = "none"
)

// BuilderInfo is what the local Docker build can do
type BuilderInfo struct {
	// Buildx tells whether docker buildx is there
	Buildx bool
	// Driver is the buildx builder's driver: docker, docker-container,
	// remote, kubernetes
	Driver string
	// ContainerdStore tells whether the Docker daemon keeps images in the
	// containerd image store, which takes any build cache export
	ContainerdStore bool
}

// Mode is how images are built and pushed: BuildModeLegacy,
// BuildModeDaemon or BuildModeContainer
func (b BuilderInfo) Mode() string {
	switch {
	case !b.Buildx:
		return BuildModeLegacy
	case b.Driver == "" || b.Driver == "docker":
		return BuildModeDaemon
	default:
		return BuildModeContainer
	}
}

// Cache is the build cache this builder can use: a registry cache needs a
// builder that exports one (any driver but docker, or docker with the
// containerd image store); the docker driver on the classic image store
// exports inline cache only
func (b BuilderInfo) Cache() string {
	switch {
	case !b.Buildx:
		return CacheNone
	case b.Mode() == BuildModeContainer || b.ContainerdStore:
		return CacheRegistry
	default:
		return CacheInline
	}
}

// DetectBuilder reads what the local Docker build can do. Anything it cannot
// read (no buildx, a Docker that does not answer within timeout) is reported
// as the plainest build, so detection never fails or holds up a deploy.
func DetectBuilder(timeout time.Duration) BuilderInfo {
	return detectBuilder(dockerExec(timeout))
}

// dockerWaitDelay is how long a timed-out docker command's output is still
// waited for, past its timeout
const dockerWaitDelay = 500 * time.Millisecond

// dockerRunner runs one docker command and returns its output
type dockerRunner func(args ...string) (string, error)

// dockerExec runs docker commands for their output, each given at most
// timeout: they only read, and a Docker that hangs must not hang the CLI
func dockerExec(timeout time.Duration) dockerRunner {
	return func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		cmd := exec.CommandContext(ctx, "docker", args...)
		// once the timeout kills docker, its own children (a buildx
		// plugin) may still hold the output open: stop waiting for them
		cmd.WaitDelay = dockerWaitDelay
		out, err := cmd.Output()
		return string(out), err
	}
}

func detectBuilder(docker dockerRunner) (info BuilderInfo) {
	out, err := docker("buildx", "inspect")
	if err != nil {
		return
	}

	info.Buildx = true
	info.Driver = parseBuildxDriver(out)

	if info.Driver == "docker" || info.Driver == "" {
		if status, err := docker("info", "--format", "{{json .DriverStatus}}"); err == nil {
			info.ContainerdStore = strings.Contains(status, "io.containerd.snapshotter")
		}
	}

	return
}

// parseBuildxDriver reads the driver of the builder docker buildx inspect
// describes (its first Driver: line, the builder's own)
func parseBuildxDriver(inspect string) string {
	for _, line := range strings.Split(inspect, "\n") {
		if name, value, found := strings.Cut(line, ":"); found && strings.TrimSpace(name) == "Driver" {
			return strings.TrimSpace(value)
		}
	}

	return ""
}
