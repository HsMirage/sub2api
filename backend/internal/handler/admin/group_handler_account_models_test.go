//go:build unit

package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestGetGroupModelAllowlistCandidates_SourceDispatch(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &stubAdminService{}
	h := NewGroupHandlerWithConfig(stub, nil, nil, &config.Config{RunMode: config.RunModeStandard})
	r := gin.New()
	r.GET("/groups/:id/model-allowlist-candidates", h.GetGroupModelAllowlistCandidates)

	t.Run("default source returns full allowlist candidates", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/groups/42/model-allowlist-candidates?platform=openai", nil)
		r.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Data struct {
				Models []string `json:"models"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, []string{"gpt-5.5", "gpt-5.4"}, resp.Data.Models)
	})

	t.Run("source=accounts returns only group account models", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/groups/42/model-allowlist-candidates?platform=openai&source=accounts", nil)
		r.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		var resp struct {
			Data struct {
				Models []string `json:"models"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
		require.Equal(t, []string{"gpt-account-only"}, resp.Data.Models)
	})

	t.Run("invalid source returns 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/groups/42/model-allowlist-candidates?platform=openai&source=bogus", nil)
		r.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code)
	})
}
