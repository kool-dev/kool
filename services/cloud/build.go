package cloud

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	yaml "gopkg.in/yaml.v2"
)

// BuildTarget is where a build pushes its images: the registry, repository
// and tag suffix Kool.dev Cloud gave for a deploy (or a kool cloud build),
// and the credentials to push there
type BuildTarget struct {
	ImagePrefix     string
	ImageRepository string
	ImageTag        string
	Login           string
	Password        string
	// Env is the environment's variables, for {{NAME}} in build args
	Env interface{}
	// CacheFrom names, by service, the image the environment runs now: its
	// inline cache seeds the build
	CacheFrom map[string]string
}

// TargetFromDeploy is where a deploy's images go
func TargetFromDeploy(deploy *api.DeployCreateResponse) BuildTarget {
	return BuildTarget{
		ImagePrefix:     deploy.Config.ImagePrefix,
		ImageRepository: deploy.Config.ImageRepository,
		ImageTag:        deploy.Config.ImageTag,
		Login:           deploy.Docker.Login,
		Password:        deploy.Docker.Password,
		Env:             deploy.Deploy.Environment.Env,
		CacheFrom:       deploy.CacheFrom,
	}
}

// ImageRef is the image a service's build is pushed as
func (t BuildTarget) ImageRef(service string) string {
	return fmt.Sprintf("%s/%s:%s-%s", t.ImagePrefix, t.ImageRepository, service, t.ImageTag)
}

// CacheRef is where a service's registry build cache is kept: one tag per
// service, next to its images, rewritten by every build
func (t BuildTarget) CacheRef(service string) string {
	return fmt.Sprintf("%s/%s:%s-buildcache", t.ImagePrefix, t.ImageRepository, service)
}

// ownsImage tells whether ref is an image of service in the target's own
// repository ({prefix}/{repo}:{service}-...), with nothing a flag could
// smuggle into a --cache-from value
func (t BuildTarget) ownsImage(service, ref string) bool {
	if t.ImagePrefix == "" || t.ImageRepository == "" || strings.ContainsAny(ref, ", \t\n=") {
		return false
	}

	return strings.HasPrefix(ref, fmt.Sprintf("%s/%s:%s-", t.ImagePrefix, t.ImageRepository, service))
}

// BuildOptions is how images are built
type BuildOptions struct {
	// Platform is the --platform of the build
	Platform string
	// NoCache builds every layer again (the cache is still exported)
	NoCache bool
	// Builder is what the local Docker build can do (DetectBuilder)
	Builder BuilderInfo
}

// BuildPushImage builds one service image and pushes it to the target,
// returning what was pushed: its reference and digest
func BuildPushImage(service string, config *DeployConfigService, target BuildTarget, opts BuildOptions) (image api.DeployImage, err error) {
	if config.Build == nil {
		err = errors.New("service " + service + " has no build configuration")
		return
	}

	var (
		env    = environment.NewEnvStorage()
		sh     = shell.NewShell()
		ref    = target.ImageRef(service)
		mode   = opts.Builder.Mode()
		output string
	)

	image = api.DeployImage{
		Ref:      ref,
		Source:   api.ImageSourceBuilt,
		Platform: opts.Platform,
		Cache:    opts.Builder.Cache(),
	}

	// create a default io.Reader for stdin
	var in = bytes.NewBuffer([]byte{})
	sh.SetInStream(in)

	// with --output json, stdout carries only the result: the build's
	// output goes to stderr
	if sh.IsJSONOutput() {
		sh.SetOutStream(sh.ErrStream())
	}

	// log in first: the build reads and writes its cache in the registry
	if _, err = in.Write([]byte(target.Password)); err != nil {
		return
	}

	dockerLogin := builder.NewCommand("docker", "login", "-u", target.Login, "--password-stdin", target.ImagePrefix)
	loggedIn := false
	err = watchBuildStep(BuildStepLogin, service, func() (loginErr error) {
		if output, loginErr = sh.Exec(dockerLogin); loginErr != nil {
			loginErr = dockerLoginError(target.ImagePrefix, output, loginErr)
		}
		loggedIn = loginErr == nil
		return
	})

	// a login that succeeded is undone even when a later step fails or is
	// cancelled, so the registry credentials are not left behind
	if loggedIn && target.ImagePrefix != "" {
		defer dockerLogout(sh, dockerLogoutCommand(target.ImagePrefix))
	}

	if err != nil {
		return
	}

	// buildx writes what it built (and pushed) here
	var metadataFile string
	if mode != BuildModeLegacy {
		if metadataFile, err = newMetadataFile(); err != nil {
			return
		}
		defer func() { _ = os.Remove(metadataFile) }()
	}

	dockerBuild := buildCommand(service, target, opts, metadataFile)

	if folder, isStr := (*config.Build).(string); isStr {
		// this should be a simple build with a context folder
		// docker build -t <image>:<tag> <folder>
		dockerBuild.AppendArgs(parseContext(folder, env.Get("PWD")))
	} else {
		// it's not a string, so it should be a map...
		var buildConfig *DeployConfigBuild
		if buildConfig, err = parseBuild(*config.Build); err != nil {
			return
		}

		if buildConfig.Dockerfile != nil {
			dockerBuild.AppendArgs("-f", *buildConfig.Dockerfile)
		}

		if buildConfig.Args != nil {
			for k, v := range *buildConfig.Args {
				dockerBuild.AppendArgs("--build-arg", fmt.Sprintf("%s=%s", k, parseDeployEnvs(v, target.Env)))
			}
		}

		if buildConfig.Context != nil {
			dockerBuild.AppendArgs(parseContext(*buildConfig.Context, env.Get("PWD")))
		}
	}

	if err = runBuildStep(sh, BuildStepBuild, service, dockerBuild); err != nil {
		return
	}

	// a container builder pushed the image already
	if mode != BuildModeContainer {
		dockerPush := builder.NewCommand("docker", "push", ref)
		if err = runBuildStep(sh, BuildStepPush, service, dockerPush); err != nil {
			return
		}
	}

	image.Digest = pushedDigest(dockerExec(digestTimeout), ref, opts.Builder, metadataFile)

	if image.Digest == "" {
		sh.Warning("could not read the digest of ", ref, ": the deploy is recorded with its tag only")
	}

	return
}

// buildCommand is the docker command that builds one service image (and,
// on a container builder, pushes it), with the build cache this builder can
// use. The build's own args (Dockerfile, build args, context) come after.
func buildCommand(service string, target BuildTarget, opts BuildOptions, metadataFile string) *builder.DefaultCommand {
	ref := target.ImageRef(service)

	if opts.Builder.Mode() == BuildModeLegacy {
		cmd := builder.NewCommand("docker", "build", "-t", ref, "--platform", opts.Platform)
		if opts.NoCache {
			cmd.AppendArgs("--no-cache")
		}
		return cmd
	}

	cmd := builder.NewCommand("docker", "buildx", "build", "-t", ref, "--platform", opts.Platform)

	if metadataFile != "" {
		cmd.AppendArgs("--metadata-file", metadataFile)
	}

	if opts.Builder.Mode() == BuildModeContainer {
		cmd.AppendArgs("--push")
	}

	cmd.AppendArgs(cacheArgs(service, target, opts)...)

	return cmd
}

// cacheArgs are the build cache flags. A registry cache (mode=max: every
// stage of a multi-stage build) is imported and exported where the builder
// can; ignore-error keeps a registry that refuses it from failing the build.
// The image the environment runs is imported too: its inline cache (any
// builder writes one, the classic image store only that one) seeds a build
// on a machine that has no cache yet.
func cacheArgs(service string, target BuildTarget, opts BuildOptions) (args []string) {
	if opts.NoCache {
		args = append(args, "--no-cache")
	}

	if target.ImagePrefix == "" {
		return
	}

	switch opts.Builder.Cache() {
	case CacheRegistry:
		cacheRef := target.CacheRef(service)

		if !opts.NoCache {
			args = append(args, "--cache-from", "type=registry,ref="+cacheRef)
		}

		args = append(args, "--cache-to", "type=registry,ref="+cacheRef+",mode=max,image-manifest=true,oci-mediatypes=true,ignore-error=true")
	case CacheInline:
		args = append(args, "--cache-to", "type=inline")
	default:
		return
	}

	// only an image of this environment's own repository: the builder
	// pulls whatever it is given
	if from := strings.TrimSpace(target.CacheFrom[service]); from != "" && !opts.NoCache && target.ownsImage(service, from) {
		args = append(args, "--cache-from", from)
	}

	return
}

// newMetadataFile makes the file buildx writes its build metadata to
func newMetadataFile() (path string, err error) {
	var f *os.File
	if f, err = os.CreateTemp("", "kool-build-*.json"); err != nil {
		return
	}

	path = f.Name()
	err = f.Close()
	return
}

// digestPattern is an image content digest
var digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// pushedDigest is the registry digest of the image just pushed: from the
// build metadata when the build pushed it, else read back from the
// registry; "" when it cannot be read
func pushedDigest(docker dockerRunner, ref string, info BuilderInfo, metadataFile string) string {
	var fromMetadata = metadataDigest(metadataFile)

	if info.Mode() == BuildModeContainer && fromMetadata != "" {
		return fromMetadata
	}

	if info.Buildx {
		if digest, err := remoteDigest(docker, ref); err == nil {
			return digest
		}
	} else if out, err := docker("inspect", "--format", "{{json .RepoDigests}}", ref); err == nil {
		if digest := repoDigest(out, ref); digest != "" {
			return digest
		}
	}

	// with the containerd image store, the pushed manifest is the one built
	if info.ContainerdStore {
		return fromMetadata
	}

	return ""
}

// metadataDigest reads containerimage.digest from a buildx metadata file
func metadataDigest(path string) string {
	if path == "" {
		return ""
	}

	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}

	var metadata struct {
		Digest string `json:"containerimage.digest"`
	}

	if json.Unmarshal(b, &metadata) != nil || !digestPattern.MatchString(metadata.Digest) {
		return ""
	}

	return metadata.Digest
}

// remoteDigest reads an image's digest from its registry
func remoteDigest(docker dockerRunner, ref string) (digest string, err error) {
	var out string
	if out, err = docker("buildx", "imagetools", "inspect", ref, "--format", "{{json .Manifest}}"); err != nil {
		return
	}

	return parseManifestDigest(out)
}

// parseManifestDigest reads the digest of imagetools inspect's {{json .Manifest}}
func parseManifestDigest(out string) (digest string, err error) {
	var manifest struct {
		Digest string `json:"digest"`
	}

	if err = json.Unmarshal([]byte(strings.TrimSpace(out)), &manifest); err != nil {
		return
	}

	if !digestPattern.MatchString(manifest.Digest) {
		err = fmt.Errorf("no digest in %q", out)
		return
	}

	digest = manifest.Digest
	return
}

// repoDigest picks the digest of ref's repository out of docker inspect's
// {{json .RepoDigests}} (repository@sha256:...)
func repoDigest(out, ref string) string {
	var digests []string
	if json.Unmarshal([]byte(strings.TrimSpace(out)), &digests) != nil {
		return ""
	}

	repository := ref
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		repository = ref[:i]
	}

	for _, d := range digests {
		if name, digest, found := strings.Cut(d, "@"); found && name == repository && digestPattern.MatchString(digest) {
			return digest
		}
	}

	return ""
}

// digestTimeout bounds each docker command that reads a pushed digest
const digestTimeout = 30 * time.Second

// dockerLogoutCommand logs out of the given registry only - a bare
// docker logout would log the user out of Docker Hub instead
func dockerLogoutCommand(registry string) builder.Command {
	return builder.NewCommand("docker", "logout", registry)
}

// dockerLogout runs the logout after the push; by then the image is pushed
// (or the push failed already), so a failed logout is only a warning
func dockerLogout(sh shell.Shell, logout builder.Command) {
	if _, err := sh.Exec(logout); err != nil {
		sh.Warning("failed to log out of the Kool.dev Cloud registry: ", err)
	}
}

// dockerLoginError tells which registry docker login failed for, along
// with what docker printed - not only its exit status.
func dockerLoginError(registry, output string, err error) error {
	if output = strings.TrimSpace(output); output != "" && !strings.Contains(err.Error(), output) {
		return fmt.Errorf("docker login to %s failed: %s (%w)", registry, output, err)
	}

	return fmt.Errorf("docker login to %s failed: %w", registry, err)
}

// parseContext parses the build context from the build configuration
// changing . to the current working directory
func parseContext(context string, cwd string) (parsed string) {
	context = strings.Trim(context, " ")
	parsed = context

	if strings.HasPrefix(context, "..") {
		// relative path
		parsed = filepath.Join(cwd, context)
	} else if strings.HasPrefix(context, ".") {
		// relative path
		parsed = filepath.Join(cwd, strings.TrimPrefix(context, "."))
	}

	return
}

func parseBuild(build interface{}) (config *DeployConfigBuild, err error) {
	var (
		b []byte
	)

	config = &DeployConfigBuild{}

	if b, err = yaml.Marshal(build); err != nil {
		return
	}

	err = yaml.Unmarshal(b, config)
	return
}

func parseDeployEnvs(i interface{}, env interface{}) string {
	// workaround to allow for escaping $ with a double $$
	_ = os.Setenv("$", "$")

	var value = os.ExpandEnv(fmt.Sprintf("%s", i))

	if strings.Contains(value, "{{") && strings.Contains(value, "}}") {
		// we have something to replace!
		if recs, ok := env.(map[string]interface{}); ok {
			for k, v := range recs {
				if strings.Contains(value, "{{"+k+"}}") {
					value = strings.ReplaceAll(value, "{{"+k+"}}", fmt.Sprintf("%v", v))
				}
			}
		}
	}

	return value
}
