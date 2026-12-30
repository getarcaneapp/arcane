package httpx

import (
	"compress/gzip"
	"io/fs"
	"mime"
	"net/http"
	"path"

	"github.com/danielgtaylor/huma/v2/negotiation"
	"github.com/labstack/echo/v5"
)

func ServeGzip(c *echo.Context, name string, filesystem fs.FS) error {
	header := c.Response().Header()
	header.Add(echo.HeaderVary, echo.HeaderAcceptEncoding)
	contentType := mime.TypeByExtension(path.Ext(name))

	if negotiation.SelectQValue(c.Request().Header.Get(echo.HeaderAcceptEncoding), []string{"identity", "gzip"}) == "gzip" {
		header.Set(echo.HeaderContentEncoding, "gzip")
		header.Set(echo.HeaderContentType, contentType)
		return c.FileFS(name+".gz", filesystem)
	}

	file, err := filesystem.Open(name + ".gz")
	if err != nil {
		return echo.ErrNotFound
	}
	defer func() {
		_ = file.Close()
	}()

	reader, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	return c.Stream(http.StatusOK, contentType, reader)
}
