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

	// in the order kool cloud --help lists them: how a deploy goes, then
	// how to reach what it deployed
	deployCommands := []*cobra.Command{
		NewSetupCommand(NewKoolCloudSetup()),
		NewCloudBuildCommand(NewKoolDeploy(cloud)),
		NewDeployCommand(NewKoolDeploy(cloud)),
		NewDeployDestroyCommand(NewKoolDeployDestroy()),
	}
	accessCommands := []*cobra.Command{
		NewDeployLogsCommand(NewKoolDeployLogs()),
		NewDeployExecCommand(NewKoolDeployExec()),
		NewCloudTunnelCommand(NewKoolCloudTunnel()),
		NewCloudDBCommand(),
	}

	for _, cmd := range deployCommands {
		cmd.GroupID = cloudGroupDeploy
		cloudCmd.AddCommand(cmd)
	}
	for _, cmd := range accessCommands {
		cmd.GroupID = cloudGroupAccess
		cloudCmd.AddCommand(cmd)
	}

	root.AddCommand(cloudCmd)
}

// Command groups of kool cloud --help
const (
	cloudGroupDeploy = "cloud-deploy"
	cloudGroupAccess = "cloud-access"
)

// NewCloudCommand initializes new kool cloud command
func NewCloudCommand(cloud *Cloud) (cloudCmd *cobra.Command) {
	cloudCmd = &cobra.Command{
		Use:   "cloud COMMAND [flags]",
		Short: "Deploy and manage apps on Kool.dev Cloud",
		Long: `Deploy the app in this folder to Kool.dev Cloud, then reach what you
deployed: the logs and a shell of its containers, a tunnel to a port or to a
database.

Pick the environment with --domain, or set KOOL_DEPLOY_DOMAIN. Authenticate
with the KOOL_API_TOKEN environment variable: prefer it over --token, whose
value shows up in the process list (ps) and in your shell history.

--json (the same as --output json) prints the result as JSON on stdout and
progress on stderr; a failure is one JSON object (error, code, hint, docs_url)
on stderr.`,
		Example: `kool cloud setup
kool cloud deploy --domain app.example.com
kool cloud logs app --follow
kool cloud exec app -- sh`,
		Annotations: map[string]string{
			annotationEnv: "KOOL_API_TOKEN\tAPI token of your Kool.dev Cloud team (required)\n" +
				"KOOL_DEPLOY_DOMAIN\tThe environment to act on, instead of --domain",
		},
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

			if hasCommands(cmd) {
				// kool cloud, kool cloud db: they only show their help, or
				// refuse an unknown command, and need no token nor domain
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

	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.Token, "token", "", "", "Kool.dev Cloud API token; prefer the KOOL_API_TOKEN environment variable, as a --token value shows up in the process list")
	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.DeployDomain, "domain", "", "", "Domain of the environment to act on (or KOOL_DEPLOY_DOMAIN)")
	cloudCmd.PersistentFlags().BoolVar(&cloud.flags.JSON, "json", false, "Machine-readable output, the same as --output json: the result as JSON on stdout, progress on stderr")

	cloudCmd.AddGroup(
		&cobra.Group{ID: cloudGroupDeploy, Title: "Deploy"},
		&cobra.Group{ID: cloudGroupAccess, Title: "Inspect and access"},
	)
	asCommandGroup(cloudCmd)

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
