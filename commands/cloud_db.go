package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

// DatabasesAPI is what kool cloud db calls
type DatabasesAPI interface {
	List(ctx context.Context) ([]api.Database, []json.RawMessage, error)
	Secret(ctx context.Context, ref string) (*api.DatabaseSecret, json.RawMessage, error)
}

// NewCloudDBCommand initializes the kool cloud db command and its
// subcommands
func NewCloudDBCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "db COMMAND",
		Short: "List databases and read their credentials",
		Long: `Commands for the databases of your team on Kool.dev Cloud: the managed
databases Kool.dev Cloud runs in a cluster, and the shared databases of your
environments' services.

A database is named by its id or its name, as 'kool cloud db list' and the
dashboard show them. The API token (KOOL_API_TOKEN) needs the 'database'
permission. A token scoped to one environment reaches only the managed
databases linked to that environment, and that environment's shared ones.`,
		Args: cobra.NoArgs,

		DisableFlagsInUseLine: true,
	}

	cmd.AddCommand(NewCloudDBListCommand(NewKoolCloudDBList()))
	cmd.AddCommand(NewCloudDBSecretCommand(NewKoolCloudDBSecret()))
	asCommandGroup(cmd)

	return cmd
}

// cloudCommandSkipsDomain tells whether cmd needs no environment domain: a
// tunnel to a database, and the kool cloud db and kool cloud watch commands
func cloudCommandSkipsDomain(cmd *cobra.Command) bool {
	if cmd.Name() == "deployment-status" || tunnelSkipsDomain(cmd) || isCloudAuthCommand(cmd) || isCloudWatchCommand(cmd) {
		return true
	}

	for c := cmd; c != nil; c = c.Parent() {
		if c.Name() == "db" && c.Parent() != nil && c.Parent().Name() == "cloud" {
			return true
		}
	}

	return false
}

// KoolCloudDBList lists the databases the token reaches
type KoolCloudDBList struct {
	DefaultKoolService

	env   environment.EnvStorage
	api   DatabasesAPI
	table shell.TableWriter
}

// NewKoolCloudDBList creates the kool cloud db list service with its
// default dependencies
func NewKoolCloudDBList() *KoolCloudDBList {
	return &KoolCloudDBList{
		*newDefaultKoolService(),
		environment.NewEnvStorage(),
		api.NewDatabases(),
		shell.NewTableWriter(),
	}
}

// NewCloudDBListCommand initializes the kool cloud db list command
func NewCloudDBListCommand(l *KoolCloudDBList) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the databases your API token reaches",
		Long: `Lists the databases your API token reaches: name, kind (managed or shared),
engine, version, status, where it runs (the cluster of a managed database, the
environment and service of a shared one) and id.

With --json, the rows are printed on stdout as one JSON array, as Kool.dev
Cloud returns them, including the command that opens a tunnel to each one.`,
		Example: `  kool cloud db list
  kool cloud db list --json`,
		Args: cobra.NoArgs,
		RunE: DefaultCommandRunFunction(l),

		DisableFlagsInUseLine: true,
	}
}

// Execute lists the databases
func (l *KoolCloudDBList) Execute(args []string) (err error) {
	wait := startWait(l.Shell(), "Listing databases")
	rows, raw, err := l.api.List(context.Background())
	wait.Stop()
	if err != nil {
		return explainDatabaseError(err, "list", "Meanwhile, the dashboard lists your databases, under Clusters.")
	}

	if l.Shell().IsJSONOutput() {
		return printJSONResult(l.Shell(), raw)
	}

	if len(rows) == 0 {
		l.Shell().Println("No databases this API token can reach.")
		return
	}

	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind == api.DatabaseKindManaged
		}
		return rows[i].Name < rows[j].Name
	})

	l.table.SetWriter(l.Shell().OutStream())
	l.table.AppendHeader("Name", "Kind", "Engine", "Version", "Status", "Where", "ID")
	for _, row := range rows {
		l.table.AppendRow(row.Name, row.Kind, row.Engine, dash(row.Version), dash(row.Status), databaseWhere(row), row.ID)
	}
	l.table.Render()

	return
}

// databaseWhere is where a database runs: the cluster of a managed one, the
// environment and service of a shared one
func databaseWhere(row api.Database) string {
	if row.Kind == api.DatabaseKindShared {
		if row.Environment == "" {
			return "-"
		}
		if row.Service == "" {
			return row.Environment
		}
		return fmt.Sprintf("%s (service %s)", row.Environment, row.Service)
	}

	if row.Cluster != "" {
		return "cluster " + row.Cluster
	}
	if row.ClusterID != 0 {
		return fmt.Sprintf("cluster %d", row.ClusterID)
	}
	return "-"
}

func dash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// KoolCloudDBSecretFlags holds the flags of kool cloud db secret
type KoolCloudDBSecretFlags struct {
	Field string
}

// KoolCloudDBSecret prints the credentials of a database
type KoolCloudDBSecret struct {
	DefaultKoolService
	Flags *KoolCloudDBSecretFlags

	env environment.EnvStorage
	api DatabasesAPI
}

// NewKoolCloudDBSecret creates the kool cloud db secret service with its
// default dependencies
func NewKoolCloudDBSecret() *KoolCloudDBSecret {
	return &KoolCloudDBSecret{
		*newDefaultKoolService(),
		&KoolCloudDBSecretFlags{},
		environment.NewEnvStorage(),
		api.NewDatabases(),
	}
}

// secretFields are the values --field prints on their own
var secretFields = []string{"host", "port", "database", "username", "password", "url"}

// NewCloudDBSecretCommand initializes the kool cloud db secret command
func NewCloudDBSecretCommand(s *KoolCloudDBSecret) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secret ID|NAME",
		Short: "Print the credentials of a database",
		Long: `Prints the credentials an application uses to connect to the database ID or
NAME (as 'kool cloud db list' shows it): host, port, database, username,
password and a connection URL. The host is the address inside the cluster;
from your machine, open a tunnel with 'kool cloud tunnel --database NAME'.

The credentials are printed on stdout only; with --json, as one JSON object
(with --field, an object holding that one field).

Every read is recorded in your team's activity log. Admin passwords are never
returned: an engine with no application user has no password here.`,
		Example: `  kool cloud db secret db-orders
  kool cloud db secret 42 --field password
  kool cloud db secret db-orders --json`,
		Args: cobra.ExactArgs(1),
		RunE: DefaultCommandRunFunction(s),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().StringVar(&s.Flags.Field, "field", "", "Print only this value: "+strings.Join(secretFields, ", "))

	return cmd
}

// Execute prints the credentials of a database
func (s *KoolCloudDBSecret) Execute(args []string) (err error) {
	ref := strings.TrimSpace(args[0])
	if !validDatabaseRef(ref) {
		return errors.New("pass the id or the name of a database, as 'kool cloud db list' shows it")
	}

	field := strings.ToLower(strings.TrimSpace(s.Flags.Field))
	if field != "" && !contains(secretFields, field) {
		return fmt.Errorf("--field takes one of: %s", strings.Join(secretFields, ", "))
	}

	wait := startWait(s.Shell(), "Reading the credentials of "+ref)
	secret, raw, err := s.api.Secret(context.Background(), ref)
	wait.Stop()
	if err != nil {
		return explainDatabaseError(err, "secret", "Meanwhile, 'kool cloud tunnel --database ID --show-password' prints the credentials of a managed database.")
	}

	if field != "" {
		value := secretField(secret, field)
		if value == "" {
			return fmt.Errorf("database %s has no %s%s", secret.Name, field, noteSuffix(secret.Note))
		}
		if s.Shell().IsJSONOutput() {
			var typed any = value
			if field == "port" {
				typed = secret.Port
			}
			return printJSONResult(s.Shell(), map[string]any{field: typed})
		}
		s.Shell().Println(value)
		return
	}

	if s.Shell().IsJSONOutput() {
		return printJSONResult(s.Shell(), raw)
	}

	out := s.Shell()
	out.Println(fmt.Sprintf("Database %s (%s, %s)", secret.Name, secret.Engine, secret.Kind))
	for _, line := range [][2]string{
		{"Host", secret.Host},
		{"Port", fmt.Sprint(secret.Port)},
		{"Database", secret.Database},
		{"Username", secret.Username},
		{"Password", secret.Password},
		{"URL", secret.URL},
	} {
		out.Println(fmt.Sprintf("  %-9s %s", line[0]+":", dash(line[1])))
	}
	if secret.Note != "" {
		out.Println("Note: " + secret.Note)
	}
	out.Info("The host is inside the cluster. From your machine: ", out.Copyable("kool cloud tunnel --database "+secret.Name))

	return
}

func secretField(secret *api.DatabaseSecret, field string) string {
	switch field {
	case "host":
		return secret.Host
	case "port":
		if secret.Port == 0 {
			return ""
		}
		return fmt.Sprint(secret.Port)
	case "database":
		return secret.Database
	case "username":
		return secret.Username
	case "password":
		return secret.Password
	case "url":
		return secret.URL
	}
	return ""
}

func noteSuffix(note string) string {
	if note = strings.TrimSpace(note); note == "" {
		return ""
	}
	return ": " + note
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// explainDatabaseError adds the hint of a known database error code to an
// API error; the message itself is Kool.dev Cloud's, as it is. A 404 with no
// code comes from a Kool.dev Cloud without the kool cloud db endpoints: every
// database miss of one that has them carries a code.
func explainDatabaseError(err error, command, meanwhile string) error {
	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) {
		return err
	}

	if apiErr.Status == http.StatusNotFound && strings.TrimSpace(apiErr.Code) == "" {
		apiErr.Message = fmt.Sprintf("this Kool.dev Cloud version doesn't support 'kool cloud db %s' yet", command)
		apiErr.Hint = meanwhile
		return err
	}

	if strings.TrimSpace(apiErr.Hint) == "" {
		apiErr.Hint = api.DatabaseErrorHint(apiErr.Code)
	}

	return err
}
