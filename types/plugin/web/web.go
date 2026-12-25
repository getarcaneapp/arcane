// Package web lets a plugin serve HTTP through Arcane and stream Arcane responses. It is separate so other plugins do not link net/http.
package web

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"net"
	"net/http"
	"strconv"
	"time"

	"getarcane.dev/types/v3/plugin"
)

type requestKey struct{}

var arcane = &http.Client{
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", plugin.APISocket)
		},
		DisableCompression: true,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// Serve adapts a handler for plugin.Plugin.HTTP.
func Serve(handler http.Handler) func(plugin.Context, string) error {
	return func(ctx plugin.Context, socket string) error {
		listener, err := new(net.ListenConfig).Listen(ctx, "unix", socket)
		if err != nil {
			return err
		}
		server := &http.Server{
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			IdleTimeout:       2 * time.Minute,
			BaseContext: func(net.Listener) context.Context {
				return context.WithValue(ctx.Context, requestKey{}, ctx)
			},
		}
		go func() {
			if serveErr := server.Serve(listener); serveErr != nil && ctx.Err() == nil {
				panic(serveErr)
			}
		}()
		return nil
	}
}

// PluginContext returns a context for calling Arcane from a handler, with the plugin's background permissions.
func PluginContext(r *http.Request) plugin.Context {
	ctx, _ := r.Context().Value(requestKey{}).(plugin.Context)
	return ctx.WithContext(r.Context())
}

// Open calls Arcane like plugin.Context.Call, but streams a response of any type and size.
// The caller checks the status and closes the body. The stream ends with the current invocation.
func Open(ctx plugin.Context, call plugin.Request) (*http.Response, error) {
	body, err := json.Marshal(call)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://arcane/", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Arcane-Invocation", strconv.FormatUint(ctx.Invocation(), 10))
	return arcane.Do(req)
}
