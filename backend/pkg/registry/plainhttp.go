package registry

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"sync"

	"github.com/google/go-containerregistry/pkg/v1/remote"
)

type (
	plainHTTPKey struct{}

	GuardedTransport struct {
		Inner http.RoundTripper
	}
)

var (
	ErrPlainHTTPPassword = errors.New("the registry only answers over plain HTTP, so Arcane did not send the saved password; " +
		`turn on "Allow Insecure Connection" for this registry (--insecure in the CLI) to allow it`)

	GuardDefaultTransport = sync.OnceFunc(func() {
		remote.DefaultTransport = GuardedTransport{Inner: remote.DefaultTransport}
	})
)

func AllowPlainHTTP(ctx context.Context, allowed bool) context.Context {
	return context.WithValue(ctx, plainHTTPKey{}, allowed)
}

func (t GuardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	allowed, _ := req.Context().Value(plainHTTPKey{}).(bool)
	hasBody := req.Body != nil && req.Body != http.NoBody
	host := strings.ToLower(req.URL.Hostname())
	addr, addrErr := netip.ParseAddr(host)
	loopback := (addrErr == nil && addr.IsLoopback()) || host == "localhost" || strings.HasSuffix(host, ".localhost")
	if req.URL.Scheme != "http" || allowed || loopback || (req.Header.Get("Authorization") == "" && !hasBody) {
		return t.Inner.RoundTrip(req)
	}
	if hasBody {
		_ = req.Body.Close()
	}
	return nil, ErrPlainHTTPPassword
}
