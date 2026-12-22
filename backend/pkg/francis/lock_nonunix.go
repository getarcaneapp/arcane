//go:build !unix

package francis

import (
	"errors"
	"os"
)

func lockStore(string) (*os.File, error) { return nil, errors.ErrUnsupported }
