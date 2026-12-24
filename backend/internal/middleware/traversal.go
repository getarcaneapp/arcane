package middleware

import (
	"net/http"
	"slices"

	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/internal/common"
)

func RejectDotSegmentParams(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c *echo.Context) error {
		if slices.ContainsFunc(c.PathValues(), func(pv echo.PathValue) bool {
			return common.HasDotSegment(pv.Value)
		}) {
			return c.JSON(http.StatusBadRequest, common.APIError{
				Code:    common.APIErrorCodeBadRequest,
				Message: "Path parameters must not contain '.' or '..' segments",
			})
		}
		return next(c)
	}
}
