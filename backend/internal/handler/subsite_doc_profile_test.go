//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestSubsiteAdminBrand_DocURLAndDocContent(t *testing.T) {
	const subID int64 = 77
	sub := &service.Subsite{
		ID:          subID,
		OwnerUserID: 7701,
		Status:      service.SubsiteStatusActive,
		SiteName:    "Partner Docs Site",
	}
	repo := &fakeConsoleSubsiteRepo{
		subsites: map[int64]*service.Subsite{subID: sub},
		wallets:  map[int64]*service.SubsiteWallet{subID: {SubsiteID: subID}},
	}
	subsiteSvc := service.NewSubsiteService(repo, &config.Config{
		Server: config.ServerConfig{FrontendURL: "https://main.example.com"},
	}, nil, nil, nil, nil)
	consoleSvc := service.NewSubsiteConsoleService(subsiteSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewSubsiteAdminHandler(consoleSvc)
	r := mountSubsiteAdminTestRouter(h, sub)

	// 1. Update with valid https:// doc_url and Markdown doc_content (stripping script tag).
	body := `{"doc_url":"https://docs.partner.example.org/guide","doc_content":"### Partner Guide\n<script>alert(1)</script>Body"}`
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/subsite-admin/brand", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var updateResp struct {
		Data subsiteBrandDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &updateResp))
	require.Equal(t, "https://docs.partner.example.org/guide", updateResp.Data.DocURL)
	require.Contains(t, updateResp.Data.DocContent, "### Partner Guide")
	require.NotContains(t, updateResp.Data.DocContent, "<script>")
	require.Equal(t, "https://docs.partner.example.org/guide", repo.subsites[subID].DocURL)

	// Verify audit log records doc metadata.
	require.NotEmpty(t, repo.auditLogs)
	lastAudit := repo.auditLogs[len(repo.auditLogs)-1]
	require.Equal(t, "subsite.brand.update", lastAudit.Action)
	require.Contains(t, lastAudit.DetailJSON, "doc_url")
	require.Contains(t, lastAudit.DetailJSON, "doc_content_len")

	// 2. GET /brand returns persisted doc_url and doc_content.
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/subsite-admin/brand", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var getResp struct {
		Data subsiteBrandDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &getResp))
	require.Equal(t, "https://docs.partner.example.org/guide", getResp.Data.DocURL)
	require.Contains(t, getResp.Data.DocContent, "### Partner Guide")

	// 3. Reject unsafe doc_url schemes and main-site hosts with 400.
	for _, badURL := range []string{
		"javascript:alert(1)",
		"http://docs.partner.example.org",
		"//evil.example.org/docs",
		"https://docs.main.example.com/guide",
	} {
		w = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPut, "/api/v1/subsite-admin/brand", bytes.NewBufferString(`{"doc_url":"`+badURL+`"}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		require.Equal(t, http.StatusBadRequest, w.Code, "expected 400 for doc_url=%s, body=%s", badURL, w.Body.String())
	}

	// 4. Relative path and empty clear succeed.
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/subsite-admin/brand", bytes.NewBufferString(`{"doc_url":"/docs?page=claude-code","doc_content":""}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "/docs?page=claude-code", repo.subsites[subID].DocURL)
	require.Empty(t, repo.subsites[subID].DocContent)
}

func TestCurrentUserTenantProfile_DocFieldsAndRevision(t *testing.T) {
	const subID int64 = 88
	repo := &fakeConsoleSubsiteRepo{
		subsites: map[int64]*service.Subsite{
			subID: {
				ID:         subID,
				Status:     service.SubsiteStatusActive,
				SiteName:   "Partner Profile",
				DocURL:     "https://docs.partner.example.org",
				DocContent: "### Welcome",
			},
		},
		wallets: map[int64]*service.SubsiteWallet{subID: {SubsiteID: subID}},
	}
	subsiteSvc := service.NewSubsiteService(repo, &config.Config{
		Server: config.ServerConfig{FrontendURL: "https://main.example.com"},
	}, nil, nil, nil, nil)
	h := &AuthHandler{
		subsiteService: subsiteSvc,
		cfg: &config.Config{
			Server: config.ServerConfig{FrontendURL: "https://main.example.com"},
		},
	}

	p1 := h.buildCurrentUserTenantProfile(context.Background(), subID)
	require.NotNil(t, p1)
	require.Equal(t, "https://docs.partner.example.org", p1.DocURL)
	require.Equal(t, "### Welcome", p1.DocContent)
	require.NotEmpty(t, p1.ProfileRevision)

	// Changing doc_url or pointing to main-site host strips doc_url and changes revision.
	repo.subsites[subID].DocURL = "https://docs.main.example.com/leak"
	repo.subsites[subID].DocContent = "### Updated Welcome"
	subsiteSvc.InvalidateCaches(context.Background())

	p2 := h.buildCurrentUserTenantProfile(context.Background(), subID)
	require.NotNil(t, p2)
	require.Empty(t, p2.DocURL)
	require.Equal(t, "### Updated Welcome", p2.DocContent)
	require.NotEqual(t, p1.ProfileRevision, p2.ProfileRevision)
}
