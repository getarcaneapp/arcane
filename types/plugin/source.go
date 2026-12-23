package plugin

import "embed"

// Source lets arcane-cli build standalone plugins without fetching an SDK module.
//
//go:embed contract.go sdk.go protocol.go web/web.go
var Source embed.FS
