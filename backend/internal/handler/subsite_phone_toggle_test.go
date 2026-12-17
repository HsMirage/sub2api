//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestSubsiteAdminBrand_PhoneEnabledToggleAndCacheKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	boolPtr := func(v bool) *bool { return &v }

	sub := &service.Subsite{
		ID:           15,
		OwnerUserID:  501,
		Status:       service.SubsiteStatusActive,
		SiteName:     "Partner Sub",
		PhoneEnabled: true,
	}
	repo := &rtSubsiteRepo{
		subsites: map[int64]*service.Subsite{
			15: sub,
		},
		domains: map[int64]*service.SubsiteDomain{},
	}
	subSvc := service.NewSubsiteService(repo, &config.Config{}, nil, nil, nil, nil)
	consoleSvc := service.NewSubsiteConsoleService(subSvc, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	h := NewSubsiteAdminHandler(consoleSvc)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: sub.OwnerUserID})
		c.Set(middleware2.ContextKeySubsiteOwnerSubsite, repo.subsites[15])
		c.Next()
	})
	r.GET("/api/v1/subsite-admin/brand", h.GetBrand)
	r.PUT("/api/v1/subsite-admin/brand", h.UpdateBrand)

	// 1. GET returns phone_enabled=true initially.
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/subsite-admin/brand", nil))
	require.Equal(t, http.StatusOK, w1.Code)
	var getResp struct {
		Data subsiteBrandDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &getResp))
	require.True(t, getResp.Data.PhoneEnabled)

	// 2. PUT disables phone_enabled.
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodPut, "/api/v1/subsite-admin/brand", bytes.NewBufferString(`{"phone_enabled":false}`)))
	require.Equal(t, http.StatusOK, w2.Code)
	var putOffResp struct {
		Data subsiteBrandDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &putOffResp))
	require.False(t, putOffResp.Data.PhoneEnabled)
	require.False(t, repo.subsites[15].PhoneEnabled)

	// 3. PUT re-enables phone_enabled.
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, httptest.NewRequest(http.MethodPut, "/api/v1/subsite-admin/brand", bytes.NewBufferString(`{"phone_enabled":true}`)))
	require.Equal(t, http.StatusOK, w3.Code)
	var putOnResp struct {
		Data subsiteBrandDTO `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w3.Body.Bytes(), &putOnResp))
	require.True(t, putOnResp.Data.PhoneEnabled)
	require.True(t, repo.subsites[15].PhoneEnabled)

	// 4. Public settings cache key differentiates phone_enabled true vs false.
	now := time.Now().UTC()
	ctxOn := service.WithSubsiteTenant(context.Background(), &service.SubsiteTenant{
		ID:           15,
		Status:       service.SubsiteStatusActive,
		Domain:       "partner.example.test",
		DomainStatus: service.SubsiteDomainStatusActive,
		PhoneEnabled: boolPtr(true),
	})
	ctxOff := service.WithSubsiteTenant(context.Background(), &service.SubsiteTenant{
		ID:           15,
		Status:       service.SubsiteStatusActive,
		Domain:       "partner.example.test",
		DomainStatus: service.SubsiteDomainStatusActive,
		PhoneEnabled: boolPtr(false),
	})
	keyOn := buildPublicSettingsCacheKey(ctxOn, 1, 1, "", "v1", "codex", now)
	keyOff := buildPublicSettingsCacheKey(ctxOff, 1, 1, "", "v1", "codex", now)
	require.NotEqual(t, keyOn, keyOff)
	require.NotEqual(t, keyOn.flightKey(), keyOff.flightKey())

	// 5. CurrentUserTenantProfile revision changes when PhoneEnabled flips.
	pOn := &CurrentUserTenantProfile{SiteName: "Partner Sub", PhoneEnabled: true, TenantActive: true}
	pOff := &CurrentUserTenantProfile{SiteName: "Partner Sub", PhoneEnabled: false, TenantActive: true}
	require.NotEqual(t,
		computeCurrentUserTenantProfileRevision(15, service.SubsiteStatusActive, pOn),
		computeCurrentUserTenantProfileRevision(15, service.SubsiteStatusActive, pOff),
	)
}
