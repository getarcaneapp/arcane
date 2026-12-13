//go:build !exclude_frontend

package resources

import "embed"

//go:embed images scalar aaguids.json providers
var FS embed.FS
