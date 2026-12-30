//go:build exclude_frontend && exclude_dev_images

package resources

import "embed"

//go:embed providers
var FS embed.FS
