package commands

import (
	"fmt"
	"kool-dev/kool/core/environment"
	"strings"

	"github.com/spf13/cobra"
)

// KoolCloudDeployFlags holds the flags for the kool cloud deploy command
type KoolCloudFlags struct {
	Token        string // env: KOOL_API_TOKEN
	DeployDomain string // env: KOOL_DEPLOY_DOMAIN
	JSON         bool   // same as --output json
}

type Cloud struct {
	DefaultKoolService

	flags *KoolCloudFlags
	env   environment.EnvStorage
}

func NewCloud() *Cloud {
	return &Cloud{
		*newDefaultKoolService(),
		&KoolCloudFlags{},
		environment.NewEnvStorage(),
	}
}

func AddKoolCloud(root *cobra.Command) {
	var (
		cloud    = NewCloud()
		cloudCmd = NewCloudCommand(cloud)
	)

	cloudCmd.AddCommand(NewDeployCommand(NewKoolDeploy(cloud)))
	cloudCmd.AddCommand(NewCloudBuildCommand(NewKoolDeploy(cloud)))
	cloudCmd.AddCommand(NewDeployExecCommand(NewKoolDeployExec()))
	cloudCmd.AddCommand(NewDeployDestroyCommand(NewKoolDeployDestroy()))
	cloudCmd.AddCommand(NewDeployLogsCommand(NewKoolDeployLogs()))
	cloudCmd.AddCommand(NewSetupCommand(NewKoolCloudSetup()))
	cloudCmd.AddCommand(NewCloudTunnelCommand(NewKoolCloudTunnel()))
	cloudCmd.AddCommand(NewCloudDBCommand())

	root.AddCommand(cloudCmd)
}

// NewCloudCommand initializes new kool cloud command
func NewCloudCommand(cloud *Cloud) (cloudCmd *cobra.Command) {
	cloudCmd = &cobra.Command{
		Use:   "cloud COMMAND [flags]",
		Short: "Interact with Kool.dev Cloud and manage your deployments.",
		Long: `The cloud subcommand encapsulates a set of APIs to interact with Kool.dev Cloud and deploy, access and tail logs from your deployments.

Authentication: the API token is read from the KOOL_API_TOKEN environment variable.
Prefer it over the --token flag, whose value shows up in the process list (ps) and in your shell history.`,
		Example: `kool cloud deploy`,
		//	add cobra usage help content
		DisableFlagsInUseLine: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) (err error) {
			// calls root PersistentPreRunE
			var (
				requiredFlags = cmd.Use != "setup"
				root          = cmd
			)

			for root.HasParent() {
				root = root.Parent()
			}

			// --json is --output json: set before the root's checks, so
			// even their errors come out as JSON
			if err = cloud.jsonOutput(cmd); err != nil {
				return
			}
			if err = root.PersistentPreRunE(cmd, args); err != nil {
				return
			}
			if err = cloud.jsonOutput(cmd); err != nil {
				return
			}

			if err = applyCloudAPIURL(cloud.env, cloud.Shell(), true); err != nil {
				return
			}

			// if no domain is set, we try to get it from the environment
			if cloud.flags.DeployDomain == "" && cloud.env.Get("KOOL_DEPLOY_DOMAIN") == "" {
				if requiredFlags && !cloudCommandSkipsDomain(cmd) {
					err = fmt.Errorf("missing deploy domain - please set it via --domain or KOOL_DEPLOY_DOMAIN environment variable")
					return
				}
			} else if cloud.flags.DeployDomain != "" {
				// shares the flag via environment variable
				cloud.env.Set("KOOL_DEPLOY_DOMAIN", cloud.flags.DeployDomain)
			}

			// if no token is set, we try to get it from the environment
			if cloud.flags.Token == "" && cloud.env.Get("KOOL_API_TOKEN") == "" {
				if requiredFlags {
					err = fmt.Errorf("missing Kool.dev Cloud API token - please set the KOOL_API_TOKEN environment variable (preferred over --token, whose value shows up in the process list)")
					return
				}
			} else if cloud.flags.Token != "" {
				cloud.env.Set("KOOL_API_TOKEN", cloud.flags.Token)
			}

			return
		},
	}

	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.Token, "token", "", "", "Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list")
	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.DeployDomain, "domain", "", "", "Environment domain name to deploy to")
	cloudCmd.PersistentFlags().BoolVar(&cloud.flags.JSON, "json", false, "Machine-readable output, the same as --output json: results on stdout, progress on stderr, and a failure as one JSON object (error, code, hint, docs_url) on stderr")

	return
}

// jsonOutput applies --json, which is --output json; another --output with
// it is an error
func (c *Cloud) jsonOutput(cmd *cobra.Command) error {
	if !c.flags.JSON {
		return nil
	}

	if output := cmd.Flags().Lookup("output"); output != nil && output.Changed && !strings.EqualFold(output.Value.String(), "json") {
		return fmt.Errorf("--json conflicts with --output %s: pass only one of them", output.Value.String())
	}

	c.env.Set("KOOL_OUTPUT", "json")
	return nil
}
