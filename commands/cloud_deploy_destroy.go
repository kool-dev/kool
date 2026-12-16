package commands

import (
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/cloud/api"

	"github.com/spf13/cobra"
)

// KoolDeployDestroy holds handlers and functions for using Deploy API
type KoolDeployDestroy struct {
	DefaultKoolService

	env        environment.EnvStorage
	apiDestroy api.DeployDestroy
}

// NewDeployDestroyCommand initializes new kool deploy Cobra command
func NewDeployDestroyCommand(destroy *KoolDeployDestroy) *cobra.Command {
	return &cobra.Command{
		Use:   "destroy",
		Short: "Delete an environment from Kool.dev Cloud",
		Long: `Schedule the deletion of the environment named by --domain (or
KOOL_DEPLOY_DOMAIN) from Kool.dev Cloud. It cannot be undone.`,
		Example: `kool cloud destroy --domain staging.example.com`,
		Args:    cobra.NoArgs,
		RunE:    DefaultCommandRunFunction(destroy),

		DisableFlagsInUseLine: true,
	}
}

// NewKoolDeployDestroy creates a new pointer with default KoolDeployDestroy service dependencies
func NewKoolDeployDestroy() *KoolDeployDestroy {
	return &KoolDeployDestroy{
		*newDefaultKoolService(),
		environment.NewEnvStorage(),
		*api.NewDeployDestroy(),
	}
}

// Execute runs the deploy destroy logic - integrating with Deploy API
func (d *KoolDeployDestroy) Execute(args []string) (err error) {
	var (
		domain string
		resp   *api.DeployDestroyResponse
	)

	if err = applyCloudAPIURL(d.env, d.Shell(), false); err != nil {
		return
	}

	if domain = d.env.Get("KOOL_DEPLOY_DOMAIN"); domain == "" {
		err = fmt.Errorf("missing deploy domain (env KOOL_DEPLOY_DOMAIN)")
		return
	}

	d.apiDestroy.Query().Set("domain", domain)

	if resp, err = d.apiDestroy.Call(); err != nil {
		return
	}

	d.Shell().Success(fmt.Sprintf("Environment (ID: %d) scheduled for deleting.", resp.Environment.ID))

	if d.Shell().IsJSONOutput() {
		err = printJSONResult(d.Shell(), destroyResultJSON{
			Status:        "scheduled",
			Domain:        domain,
			EnvironmentID: resp.Environment.ID,
		})
	}

	return
}

// destroyResultJSON is what kool cloud destroy prints on stdout with
// --output json
type destroyResultJSON struct {
	Status        string `json:"status"`
	Domain        string `json:"domain"`
	EnvironmentID int    `json:"environment_id"`
}
