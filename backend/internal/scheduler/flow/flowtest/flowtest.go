package flowtest

import (
	"testing"
	"time"

	"github.com/libtnb/sqlite"
	"gorm.io/gorm"

	"getarcane.dev/arcane/v3/internal/database"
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
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if migrateErr := db.AutoMigrate(&kvInternal.KVEntry{}); migrateErr != nil {
		t.Fatal(migrateErr)
	}
	runtime := francistest.New(t)
	coordinator := runs.New(kvInternal.NewKVService(&database.DB{DB: db}), runtime.Service(), time.UTC)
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
