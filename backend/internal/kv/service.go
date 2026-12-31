package kv

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"getarcane.dev/arcane/v3/internal/database"
)

type (
	KVService struct {
		db *database.DB
	}
)

func NewKVService(db *database.DB) *KVService {
	return &KVService{db: db}
}

func (s *KVService) Get(ctx context.Context, key string) (string, bool, error) {
	entry, err := s.db.GetKVEntry(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("failed to load kv entry %q: %w", key, err)
	}

	return entry.Value, true, nil
}

func (s *KVService) Set(ctx context.Context, key, value string) error {
	err := s.db.SetKVEntry(ctx, database.SetKVEntryParams{
		Key:   key,
		Value: value,
		Now:   time.Now().UTC(),
	})
	if err != nil {
		return fmt.Errorf("failed to upsert kv entry %q: %w", key, err)
	}

	return nil
}

func (s *KVService) Delete(ctx context.Context, key string) error {
	if err := s.db.DeleteKVEntry(ctx, key); err != nil {
		return fmt.Errorf("failed to delete kv entry %q: %w", key, err)
	}
	return nil
}

func (s *KVService) ListByPrefix(ctx context.Context, prefix string) ([]database.KVEntry, error) {
	escapedPrefix := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix)
	entries, err := s.db.ListKVEntriesByPattern(ctx, escapedPrefix+"%")
	if err != nil {
		return nil, fmt.Errorf("failed to list kv entries with prefix %q: %w", prefix, err)
	}
	return entries, nil
}

func (s *KVService) GetTyped[T any](ctx context.Context, key string, defaultValue T, parse func(string) (T, error)) (T, error) {
	rawValue, ok, err := s.Get(ctx, key)
	if err != nil || !ok {
		return defaultValue, err
	}

	parsedValue, err := parse(rawValue)
	if err != nil {
		return defaultValue, fmt.Errorf("failed to parse kv entry %q as %T: %w", key, defaultValue, err)
	}

	return parsedValue, nil
}

func (s *KVService) GetBool(ctx context.Context, key string, defaultValue bool) (bool, error) {
	return s.GetTyped(ctx, key, defaultValue, strconv.ParseBool)
}

func (s *KVService) SetBool(ctx context.Context, key string, value bool) error {
	return s.Set(ctx, key, strconv.FormatBool(value))
}

func (s *KVService) GetInt64(ctx context.Context, key string, defaultValue int64) (int64, error) {
	return s.GetTyped(ctx, key, defaultValue, func(value string) (int64, error) {
		return strconv.ParseInt(value, 10, 64)
	})
}

func (s *KVService) IncrementInt64(ctx context.Context, key string, delta int64) (int64, error) {
	var nextValue int64
	err := s.db.InTx(ctx, func(tx *database.Queries) error {
		if _, err := tx.CreateKVEntryIfAbsent(ctx, database.CreateKVEntryIfAbsentParams{
			Key:   key,
			Value: "0",
			Now:   time.Now().UTC(),
		}); err != nil {
			return err
		}
		entry, err := tx.GetKVEntryForUpdate(ctx, key)
		if err != nil {
			return err
		}

		currentValue, parseErr := strconv.ParseInt(entry.Value, 10, 64)
		if parseErr != nil {
			return fmt.Errorf("failed to parse kv entry %q as int64: %w", key, parseErr)
		}

		nextValue = currentValue + delta
		return tx.SetKVEntry(ctx, database.SetKVEntryParams{
			Key:   key,
			Value: strconv.FormatInt(nextValue, 10),
			Now:   time.Now().UTC(),
		})
	})
	if err != nil {
		return 0, fmt.Errorf("failed to increment kv entry %q: %w", key, err)
	}

	return nextValue, nil
}

// CreateIfAbsent atomically creates an entry without replacing an existing value.
func (s *KVService) CreateIfAbsent(ctx context.Context, key, value string) (bool, error) {
	created, err := s.db.CreateKVEntryIfAbsent(ctx, database.CreateKVEntryIfAbsentParams{
		Key:   key,
		Value: value,
		Now:   time.Now().UTC(),
	})
	if err != nil {
		return false, fmt.Errorf("create kv entry: %w", err)
	}
	return created == 1, nil
}

func (s *KVService) CompareAndSwap(ctx context.Context, key, previous, next string) (bool, error) {
	swapped, err := s.db.CompareAndSwapKVEntry(ctx, database.CompareAndSwapKVEntryParams{
		Next:     next,
		Now:      new(time.Now()),
		Key:      key,
		Previous: previous,
	})
	if err != nil {
		return false, fmt.Errorf("compare and swap kv entry: %w", err)
	}
	return swapped == 1, nil
}
