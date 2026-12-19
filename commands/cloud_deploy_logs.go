package commands

import (
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/cloud/k8s"

	"github.com/spf13/cobra"
)

// KoolDeployLogs holds handlers and functions for using Deploy API
type KoolDeployLogs struct {
	DefaultKoolService
	Flags *KoolDeployLogsFlags
	env   environment.EnvStorage
	cloud k8s.K8S
}

// KoolDeployLogsFlags holds flags to kool deploy logs command
type KoolDeployLogsFlags struct {
	KoolLogsFlags
	Container string
}

// NewDeployLogsCommand inits Cobra command for kool deploy logs
func NewDeployLogsCommand(deployLogs *KoolDeployLogs) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "logs [OPTIONS] SERVICE",
		Short: "Show the logs of a deployed service container",
		Long: `Shows the logs of the SERVICE container that 'kool cloud deploy' deployed to
the environment. With --follow they keep streaming until Ctrl-C.`,
		Example: `kool cloud logs app
kool cloud logs app --follow --tail 100
kool cloud logs app --container worker`,
		Args: cobra.ExactArgs(1),
		RunE: DefaultCommandRunFunction(deployLogs),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().IntVarP(&deployLogs.Flags.Tail, "tail", "t", 25, "Number of lines to show from the end of the logs for each container. A value equal to 0 will show all lines.")
	cmd.Flags().BoolVarP(&deployLogs.Flags.Follow, "follow", "f", false, "Follow log output.")
	cmd.Flags().StringVarP(&deployLogs.Flags.Container, "container", "c", "default", "Container target.")
	return
}

// NewKoolDeployLogs creates a new pointer with default KoolDeployLogs service dependencies
func NewKoolDeployLogs() *KoolDeployLogs {
	return &KoolDeployLogs{
		*newDefaultKoolService(),
		&KoolDeployLogsFlags{KoolLogsFlags{25, false}, "default"},
		environment.NewEnvStorage(),
		k8s.NewDefaultK8S(),
	}
}

// Execute runs the deploy logs logic - integrating with API and K8S
func (e *KoolDeployLogs) Execute(args []string) (err error) {
	var (
		domain, service, cloudService string

		kubectl builder.Command
	)

	service = args[0]

	if err = applyCloudAPIURL(e.env, e.Shell(), false); err != nil {
		return
	}

	if domain = e.env.Get("KOOL_DEPLOY_DOMAIN"); domain == "" {
		err = fmt.Errorf("missing deploy domain (env KOOL_DEPLOY_DOMAIN)")
		return
	}

	cluster := e.env.Get("KOOL_CLOUD_CLUSTER")

	// the spinner ends before the logs stream, and on every way out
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

	kubectl.AppendArgs("logs")
	if e.Flags.Follow {
		kubectl.AppendArgs("-f")
	}
	if e.Flags.Tail > 0 {
		kubectl.AppendArgs("--tail", fmt.Sprintf("%d", e.Flags.Tail))
	}
	kubectl.AppendArgs(cloudService, "-c", e.Flags.Container)

	err = e.Shell().Interactive(kubectl)
	return
}
