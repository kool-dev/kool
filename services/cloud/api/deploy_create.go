package api

// DeployCreateResponse holds data returned from the deploy endpoint
type DeployCreateResponse struct {
	Deploy struct {
		ID          int    `json:"id"`
		Project     string `json:"project"`
		Url         string `json:"url"`
		Environment struct {
			Name string      `json:"name"`
			Env  interface{} `json:"env"`
		} `json:"environment"`
		Cluster struct {
			Region string `json:"region"`
			// Architectures lists the CPU architectures of the cluster's
			// nodes (amd64, arm64); empty when Kool.dev Cloud does not know
			// them, or is too old to say.
			Architectures []string `json:"architectures"`
			// Platform is the image platform to build for when none was
			// asked for (linux/amd64, linux/arm64); empty when unknown.
			Platform string `json:"platform"`
		} `json:"cluster"`
	} `json:"deploy"`

	Config struct {
		ImagePrefix     string `json:"image_prefix"`
		ImageRepository string `json:"image_repository"`
		ImageTag        string `json:"image_tag"`
	} `json:"stuff"`

	Docker struct {
		Login    string `json:"login"`
		Password string `json:"password"`
	} `json:"docker"`

	LogsUrl string `json:"logs_url"`

	// CacheFrom names, by service, the image the environment runs now: a
	// build imports its layer cache from it. Empty from a Kool.dev Cloud
	// that does not send it, or for a first deploy.
	CacheFrom map[string]string `json:"cache_from"`

	// UsedBuild is the build a --use-build deploy runs, as Kool.dev Cloud
	// accepted it; nil from a Kool.dev Cloud that does not know builds,
	// which then expects this deploy's own images to be pushed.
	UsedBuild *struct {
		ID       int          `json:"id"`
		ImageTag string       `json:"image_tag"`
		Platform string       `json:"platform"`
		Images   DeployImages `json:"images"`
	} `json:"build"`

	// Warnings of the kool.cloud.yml validation: it deploys, but most
	// likely not as meant. nil from a Kool.dev Cloud that does not validate
	// it (it sends none at all), an empty list from one that does and found
	// nothing
	Warnings []ConfigIssue `json:"warnings"`
}

// DeployCreate consumes the API endpoint to create a new deployment
type DeployCreate struct {
	Endpoint
}

// NewDeployCreate creates a new DeployCreate instance
func NewDeployCreate() (c *DeployCreate) {
	c = &DeployCreate{
		Endpoint: NewDefaultEndpoint("POST"),
	}

	c.SetPath("deploy/create")
	_ = c.PostField("is_local", "1")

	return
}

// Run calls deploy/create in the Kool Dev API
func (c *DeployCreate) Run() (resp *DeployCreateResponse, err error) {
	resp = &DeployCreateResponse{}

	c.SetResponseReceiver(resp)

	err = c.DoCall()

	return
}
