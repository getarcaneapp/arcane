package remotestore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"uuid"

	"getarcane.dev/types/v3"
)

type (
	Options struct {
		Type         string `json:"type"`
		Endpoint     string `json:"endpoint,omitempty"`
		User         string `json:"user"`
		Secret       string `json:"secret"`
		HostKey      string `json:"hostKey,omitempty"`
		Root         string `json:"root"`
		TrustHostKey bool   `json:"-"`
	}

	Entry struct {
		Name        string
		Size        int64
		IsDirectory bool
	}

	Store interface {
		List(ctx context.Context, directory string) ([]Entry, error)
		Exists(ctx context.Context, name string) (bool, error)
		Read(ctx context.Context, name, byteRange string) (io.ReadCloser, error)
		Write(ctx context.Context, name string, content io.Reader) error
		Remove(ctx context.Context, name string) error
		HostKey() string
		Close() error
	}
)

const (
	Environment = "ARCANE_BACKUP_REMOTE"

	connectTimeout = 10 * time.Second
	testPayload    = "arcane-connection-test"
)

func Open(ctx context.Context, options Options) (Store, error) {
	if options.Type == types.RemoteDestinationTypeSFTP {
		return openSFTP(ctx, options)
	}
	return openGoogleDrive(ctx, options)
}

func testStore(ctx context.Context, store Store) (err error) {
	name := ".arcane-connection-test-" + uuid.New().String()
	if writeErr := store.Write(ctx, name, strings.NewReader(testPayload)); writeErr != nil {
		return fmt.Errorf("failed to upload the connection test file: %w", writeErr)
	}
	defer func() {
		if removeErr := store.Remove(context.WithoutCancel(ctx), name); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("failed to delete the connection test file: %w", removeErr))
		}
	}()
	content, err := store.Read(ctx, name, "")
	if err != nil {
		return fmt.Errorf("failed to download the connection test file: %w", err)
	}
	downloaded, readErr := io.ReadAll(content)
	if err = errors.Join(readErr, content.Close()); err != nil {
		return fmt.Errorf("failed to download the connection test file: %w", err)
	}
	if string(downloaded) != testPayload {
		return errors.New("the connection test file contents did not match")
	}
	return nil
}
