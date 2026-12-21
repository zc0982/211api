package routes

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/sysutil"
	"github.com/Wei-Shaw/sub2api/internal/server/drain"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestEndpointSpeedTestCORS(t *testing.T) {
	r := gin.New()
	r.Use(middleware.CORS(config.CORSConfig{}))
	RegisterCommonRoutes(r)
	r.GET("/v1/models", func(c *gin.Context) { c.Status(http.StatusUnauthorized) })

	for _, tt := range []struct {
		name, host, origin, path, method string
		status                           int
		allowOrigin                      string
	}{
		{"panel health probe", "go.211api.com", "https://www.211api.com", "/health", http.MethodGet, 200, "https://www.211api.com"},
		{"existing health check", "go.211api.com", "", "/health", http.MethodGet, 200, ""},
		{"other origin", "go.211api.com", "https://www.211api.com.example.org", "/health", http.MethodGet, 200, ""},
		{"other host", "example.org", "https://www.211api.com", "/health", http.MethodGet, 200, ""},
		{"no preflight extension", "go.211api.com", "https://www.211api.com", "/health", http.MethodOptions, 403, ""},
		{"models keep default policy", "go.211api.com", "https://www.211api.com", "/v1/models", http.MethodGet, 401, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tt.method, "https://"+tt.host+tt.path, nil)
			req.Header.Set("Origin", tt.origin)
			r.ServeHTTP(rec, req)
			require.Equal(t, tt.status, rec.Code)
			require.Equal(t, tt.allowOrigin, rec.Header().Get("Access-Control-Allow-Origin"))
			require.Empty(t, rec.Header().Get("Access-Control-Allow-Credentials"))
			if tt.path == "/health" && tt.status == 200 {
				require.JSONEq(t, `{"status":"ok"}`, rec.Body.String())
				if tt.host == "go.211api.com" {
					require.Contains(t, rec.Header().Values("Vary"), "Origin")
				}
			}
		})
	}
}

func TestHealthRouteSupportsGetAndHeadWithBootID(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	RegisterCommonRoutes(r)

	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/health", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusOK, rec.Code, "method=%s", method)
		require.Equal(t, sysutil.BootID(), rec.Header().Get(sysutil.BootIDHeader), "method=%s", method)
	}

	drain.Begin()
	// Drain state cannot be reversed in production, so verify 503 only if drain was not already set;
	// restore via Begin check. Note: routes package tests do not depend on drain.Draining() == false.
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/health", nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)

		require.Equal(t, http.StatusServiceUnavailable, rec.Code, "draining method=%s", method)
		require.Equal(t, sysutil.BootID(), rec.Header().Get(sysutil.BootIDHeader), "draining method=%s", method)
	}
}
