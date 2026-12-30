//go:build !exclude_frontend && exclude_dev_images

package resources

import "embed"

//go:embed images/*.ico images/*.png images/*.svg images/*.webp scalar aaguids.json providers
var FS embed.FS
