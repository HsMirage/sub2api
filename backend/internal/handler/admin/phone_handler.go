package admin

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

const (
	phoneOverviewCacheTTL        = 15 * time.Second
	phoneOverviewCacheMaxEntries = 64
	phoneAnalyticsMaxRangeDays   = 366
)

type phoneAnalyticsService interface {
	AdminOverview(ctx context.Context, query service.PhoneAnalyticsQuery) (service.PhoneAdminOverview, error)
	AdminUsers(ctx context.Context, query service.PhoneAdminUsersQuery) (service.PhoneAdminUsersResult, error)
}

type phoneOverviewCacheEntry struct {
	data      service.PhoneAdminOverview
	expiresAt time.Time
}

// PhoneHandler serves administrator-only analytics for Mirage Space.
type PhoneHandler struct {
	svc      phoneAnalyticsService
	cacheMu  sync.RWMutex
	cache    map[string]phoneOverviewCacheEntry
	cacheTTL time.Duration
	nowFunc  func() time.Time
}

// NewPhoneHandler creates an admin Mirage Space analytics handler.
func NewPhoneHandler(phoneService *service.PhoneService) *PhoneHandler {
	return newPhoneHandlerWithService(phoneService)
}

func newPhoneHandlerWithService(svc phoneAnalyticsService) *PhoneHandler {
	return &PhoneHandler{
		svc:      svc,
		cache:    make(map[string]phoneOverviewCacheEntry),
		cacheTTL: phoneOverviewCacheTTL,
		nowFunc:  time.Now,
	}
}

func (h *PhoneHandler) now() time.Time {
	if h != nil && h.nowFunc != nil {
		return h.nowFunc()
	}
	return time.Now()
}

func parsePhoneOverviewRange(c *gin.Context) (time.Time, time.Time, string, error) {
	userTZ := strings.TrimSpace(c.Query("timezone"))
	now := timezone.NowInUserLocation(userTZ)
	startRaw := strings.TrimSpace(c.Query("start_date"))
	endRaw := strings.TrimSpace(c.Query("end_date"))

	var (
		startTime time.Time
		endTime   time.Time
		err       error
	)
	if startRaw == "" {
		startTime = timezone.StartOfDayInUserLocation(now.AddDate(0, 0, -29), userTZ)
	} else {
		startTime, err = parseUsageDateBoundary(startRaw, userTZ, false)
		if err != nil {
			return time.Time{}, time.Time{}, "", fmt.Errorf("invalid start_date: %w", err)
		}
	}
	if endRaw == "" {
		endTime = timezone.StartOfDayInUserLocation(now.AddDate(0, 0, 1), userTZ)
	} else {
		endTime, err = parseUsageDateBoundary(endRaw, userTZ, true)
		if err != nil {
			return time.Time{}, time.Time{}, "", fmt.Errorf("invalid end_date: %w", err)
		}
	}
	if !endTime.After(startTime) {
		return time.Time{}, time.Time{}, "", fmt.Errorf("end_date must be on or after start_date")
	}
	if endTime.Sub(startTime) > time.Duration(phoneAnalyticsMaxRangeDays+1)*24*time.Hour {
		return time.Time{}, time.Time{}, "", fmt.Errorf("date range cannot exceed %d days", phoneAnalyticsMaxRangeDays)
	}
	return startTime, endTime, userTZ, nil
}

func parsePhoneOptionalRange(c *gin.Context) (*time.Time, *time.Time, error) {
	userTZ := strings.TrimSpace(c.Query("timezone"))
	startRaw := strings.TrimSpace(c.Query("start_date"))
	endRaw := strings.TrimSpace(c.Query("end_date"))
	if startRaw == "" && endRaw == "" {
		return nil, nil, nil
	}
	var (
		startPtr *time.Time
		endPtr   *time.Time
	)
	if startRaw != "" {
		t, err := parseUsageDateBoundary(startRaw, userTZ, false)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid start_date: %w", err)
		}
		startPtr = &t
	}
	if endRaw != "" {
		t, err := parseUsageDateBoundary(endRaw, userTZ, true)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid end_date: %w", err)
		}
		endPtr = &t
	}
	if startPtr != nil && endPtr != nil && !endPtr.After(*startPtr) {
		return nil, nil, fmt.Errorf("end_date must be on or after start_date")
	}
	return startPtr, endPtr, nil
}

func parsePhoneBoolParam(raw string) bool {
	v, err := strconv.ParseBool(strings.TrimSpace(raw))
	return err == nil && v
}

func (h *PhoneHandler) getCachedOverview(key string) (service.PhoneAdminOverview, bool) {
	now := h.now()
	h.cacheMu.RLock()
	entry, ok := h.cache[key]
	h.cacheMu.RUnlock()
	if !ok || now.After(entry.expiresAt) {
		return service.PhoneAdminOverview{}, false
	}
	return entry.data, true
}

func (h *PhoneHandler) setCachedOverview(key string, data service.PhoneAdminOverview) {
	if h.cacheTTL <= 0 {
		return
	}
	now := h.now()
	h.cacheMu.Lock()
	defer h.cacheMu.Unlock()
	if h.cache == nil {
		h.cache = make(map[string]phoneOverviewCacheEntry)
	}
	if len(h.cache) >= phoneOverviewCacheMaxEntries {
		for k, v := range h.cache {
			if now.After(v.expiresAt) {
				delete(h.cache, k)
			}
		}
		if len(h.cache) >= phoneOverviewCacheMaxEntries {
			clear(h.cache)
		}
	}
	h.cache[key] = phoneOverviewCacheEntry{
		data:      data,
		expiresAt: now.Add(h.cacheTTL),
	}
}

// GetOverview returns aggregated Mirage Space analytics for administrators.
// GET /api/v1/admin/phone/overview
func (h *PhoneHandler) GetOverview(c *gin.Context) {
	if h == nil || h.svc == nil {
		response.Error(c, http.StatusServiceUnavailable, "Mirage Space analytics unavailable")
		return
	}
	startTime, endTime, userTZ, err := parsePhoneOverviewRange(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	excludeAdmins := parsePhoneBoolParam(c.Query("exclude_admins"))
	forceRefresh := parsePhoneBoolParam(c.Query("refresh"))

	cacheKey := fmt.Sprintf("%d|%d|%s|%t", startTime.Unix(), endTime.Unix(), userTZ, excludeAdmins)
	c.Header("Cache-Control", "private, no-store")
	if !forceRefresh {
		if cached, ok := h.getCachedOverview(cacheKey); ok {
			c.Header("X-Phone-Analytics-Cache", "hit")
			response.Success(c, cached)
			return
		}
	}

	overview, err := h.svc.AdminOverview(c.Request.Context(), service.PhoneAnalyticsQuery{
		StartTime:     startTime,
		EndTime:       endTime,
		Timezone:      userTZ,
		ExcludeAdmins: excludeAdmins,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.setCachedOverview(cacheKey, overview)
	if forceRefresh {
		c.Header("X-Phone-Analytics-Cache", "refresh")
	} else {
		c.Header("X-Phone-Analytics-Cache", "miss")
	}
	response.Success(c, overview)
}

// ListUsers returns paginated per-user Mirage Space usage, token, cost, and storage analytics.
// GET /api/v1/admin/phone/users
func (h *PhoneHandler) ListUsers(c *gin.Context) {
	if h == nil || h.svc == nil {
		response.Error(c, http.StatusServiceUnavailable, "Mirage Space analytics unavailable")
		return
	}
	startTime, endTime, err := parsePhoneOptionalRange(c)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	page, _ := strconv.Atoi(strings.TrimSpace(c.DefaultQuery("page", "1")))
	pageSize, _ := strconv.Atoi(strings.TrimSpace(c.DefaultQuery("page_size", "20")))

	result, err := h.svc.AdminUsers(c.Request.Context(), service.PhoneAdminUsersQuery{
		StartTime:     startTime,
		EndTime:       endTime,
		Search:        c.Query("search"),
		Stage:         c.Query("stage"),
		ExcludeAdmins: parsePhoneBoolParam(c.Query("exclude_admins")),
		SortBy:        c.Query("sort_by"),
		SortOrder:     c.Query("sort_order"),
		Page:          page,
		PageSize:      pageSize,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	response.Success(c, result)
}
