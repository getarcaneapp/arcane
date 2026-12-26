package flow_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"testing"

	"github.com/go-openapi/testify/v2/require"

	"getarcane.dev/arcane/v3/internal/common"
	"getarcane.dev/arcane/v3/internal/scheduler/flow"
)

func TestRetryable(t *testing.T) {
	var netErr net.Error = &net.DNSError{IsTimeout: true}
	cases := map[string]struct {
		err  error
		want bool
	}{
		"unavailable":  {common.Classify(common.ErrUnavailable, errors.New("503")), true},
		"timeout":      {common.Classify(common.ErrTimeout, errors.New("slow")), true},
		"deadline":     {fmt.Errorf("lookup: %w", context.DeadlineExceeded), true},
		"network":      {netErr, true},
		"tls":          {&url.Error{Op: "Get", URL: "https://registry", Err: errors.New("x509: certificate signed by unknown authority")}, false},
		"unauthorized": {common.Classify(common.ErrUnauthorized, errors.New("denied")), false},
		"plain":        {errors.New("boom"), false},
	}
	for name, tc := range cases {
		require.Equal(t, tc.want, flow.Retryable(tc.err), name)
	}
}
