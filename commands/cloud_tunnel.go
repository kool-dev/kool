package commands

import (
	"context"
	"errors"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/cloud/tunnel"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

// KoolCloudTunnelFlags holds the flags of kool cloud tunnel
type KoolCloudTunnelFlags struct {
	Database     string
	Port         int
	LocalPort    int
	ShowPassword bool
	JSON         bool
}

// KoolCloudTunnel opens a tunnel from a local port to a service of a
// deployed environment or to a managed database
type KoolCloudTunnel struct {
	DefaultKoolService
	Flags *KoolCloudTunnelFlags
	env   environment.EnvStorage

	api          tunnel.API
	newForwarder func() tunnel.Forwarder
	dialer       tunnel.ContextDialer
	resolve      tunnel.Resolver
	// signalContext is done on Ctrl-C or SIGTERM
	signalContext func(context.Context) (context.Context, context.CancelFunc)
	// tune adjusts the run options; tests use it for short intervals
	tune func(*tunnel.Options)
}

// NewKoolCloudTunnel creates the kool cloud tunnel service with its
// default dependencies
func NewKoolCloudTunnel() *KoolCloudTunnel {
	return &KoolCloudTunnel{
		*newDefaultKoolService(),
		&KoolCloudTunnelFlags{},
		environment.NewEnvStorage(),
		api.NewTunnels(),
		tunnel.NewKubeForwarder,
		nil,
		nil,
		func(ctx context.Context) (context.Context, context.CancelFunc) {
			return signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		},
		nil,
	}
}

// NewCloudTunnelCommand initializes the kool cloud tunnel command
func NewCloudTunnelCommand(t *KoolCloudTunnel) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "tunnel [SERVICE] [--database ID|NAME]",
		Short: "Open a local port to a service of a Kool.dev Cloud environment or to a database",
		Long: `Opens a tunnel from a local port, on 127.0.0.1 only, to a port of SERVICE in
the environment set by --domain (or KOOL_DEPLOY_DOMAIN), or to the database
--database ID or NAME, as 'kool cloud db list' and the dashboard show it (no
domain needed). It prints the address to connect
to - a full URL for a database, with the password masked unless --show-password -
and stays open until Ctrl-C, reconnecting on the same local port if the
connection drops. Ctrl-C closes the tunnel and exits with status 0.

A tunnel lasts at most its session's maximum duration (8h): then it closes
itself and the command exits with status 1; run it again to reopen it. It
also exits with status 1 when Kool.dev Cloud ends the session.

A service listening on several ports needs --port. Without --local-port a
free local port is picked.

With --json, the connection details are printed on stdout as one JSON object
once the tunnel is open (the password only with --show-password), and
everything else goes to stderr.

The API token (KOOL_API_TOKEN) needs the 'exec' permission for a service and
the 'database' permission for a database.`,
		Example: `  kool cloud tunnel database --domain app.example.com
  kool cloud tunnel app --port 8080 --local-port 8080
  kool cloud tunnel --database db-orders
  kool cloud tunnel --database 42 --show-password --json`,
		Args: t.validateArgs,
		RunE: DefaultCommandRunFunction(t),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().StringVar(&t.Flags.Database, "database", "", "ID or NAME of the database to open a tunnel to, instead of a SERVICE (kool cloud db list shows them)")
	cmd.Flags().IntVar(&t.Flags.Port, "port", 0, "Port of the SERVICE to reach, when it listens on several")
	cmd.Flags().IntVar(&t.Flags.LocalPort, "local-port", 0, "Local port to listen on (127.0.0.1); a free one by default")
	cmd.Flags().BoolVar(&t.Flags.ShowPassword, "show-password", false, "Print the database password instead of masking it")
	cmd.Flags().BoolVar(&t.Flags.JSON, "json", false, "Print the connection details as one JSON object on stdout once open; everything else goes to stderr")

	return
}

// tunnelSkipsDomain tells whether cmd is a tunnel to a managed database,
// which needs no environment domain
func tunnelSkipsDomain(cmd *cobra.Command) bool {
	return cmd.Name() == "tunnel" && cmd.Flags().Changed("database")
}

func (t *KoolCloudTunnel) validateArgs(cmd *cobra.Command, args []string) error {
	database := cmd.Flags().Changed("database")

	switch {
	case database && len(args) > 0:
		return errors.New("pass either a SERVICE or --database ID|NAME, not both")
	case !database && len(args) == 0:
		return errors.New("missing the SERVICE to open a tunnel to (or --database ID|NAME for a database)")
	case len(args) > 1:
		return fmt.Errorf("expected one SERVICE, got %d arguments", len(args))
	case database && !validDatabaseRef(t.Flags.Database):
		return errors.New("--database takes the id or the name of a database, as 'kool cloud db list' shows it")
	case database && cmd.Flags().Changed("port"):
		return errors.New("--port is for a SERVICE tunnel; a database tunnel reaches the database port")
	case cmd.Flags().Changed("port") && (t.Flags.Port < 1 || t.Flags.Port > 65535):
		return fmt.Errorf("--port %d is not a valid port", t.Flags.Port)
	case t.Flags.LocalPort < 0 || t.Flags.LocalPort > 65535:
		return fmt.Errorf("--local-port %d is not a valid port", t.Flags.LocalPort)
	}

	return nil
}

// Execute opens the tunnel and serves it until Ctrl-C
func (t *KoolCloudTunnel) Execute(args []string) (err error) {
	jsonOutput := t.Flags.JSON || t.Shell().IsJSONOutput()
	if jsonOutput {
		// so a failure is reported as JSON on stderr too
		t.env.Set("KOOL_OUTPUT", "json")
	}

	if url := t.env.Get("KOOL_API_URL"); url != "" {
		api.SetBaseURL(url)
	}

	var req api.TunnelOpenRequest
	if ref := strings.TrimSpace(t.Flags.Database); ref != "" {
		// An id goes as database_id, which every panel with tunnels takes;
		// a name as database
		if id, idErr := strconv.ParseInt(ref, 10, 64); idErr == nil && id > 0 {
			req.DatabaseID = id
		} else {
			req.Database = ref
		}
	} else {
		if len(args) != 1 {
			return errors.New("missing the SERVICE to open a tunnel to")
		}
		if req.Domain = t.env.Get("KOOL_DEPLOY_DOMAIN"); req.Domain == "" {
			return errors.New("missing deploy domain - please set it via --domain or KOOL_DEPLOY_DOMAIN environment variable")
		}
		req.Service = args[0]
		req.Port = t.Flags.Port
		req.Cluster = t.env.Get("KOOL_CLOUD_CLUSTER")
	}

	options := tunnel.Options{
		Request:      req,
		LocalPort:    t.Flags.LocalPort,
		ShowPassword: t.Flags.ShowPassword,
		JSON:         jsonOutput,
		Out:          t.Shell().OutStream(),
		Err:          t.Shell().ErrStream(),
		API:          t.api,
		Forwarder:    t.newForwarder(),
		Dialer:       t.dialer,
		Resolve:      t.resolve,
		Verbose:      t.env.IsTrue("KOOL_VERBOSE"),
	}
	if t.tune != nil {
		t.tune(&options)
	}

	ctx, stop := t.signalContext(context.Background())
	defer stop()

	return tunnel.Run(ctx, options)
}

// databaseRefRe is a database id or name: letters, digits, '_', '-' and '.'
var databaseRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// validDatabaseRef tells whether ref can be a database id or name
func validDatabaseRef(ref string) bool {
	ref = strings.TrimSpace(ref)
	return len(ref) <= 120 && databaseRefRe.MatchString(ref) && ref != "0"
}
