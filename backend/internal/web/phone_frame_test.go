//go:build embed

package web

import (
	"compress/gzip"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPhoneFrameIsolation(t *testing.T) {
	server, err := NewFrontendServer(nil)
	require.NoError(t, err)
	frame, err := frontendFS.ReadFile("dist/phone.html")
	require.NoError(t, err)
	require.NotEmpty(t, frame)
	for name, serve := range map[string]gin.HandlerFunc{"console": server.Middleware(), "setup": ServeEmbeddedFrontend()} {
		t.Run(name, func(t *testing.T) {
			router := gin.New()
			router.Use(middleware.SecurityHeaders(config.CSPConfig{Enabled: true, Policy: config.DefaultCSPPolicy}, nil))
			router.Use(serve)
			request := func(method, path, encoding string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(method, path, nil)
				req.Header.Set("Accept-Encoding", encoding)
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				return w
			}
			for _, tc := range []struct{ method, accept, encoding string }{
				{"GET", "gzip;q=0", ""},
				{"GET", "br, gzip", "gzip"},
				{"HEAD", "gzip", "gzip"},
			} {
				w := request(tc.method, "/phone.html?version=1", tc.accept)
				require.Equal(t, http.StatusOK, w.Code)
				headers := w.Header()
				require.Equal(t, "text/html; charset=utf-8", headers.Get("Content-Type"))
				require.Equal(t, "SAMEORIGIN", headers.Get("X-Frame-Options"))
				require.Equal(t, "no-referrer", headers.Get("Referrer-Policy"))
				require.Equal(t, "private, no-cache", headers.Get("Cache-Control"))
				require.Equal(t, tc.encoding, headers.Get("Content-Encoding"))
				require.Contains(t, headers.Get("Vary"), "Accept-Encoding")
				csp := headers.Get("Content-Security-Policy")
				require.ElementsMatch(t, []string{"allow-scripts", "allow-downloads", "allow-modals"}, strings.Fields(cspDirective(csp, "sandbox")))
				for _, directive := range []string{"default-src", "connect-src", "base-uri", "form-action"} {
					require.Equal(t, "'none'", cspDirective(csp, directive), directive)
				}
				require.Equal(t, "'self'", cspDirective(csp, "frame-ancestors"))
				require.Equal(t, "'unsafe-inline'", cspDirective(csp, "script-src"))
				require.Equal(t, "'unsafe-inline'", cspDirective(csp, "style-src"))
				require.Equal(t, "data: blob:", cspDirective(csp, "img-src"))
				require.Equal(t, "data: blob:", cspDirective(csp, "media-src"))
				require.Equal(t, "data:", cspDirective(csp, "font-src"))
				if tc.method == "HEAD" {
					require.Zero(t, w.Body.Len())
					compressed, err := frontendFS.ReadFile("dist/phone.html.gz")
					require.NoError(t, err)
					require.Equal(t, strconv.Itoa(len(compressed)), headers.Get("Content-Length"))
					continue
				}
				body := w.Body.Bytes()
				if tc.encoding == "gzip" {
					reader, err := gzip.NewReader(w.Body)
					require.NoError(t, err)
					body, err = io.ReadAll(io.LimitReader(reader, int64(len(frame))+1))
					require.NoError(t, err)
					require.NoError(t, reader.Close())
				}
				require.Equal(t, sha256.Sum256(frame), sha256.Sum256(body))
			}
			require.Equal(t, http.StatusNotFound, request("GET", "/phone.html.gz", "").Code)
			require.Equal(t, http.StatusNotFound, request("POST", "/phone.html", "").Code)
			ordinary := request("GET", "/api/v1/phone/state", "")
			require.Equal(t, http.StatusNotFound, ordinary.Code)
			require.Empty(t, cspDirective(ordinary.Header().Get("Content-Security-Policy"), "sandbox"))
			require.NotContains(t, cspDirective(ordinary.Header().Get("Content-Security-Policy"), "script-src"), "'unsafe-inline'")
		})
	}
}

func TestPhoneFrameSubsitePhoneToggle(t *testing.T) {
	server, err := NewFrontendServer(nil)
	require.NoError(t, err)
	boolPtr := func(v bool) *bool { return &v }

	serveWithTenant := func(tenant *service.SubsiteTenant) *httptest.ResponseRecorder {
		router := gin.New()
		router.Use(func(c *gin.Context) {
			if tenant != nil {
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
			}
			c.Next()
		})
		router.Use(server.Middleware())
		req := httptest.NewRequest(http.MethodGet, "/phone.html", nil)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	disabled := serveWithTenant(&service.SubsiteTenant{
		ID:           42,
		Status:       service.SubsiteStatusActive,
		Domain:       "off.example.test",
		DomainStatus: service.SubsiteDomainStatusActive,
		PhoneEnabled: boolPtr(false),
	})
	require.Equal(t, http.StatusNotFound, disabled.Code)

	enabled := serveWithTenant(&service.SubsiteTenant{
		ID:           42,
		Status:       service.SubsiteStatusActive,
		Domain:       "on.example.test",
		DomainStatus: service.SubsiteDomainStatusActive,
		PhoneEnabled: boolPtr(true),
	})
	require.Equal(t, http.StatusOK, enabled.Code)
}
