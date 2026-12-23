// Package web lets a plugin serve HTTP through Arcane. It is separate so other plugins do not link net/http.
package web

import (
	"context"
	"net"
	"net/http"

	"getarcane.dev/types/v3/plugin"
)

type requestKey struct{}

// Serve adapts a handler for plugin.Plugin.HTTP.
func Serve(handler http.Handler) func(plugin.Context, string) error {
	return func(ctx plugin.Context, socket string) error {
		listener, err := new(net.ListenConfig).Listen(ctx, "unix", socket)
		if err != nil {
			return err
		}
		server := &http.Server{
			Handler: handler,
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
	ctx.Context = r.Context()
	return ctx
}
