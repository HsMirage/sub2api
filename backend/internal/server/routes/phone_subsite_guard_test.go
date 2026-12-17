//go:build unit

package routes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type stubPhoneGuardSubsiteRepo struct {
	service.SubsiteRepository
	subsites map[int64]*service.Subsite
	userSub  map[int64]*int64
}

func (r *stubPhoneGuardSubsiteRepo) GetSubsiteByID(_ context.Context, id int64) (*service.Subsite, error) {
	if s, ok := r.subsites[id]; ok {
		cp := *s
		return &cp, nil
	}
	return nil, service.ErrSubsiteNotFound
}

func (r *stubPhoneGuardSubsiteRepo) ListGroupConfigsBySubsiteID(_ context.Context, _ int64) ([]service.SubsiteGroupConfig, error) {
	return nil, nil
}

func (r *stubPhoneGuardSubsiteRepo) ListUserGroupRatesBySubsiteID(_ context.Context, _ int64) ([]service.SubsiteUserGroupRate, error) {
	return nil, nil
}

func (r *stubPhoneGuardSubsiteRepo) GetUserSubsiteID(_ context.Context, userID int64) (*int64, error) {
	if id, ok := r.userSub[userID]; ok {
		return id, nil
	}
	return nil, nil
}

func TestPhoneSubsiteAccessGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	boolPtr := func(v bool) *bool { return &v }
	int64Ptr := func(v int64) *int64 { return &v }

	repo := &stubPhoneGuardSubsiteRepo{
		subsites: map[int64]*service.Subsite{
			10: {ID: 10, Status: service.SubsiteStatusActive, PhoneEnabled: false},
			11: {ID: 11, Status: service.SubsiteStatusActive, PhoneEnabled: true},
			12: {ID: 12, Status: service.SubsiteStatusSuspended, PhoneEnabled: true},
		},
		userSub: map[int64]*int64{
			100: int64Ptr(10),
			101: int64Ptr(11),
			102: int64Ptr(12),
			200: nil,
		},
	}
	subSvc := service.NewSubsiteService(repo, &config.Config{}, nil, nil, nil, nil)

	run := func(userID int64, tenant *service.SubsiteTenant) int {
		r := gin.New()
		r.GET("/api/v1/phone/state", func(c *gin.Context) {
			if userID > 0 {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: userID})
			}
			if tenant != nil {
				c.Request = c.Request.WithContext(service.WithSubsiteTenant(c.Request.Context(), tenant))
			}
			c.Next()
		}, phoneSubsiteAccessGuard(subSvc), func(c *gin.Context) {
			c.Status(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodGet, "/api/v1/phone/state", nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code
	}

	t.Run("blocks active subsite host when phone_enabled is false", func(t *testing.T) {
		code := run(100, &service.SubsiteTenant{
			ID:           10,
			Status:       service.SubsiteStatusActive,
			DomainStatus: service.SubsiteDomainStatusActive,
			PhoneEnabled: boolPtr(false),
		})
		require.Equal(t, http.StatusForbidden, code)
	})

	t.Run("allows active subsite host when phone_enabled is true", func(t *testing.T) {
		code := run(101, &service.SubsiteTenant{
			ID:           11,
			Status:       service.SubsiteStatusActive,
			DomainStatus: service.SubsiteDomainStatusActive,
			PhoneEnabled: boolPtr(true),
		})
		require.Equal(t, http.StatusOK, code)
	})

	t.Run("blocks cross-subsite user even on enabled subsite host", func(t *testing.T) {
		code := run(100, &service.SubsiteTenant{
			ID:           11,
			Status:       service.SubsiteStatusActive,
			DomainStatus: service.SubsiteDomainStatusActive,
			PhoneEnabled: boolPtr(true),
		})
		require.Equal(t, http.StatusForbidden, code)
	})

	t.Run("blocks subsite user on main host when bound subsite disables phone", func(t *testing.T) {
		require.Equal(t, http.StatusForbidden, run(100, nil))
	})

	t.Run("blocks suspended subsite user on main host fail-closed", func(t *testing.T) {
		require.Equal(t, http.StatusForbidden, run(102, nil))
	})

	t.Run("allows subsite user on main host when bound subsite enables phone", func(t *testing.T) {
		require.Equal(t, http.StatusOK, run(101, nil))
	})

	t.Run("allows main-site user on main host", func(t *testing.T) {
		require.Equal(t, http.StatusOK, run(200, nil))
	})
}
