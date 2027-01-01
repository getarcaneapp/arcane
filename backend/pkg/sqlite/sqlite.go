package sqlite

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"uuid"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
)

var (
	registerOnce sync.Once
	errRegister  error
)

func init() {
	sqlite.StrictPragmas(true)
	if _, set := os.LookupEnv("MODERNC_SQLITE_OFD_LOCK"); !set {
		_, _ = sqlite.OFDLocking(true)
	}
	_, _ = sqlite.Fdatasync(true)
	fold := cases.Fold()
	sqlite.MustRegisterDeterministicScalarFunction("casefold", 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			if args[0] == nil {
				return nil, nil
			}
			value, ok := args[0].(string)
			if !ok {
				return nil, errors.New("casefold requires text")
			}
			return fold.String(value), nil
		},
	)
	sqlite.MustRegisterScalarFunction("gen_random_uuid", 0,
		func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			return uuid.New().String(), nil
		},
	)
}

func RegisterFunctions() error {
	registerOnce.Do(func() {
		errRegister = sqlite.RegisterDeterministicScalarFunction("normalize", 2,
			func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
				if args[0] == nil {
					return nil, nil
				}
				value, ok := args[0].(string)
				if !ok {
					return nil, errors.New("normalize requires text as its first argument")
				}
				name, ok := args[1].(string)
				if !ok {
					return nil, errors.New("normalize requires a form as its second argument")
				}
				var form norm.Form
				switch strings.ToLower(name) {
				case "nfc":
					form = norm.NFC
				case "nfd":
					form = norm.NFD
				case "nfkc":
					form = norm.NFKC
				case "nfkd":
					form = norm.NFKD
				default:
					return nil, fmt.Errorf("unsupported normalization form: %s", name)
				}
				return form.String(value), nil
			},
		)
	})
	return errRegister
}
