package api

import "fmt"

// BuildCreateResponse is a kool cloud build Kool.dev Cloud created: where to
// push its images, shaped like a deploy's (DeployCreateResponse), and the
// build's own id
type BuildCreateResponse struct {
	DeployCreateResponse

	Build struct {
		ID     int    `json:"id"`
		Status string `json:"status"`
	} `json:"build"`
}

// BuildCreate consumes the API endpoint that creates a build
type BuildCreate struct {
	Endpoint
}

// NewBuildCreate creates a build of the environment KOOL_DEPLOY_DOMAIN names,
// for platform ("auto": the cluster's own)
func NewBuildCreate(domain, platform string) (c *BuildCreate) {
	c = &BuildCreate{
		Endpoint: NewDefaultEndpoint("POST"),
	}

	c.SetPath("build/create")
	c.Body().Set("domain", domain)

	if platform != "" {
		c.Body().Set("platform", platform)
	}

	return
}

// Run calls build/create in the Kool Dev API
func (c *BuildCreate) Run() (resp *BuildCreateResponse, err error) {
	resp = &BuildCreateResponse{}
	c.SetResponseReceiver(resp)
	err = c.DoCall()
	return
}

// BuildFinishResponse is a finished build
type BuildFinishResponse struct {
	ID     int    `json:"id"`
	Status string `json:"status"`
}

// BuildFinish consumes the API endpoint that ends a build: its images, or
// why it failed
type BuildFinish struct {
	Endpoint
}

// NewBuildFinish ends build id with the images it pushed, or failed with
// buildErr (then images are left out)
func NewBuildFinish(id int, images DeployImages, buildErr error) (c *BuildFinish, err error) {
	c = &BuildFinish{
		Endpoint: NewDefaultEndpoint("POST"),
	}

	c.SetPath("build/finish")
	c.Body().Set("id", fmt.Sprintf("%d", id))

	if buildErr != nil {
		c.Body().Set("error", buildErr.Error())
		return
	}

	var encoded string
	if encoded, err = images.JSON(); err != nil {
		return
	}

	c.Body().Set("images", encoded)
	return
}

// Run calls build/finish in the Kool Dev API
func (c *BuildFinish) Run() (resp *BuildFinishResponse, err error) {
	resp = &BuildFinishResponse{}
	c.SetResponseReceiver(resp)
	err = c.DoCall()
	return
}
