package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
)

// maxSecretBytes is the largest value Kool.dev Cloud takes
const maxSecretBytes = 16 << 10

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// SecretsAPI is what kool cloud secret calls
type SecretsAPI interface {
	List(ctx context.Context, environment string) (*api.SecretList, json.RawMessage, error)
	Set(ctx context.Context, environment, name, value string) (*api.SecretChange, json.RawMessage, error)
	Remove(ctx context.Context, environment, name string) (*api.SecretChange, json.RawMessage, error)
}

// NewCloudSecretCommand initializes the kool cloud secret command and its
// subcommands
func NewCloudSecretCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secret COMMAND",
		Short: "Set, list and remove the secrets of an environment",
		Long: `Commands for the secrets of an environment on Kool.dev Cloud: environment
variables, such as API keys, whose value can be set, replaced or removed, but
never read back.

The environment is the one of --domain or KOOL_DEPLOY_DOMAIN. The API token
needs the 'secrets' permission, which a token with every permission and a
'kool cloud login' don't have until someone selects it on the token's page.

The environment's own code, and anyone who may run commands in it, can read
the values. They are not available while images are built.`,
		Args: cobra.NoArgs,

		DisableFlagsInUseLine: true,
	}

	cmd.AddCommand(NewCloudSecretListCommand(NewKoolCloudSecretList()))
	cmd.AddCommand(NewCloudSecretSetCommand(NewKoolCloudSecretSet()))
	cmd.AddCommand(NewCloudSecretRemoveCommand(NewKoolCloudSecretRemove()))
	asCommandGroup(cmd)

	return cmd
}

// KoolCloudSecretList lists the names of an environment's secrets
type KoolCloudSecretList struct {
	DefaultKoolService

	env   environment.EnvStorage
	api   SecretsAPI
	table shell.TableWriter
}

// NewKoolCloudSecretList creates the kool cloud secret list service with its
// default dependencies
func NewKoolCloudSecretList() *KoolCloudSecretList {
	return &KoolCloudSecretList{
		*newDefaultKoolService(),
		environment.NewEnvStorage(),
		api.NewSecrets(),
		shell.NewTableWriter(),
	}
}

// NewCloudSecretListCommand initializes the kool cloud secret list command
func NewCloudSecretListCommand(l *KoolCloudSecretList) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the names of an environment's secrets",
		Long: `Lists the names of the environment's secrets and when each one was last set,
never a value. It also says when the environment needs a redeploy or a restart
to see them as they are now.`,
		Example: `  kool cloud secret list --domain app.example.com
  kool cloud secret list --domain app.example.com --json`,
		Args: cobra.NoArgs,
		RunE: DefaultCommandRunFunction(l),

		DisableFlagsInUseLine: true,
	}
}

// Execute lists the secrets
func (l *KoolCloudSecretList) Execute(args []string) (err error) {
	domain := l.env.Get("KOOL_DEPLOY_DOMAIN")

	wait := startWait(l.Shell(), "Listing secrets")
	list, raw, err := l.api.List(context.Background(), domain)
	wait.Stop()
	if err != nil {
		return explainSecretError(err)
	}

	if l.Shell().IsJSONOutput() {
		return printJSONResult(l.Shell(), raw)
	}

	if len(list.Secrets) == 0 {
		l.Shell().Println("No secrets in " + domain + ".")
	} else {
		l.table.SetWriter(l.Shell().OutStream())
		l.table.AppendHeader("Name", "Last set")
		for _, secret := range list.Secrets {
			l.table.AppendRow(secret.Name, dash(secret.UpdatedAt))
		}
		l.table.Render()
	}

	sayPending(l.Shell(), list.Pending)

	return
}

// KoolCloudSecretSet sets one secret of an environment
type KoolCloudSecretSet struct {
	DefaultKoolService

	env    environment.EnvStorage
	api    SecretsAPI
	prompt shell.PromptPassword
}

// NewKoolCloudSecretSet creates the kool cloud secret set service with its
// default dependencies
func NewKoolCloudSecretSet() *KoolCloudSecretSet {
	return &KoolCloudSecretSet{
		*newDefaultKoolService(),
		environment.NewEnvStorage(),
		api.NewSecrets(),
		shell.NewPromptPassword(),
	}
}

// NewCloudSecretSetCommand initializes the kool cloud secret set command
func NewCloudSecretSetCommand(s *KoolCloudSecretSet) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "set NAME",
		Short: "Set or replace a secret",
		Long: `Sets the secret NAME of the environment, or replaces its value. The value is
asked for without showing it or, without a terminal, read from stdin. It is
never an argument: those show up in the process list and in your shell history.

One line break at the end of what comes from stdin is left out. A value may
have several lines, up to 16 KB.`,
		Example: `  kool cloud secret set STRIPE_KEY --domain app.example.com
  kool cloud secret set STRIPE_KEY --domain app.example.com < stripe.key
  op read op://team/stripe/key | kool cloud secret set STRIPE_KEY --domain app.example.com`,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 || len(args) == 1 && strings.Contains(args[0], "=") {
				// what came along may be the value, so it isn't repeated
				return errors.New("pass only the name of the secret: its value is asked for, or read from stdin")
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: DefaultCommandRunFunction(s),

		DisableFlagsInUseLine: true,
	}

	// a value that starts with a dash is parsed as a flag, before Args, and
	// the parser's own error repeats it
	cmd.SetFlagErrorFunc(func(cmd *cobra.Command, _ error) error {
		return newUsageError(cmd, errors.New("a flag is unknown or not valid; it isn't repeated here, as it may be the value. Pass only the name of the secret: its value is asked for, or read from stdin"))
	})

	return cmd
}

// Execute sets the secret
func (s *KoolCloudSecretSet) Execute(args []string) (err error) {
	name := args[0]
	if err = validSecretName(name); err != nil {
		return
	}

	value, err := s.value(name)
	if err != nil {
		return
	}

	domain := s.env.Get("KOOL_DEPLOY_DOMAIN")
	wait := startWait(s.Shell(), "Setting "+name)
	change, raw, err := s.api.Set(context.Background(), domain, name, value)
	wait.Stop()
	if err != nil {
		return explainSecretError(err)
	}

	if s.Shell().IsJSONOutput() {
		return printJSONResult(s.Shell(), raw)
	}

	done := "replaced"
	if change.Created {
		done = "set"
	}
	s.Shell().Success(fmt.Sprintf("Secret %s %s in %s.", name, done, domain))
	sayPending(s.Shell(), change.Pending)

	return
}

// value asks for the value, or reads it from stdin when that is no terminal.
// Only stdin and stderr, where the prompt goes, matter: with stdout sent to a
// file, reading a terminal's stdin as it is would show what is typed.
func (s *KoolCloudSecretSet) value(name string) (value string, err error) {
	if ui.IsTerminal(s.Shell().InStream()) {
		if !ui.IsTerminal(s.Shell().ErrStream()) {
			return "", errors.New("the value can't be asked for with stderr redirected: leave stderr in the terminal, or pipe the value to this command")
		}
		if value, err = s.prompt.Password("Value of " + name); err != nil {
			return
		}
	} else {
		var text []byte
		if text, err = io.ReadAll(io.LimitReader(s.Shell().InStream(), maxSecretBytes+3)); err != nil {
			return "", fmt.Errorf("the value can't be read from stdin: %v", err)
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(text), "\n"), "\r")
	}

	if value == "" {
		return "", errors.New("the value is empty: type it when asked, or pipe it to this command. To remove a secret, use 'kool cloud secret rm'")
	}
	if len(value) > maxSecretBytes {
		return "", errors.New("the value is larger than 16 KB")
	}
	if !utf8.ValidString(value) {
		// sent as JSON, its invalid bytes would be replaced without a word
		return "", errors.New("the value isn't valid UTF-8 text: convert it, or encode it (as base64, for example)")
	}

	return
}

// KoolCloudSecretRemoveFlags holds the flags of kool cloud secret rm
type KoolCloudSecretRemoveFlags struct {
	Yes bool
}

// KoolCloudSecretRemove removes one secret of an environment
type KoolCloudSecretRemove struct {
	DefaultKoolService
	Flags *KoolCloudSecretRemoveFlags

	env    environment.EnvStorage
	api    SecretsAPI
	prompt shell.PromptSelect
}

// NewKoolCloudSecretRemove creates the kool cloud secret rm service with its
// default dependencies
func NewKoolCloudSecretRemove() *KoolCloudSecretRemove {
	return &KoolCloudSecretRemove{
		*newDefaultKoolService(),
		&KoolCloudSecretRemoveFlags{},
		environment.NewEnvStorage(),
		api.NewSecrets(),
		shell.NewPromptSelect(),
	}
}

// NewCloudSecretRemoveCommand initializes the kool cloud secret rm command
func NewCloudSecretRemoveCommand(r *KoolCloudSecretRemove) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rm NAME",
		Short: "Remove a secret",
		Long: `Removes the secret NAME of the environment. Its value can't be brought back, so
it asks first; without a terminal, it needs --yes. What is running keeps the
value until the next deploy.`,
		Example: `  kool cloud secret rm STRIPE_KEY --domain app.example.com
  kool cloud secret rm STRIPE_KEY --domain app.example.com --yes`,
		Args: cobra.ExactArgs(1),
		RunE: DefaultCommandRunFunction(r),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().BoolVarP(&r.Flags.Yes, "yes", "y", false, "Remove it without asking")

	return cmd
}

// Execute removes the secret
func (r *KoolCloudSecretRemove) Execute(args []string) (err error) {
	name, domain := args[0], r.env.Get("KOOL_DEPLOY_DOMAIN")
	if err = validSecretName(name); err != nil {
		return
	}

	if !r.Flags.Yes {
		if !r.Shell().IsTerminal() || r.Shell().IsJSONOutput() {
			return errors.New("removing a secret can't be undone: confirm it with --yes")
		}
		var confirmed bool
		if confirmed, err = r.prompt.Confirm("Remove the secret %s of %s? Its value can't be brought back.", name, domain); err != nil {
			return
		}
		if !confirmed {
			return shell.ErrUserCancelled
		}
	}

	wait := startWait(r.Shell(), "Removing "+name)
	change, raw, err := r.api.Remove(context.Background(), domain, name)
	wait.Stop()
	if err != nil {
		return explainSecretError(err)
	}

	if r.Shell().IsJSONOutput() {
		return printJSONResult(r.Shell(), raw)
	}

	r.Shell().Success(fmt.Sprintf("Secret %s removed from %s.", name, domain))
	sayPending(r.Shell(), change.Pending)

	return
}

func validSecretName(name string) error {
	if len(name) > 255 || !secretName.MatchString(name) {
		return errors.New("a secret's name has letters, numbers and underscores, and doesn't start with a number")
	}
	return nil
}

// sayPending says what the running environment needs to see the secrets as
// they are now
func sayPending(sh shell.Shell, pending string) {
	switch pending {
	case api.SecretsPendingFirstDeploy:
		sh.Info("The environment gets them with its first deploy.")
	case api.SecretsPendingRestart:
		sh.Info("The running containers have the old value until the environment is stopped and started, or deployed again.")
	case api.SecretsPendingRedeploy:
		sh.Info("The running containers see this after the next deploy: ", sh.Copyable("kool cloud deploy"))
	}
}

// explainSecretError adds what to do to an API error that doesn't say so
func explainSecretError(err error) error {
	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) || strings.TrimSpace(apiErr.Hint) != "" {
		return err
	}

	switch apiErr.Status {
	case http.StatusForbidden:
		apiErr.Hint = "The API token needs the 'secrets' permission. Select it on the token's page in the dashboard."
	case http.StatusNotFound:
		apiErr.Hint = "Check the domain and, with rm, the name: 'kool cloud secret list' shows them. A Kool.dev Cloud version without secrets answers the same."
	}

	return err
}
