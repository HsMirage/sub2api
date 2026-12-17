//go:build embed

package web

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// Only this embedded, opaque document uses inline handlers. Never relax the
// console policy or grant this frame same-origin access, even when opened alone.
const phonePolicy = "sandbox allow-scripts allow-downloads allow-modals; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"

func servePhoneFrame(c *gin.Context, path string) bool {
	if path != "/phone.html" && path != "/phone.html.gz" {
		return false
	}
	if path != "/phone.html" || (c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead) {
		c.AbortWithStatus(http.StatusNotFound)
		return true
	}
	if tenant, ok := activeSubsiteTenant(c.Request.Context()); ok && !tenant.ShouldEnablePhone() {
		c.AbortWithStatus(http.StatusNotFound)
		return true
	}
	name := "dist/phone.html"
	compressed := acceptsGzipEncoding(c.GetHeader("Accept-Encoding"))
	if compressed {
		name += ".gz"
	}
	data, err := frontendFS.ReadFile(name)
	if err != nil {
		c.AbortWithStatus(http.StatusNotFound)
		return true
	}
	c.Header("Content-Security-Policy", phonePolicy)
	c.Header("X-Frame-Options", "SAMEORIGIN")
	c.Header("Referrer-Policy", "no-referrer")
	c.Header("Cache-Control", "private, no-cache")
	appendStaticVaryHeader(c.Writer.Header(), "Accept-Encoding")
	if compressed {
		c.Header("Content-Encoding", "gzip")
	}
	if c.Request.Method == http.MethodHead {
		c.Header("Content-Length", strconv.Itoa(len(data)))
		data = nil
	}
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
	c.Abort()
	return true
}
