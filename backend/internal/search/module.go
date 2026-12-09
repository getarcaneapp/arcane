package search

import (
	"github.com/danielgtaylor/huma/v2"

	"getarcane.dev/arcane/v3/internal/search/children/resources"
)

func RegisterRoutes(api huma.API) {
	resources.RegisterRoutes(api)
}
