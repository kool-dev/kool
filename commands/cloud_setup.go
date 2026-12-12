package commands

import (
	"bytes"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/setup"
	"kool-dev/kool/services/compose"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	yaml3 "gopkg.in/yaml.v3"
)

// KoolCloudSetupFlags holds the flags of kool cloud setup, which answer its
// questions beforehand
type KoolCloudSetupFlags struct {
	// Yes takes the default answer to every question instead of asking
	Yes bool
	// Services are the docker-compose services to deploy (default: all of
	// them that build or name an image)
	Services []string
	// Public is the service the domain routes to
	Public string
	// Ports picks the port to expose per service (service=port)
	Ports map[string]string
	// CreateDockerfile writes a basic Dockerfile for a service that runs an
	// image with bind-mounted folders
	CreateDockerfile bool
	// DryRun prints the kool.cloud.yml instead of writing any file
	DryRun bool
}

// KoolCloudSetup holds handlers and functions for setting up deployment configuration
type KoolCloudSetup struct {
	DefaultKoolService

	setupParser  setup.CloudSetupParser
	promptSelect shell.PromptSelect
	env          environment.EnvStorage

	// NoAgentsMD skips writing the Kool rules for coding agents
	NoAgentsMD bool
	agentRules agentRulesWriter

	Flags *KoolCloudSetupFlags
}

// setupResultJSON is what kool cloud setup prints on stdout with
// --output json
type setupResultJSON struct {
	Status      string              `json:"status"`
	ConfigFile  string              `json:"config_file"`
	Services    []string            `json:"services"`
	Public      string              `json:"public,omitempty"`
	Dockerfiles []string            `json:"dockerfiles,omitempty"`
	AgentRules  []agents.FileResult `json:"agent_rules,omitempty"`
	Config      string              `json:"config,omitempty"`
	Notes       []string            `json:"notes,omitempty"`
	DryRun      bool                `json:"dry_run"`
}

// NewSetupCommand initializes new kool deploy Cobra command
func NewSetupCommand(setup *KoolCloudSetup) (cmd *cobra.Command) {
	if setup.Flags == nil {
		setup.Flags = &KoolCloudSetupFlags{}
	}

	cmd = &cobra.Command{
		Use:   "setup",
		Short: "Set up local configuration files for deployment",
		Long: `Set up local configuration files for deployment: a kool.cloud.yml built from
your docker-compose.yml services.

In a terminal it asks which services to deploy, which one is public and which
port each exposes. Flags answer those questions beforehand. Without a terminal
(a coding agent, CI), with --yes, or with --output json, it never asks: it
takes the flags, and a default for the rest:

- every service that builds or names an image is deployed (--service picks them);
- the public service is "app" if it exposes a port, else the first one that
  does (--public picks it);
- a service that maps several ports exposes the first one (--port SERVICE=PORT);
- no Dockerfile is written for a service that runs an image with bind-mounted
  folders (--create-dockerfile writes a basic one).

--dry-run prints the kool.cloud.yml without writing any file.

It also writes the Kool rules for coding agents: a section between kool:begin
and kool:end markers in AGENTS.md, and a CLAUDE.md that imports it (Claude Code
reads CLAUDE.md). Skip them with --no-agents-md.`,
		Example: `kool cloud setup
kool cloud setup --yes
kool cloud setup --service app --service worker --public app --port app=80 --dry-run`,
		RunE: DefaultCommandRunFunction(setup),
		Args: cobra.NoArgs,

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().BoolVarP(&setup.Flags.Yes, "yes", "y", false, "Don't ask: take the flags, and the default for every other question")
	cmd.Flags().StringSliceVar(&setup.Flags.Services, "service", nil, "A docker-compose service to deploy (repeatable, or comma separated; default: every service that builds or names an image)")
	cmd.Flags().StringVar(&setup.Flags.Public, "public", "", "The service the domain routes to (default without a terminal: app, else the first service that exposes a port)")
	cmd.Flags().StringToStringVar(&setup.Flags.Ports, "port", nil, "The port a service exposes, as SERVICE=PORT (repeatable; default: the first port it maps)")
	cmd.Flags().BoolVar(&setup.Flags.CreateDockerfile, "create-dockerfile", false, "Write a basic Dockerfile for a service that runs an image with bind-mounted folders, copying them in")
	cmd.Flags().BoolVar(&setup.Flags.DryRun, "dry-run", false, "Print the kool.cloud.yml instead of writing any file")
	addNoAgentsMDFlag(cmd, &setup.NoAgentsMD)

	return
}

// NewKoolCloudSetup factories new KoolCloudSetup instance pointer
func NewKoolCloudSetup() *KoolCloudSetup {
	env := environment.NewEnvStorage()
	return &KoolCloudSetup{
		*newDefaultKoolService(),

		nil, // built in Execute, once PWD is the working directory (-w)
		shell.NewPromptSelect(),
		env,
		false,
		writeEmbeddedAgentRules,
		&KoolCloudSetupFlags{},
	}
}

// interactive tells whether setup may ask: in a terminal, without --yes,
// and not with JSON output (whose stdout carries only the result)
func (s *KoolCloudSetup) interactive() bool {
	return s.Shell().IsTerminal() && !s.Flags.Yes && !s.Shell().IsJSONOutput()
}

// confirm asks a yes/no question when setup is interactive; otherwise it
// takes the given default
func (s *KoolCloudSetup) confirm(fallback bool, question string, args ...any) (bool, error) {
	if !s.interactive() {
		return fallback, nil
	}

	return s.promptSelect.Confirm(question, args...)
}

// validateFlags checks the flags against the docker-compose services, before
// anything is asked or written
func (s *KoolCloudSetup) validateFlags(serviceNames []string) (selected map[string]bool, err error) {
	known := make(map[string]bool, len(serviceNames))
	for _, name := range serviceNames {
		known[name] = true
	}
	available := strings.Join(serviceNames, ", ")

	for _, name := range s.Flags.Services {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !known[name] {
			return nil, fmt.Errorf("--service %s: docker-compose.yml has no service %q (services: %s)", name, name, available)
		}
		if selected == nil {
			selected = map[string]bool{}
		}
		selected[name] = true
	}

	if s.Flags.Public != "" {
		if !known[s.Flags.Public] {
			return nil, fmt.Errorf("--public %s: docker-compose.yml has no service %q (services: %s)", s.Flags.Public, s.Flags.Public, available)
		}
		if selected != nil && !selected[s.Flags.Public] {
			return nil, fmt.Errorf("--public %s: the public service must also be deployed; add --service %s", s.Flags.Public, s.Flags.Public)
		}
	}

	for name, port := range s.Flags.Ports {
		if !known[name] {
			return nil, fmt.Errorf("--port %s=%s: docker-compose.yml has no service %q (services: %s)", name, port, name, available)
		}
		if n, convErr := strconv.Atoi(port); convErr != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("--port %s=%s: the port must be a number from 1 to 65535", name, port)
		}
	}

	return
}

// containerPort is the container side of a docker-compose port mapping
// ("8080:80", "127.0.0.1:8080:80/tcp" and "80" all give "80")
func containerPort(mapping string) string {
	parts := strings.Split(mapping, ":")
	port, _, _ := strings.Cut(parts[len(parts)-1], "/")
	return strings.TrimSpace(port)
}

// Execute runs the setup logic.
func (s *KoolCloudSetup) Execute(args []string) (err error) {
	var (
		composeConfig *compose.DockerComposeConfig
		serviceName   string
		selected      map[string]bool

		deployConfig = &cloud.CloudConfig{
			Version:  "1.0",
			Services: make(map[string]*cloud.DeployConfigService),
		}

		postInstructions []string
		dockerfiles      []string
		deployed         []string
		publicService    string
	)

	if s.Flags == nil {
		s.Flags = &KoolCloudSetupFlags{}
	}

	if s.setupParser == nil {
		s.setupParser = setup.NewDefaultCloudSetupParser(s.env.Get("PWD"))
	}

	projectDir := filepath.Dir(s.setupParser.ConfigFilePath())

	if s.setupParser.HasDeployConfig() {
		err = fmt.Errorf("you already have a %s file - if you want to create a new one using the setup wizard rename/remove the existing file", setup.KoolDeployFile)
		return
	}

	s.Shell().Warning("Kool.dev Cloud auto-setup is an experimental feature. Make sure to review all the generated configuration files before deploying.")

	s.Shell().Info("Loading docker compose configuration...")

	if composeConfig, err = compose.ParseConsolidatedDockerComposeConfig(s.env.Get("PWD")); err != nil {
		err = fmt.Errorf("%w\nkool cloud setup builds %s from your docker-compose.yml services. Without one, write %s, a production Dockerfile and a .dockerignore by hand (how: %s)", err, setup.KoolDeployFile, setup.KoolDeployFile, cloud.DeploySkillURL)
		return
	}

	var serviceNames []string

	for serviceName = range composeConfig.Services {
		serviceNames = append(serviceNames, serviceName)
	}

	slices.Sort[[]string](serviceNames)

	if selected, err = s.validateFlags(serviceNames); err != nil {
		return
	}

	if s.interactive() {
		s.Shell().Info("Docker compose configuration loaded. Starting interactive setup:")
	} else {
		s.Shell().Info("Docker compose configuration loaded. Setting up without questions: flags, then defaults (see kool cloud setup --help).")
	}

	var hasPublicPort = false

	for _, serviceName = range serviceNames {
		var (
			confirmed bool
			isPublic  = false
			answer    string

			composeService = composeConfig.Services[serviceName]
			deployable     = composeService.Build != nil || composeService.Image != nil
		)

		switch {
		case selected != nil:
			confirmed = selected[serviceName]
		case s.interactive():
			if confirmed, err = s.promptSelect.Confirm("Do you want to deploy the service container '%s'?", serviceName); err != nil {
				return
			}
		default:
			// without questions, every service that can deploy does
			confirmed = deployable
		}

		if !confirmed {
			if !deployable && selected == nil && !s.interactive() {
				s.Shell().Warning(fmt.Sprintf("SKIP - not deploying service container '%s': it defines no image or build", serviceName))
			} else {
				s.Shell().Warning(fmt.Sprintf("SKIP - not deploying service container '%s'", serviceName))
			}
			continue
		}

		s.Shell().Info(fmt.Sprintf("Setting up service container '%s' for deployment", serviceName))
		deployConfig.Services[serviceName] = &cloud.DeployConfigService{
			Environment: map[string]string{},
		}
		deployed = append(deployed, serviceName)

		// services needs to have either a build config or refer to a pre-built image
		if !deployable {
			err = fmt.Errorf("unable to deploy service '%s': it needs to define an image or spec to build one", serviceName)
			return
		}

		// handle image/build config
		if composeService.Build != nil {
			// validate the referenced file exists
			var buildFilePath string
			if ctx, isString := (*composeService.Build).(string); isString {
				// if it's a string, that should be the build path
				buildFilePath = filepath.Join(ctx, "Dockerfile")
			} else if buildConfig, isMap := (*composeService.Build).(map[string]interface{}); isMap {
				ctx, exists := buildConfig["context"].(string)
				if !exists || ctx == "" {
					ctx = "."
				}

				if customFilename, exists := buildConfig["dockerfile"].(string); exists {
					buildFilePath = filepath.Join(ctx, customFilename)
				} else {
					buildFilePath = filepath.Join(ctx, "Dockerfile")
				}
			}

			// now just make sure we can see/have this file
			checkPath := buildFilePath
			if !filepath.IsAbs(checkPath) {
				checkPath = filepath.Join(projectDir, checkPath)
			}
			if _, buildPathErr := os.Stat(checkPath); os.IsNotExist(buildPathErr) {
				err = fmt.Errorf("build config error: service '%s' points to non-existing Dockerfile '%s'", serviceName, buildFilePath)
				return
			}

			s.Shell().Info(fmt.Sprintf("Service container '%s' builds its image from '%s'", serviceName, buildFilePath))
		} else {
			s.Shell().Info(fmt.Sprintf("Service container '%s' uses image '%v'", serviceName, *composeService.Image))

			// no build config, so we'll need to build
			if len(composeService.Volumes) > 0 {
				if s.Flags.CreateDockerfile {
					confirmed = true
				} else if confirmed, err = s.confirm(false, "Do you want to create a new Dockerfile to build service '%s'?", serviceName); err != nil {
					return
				}

				if confirmed {
					s.Shell().Info(fmt.Sprintf("Going to create Dockerfile for service '%s'", serviceName))

					// so here we should build the basic/simplest Dockerfile
					var strPtr interface{} = new(string)
					deployConfig.Services[serviceName].Build = &strPtr
					(*deployConfig.Services[serviceName].Build) = "."

					dockerfilePath := filepath.Join(projectDir, "Dockerfile")
					if _, errStat := os.Stat(dockerfilePath); os.IsNotExist(errStat) {
						// we don't have a Dockerfile, let's make a basic one!
						var content bytes.Buffer

						fmt.Fprintf(&content, "FROM %v\n", *composeService.Image)

						for _, vol := range composeService.Volumes {
							volParts := strings.Split(vol, ":")

							if !strings.HasPrefix(volParts[0], ".") && !strings.HasPrefix(volParts[0], "/") {
								s.Shell().Println(fmt.Sprintf("Skipping named volume '%s'", volParts[0]))
								continue
							}

							if len(volParts) < 2 {
								continue
							}

							if s.Flags.CreateDockerfile {
								confirmed = true
							} else if confirmed, err = s.confirm(true, "Do you want to add folder '%s' onto '%s' in the Dockerfile for service '%s'?", volParts[0], volParts[1], serviceName); err != nil {
								return
							}

							if confirmed {
								fmt.Fprintf(&content, "\nCOPY %s %s\n", volParts[0], volParts[1])
							}
						}

						if !s.Flags.DryRun {
							if err = os.WriteFile(dockerfilePath, content.Bytes(), 0644); err != nil {
								return
							}
						}
						dockerfiles = append(dockerfiles, dockerfilePath)

						postInstructions = append(postInstructions, fmt.Sprintf("⇒ New Dockerfile was created to build service '%s' for deploy. Review and make sure it has all the required steps. ", serviceName))
					}
				} else {
					postInstructions = append(postInstructions, fmt.Sprintf("⇒ Service '%s' uses volumes. Make sure to create the necessary Dockerfile and build it to deploy if necessary (or run setup with --create-dockerfile).", serviceName))
				}
			}
		}

		// handle port/public config
		potentialPorts := []string{}
		for _, mapping := range composeService.Ports {
			if port := containerPort(mapping); port != "" {
				potentialPorts = append(potentialPorts, port)
			}
		}
		flagPort, hasFlagPort := s.Flags.Ports[serviceName]

		if len(potentialPorts) > 0 || hasFlagPort {
			s.Shell().Info(fmt.Sprintf("Service container '%s' exposes network ports", serviceName))

			if !hasPublicPort {
				switch {
				case s.Flags.Public != "":
					isPublic = serviceName == s.Flags.Public
				case s.interactive():
					if isPublic, err = s.promptSelect.Confirm("Do you want to make service '%s' publicly accessible?", serviceName); err != nil {
						return
					}
				}
				// without questions nor --public, the public service is
				// picked once every service is set up

				if isPublic {
					hasPublicPort = true
					publicService = serviceName
				}
			}

			switch {
			case hasFlagPort:
				answer = flagPort
			case len(potentialPorts) > 1 && s.interactive():
				if answer, err = s.promptSelect.Ask("Which port do you want to use for this service?", potentialPorts); err != nil {
					return
				}
			default:
				answer = potentialPorts[0]
				if len(potentialPorts) > 1 {
					s.Shell().Info(fmt.Sprintf("Service container '%s' exposes port %s, the first it maps (pass --port %s=<port> for another)", serviceName, answer, serviceName))
				}
			}

			deployConfig.Services[serviceName].Expose = new(int)
			*deployConfig.Services[serviceName].Expose, _ = strconv.Atoi(answer)

			if isPublic {
				deployConfig.Services[serviceName].Public = true
			}
		} else if serviceName == s.Flags.Public {
			err = fmt.Errorf("--public %s: service '%s' maps no port in docker-compose.yml; pass the port it listens on with --port %s=<port>", serviceName, serviceName, serviceName)
			return
		}
	}

	if len(deployed) == 0 {
		err = fmt.Errorf("no service to deploy: pick the docker-compose services with --service (services: %s)", strings.Join(serviceNames, ", "))
		return
	}

	if s.Flags.Public != "" && !hasPublicPort {
		err = fmt.Errorf("--public %s: service '%s' is not deployed (deployed: %s)", s.Flags.Public, s.Flags.Public, strings.Join(deployed, ", "))
		return
	}

	if !hasPublicPort && s.Flags.Public == "" && !s.interactive() {
		publicService = defaultPublicService(deployConfig)
		if publicService != "" {
			deployConfig.Services[publicService].Public = true
			s.Shell().Info(fmt.Sprintf("Service container '%s' is public: the domain routes to it (pass --public <service> for another)", publicService))
		} else {
			postInstructions = append(postInstructions, "⇒ No service exposes a port, so none is public. Set expose and public: true on the service the domain routes to (or run setup with --public <service> --port <service>=<port>).")
		}
	}

	var yaml []byte
	if yaml, err = yaml3.Marshal(deployConfig); err != nil {
		return
	}

	result := setupResultJSON{
		Status:      "created",
		ConfigFile:  s.setupParser.ConfigFilePath(),
		Services:    deployed,
		Public:      publicService,
		Dockerfiles: dockerfiles,
		Notes:       postInstructions,
		DryRun:      s.Flags.DryRun,
	}

	if s.Flags.DryRun {
		result.Status = "dry-run"
		result.Config = string(yaml)

		if s.Shell().IsJSONOutput() {
			return printJSONResult(s.Shell(), result)
		}

		s.Shell().Info(fmt.Sprintf("Dry run: nothing was written. %s would be:", s.setupParser.ConfigFilePath()))
		s.Shell().Println(strings.TrimRight(string(yaml), "\n"))
		for _, instruction := range postInstructions {
			s.Shell().Info(instruction)
		}
		return
	}

	if err = os.WriteFile(s.setupParser.ConfigFilePath(), yaml, 0644); err != nil {
		return
	}

	progress(s.Shell(), "")

	if !s.NoAgentsMD {
		result.AgentRules = writeProjectAgentRules(s.Shell(), projectDir, s.agentRules)
	}

	for _, instruction := range postInstructions {
		s.Shell().Info(instruction)
	}

	if s.Shell().IsJSONOutput() {
		s.Shell().Success("Setup completed. Please review the generated configuration file before deploying.")
		return printJSONResult(s.Shell(), result)
	}

	s.Shell().Println("")
	s.Shell().Println("")
	s.Shell().Success("Setup completed. Please review the generated configuration file before deploying.")
	s.Shell().Println("")
	s.Shell().Println("Configuration file: " + s.setupParser.ConfigFilePath())
	s.Shell().Println("")
	s.Shell().Println("Reference: " + cloud.ConfigReferenceURL)
	s.Shell().Println("")

	return
}

// defaultPublicService is the service the domain routes to when nothing
// says: app if it exposes a port, else the first (by name) that does
func defaultPublicService(config *cloud.CloudConfig) string {
	if app, has := config.Services["app"]; has && app.Expose != nil {
		return "app"
	}

	var names []string
	for name, service := range config.Services {
		if service.Expose != nil {
			names = append(names, name)
		}
	}
	slices.Sort(names)

	if len(names) == 0 {
		return ""
	}

	return names[0]
}
