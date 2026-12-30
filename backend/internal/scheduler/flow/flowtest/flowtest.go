package flowtest

import (
	"testing"
	"time"

	databaseTesting "getarcane.dev/arcane/v3/internal/database/testing"
	kvInternal "getarcane.dev/arcane/v3/internal/kv"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
	"getarcane.dev/arcane/v3/internal/scheduler/runs"
	francistest "getarcane.dev/arcane/v3/pkg/francis/testing"
)

type (
	Harness struct {
		Engine *flow.Engine
	}
)

func New(t testing.TB, activities flow.Activities) *Harness {
	t.Helper()
	runtime := francistest.New(t)
	coordinator := runs.New(kvInternal.NewKVService(databaseTesting.New(t)), runtime.Service(), time.UTC)
	if registerErr := coordinator.Register(runtime); registerErr != nil {
		t.Fatal(registerErr)
	}
	engine, err := flow.New(t.Context(), runtime, coordinator, activities)
	if err != nil {
		t.Fatal(err)
	}
	return &Harness{Engine: engine}
}

func AssertDefinitions(t testing.TB, h *Harness) {
	t.Helper()
	for _, wf := range h.Engine.Workflows() {
		name, _, got := wf.Francis().ManagementDefinition()
		if got != wf.Fingerprint() {
			t.Errorf("workflow %q no longer matches its Fingerprint: bump Version if this change is not yet released, then set Fingerprint to %q", name, got)
		}
	}
}
