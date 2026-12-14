package update

import (
	"testing"

	"github.com/go-openapi/testify/v2/assert"

	kit "kit.getarcane.app"
)

func TestApplyChanged(t *testing.T) {
	target := "initial"

	assert.True(t, ApplyChanged(&target, kit.Some("new")))
	assert.Equal(t, "new", target)
	assert.False(t, ApplyChanged(&target, kit.Some("new")))
	assert.False(t, ApplyChanged(&target, kit.None[string]()))
	assert.Equal(t, "new", target)
}

func TestApplyNullable(t *testing.T) {
	target := new("initial")

	assert.True(t, ApplyNullable(&target, kit.Some("new")))
	assert.Equal(t, "new", *target)
	assert.False(t, ApplyNullable(&target, kit.Some("new")))
	assert.True(t, ApplyNullable(&target, kit.None[string]()))
	assert.Nil(t, target)
	assert.False(t, ApplyNullable(&target, kit.None[string]()))
}
