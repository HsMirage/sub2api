package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubPhoneAnalyticsService struct {
	overviewCalls int
	usersCalls    int
	lastOverviewQ service.PhoneAnalyticsQuery
	lastUsersQ    service.PhoneAdminUsersQuery
	overviewResp  service.PhoneAdminOverview
	usersResp     service.PhoneAdminUsersResult
	err           error
}

func (s *stubPhoneAnalyticsService) AdminOverview(_ context.Context, q service.PhoneAnalyticsQuery) (service.PhoneAdminOverview, error) {
	s.overviewCalls++
	s.lastOverviewQ = q
	return s.overviewResp, s.err
}

func (s *stubPhoneAnalyticsService) AdminUsers(_ context.Context, q service.PhoneAdminUsersQuery) (service.PhoneAdminUsersResult, error) {
	s.usersCalls++
	s.lastUsersQ = q
	return s.usersResp, s.err
}

func TestPhoneHandlerGetOverviewCachingAndValidation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &stubPhoneAnalyticsService{
		overviewResp: service.PhoneAdminOverview{
			Summary: service.PhoneAdminSummary{
				TotalUsers:      16,
				RangeActualCost: 0.6553,
			},
			Trend:        []service.PhoneAdminTrendPoint{},
			Models:       []service.PhoneAdminModelBreakdown{},
			StoragePlans: []service.PhoneAdminStoragePlan{},
		},
	}
	now := time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC)
	h := newPhoneHandlerWithService(stub)
	h.nowFunc = func() time.Time { return now }

	r := gin.New()
	r.GET("/api/v1/admin/phone/overview", h.GetOverview)

	// 1. First request misses cache.
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/admin/phone/overview?start_date=2026-12-01&end_date=2026-12-16&exclude_admins=true", nil))
	require.Equal(t, http.StatusOK, w1.Code)
	require.Equal(t, "miss", w1.Header().Get("X-Phone-Analytics-Cache"))
	require.Equal(t, "private, no-store", w1.Header().Get("Cache-Control"))
	require.Equal(t, 1, stub.overviewCalls)
	require.True(t, stub.lastOverviewQ.ExcludeAdmins)

	var body struct {
		Code int                        `json:"code"`
		Data service.PhoneAdminOverview `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &body))
	require.Equal(t, 0, body.Code)
	require.Equal(t, int64(16), body.Data.Summary.TotalUsers)

	// 2. Second identical request within TTL hits cache.
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/admin/phone/overview?start_date=2026-12-01&end_date=2026-12-16&exclude_admins=true", nil))
	require.Equal(t, http.StatusOK, w2.Code)
	require.Equal(t, "hit", w2.Header().Get("X-Phone-Analytics-Cache"))
	require.Equal(t, 1, stub.overviewCalls)

	// 3. Explicit refresh bypasses cache.
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, httptest.NewRequest(http.MethodGet, "/api/v1/admin/phone/overview?start_date=2026-12-01&end_date=2026-12-16&exclude_admins=true&refresh=true", nil))
	require.Equal(t, http.StatusOK, w3.Code)
	require.Equal(t, "refresh", w3.Header().Get("X-Phone-Analytics-Cache"))
	require.Equal(t, 2, stub.overviewCalls)

	// 4. Reversed date range returns 400.
	w4 := httptest.NewRecorder()
	r.ServeHTTP(w4, httptest.NewRequest(http.MethodGet, "/api/v1/admin/phone/overview?start_date=2026-12-20&end_date=2026-12-16", nil))
	require.Equal(t, http.StatusBadRequest, w4.Code)
}

func TestPhoneHandlerListUsersQueryParams(t *testing.T) {
	gin.SetMode(gin.TestMode)
	stub := &stubPhoneAnalyticsService{
		usersResp: service.PhoneAdminUsersResult{
			Items: []service.PhoneAdminUserItem{
				{UserID: 87, Email: "u@example.com", TotalTokens: 42000, ActualCost: 0.1155},
			},
			Total:    1,
			Page:     2,
			PageSize: 25,
			Pages:    1,
		},
	}
	h := newPhoneHandlerWithService(stub)
	r := gin.New()
	r.GET("/api/v1/admin/phone/users", h.ListUsers)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/phone/users?start_date=2026-12-01&end_date=2026-12-16&stage=active_ai&search=example&exclude_admins=1&sort_by=total_tokens&sort_order=desc&page=2&page_size=25", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, 1, stub.usersCalls)
	require.NotNil(t, stub.lastUsersQ.StartTime)
	require.NotNil(t, stub.lastUsersQ.EndTime)
	require.Equal(t, "active_ai", stub.lastUsersQ.Stage)
	require.Equal(t, "example", stub.lastUsersQ.Search)
	require.True(t, stub.lastUsersQ.ExcludeAdmins)
	require.Equal(t, "total_tokens", stub.lastUsersQ.SortBy)
	require.Equal(t, "desc", stub.lastUsersQ.SortOrder)
	require.Equal(t, 2, stub.lastUsersQ.Page)
	require.Equal(t, 25, stub.lastUsersQ.PageSize)

	// Invalid start_date returns 400.
	wBad := httptest.NewRecorder()
	r.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/api/v1/admin/phone/users?start_date=not-a-date", nil))
	require.Equal(t, http.StatusBadRequest, wBad.Code)
}
