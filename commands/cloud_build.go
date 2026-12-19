package commands

import (
	"errors"
	"fmt"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// buildCreate creates a build on Kool.dev Cloud; a variable so tests do not
// reach the API
var buildCreate = func(domain, platform string) (*api.BuildCreateResponse, error) {
	return api.NewBuildCreate(domain, platform).Run()
}

// buildFinish ends a build on Kool.dev Cloud; a variable so tests do not
// reach the API
var buildFinish = func(id int, images api.DeployImages, buildErr error) (*api.BuildFinishResponse, error) {
	finish, err := api.NewBuildFinish(id, images, buildErr)
	if err != nil {
		return nil, err
	}

	return finish.Run()
}

// buildResultJSON is kool cloud build's result with --output json
type buildResultJSON struct {
	Status  string           `json:"status"`
	BuildID string           `json:"build_id"`
	Images  api.DeployImages `json:"images"`
}

// NewCloudBuildCommand initializes the kool cloud build command, which
// builds and pushes the deploy images only, for a later
// kool cloud deploy --use-build
func NewCloudBuildCommand(deploy *KoolDeploy) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "build",
		Short: "Build images now, to deploy later with --use-build",
		Long: `Builds the images of every service of kool.cloud.yml that has a build, and
pushes them to the environment's registry on Kool.dev Cloud, without deploying.
It prints a build id: 'kool cloud deploy --use-build=ID' then deploys these
images without building anything.

In CI this lets the images build while the tests run, so the deploy that
follows them only rolls out:

  build:  kool cloud build --json   -> {"build_id": "123", ...}
  deploy: kool cloud deploy --use-build=123

The build reuses the layers of the previous build from the registry (see
'kool cloud deploy --help'), and records the digest of every image it pushed.`,
		Example: `kool cloud build
kool cloud build --json
kool cloud build --platform linux/arm64`,
		Args: cobra.NoArgs,
		RunE: DefaultCommandRunFunction(&kloudBuild{deploy}),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().StringVarP(&deploy.flags.Platform, "platform", "", "", "Platform to build images for, such as linux/arm64, or a comma-separated list for a multi-platform image (default: the cluster's architecture)")
	cmd.Flags().BoolVarP(&deploy.flags.NoCache, "no-cache", "", false, "Build every image layer again, without importing the build cache (the cache is still saved for the next build)")

	return
}

// kloudBuild runs kool cloud build with the deploy's config and builder
type kloudBuild struct {
	*KoolDeploy
}

// Execute builds and pushes the images, and records them as a build
func (b *kloudBuild) Execute(args []string) (err error) {
	d := b.KoolDeploy

	d.Shell().Info("Load and validate config files...")

	if err = d.loadAndValidateConfig(); err != nil {
		return
	}

	if !d.buildsImages() {
		err = errors.New("no service in kool.cloud.yml has a build: there is nothing to build")
		return
	}

	var requestedPlatform string
	if requestedPlatform, err = normalizePlatformFlag(d.flags.Platform); err != nil {
		return
	}

	var created *api.BuildCreateResponse
	step := startStep(d.Shell(), "Creating build")
	if created, err = buildCreate(d.env.Get("KOOL_DEPLOY_DOMAIN"), platformField(requestedPlatform)); err != nil {
		step.Fail("Could not create the build")
		err = buildAPIError(err)
		return
	}
	step.Done(fmt.Sprintf("Build %d created", created.Build.ID))

	buildID := created.Build.ID
	platform := d.buildPlatform(requestedPlatform, &created.DeployCreateResponse)

	images, buildErr := d.buildImages(cloud.TargetFromDeploy(&created.DeployCreateResponse), platform, func(error) error { return nil })

	if _, finishErr := buildFinish(buildID, images, buildErr); finishErr != nil && buildErr == nil {
		err = fmt.Errorf("the images were pushed, but Kool.dev Cloud did not record build %d: %w", buildID, finishErr)
		return
	}

	if buildErr != nil {
		err = buildErr
		return
	}

	id := strconv.Itoa(buildID)

	d.Shell().Success(ui.DefaultSymbols().Success, " Build ", id, " is ready. Deploy it with:")
	d.Shell().Info("  ", d.Shell().Copyable("kool cloud deploy --use-build="+id))

	if d.Shell().IsJSONOutput() {
		err = printJSONResult(d.Shell(), buildResultJSON{
			Status:  "ready",
			BuildID: id,
			Images:  images,
		})
	}

	return
}

// buildAPIError explains a build/create that failed: a Kool.dev Cloud too
// old to know builds answers 404
func buildAPIError(err error) error {
	if isMissingRoute(err) {
		return errors.New("this Kool.dev Cloud does not support kool cloud build yet: deploy with kool cloud deploy")
	}

	return apiErrorWithFields(err)
}

// isMissingRoute tells a Kool.dev Cloud that has no such endpoint (the
// framework's own 404: no message, or "The route … could not be found.")
// from one that answered 404 for a build it does not have ("Build not
// found.")
func isMissingRoute(err error) bool {
	var apiErr *api.ErrAPI
	return errors.As(err, &apiErr) && apiErr.Status == 404 &&
		(apiErr.Message == "" || strings.Contains(apiErr.Message, "could not be found"))
}

// buildShow reads a build; a variable so tests do not reach the API
var buildShow = func(id string) (*api.BuildShowResponse, error) {
	return api.NewBuildShow(id).Run()
}

// checkUseBuild makes sure, before anything is created on Kool.dev Cloud,
// that it knows builds and that build id can be deployed
func checkUseBuild(id string) (build *api.BuildShowResponse, err error) {
	if build, err = buildShow(id); err != nil {
		if isMissingRoute(err) {
			return nil, errors.New("this Kool.dev Cloud does not support --use-build yet: deploy without it")
		}

		return nil, apiErrorWithFields(err)
	}

	if build.Status != "ready" {
		msg := fmt.Sprintf("build %s is %s, so it cannot be deployed", id, build.Status)
		if build.Error != "" {
			msg += ": " + strings.TrimSpace(build.Error)
		}

		return nil, errors.New(strings.TrimRight(msg, ".") + ". Run kool cloud build again.")
	}

	return
}
