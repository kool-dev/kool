package commands

import (
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/cloud/k8s"

	"github.com/spf13/cobra"
)

// KoolDeployExec holds handlers and functions for using Deploy API
type KoolDeployExec struct {
	DefaultKoolService
	Flags *KoolDeployExecFlags
	env   environment.EnvStorage
	cloud k8s.K8S
}

// KoolDeployExecFlags holds flags to kool deploy exec command
type KoolDeployExecFlags struct {
	Container string
}

// NewDeployExecCommand inits Cobra command for kool deploy exec
func NewDeployExecCommand(deployExec *KoolDeployExec) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "exec SERVICE [--] [COMMAND] [ARG...]",
		Short: "Run a command in a deployed service container",
		Long: `Runs COMMAND (bash when none is given) in the SERVICE container that 'kool
cloud deploy' deployed to the environment, like an SSH session: in a terminal
it is interactive.`,
		Example: `kool cloud exec app -- sh
kool cloud exec app -- php artisan migrate --force`,
		Args: cobra.MinimumNArgs(1),
		RunE: DefaultCommandRunFunction(deployExec),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().SetInterspersed(false)
	cmd.Flags().StringVarP(&deployExec.Flags.Container, "container", "c", "default", "Container target.")
	return
}

// NewKoolDeployExec creates a new pointer with default KoolDeployExec service dependencies
func NewKoolDeployExec() *KoolDeployExec {
	return &KoolDeployExec{
		*newDefaultKoolService(),
		&KoolDeployExecFlags{"default"},
		environment.NewEnvStorage(),
		k8s.NewDefaultK8S(),
	}
}

// Execute runs the deploy exec logic - integrating with Deploy API
func (e *KoolDeployExec) Execute(args []string) (err error) {
	var (
		domain, service, cloudService string

		kubectl builder.Command
	)

	if len(args) == 0 {
		err = fmt.Errorf("KoolDeployExec.Execute: required at least one argument")
		return
	}

	service = args[0]
	args = args[1:]

	// flags parsing stops at SERVICE, so in "kool cloud exec SERVICE -- COMMAND"
	// the "--" reaches us as an argument; it is not part of the command
	if len(args) > 0 && args[0] == "--" {
		args = args[1:]
	}

	if err = applyCloudAPIURL(e.env, e.Shell(), false); err != nil {
		return
	}

	if domain = e.env.Get("KOOL_DEPLOY_DOMAIN"); domain == "" {
		err = fmt.Errorf("missing deploy domain (env KOOL_DEPLOY_DOMAIN)")
		return
	}

	cluster := e.env.Get("KOOL_CLOUD_CLUSTER")

	// the spinner ends before the session starts, and on every way out
	wait := startWait(e.Shell(), "Connecting to "+service)
	defer wait.Stop()

	if cloudService, err = e.cloud.Authenticate(domain, service, cluster); err != nil {
		return
	}

	defer e.cloud.Cleanup(e.Shell())

	kubectl, err = e.cloud.Kubectl(e.Shell())
	wait.Stop()
	if err != nil {
		return
	}

	// finish building exec command
	kubectl.AppendArgs("exec", "-i")
	if e.Shell().IsTerminal() {
		kubectl.AppendArgs("-t")
	}
	kubectl.AppendArgs(cloudService, "-c", e.Flags.Container)
	kubectl.AppendArgs("--")
	if len(args) == 0 {
		args = []string{"bash"}
	}
	kubectl.AppendArgs(args...)

	err = e.Shell().Interactive(kubectl)
	return
}
