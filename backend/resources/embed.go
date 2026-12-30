//go:build !exclude_frontend && !exclude_dev_images

package resources

import "embed"

//go:embed images scalar aaguids.json providers
var FS embed.FS
