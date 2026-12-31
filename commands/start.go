package commands

import (
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/network"
	"kool-dev/kool/services/checker"
	"kool-dev/kool/services/proxy"
	"kool-dev/kool/services/updater"
	"strings"

	"github.com/spf13/cobra"
)

// KoolStartFlags holds the flags for the kool start command
type KoolStartFlags struct {
	Foreground bool
	Rebuild    bool
	Profile    string
}

// KoolStart holds handlers and functions for starting containers logic
type KoolStart struct {
	DefaultKoolService
	Flags *KoolStartFlags

	check      checker.Checker
	net        network.Handler
	envStorage environment.EnvStorage
	start      builder.Command

	rebuilder KoolService
}

// KoolRebuild holds handlers for updating the service's images
type KoolRebuild struct {
	DefaultKoolService

	pull, build builder.Command
}

// NewStartCommand initializes new kool start Cobra command
func NewStartCommand(start *KoolStart) (startCmd *cobra.Command) {
	startCmd = &cobra.Command{
		Use:        "start [SERVICE...]",
		SuggestFor: []string{"up"},
		Short:      "Start the containers of docker-compose.yml",
		Long: `Start one or more specified [SERVICE] containers. If no [SERVICE] is provided,
all containers are started. If the containers are already running, they are recreated.`,
		RunE: DefaultCommandRunFunction(CheckNewVersion(start, &updater.DefaultUpdater{RootCommand: rootCmd}, version == DEV_VERSION)),

		DisableFlagsInUseLine: true,
	}

	startCmd.Flags().BoolVarP(&start.Flags.Foreground, "foreground", "f", false, "Start containers in foreground mode")
	startCmd.Flags().BoolVarP(&start.Flags.Rebuild, "rebuild", "b", false, "Updates and builds service's images")
	startCmd.Flags().StringVarP(&start.Flags.Profile, "profile", "", "", "Specify a profile to enable")

	return
}

// NewKoolStart creates a new pointer with default KoolStart service
// dependencies.
func NewKoolStart() *KoolStart {
	defaultKoolService := newDefaultKoolService()
	return &KoolStart{
		*defaultKoolService,
		&KoolStartFlags{false, false, ""},
		checker.NewChecker(defaultKoolService.shell),
		network.NewHandler(defaultKoolService.shell),
		environment.NewEnvStorage(),
		builder.NewCommand("docker", "compose", "up", "--force-recreate"),
		&KoolRebuild{
			*newDefaultKoolService(),
			builder.NewCommand("docker", "compose", "pull"),
			builder.NewCommand("docker", "compose", "build", "--pull"),
		},
	}
}

func AddKoolStart(root *cobra.Command) {
	root.AddCommand(NewStartCommand(NewKoolStart()))
}

// Execute runs the rebuild logic
func (r *KoolRebuild) Execute(args []string) (err error) {
	if err = r.Shell().Interactive(r.pull, args...); err != nil {
		return
	}

	err = r.Shell().Interactive(r.build, args...)
	return
}

// Execute runs the start logic with incoming arguments
func (s *KoolStart) Execute(args []string) (err error) {
	if args, err = selectWorkspaceServices(s.envStorage, args); err != nil {
		return
	}

	if s.Flags.Rebuild {
		if err = s.rebuild(args); err != nil {
			return
		}
	}

	if len(s.Flags.Profile) > 0 {
		s.start.AppendArgs("--profile", s.Flags.Profile)
	}

	if !s.Flags.Foreground {
		s.start.AppendArgs("-d")
	}
	if isWorkspace(s.envStorage) {
		s.start.AppendArgs("--no-deps")
	}

	if err = s.checkDependencies(); err != nil {
		if strings.HasPrefix(err.Error(), "no configuration file provided: not found") {
			err = fmt.Errorf("could not find docker-compose.yml - check your current working directory.\n\n[err: %v]", err)
		}
		return
	}
	if err = recordCopyRuntime(s.envStorage); err != nil {
		return err
	}
	proxyManager := proxy.Local(s.Shell(), s.envStorage)
	finishProxy := func(bool) error { return nil }
	if proxyEnabled(s.envStorage) {
		var proxyErr error
		finishProxy, proxyErr = proxyManager.Prepare(args)
		if proxyErr != nil {
			return proxyErr
		}
	}
	defer func() {
		persistRoutes := err == nil && !s.Flags.Foreground
		if finishErr := finishProxy(persistRoutes); err == nil {
			err = finishErr
		}
	}()

	err = s.Shell().Interactive(s.start, args...)
	return
}

func (s *KoolStart) rebuild(args []string) (err error) {
	var task = NewKoolTask("Updating service's images", s.rebuilder)

	task.SetFrameOutput(false)

	task.Shell().SetInStream(s.Shell().InStream())
	task.Shell().SetOutStream(s.Shell().OutStream())
	task.Shell().SetErrStream(s.Shell().ErrStream())

	err = task.Run(args)
	return
}

func (s *KoolStart) checkDependencies() (err error) {
	chErrDocker, chErrNetwork := s.checkDocker(), s.checkNetwork()
	errDocker, errNetwork := <-chErrDocker, <-chErrNetwork

	if errDocker != nil {
		err = errDocker
		return
	}

	if errNetwork != nil {
		err = errNetwork
		return
	}

	return
}

func (s *KoolStart) checkDocker() <-chan error {
	err := make(chan error)

	go func() {
		err <- s.check.Check()
	}()

	return err
}

func (s *KoolStart) checkNetwork() <-chan error {
	err := make(chan error)

	go func() {
		err <- s.net.HandleGlobalNetwork(s.envStorage.Get("KOOL_GLOBAL_NETWORK"))
	}()

	return err
}
