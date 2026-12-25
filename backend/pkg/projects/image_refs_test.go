package projects

import (
	"testing"

	composeTypes "github.com/compose-spec/compose-go/v2/types"
	"github.com/go-openapi/testify/v2/assert"
)

func TestBuildImageRefsFromComposeProject(t *testing.T) {
	project := &composeTypes.Project{
		Name: "demo",
		Services: composeTypes.Services{
			"regular": {
				Name:  "regular",
				Image: "postgres:17",
			},
			"explicit": {
				Name:  "explicit",
				Image: "test2:latest",
				Build: &composeTypes.BuildConfig{Context: "."},
			},
			"duplicate": {
				Name:  "duplicate",
				Image: "test2:latest",
				Build: &composeTypes.BuildConfig{Context: "./duplicate"},
			},
			"default": {
				Build: &composeTypes.BuildConfig{Context: "./default"},
			},
		},
	}

	assert.Equal(t, []string{"demo-default", "test2:latest"}, BuildImageRefsFromComposeProject(project))
}
