package api

import "encoding/json"

// Image sources of a DeployImage
const (
	// ImageSourceBuilt is an image kool built and pushed for the deploy
	ImageSourceBuilt = "built"
	// ImageSourceImage is an image the service names in kool.cloud.yml
	ImageSourceImage = "image"
	// ImageSourceBuild is an image an earlier kool cloud build pushed
	ImageSourceBuild = "build"
)

// DeployImage is the image one service of a deploy runs: where it is and its
// immutable digest, so a deploy can always tell exactly what it shipped
type DeployImage struct {
	// Ref is the image reference the deploy names (repository:tag)
	Ref string `json:"ref"`
	// Digest is the image's content digest (sha256:...) in its registry:
	// the manifest list's for a multi-platform image. Empty when it could
	// not be read.
	Digest string `json:"digest,omitempty"`
	// Source is ImageSourceBuilt, ImageSourceImage or ImageSourceBuild
	Source string `json:"source"`
	// Platform the image was built for; empty for an image not built here
	Platform string `json:"platform,omitempty"`
	// Cache is the build cache used: registry, inline or none; empty for
	// an image not built here
	Cache string `json:"cache,omitempty"`
}

// DeployImages are the images of a deploy, by service
type DeployImages map[string]DeployImage

// JSON is the images as the API takes them: a JSON object in one form field
func (images DeployImages) JSON() (string, error) {
	b, err := json.Marshal(images)
	return string(b), err
}
