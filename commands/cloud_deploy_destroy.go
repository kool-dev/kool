package commands

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud/api"
	"strings"

	"github.com/spf13/cobra"
)

// KoolDeployDestroyFlags holds the flags of kool cloud destroy
type KoolDeployDestroyFlags struct {
	// Yes destroys without asking to confirm
	Yes bool
}

// KoolDeployDestroy holds handlers and functions for using Deploy API
type KoolDeployDestroy struct {
	DefaultKoolService

	env        environment.EnvStorage
	apiDestroy api.DeployDestroy
	flags      *KoolDeployDestroyFlags
}

// NewDeployDestroyCommand initializes new kool deploy Cobra command
func NewDeployDestroyCommand(destroy *KoolDeployDestroy) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "destroy",
		Short: "Delete an environment from Kool.dev Cloud",
		Long: `Schedule the deletion of the environment named by --domain (or
KOOL_DEPLOY_DOMAIN) from Kool.dev Cloud. It cannot be undone.

In a terminal it asks you to type the environment's domain to confirm;
any other answer, or none (Ctrl-D), fails with exit code 1 and deletes
nothing. Without a terminal (CI, a coding agent) or with --json, it never
asks: it needs --yes, and fails without it, before anything is deleted.`,
		Example: `kool cloud destroy --domain staging.example.com
kool cloud destroy --domain staging.example.com --yes`,
		Args: cobra.NoArgs,
		RunE: DefaultCommandRunFunction(destroy),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().BoolVarP(&destroy.flags.Yes, "yes", "y", false, "Destroy without asking to confirm (required without a terminal, and with --json)")

	return cmd
}

// NewKoolDeployDestroy creates a new pointer with default KoolDeployDestroy service dependencies
func NewKoolDeployDestroy() *KoolDeployDestroy {
	return &KoolDeployDestroy{
		*newDefaultKoolService(),
		environment.NewEnvStorage(),
		*api.NewDeployDestroy(),
		&KoolDeployDestroyFlags{},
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

	if err = d.confirm(domain); err != nil {
		return
	}

	d.apiDestroy.Query().Set("domain", domain)

	step := startStep(d.Shell(), "Destroying "+domain)
	if resp, err = d.apiDestroy.Call(); err != nil {
		step.Fail("Could not destroy " + domain)
		return
	}
	step.Stop()

	d.Shell().Success(fmt.Sprintf("%s Environment %s (ID: %d) scheduled for deletion.", ui.DefaultSymbols().Success, domain, resp.Environment.ID))

	if d.Shell().IsJSONOutput() {
		err = printJSONResult(d.Shell(), destroyResultJSON{
			Status:        "scheduled",
			Domain:        domain,
			EnvironmentID: resp.Environment.ID,
		})
	}

	return
}

// errDestroyNeedsYes is the code of a destroy refused for not being
// confirmed: without a terminal, nothing can be asked
const errDestroyNeedsYes = "confirmation_required"

// confirm makes sure the environment is meant to go: --yes, or the domain
// typed back in a terminal. It never asks without a terminal or with
// --json: it fails instead, so that nothing waits for an answer that never
// comes (CI, coding agents).
func (d *KoolDeployDestroy) confirm(domain string) error {
	if d.flags.Yes {
		return nil
	}

	sh := d.Shell()

	if sh.IsJSONOutput() || !sh.IsTerminal() {
		return shell.FieldsError{
			Err: fmt.Errorf("kool cloud destroy needs --yes when not running in a terminal (or with --json): it deletes the environment %s for good; nothing was deleted", domain),
			Fields: map[string]string{
				"code": errDestroyNeedsYes,
				"hint": "Run it again with --yes to confirm the deletion.",
			},
		}
	}

	sh.Warning(fmt.Sprintf("%s This deletes the environment %s from Kool.dev Cloud. It cannot be undone.", ui.DefaultSymbols().Warning, domain))
	sh.Printf("Type the domain to confirm: ")

	answer, err := bufio.NewReader(sh.InStream()).ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || answer == "") {
		// Ctrl-D, or stdin closed: nothing was answered. This fails the
		// command (exit 1), unlike the shell.ErrUserCancelled other
		// prompts return, which ends them cleanly (exit 0): a script or
		// an agent must be able to tell a destroy that did not happen
		// from one that did.
		sh.Println()
		return fmt.Errorf("cancelled: %s was not destroyed, nothing was deleted", domain)
	}

	if strings.TrimSpace(answer) != domain {
		return fmt.Errorf("%q is not %s: nothing was deleted", strings.TrimSpace(answer), domain)
	}

	return nil
}

// destroyResultJSON is what kool cloud destroy prints on stdout with
// --output json
type destroyResultJSON struct {
	Status        string `json:"status"`
	Domain        string `json:"domain"`
	EnvironmentID int    `json:"environment_id"`
}
