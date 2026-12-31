package commands

import (
	"errors"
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

	// in the order kool cloud --help lists them: how a deploy goes, then
	// how to reach what it deployed
	deployCommands := []*cobra.Command{
		NewSetupCommand(NewKoolCloudSetup()),
		deploymentStatusCommand(),
		NewCloudBuildCommand(NewKoolDeploy(cloud)),
		NewDeployCommand(NewKoolDeploy(cloud)),
		NewDeployDestroyCommand(NewKoolDeployDestroy()),
	}
	accessCommands := []*cobra.Command{
		NewDeployLogsCommand(NewKoolDeployLogs()),
		NewDeployExecCommand(NewKoolDeployExec()),
		NewCloudTunnelCommand(NewKoolCloudTunnel()),
		NewCloudDBCommand(),
		NewCloudSecretCommand(),
	}
	monitorCommands := []*cobra.Command{
		NewCloudWatchCommand(),
	}
	accountCommands := []*cobra.Command{
		NewCloudLoginCommand(cloud),
		NewCloudWhoamiCommand(cloud),
		NewCloudLogoutCommand(cloud),
	}

	for _, cmd := range deployCommands {
		cmd.GroupID = cloudGroupDeploy
		cloudCmd.AddCommand(cmd)
	}
	for _, cmd := range accessCommands {
		cmd.GroupID = cloudGroupAccess
		cloudCmd.AddCommand(cmd)
	}
	for _, cmd := range monitorCommands {
		cmd.GroupID = cloudGroupMonitor
		cloudCmd.AddCommand(cmd)
	}
	for _, cmd := range accountCommands {
		cmd.GroupID = cloudGroupAccount
		cloudCmd.AddCommand(cmd)
	}

	root.AddCommand(cloudCmd)
}

// Command groups of kool cloud --help
const (
	cloudGroupDeploy  = "cloud-deploy"
	cloudGroupAccess  = "cloud-access"
	cloudGroupMonitor = "cloud-monitor"
	cloudGroupAccount = "cloud-account"
)

// NewCloudCommand initializes new kool cloud command
func NewCloudCommand(cloud *Cloud) (cloudCmd *cobra.Command) {
	cloudCmd = &cobra.Command{
		Use:   "cloud COMMAND [flags]",
		Short: "Deploy and manage apps on Kool.dev Cloud",
		Long: `Deploy the app in this folder to Kool.dev Cloud, then reach what you
deployed: the logs and a shell of its containers, a tunnel to a port or to a
database. Kool Watch checks that it stays up.

Authenticate with kool cloud login to act as yourself, in every team you
belong to, or with an API token in the KOOL_API_TOKEN environment variable:
prefer it over --token, whose value shows up in the process list (ps) and in
your shell history. Precedence: --token, then your login, then KOOL_API_TOKEN
(see kool cloud login --help).

--json (the same as --output json) prints the result as JSON on stdout and
progress on stderr; a failure is one JSON object (error, code, hint, docs_url)
on stderr.`,
		Example: `kool cloud login
kool cloud setup
kool cloud deploy --domain app.example.com
kool cloud logs app --follow
kool cloud exec app -- sh`,
		Annotations: map[string]string{
			annotationEnv: "KOOL_API_TOKEN\tAPI token of your Kool.dev Cloud team, used when you are not logged in\n" +
				"KOOL_DEPLOY_DOMAIN\tThe environment to act on, instead of --domain\n" +
				"KOOL_CLOUD_TEAM\tWith a login: the team to act on, instead of --team\n" +
				"KOOL_CLOUD_PROJECT\tWith a login: the project of a new environment, instead of --project",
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

	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.Token, "token", "", "", "Kool.dev Cloud API token, ahead of your login and KOOL_API_TOKEN; prefer the environment variable, as a --token value shows up in the process list")
	cloudCmd.PersistentFlags().StringVarP(&cloud.flags.DeployDomain, "domain", "", "", "Domain of the environment to act on (or KOOL_DEPLOY_DOMAIN)")
	cloudCmd.PersistentFlags().StringVar(&cloud.flags.Team, "team", "", "With a kool cloud login: the id of the team to act on, when the domain or database does not say (env: KOOL_CLOUD_TEAM)")
	cloudCmd.PersistentFlags().StringVar(&cloud.flags.Project, "project", "", "With a kool cloud login: the id or name of the project a new environment belongs to (env: KOOL_CLOUD_PROJECT)")
	cloudCmd.PersistentFlags().BoolVar(&cloud.flags.JSON, "json", false, "Machine-readable output, the same as --output json: the result as JSON on stdout, progress on stderr")

	cloudCmd.AddGroup(
		&cobra.Group{ID: cloudGroupDeploy, Title: "Deploy"},
		&cobra.Group{ID: cloudGroupAccess, Title: "Inspect and access"},
		&cobra.Group{ID: cloudGroupMonitor, Title: "Monitor"},
		&cobra.Group{ID: cloudGroupAccount, Title: "Account"},
	)
	asCommandGroup(cloudCmd)

	return
}

// jsonOutput applies --json, which is --output json; another --output with
// it is an error
func (c *Cloud) jsonOutput(cmd *cobra.Command) error {
	asked := c.flags.JSON
	// a command's own --json (kool cloud tunnel's) hides the cloud-wide
	// one, and must switch on JSON output just the same, before anything
	// (the KOOL_API_URL notice, say) prints on stdout
	if local := cmd.LocalNonPersistentFlags().Lookup("json"); local != nil && local.Changed && local.Value.String() == "true" {
		asked = true
	}
	if !asked {
		return nil
	}

	if output := cmd.Flags().Lookup("output"); output != nil && output.Changed && !strings.EqualFold(output.Value.String(), "json") {
		return errors.New("--json conflicts with the --output given: pass only one of them")
	}

	c.env.Set("KOOL_OUTPUT", "json")
	return nil
}
