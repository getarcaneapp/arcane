//go:build !exclude_frontend

package frontend

import (
	"cmp"
	"embed"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/pkg/httpx"
)

//go:embed all:dist
var frontendFS embed.FS

const indexHtmlFileConstant = "index.html"

func RegisterFrontend(e *echo.Echo) error {
	distFS, err := fs.Sub(frontendFS, "dist")
	if err != nil {
		return fmt.Errorf("failed to create sub FS: %w", err)
	}

	if err := mime.AddExtensionType(".webmanifest", "application/manifest+json"); err != nil {
		return fmt.Errorf("failed to register web manifest MIME type: %w", err)
	}

	exists := func(name string) bool {
		_, statErr := fs.Stat(distFS, name)
		return statErr == nil
	}

	e.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c *echo.Context) error {
			req := c.Request()
			if strings.HasPrefix(req.URL.Path, "/api") || (req.Method != http.MethodGet && req.Method != http.MethodHead) {
				return next(c)
			}

			p := cmp.Or(strings.TrimPrefix(req.URL.Path, "/"), indexHtmlFileConstant)
			if !exists(p+".gz") && !exists(p) {
				// Missing chunks must return 404 so SvelteKit can recover after a redeploy.
				if strings.HasPrefix(p, "_app/") {
					return echo.ErrNotFound
				}
				p = indexHtmlFileConstant
			}

			header := c.Response().Header()
			switch {
			case p == indexHtmlFileConstant || p == "service-worker.js" || p == "app.webmanifest" || p == "_app/version.json":
				header.Set("Cache-Control", "no-cache, no-store, must-revalidate")
				header.Set("Pragma", "no-cache")
				header.Set("Expires", "0")
			case strings.HasPrefix(p, "_app/immutable/"):
				header.Set("Cache-Control", "public, max-age=31536000, immutable")
			default:
				header.Set("Cache-Control", "public, max-age=86400")
			}

			if exists(p + ".gz") {
				return httpx.ServeGzip(c, p, distFS)
			}
			return c.FileFS(p, distFS)
		}
	})

	return nil
}
