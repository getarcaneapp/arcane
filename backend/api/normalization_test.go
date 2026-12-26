package api

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humaecho"
	"github.com/go-openapi/testify/v2/require"
	"github.com/labstack/echo/v5"

	"getarcane.dev/arcane/v3/pkg/jsonx"
	"getarcane.dev/types/v3"
)

type (
	normalizationTestBody struct {
		Name     string  `json:"name" minLength:"1" maxLength:"1" unorm:"nfc" trim:"true"`
		Optional *string `json:"optional,omitempty" unorm:"nfc" trim:"true"`
		Password string  `json:"password,omitempty"`
		Number   uint64  `json:"number,omitempty"`
	}
)

func TestNormalizationBeforeHumaValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		body   string
		status int
	}{
		{"normalized length", `{"name":" e\u0301 ","password":" e\u0301 ","number":9007199254740993}`, http.StatusOK},
		{"required whitespace", `{"name":" \t "}`, http.StatusUnprocessableEntity},
		{"too long", `{"name":" ab "}`, http.StatusUnprocessableEntity},
		{"empty optional", `{"name":"x","optional":" "}`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := echo.New()
			cfg := huma.DefaultConfig("test", "1")
			cfg.Formats = map[string]huma.Format{"application/json": jsonx.HumaFormat, "json": jsonx.HumaFormat}
			api := humaecho.New(router, cfg)
			registerNormalization(api)
			called := false
			var received normalizationTestBody
			huma.Register(api, huma.Operation{
				OperationID: "normalize",
				Method:      http.MethodPost,
				Path:        "/normalize",
			}, func(_ context.Context, input *struct{ Body normalizationTestBody }) (*struct{ Body normalizationTestBody }, error) {
				called = true
				received = input.Body
				return &struct{ Body normalizationTestBody }{Body: input.Body}, nil
			})
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodPost, "/normalize", strings.NewReader(tc.body))
			request.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(recorder, request)
			require.Equal(t, tc.status, recorder.Code, recorder.Body.String())
			require.Equal(t, tc.status == http.StatusOK, called)
			if tc.status == http.StatusOK {
				var result normalizationTestBody
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &result))
				switch tc.name {
				case "normalized length":
					require.Equal(t, "é", result.Name)
					require.Equal(t, " e\u0301 ", result.Password)
					require.Equal(t, uint64(9007199254740993), result.Number)
					require.Nil(t, result.Optional)
				case "empty optional":
					require.NotNil(t, received.Optional)
					require.Empty(t, *received.Optional)
				}
			}
		})
	}
	t.Run("identity fields pass through unchanged", func(t *testing.T) {
		router := echo.New()
		api := humaecho.New(router, huma.DefaultConfig("test", "1"))
		registerNormalization(api)
		var received types.User
		huma.Register(api, huma.Operation{
			OperationID: "create",
			Method:      http.MethodPost,
			Path:        "/create",
		}, func(_ context.Context, input *struct{ Body types.User }) (*struct{}, error) {
			received = input.Body
			return &struct{}{}, nil
		})
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(
			http.MethodPost,
			"/create",
			strings.NewReader("{\"username\":\" Jose\\u0301 \",\"email\":\" Jose\\u0301@example.com \",\"displayName\":\" Jose\\u0301 \",\"password"+
				"\":\" password \"}"),
		)
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
		require.Equal(t, " Jose\u0301 ", received.Username)
		require.Equal(t, " Jose\u0301@example.com ", *received.Email)
		require.Equal(t, "José", *received.DisplayName)
		require.Equal(t, " password ", received.Password)

		var login types.AuthLogin
		huma.Register(api, huma.Operation{
			OperationID: "login",
			Method:      http.MethodPost,
			Path:        "/login",
		}, func(_ context.Context, input *struct{ Body types.AuthLogin }) (*struct{}, error) {
			login = input.Body
			return &struct{}{}, nil
		})
		recorder = httptest.NewRecorder()
		request = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(`{"username":" Jose\u0301 ","password":" password "}`))
		router.ServeHTTP(recorder, request)
		require.Equal(t, http.StatusNoContent, recorder.Code, recorder.Body.String())
		require.Equal(t, " Jose\u0301 ", login.Username)
		require.Equal(t, " password ", login.Password)
	})
}

func TestNormalizationBodyLimits(t *testing.T) {
	router := echo.New()
	api := humaecho.New(router, huma.DefaultConfig("test", "1"))
	registerNormalization(api)
	huma.Register(api, huma.Operation{
		OperationID:  "limit",
		Method:       http.MethodPost,
		Path:         "/limit",
		MaxBodyBytes: 32,
	}, func(_ context.Context, _ *struct{ Body normalizationTestBody }) (*struct{}, error) {
		t.Fatal("oversized body must not reach application code")
		return nil, nil
	})
	for _, size := range []int{32, 33, 128} {
		recorder := httptest.NewRecorder()
		body := `{"name":"x"}` + strings.Repeat(" ", size-len(`{"name":"x"}`))
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/limit", strings.NewReader(body)))
		require.Equal(t, http.StatusRequestEntityTooLarge, recorder.Code)
	}
}
