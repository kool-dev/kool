package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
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
	NotDeployed []string            `json:"not_deployed,omitempty"`
	Public      string              `json:"public,omitempty"`
	Dockerfiles []string            `json:"dockerfiles,omitempty"`
	AgentRules  []agents.FileResult `json:"agent_rules,omitempty"`
	AgentNotes  []string            `json:"agent_notes,omitempty"`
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
  folders. --create-dockerfile writes a basic one for one service: the one that
  mounts the project root, else the public one, else app. No other service
  gets build: . for it.

Kool.dev Cloud deploys every docker-compose service unless kool.cloud.yml sets
deploy: false on it, so setup writes deploy: false on each service it does not
deploy. Databases and caches deployed as containers have no disk: the notes
say so.

--dry-run prints the kool.cloud.yml without writing any file.

It also writes the Kool rules for coding agents: a section between kool:begin
and kool:end markers in AGENTS.md, which Claude Code, Codex, Cursor and GitHub
Copilot read (an AGENTS.md that already has one is left as it is). An existing
CLAUDE.md gets an @AGENTS.md import, since Claude Code reads AGENTS.md only
when there is no CLAUDE.md; none is created, and nothing outside the marked
sections changes. Skip them with --no-agents-md.`,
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
	cmd.Flags().BoolVar(&setup.Flags.CreateDockerfile, "create-dockerfile", false, "Write a basic Dockerfile, copying in the bind-mounted folders, for the service that mounts the project root (else the public one, else app)")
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

	// the build and image setup copies into kool.cloud.yml are taken as
	// docker-compose.yml writes them: a ${VARIABLE} is never replaced by
	// this shell's value (a token, a local tag) in a file that is committed
	writtenConfig := composeConfig
	if written, writtenErr := compose.ParseConsolidatedDockerComposeConfigAsWritten(s.env.Get("PWD")); writtenErr == nil {
		writtenConfig = written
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

	var (
		hasPublicPort = false

		// the project root holds one Dockerfile: --create-dockerfile writes
		// it for one service only, and never sets build on a service for a
		// Dockerfile kool didn't write for it
		dockerfilePath    = filepath.Join(projectDir, "Dockerfile")
		dockerfileService = pickDockerfileService(composeConfig, servicesToDeploy(serviceNames, selected), s.Flags.Public)
		dockerfileWritten string
		dockerfileContent []byte
		dockerfileExists  bool
		notDeployed       []string
	)
	// Lstat: a symbolic link named Dockerfile, even a broken one, is the
	// project's, and kool never writes through it
	if _, statErr := os.Lstat(dockerfilePath); statErr == nil {
		dockerfileExists = true
	}

	for _, serviceName = range serviceNames {
		var (
			confirmed bool
			isPublic  = false
			answer    string

			composeService = composeConfig.Services[serviceName]
			writtenService = writtenConfig.Services[serviceName]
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
			notDeployed = append(notDeployed, serviceName)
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
			// kool cloud deploy builds only what kool.cloud.yml says, so the
			// service's build goes there as docker-compose.yml has it
			_, buildFilePath, _, buildErr := cloudBuildFromCompose(*composeService.Build)
			if buildErr != nil {
				err = fmt.Errorf("build config error: service '%s': %v", serviceName, buildErr)
				return
			}
			build, _, dropped, _ := cloudBuildFromCompose(*composeService.Build)
			if writtenService != nil && writtenService.Build != nil {
				if writtenBuild, _, writtenDropped, writtenErr := cloudBuildFromCompose(*writtenService.Build); writtenErr == nil {
					build, dropped = writtenBuild, writtenDropped
				}
			}
			deployConfig.Services[serviceName].Build = &build
			if len(dropped) > 0 {
				postInstructions = append(postInstructions, fmt.Sprintf("⇒ Service '%s' builds with %s in docker-compose.yml, which kool.cloud.yml does not take (only context, dockerfile and args): check the image builds right without them.", serviceName, strings.Join(dropped, ", ")))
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

			// the image it runs, unless a Dockerfile is written for it below
			image := strings.TrimSpace(fmt.Sprint(*composeService.Image))
			if writtenService != nil && writtenService.Image != nil {
				image = strings.TrimSpace(fmt.Sprint(*writtenService.Image))
			}
			if strings.Contains(image, "$") {
				// Kool.dev Cloud reads it from docker-compose.yml as it is
				postInstructions = append(postInstructions, fmt.Sprintf("⇒ Service '%s' runs image '%s', named with variables: kool.cloud.yml leaves it to docker-compose.yml. Set image: on it in %s to deploy a fixed one.", serviceName, image, setup.KoolDeployFile))
			} else {
				deployConfig.Services[serviceName].Image = &image
			}

			// no build config: an image with bind-mounted folders runs local
			// files that the image doesn't have
			if hasBindMounts(composeService.Volumes) {
				var write bool
				switch {
				case dockerfileWritten != "":
					postInstructions = append(postInstructions, otherDockerfileNote(serviceName, composeService, dockerfileWritten))
				case s.Flags.CreateDockerfile && serviceName != dockerfileService:
					postInstructions = append(postInstructions, fmt.Sprintf("⇒ Service '%s' runs image '%v' with bind-mounted folders. --create-dockerfile only writes the Dockerfile of the app service (%s), so write one for '%s' yourself if it needs those files.", serviceName, *composeService.Image, dockerfileServiceOrNone(dockerfileService), serviceName))
				case dockerfileExists:
					postInstructions = append(postInstructions, fmt.Sprintf("⇒ Service '%s' runs image '%v' with bind-mounted folders, and the project already has a Dockerfile, which kool left alone. If it builds '%s', set build: . on the service in %s.", serviceName, *composeService.Image, serviceName, setup.KoolDeployFile))
				case s.Flags.CreateDockerfile:
					write = true
				default:
					if write, err = s.confirm(false, "Do you want to create a new Dockerfile to build service '%s'?", serviceName); err != nil {
						return
					}
					if !write {
						postInstructions = append(postInstructions, fmt.Sprintf("⇒ Service '%s' uses volumes. Make sure to create the necessary Dockerfile and build it to deploy if necessary (or run setup with --create-dockerfile).", serviceName))
					}
				}

				if write {
					progress(s.Shell(), fmt.Sprintf("Going to create Dockerfile for service '%s'", serviceName))

					var content bytes.Buffer
					fmt.Fprintf(&content, "FROM %v\n", *composeService.Image)

					for _, vol := range composeService.Volumes {
						volParts := strings.Split(vol, ":")

						if !isBindMount(volParts[0]) {
							progress(s.Shell(), fmt.Sprintf("Skipping named volume '%s'", volParts[0]))
							continue
						}

						if len(volParts) < 2 {
							continue
						}

						if strings.HasPrefix(volParts[0], "/") {
							progress(s.Shell(), fmt.Sprintf("Skipping host path '%s': a Dockerfile copies files from the project only", volParts[0]))
							continue
						}

						add := true
						if !s.Flags.CreateDockerfile {
							if add, err = s.confirm(true, "Do you want to add folder '%s' onto '%s' in the Dockerfile for service '%s'?", volParts[0], volParts[1], serviceName); err != nil {
								return
							}
						}

						if add {
							fmt.Fprintf(&content, "\nCOPY %s %s\n", volParts[0], volParts[1])
						}
					}

					// written with kool.cloud.yml, once every flag checked out
					dockerfileContent = content.Bytes()

					// the service builds the Dockerfile written for it, and
					// only that one
					var buildDir interface{} = "."
					deployConfig.Services[serviceName].Build = &buildDir
					// its image is now the Dockerfile's base, not what it runs
					deployConfig.Services[serviceName].Image = nil

					dockerfiles = append(dockerfiles, dockerfilePath)
					dockerfileWritten = serviceName

					if s.Flags.DryRun {
						postInstructions = append(postInstructions, fmt.Sprintf("⇒ A Dockerfile would be created to build service '%s' for deploy.", serviceName))
					} else {
						postInstructions = append(postInstructions, fmt.Sprintf("⇒ New Dockerfile was created to build service '%s' for deploy. Review and make sure it has all the required steps.", serviceName))
					}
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

	postInstructions = append(postInstructions, statefulServiceNotes(composeConfig, deployed, notDeployed)...)
	if len(notDeployed) > 0 {
		progress(s.Shell(), fmt.Sprintf("Not deploying %s: %s sets deploy: false on them, since Kool.dev Cloud deploys every docker-compose service otherwise.", strings.Join(notDeployed, ", "), setup.KoolDeployFile))
	}

	var yaml []byte
	if yaml, err = yaml3.Marshal(setupConfigYAML(deployConfig, notDeployed)); err != nil {
		return
	}

	result := setupResultJSON{
		Status:      "created",
		ConfigFile:  s.setupParser.ConfigFilePath(),
		Services:    deployed,
		NotDeployed: notDeployed,
		Public:      publicService,
		Dockerfiles: dockerfiles,
		Notes:       plainNotes(postInstructions),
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

	if dockerfileContent != nil {
		if err = writeNewFile(dockerfilePath, dockerfileContent); err != nil {
			return
		}
	}

	if err = writeNewFile(s.setupParser.ConfigFilePath(), yaml); err != nil {
		if dockerfileContent != nil {
			// the Dockerfile goes with the config: a rerun must not take
			// it for the project's own
			_ = os.Remove(dockerfilePath)
		}
		return
	}

	progress(s.Shell(), "")

	if !s.NoAgentsMD {
		var notes []string
		result.AgentRules, notes = writeProjectAgentRules(s.Shell(), projectDir, s.agentRules)
		result.AgentNotes = notes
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

// cloudBuildFromCompose is a docker-compose service's build as kool.cloud.yml
// takes it: a context folder as it is, or a map of its context (the project
// root when it names none), dockerfile and args, the keys kool cloud deploy
// passes to docker build. dockerfile is the Dockerfile it builds, for setup
// to check it exists; dropped are the docker-compose build keys that
// kool.cloud.yml has no use for.
func cloudBuildFromCompose(build interface{}) (out interface{}, dockerfile string, dropped []string, err error) {
	var entries map[string]interface{}

	switch b := build.(type) {
	case string:
		context := strings.TrimSpace(b)
		if context == "" {
			context = "."
		}
		return context, filepath.Join(context, "Dockerfile"), nil, nil
	case map[string]interface{}:
		entries = b
	case map[interface{}]interface{}:
		entries = make(map[string]interface{}, len(b))
		for key, value := range b {
			entries[fmt.Sprint(key)] = value
		}
	default:
		err = fmt.Errorf("build must be a folder or a map of context, dockerfile and args, not %v", build)
		return
	}

	context, _ := entries["context"].(string)
	if context = strings.TrimSpace(context); context == "" {
		context = "."
	}
	config := map[string]interface{}{"context": context}
	dockerfile = filepath.Join(context, "Dockerfile")

	if name, isString := entries["dockerfile"].(string); isString && strings.TrimSpace(name) != "" {
		config["dockerfile"] = name
		// docker-compose reads it from the context folder
		if dockerfile = name; !filepath.IsAbs(name) {
			dockerfile = filepath.Join(context, name)
		}
	}

	if raw, has := entries["args"]; has && raw != nil {
		args := map[string]interface{}{}
		// a KEY without a value takes it from the shell when it is set,
		// and leaves the Dockerfile's default otherwise, which
		// kool.cloud.yml has no way to say: it is left out, with a note
		add := func(key string, value interface{}) {
			if value == nil {
				dropped = append(dropped, "args."+key)
				return
			}
			args[key] = value
		}
		switch list := raw.(type) {
		case map[string]interface{}:
			for key, value := range list {
				add(key, value)
			}
		case map[interface{}]interface{}:
			for key, value := range list {
				add(fmt.Sprint(key), value)
			}
		case []interface{}:
			// KEY=value
			for _, item := range list {
				if key, value, hasValue := strings.Cut(fmt.Sprint(item), "="); hasValue {
					add(key, value)
				} else {
					add(key, nil)
				}
			}
		}
		if len(args) > 0 {
			config["args"] = args
		}
	}

	for key := range entries {
		switch key {
		case "context", "dockerfile", "args":
		default:
			dropped = append(dropped, key)
		}
	}
	slices.Sort(dropped)

	return config, dockerfile, dropped, nil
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

// isBindMount tells whether a docker-compose volume source is a folder of the
// host (./src, ../shared, /data) rather than a named volume
func isBindMount(source string) bool {
	return strings.HasPrefix(source, ".") || strings.HasPrefix(source, "/")
}

// hasBindMounts tells whether a service mounts folders of the host
func hasBindMounts(volumes []string) bool {
	for _, vol := range volumes {
		if isBindMount(strings.Split(vol, ":")[0]) {
			return true
		}
	}
	return false
}

// mountsProjectRoot tells whether a service bind-mounts the project itself
func mountsProjectRoot(volumes []string) bool {
	for _, vol := range volumes {
		switch strings.TrimRight(strings.Split(vol, ":")[0], "/") {
		case ".", "":
			return true
		}
	}
	return false
}

// pickDockerfileService is the one service --create-dockerfile writes the
// project's Dockerfile for, among the services that run an image with
// bind-mounted folders: the one that mounts the project root, else the
// public one (--public), else app, else the only one there is. "" when
// none of those applies: the other services' Dockerfiles are left to the
// user, so no service builds a Dockerfile that was written for another.
// servicesToDeploy are the services --service picked, or every one when it
// picked none (the questions or the defaults decide then)
func servicesToDeploy(names []string, selected map[string]bool) []string {
	if selected == nil {
		return names
	}

	var picked []string
	for _, name := range names {
		if selected[name] {
			picked = append(picked, name)
		}
	}
	return picked
}

// writeNewFile creates a file that must not exist yet: it never replaces a
// file, nor writes through a symbolic link (a broken one included)
func writeNewFile(path string, content []byte) (err error) {
	var f *os.File
	if f, err = os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644); err != nil {
		if errors.Is(err, fs.ErrExist) {
			err = fmt.Errorf("%s already exists (or is a symbolic link): kool cloud setup only creates it, so remove or rename it first", path)
		}
		return
	}

	if _, err = f.Write(content); err == nil {
		err = f.Close()
	} else {
		_ = f.Close()
	}
	if err != nil {
		// no half-written file left behind for a later run to keep
		_ = os.Remove(path)
	}
	return
}

func pickDockerfileService(config *compose.DockerComposeConfig, names []string, public string) string {
	var candidates []string
	for _, name := range names {
		service := config.Services[name]
		if service.Build == nil && service.Image != nil && hasBindMounts(service.Volumes) {
			candidates = append(candidates, name)
		}
	}

	for _, name := range candidates {
		if mountsProjectRoot(config.Services[name].Volumes) {
			return name
		}
	}

	for _, preferred := range []string{public, "app"} {
		if preferred != "" && slices.Contains(candidates, preferred) {
			return preferred
		}
	}

	if len(candidates) == 1 {
		return candidates[0]
	}

	return ""
}

// otherDockerfileNote tells what to do for a service with bind-mounted
// folders once the project's Dockerfile was written for another one
func otherDockerfileNote(name string, service *compose.DockerComposeService, builtFor string) string {
	if mountsProjectRoot(service.Volumes) {
		return fmt.Sprintf("⇒ Service '%s' runs image '%v' on the project's files, and the Dockerfile kool wrote builds '%s'. If it runs the same code, set imageFrom: %s on it in %s; otherwise write a Dockerfile for it (build: {context: ., dockerfile: Dockerfile.%s}).", name, *service.Image, builtFor, builtFor, setup.KoolDeployFile, name)
	}
	return fmt.Sprintf("⇒ Service '%s' runs image '%v' with bind-mounted folders, and the Dockerfile kool wrote builds '%s'. Write a Dockerfile for '%s' yourself if it needs those files (build: {context: ., dockerfile: Dockerfile.%s}).", name, *service.Image, builtFor, name, name)
}

func dockerfileServiceOrNone(name string) string {
	if name == "" {
		return "none here: pass --public <service>"
	}
	return "'" + name + "'"
}

// statefulImages are images that keep data a pod restart loses: databases,
// and caches or queues
var statefulImages = map[string]string{
	"mysql": "database", "mariadb": "database", "postgres": "database", "postgis": "database",
	"mongo": "database", "mongodb": "database", "percona": "database", "mssql": "database",
	"elasticsearch": "database", "opensearch": "database", "clickhouse": "database",
	"redis": "cache", "valkey": "cache", "memcached": "cache", "keydb": "cache", "dragonfly": "cache",
	"rabbitmq": "cache",
}

// statefulKind tells whether a service runs a database or a cache image
func statefulKind(service *compose.DockerComposeService) string {
	if service == nil || service.Image == nil {
		return ""
	}

	image := strings.ToLower(fmt.Sprint(*service.Image))
	if i := strings.LastIndex(image, "/"); i >= 0 {
		image = image[i+1:]
	}
	image, _, _ = strings.Cut(image, ":")
	image, _, _ = strings.Cut(image, "@")

	for name, kind := range statefulImages {
		if image == name || strings.HasPrefix(image, name+"-") || strings.HasSuffix(image, "-"+name) {
			return kind
		}
	}
	return ""
}

// statefulServiceNotes tells what happens to the data of the database and
// cache services: deployed, they are containers without a disk; not
// deployed, the app needs another one
func statefulServiceNotes(config *compose.DockerComposeConfig, deployed, notDeployed []string) (notes []string) {
	for _, name := range deployed {
		service := config.Services[name]
		switch statefulKind(service) {
		case "database":
			notes = append(notes, fmt.Sprintf("⇒ Service '%s' (%v) deploys as a container without a disk: its data is lost whenever its pod restarts or moves. Add persists to it in %s, or use a managed database and set deploy: false on it.", name, *service.Image, setup.KoolDeployFile))
		case "cache":
			notes = append(notes, fmt.Sprintf("⇒ Service '%s' (%v) deploys as a container without a disk: what it holds is lost whenever its pod restarts, which suits a cache, not data you can't lose.", name, *service.Image))
		}
	}

	for _, name := range notDeployed {
		service := config.Services[name]
		if kind := statefulKind(service); kind != "" {
			notes = append(notes, fmt.Sprintf("⇒ Service '%s' (%v) is not deployed (deploy: false): point the app at another %s (the environment's variables), or deploy it with --service %s.", name, *service.Image, kind, name))
		}
	}

	return
}

// setupServiceYAML is a service as kool cloud setup writes it
type setupServiceYAML struct {
	Deploy      *bool              `yaml:"deploy,omitempty"`
	Image       *string            `yaml:"image,omitempty"`
	Build       *interface{}       `yaml:"build,omitempty"`
	Expose      *int               `yaml:"expose,omitempty"`
	Public      interface{}        `yaml:"public,omitempty"`
	Environment *map[string]string `yaml:"environment,omitempty"`
}

type setupCloudYAML struct {
	Version  string                       `yaml:"version"`
	Services map[string]*setupServiceYAML `yaml:"services"`
}

// setupConfigYAML is the kool.cloud.yml setup writes: the deployed services,
// and deploy: false on the docker-compose services that are not, since
// Kool.dev Cloud deploys every docker-compose service unless told otherwise
func setupConfigYAML(config *cloud.CloudConfig, notDeployed []string) *setupCloudYAML {
	out := &setupCloudYAML{Version: config.Version, Services: map[string]*setupServiceYAML{}}

	for name, service := range config.Services {
		environment := map[string]string{}
		if env, ok := service.Environment.(map[string]string); ok {
			environment = env
		}

		out.Services[name] = &setupServiceYAML{
			Image:       service.Image,
			Build:       service.Build,
			Expose:      service.Expose,
			Public:      service.Public,
			Environment: &environment,
		}
	}

	for _, name := range notDeployed {
		no := false
		out.Services[name] = &setupServiceYAML{Deploy: &no}
	}

	return out
}

// plainNotes are the setup notes without the arrow that marks them in the
// terminal, for --json
func plainNotes(notes []string) []string {
	plain := make([]string, 0, len(notes))
	for _, note := range notes {
		plain = append(plain, strings.TrimPrefix(note, "⇒ "))
	}
	return plain
}
