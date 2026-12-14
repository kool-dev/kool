package cloud

import (
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
)

// Deployer service handles the deployment process
type Deployer struct {
	env environment.EnvStorage
	out shell.Shell
}

// NewDeployer creates a new handler for using the
// Kool Dev API for deploying your application.
func NewDeployer() *Deployer {
	return &Deployer{
		env: environment.NewEnvStorage(),
		out: shell.NewShell(),
	}
}

// CreateDeploy integrates with the API to send the tarball. platform is the
// one the images will be built for (linux/arm64), or "auto" when the build
// follows the platform Kool.dev Cloud returns for the cluster; Kool.dev Cloud
// checks it against the cluster before anything builds. Older versions of
// Kool.dev Cloud ignore it.
func (d *Deployer) CreateDeploy(tarballPath string, platform string, useBuild string) (resp *api.DeployCreateResponse, err error) {
	var create = api.NewDeployCreate()

	if err = create.PostFile("deploy", tarballPath, "deploy.tgz"); err != nil {
		return
	}

	_ = create.PostField("cluster", d.env.Get("KOOL_CLOUD_CLUSTER"))
	_ = create.PostField("domain", d.env.Get("KOOL_DEPLOY_DOMAIN"))
	_ = create.PostField("domain_extras", d.env.Get("KOOL_DEPLOY_DOMAIN_EXTRAS"))
	_ = create.PostField("www_redirect", d.env.Get("KOOL_DEPLOY_WWW_REDIRECT"))

	if platform != "" {
		_ = create.PostField("platform", platform)
	}

	// the images of an earlier kool cloud build: nothing is built
	if useBuild != "" {
		_ = create.PostField("use_build", useBuild)
	}

	resp, err = create.Run()

	return
}

func (d *Deployer) StartDeploy(created *api.DeployCreateResponse, images api.DeployImages) (started *api.DeployStartResponse, err error) {
	var start = api.NewDeployStart(created)

	if err = start.SetImages(images); err != nil {
		return
	}

	started, err = start.Run()
	return
}

func (d *Deployer) PingDeploy(created *api.DeployCreateResponse) (pinged *api.DeployPingResponse, err error) {
	var ping = api.NewDeployPing(created)

	pinged, err = ping.Run()
	return
}

// BuildError reports a build that failed or was cancelled, with the failing
// step, service and exit code when gotErr is a BuildStepError
func (d *Deployer) BuildError(created *api.DeployCreateResponse, gotErr error) (resp *api.DeployErrorResponse, err error) {
	var buildErr = api.NewDeployError(created, gotErr)

	var stepErr *BuildStepError
	if errors.As(gotErr, &stepErr) {
		buildErr.SetBuildStep(stepErr.Step, stepErr.Service, stepErr.ExitCode, stepErr.Cancelled)
	}

	resp, err = buildErr.Run()
	return
}
