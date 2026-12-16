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
	Team         string // env: KOOL_CLOUD_TEAM
	Project      string // env: KOOL_CLOUD_PROJECT
}

type Cloud struct {
	DefaultKoolService

	flags *KoolCloudFlags
	env   environment.EnvStorage
	auth  cloudAuth
}

func NewCloud() *Cloud {
	return &Cloud{
		*newDefaultKoolService(),
		&KoolCloudFlags{},
		environment.NewEnvStorage(),
		cloudAuth{},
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
	cloudCmd.AddCommand(NewCloudLoginCommand(cloud))
	cloudCmd.AddCommand(NewCloudLogoutCommand(cloud))
	cloudCmd.AddCommand(NewCloudWhoamiCommand(cloud))

	root.AddCommand(cloudCmd)
}

// NewCloudCommand initializes new kool cloud command
func NewCloudCommand(cloud *Cloud) (cloudCmd *cobra.Command) {
	cloudCmd = &cobra.Command{
		Use:   "cloud COMMAND [flags]",
		Short: "Interact with Kool.dev Cloud and manage your deployments.",
		Long: `The cloud subcommand encapsulates a set of APIs to interact with Kool.dev Cloud and deploy, access and tail logs from your deployments.

Authentication: run kool cloud login to act as yourself, in every team you belong to,
or set an API token in the KOOL_API_TOKEN environment variable. Prefer it over the --token
flag, whose value shows up in the process list (ps) and in your shell history.
Precedence: --token, then your login, then KOOL_API_TOKEN (see kool cloud login --help).`,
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

			// which token: --token, then the login, then KOOL_API_TOKEN
			// (cloud_auth.go); login and logout handle their own
			target := applyCloudTarget(cloud.env, cloud.flags.Team, cloud.flags.Project)
			if !isCloudAuthCommand(cmd) || cmd.Name() == "whoami" {
				var warning string
				cloud.auth, warning = resolveCloudAuth(cloud.env, cloud.flags.Token)
				cloud.auth.target = target
				if warning != "" {
					_, _ = fmt.Fprintln(cloud.Shell().ErrStream(), warning)
				}
				if cloud.auth.source == "" && requiredFlags {
					err = cloud.auth.missingTokenError()
					return
				}
				if !isCloudAuthCommand(cmd) {
					if notice := cloud.auth.notice(); notice != "" {
						_, _ = fmt.Fprintln(cloud.Shell().ErrStream(), notice)
					}
				}
			}

			return
		},
	}

	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.Token, "token", "", "", "Token to authenticate with Kool.dev Cloud API. Prefer the KOOL_API_TOKEN environment variable, read when --token is not given: a --token value shows up in the process list")
	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.DeployDomain, "domain", "", "", "Environment domain name to deploy to")
	cloudCmd.PersistentFlags().StringVar(&cloud.flags.Team, "team", "", "With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)")
	cloudCmd.PersistentFlags().StringVar(&cloud.flags.Project, "project", "", "With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)")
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
