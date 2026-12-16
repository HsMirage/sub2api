package service

import (
	"context"
	"strings"
	"time"
)

// PhoneAnalyticsQuery scopes admin analytics aggregations for Mirage Space.
// StartTime is inclusive and EndTime is exclusive ([StartTime, EndTime)).
type PhoneAnalyticsQuery struct {
	StartTime     time.Time
	EndTime       time.Time
	Timezone      string
	ExcludeAdmins bool
}

// PhoneAdminUsersQuery controls filtering, sorting, and pagination of per-user
// Mirage Space analytics.
type PhoneAdminUsersQuery struct {
	StartTime     *time.Time
	EndTime       *time.Time
	Search        string
	Stage         string // all | browsing | engaged | active_ai | paid_storage
	ExcludeAdmins bool
	SortBy        string
	SortOrder     string // asc | desc
	Page          int
	PageSize      int
}

type PhoneAdminOverview struct {
	Summary      PhoneAdminSummary          `json:"summary"`
	Funnel       PhoneAdminFunnel           `json:"funnel"`
	Trend        []PhoneAdminTrendPoint     `json:"trend"`
	Models       []PhoneAdminModelBreakdown `json:"models"`
	StoragePlans []PhoneAdminStoragePlan    `json:"storage_plans"`
	GeneratedAt  time.Time                  `json:"generated_at"`
}

type PhoneAdminSummary struct {
	TotalUsers               int64   `json:"total_users"`
	NewUsersToday            int64   `json:"new_users_today"`
	NewUsersInRange          int64   `json:"new_users_in_range"`
	ActiveSeenUsersInRange   int64   `json:"active_seen_users_in_range"`
	ActiveAIUsersInRange     int64   `json:"active_ai_users_in_range"`
	DAUAI                    int64   `json:"dau_ai"`
	WAUAI                    int64   `json:"wau_ai"`
	MAUAI                    int64   `json:"mau_ai"`
	BrowsingOnlyUsers        int64   `json:"browsing_only_users"`
	EngagedUsers             int64   `json:"engaged_users"`
	AICallerUsers            int64   `json:"ai_caller_users"`
	ChatBoundUsers           int64   `json:"chat_bound_users"`
	ImageBoundUsers          int64   `json:"image_bound_users"`
	VideoBoundUsers          int64   `json:"video_bound_users"`
	PaidStorageUsers         int64   `json:"paid_storage_users"`
	TotalStorageOrders       int64   `json:"total_storage_orders"`
	StorageRevenueCents      int64   `json:"storage_revenue_cents"`
	StorageRevenueRangeCents int64   `json:"storage_revenue_range_cents"`
	TotalUsedBytes           int64   `json:"total_used_bytes"`
	TotalQuotaBytes          int64   `json:"total_quota_bytes"`
	RangeRequests            int64   `json:"range_requests"`
	RangeChatRequests        int64   `json:"range_chat_requests"`
	RangeImageCount          int64   `json:"range_image_count"`
	RangeVideoCount          int64   `json:"range_video_count"`
	RangeInputTokens         int64   `json:"range_input_tokens"`
	RangeOutputTokens        int64   `json:"range_output_tokens"`
	RangeCacheCreationTokens int64   `json:"range_cache_creation_tokens"`
	RangeCacheReadTokens     int64   `json:"range_cache_read_tokens"`
	RangeTotalTokens         int64   `json:"range_total_tokens"`
	RangeActualCost          float64 `json:"range_actual_cost"`
	RangeTotalCost           float64 `json:"range_total_cost"`
	RangeAccountCost         float64 `json:"range_account_cost"`
	RangeAvgDurationMs       float64 `json:"range_avg_duration_ms"`
	AllTimeRequests          int64   `json:"all_time_requests"`
	AllTimeTotalTokens       int64   `json:"all_time_total_tokens"`
	AllTimeActualCost        float64 `json:"all_time_actual_cost"`
	AllTimeTotalCost         float64 `json:"all_time_total_cost"`
	AllTimeAccountCost       float64 `json:"all_time_account_cost"`
	AllTimeImageCount        int64   `json:"all_time_image_count"`
	AllTimeVideoCount        int64   `json:"all_time_video_count"`
}

type PhoneAdminFunnel struct {
	EnteredUsers     int64 `json:"entered_users"`
	EditedUsers      int64 `json:"edited_users"`
	BoundGroupUsers  int64 `json:"bound_group_users"`
	AICallerUsers    int64 `json:"ai_caller_users"`
	PaidStorageUsers int64 `json:"paid_storage_users"`
}

type PhoneAdminTrendPoint struct {
	Date         string  `json:"date"`
	NewUsers     int64   `json:"new_users"`
	ActiveUsers  int64   `json:"active_users"`
	Requests     int64   `json:"requests"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	CacheTokens  int64   `json:"cache_tokens"`
	TotalTokens  int64   `json:"total_tokens"`
	ActualCost   float64 `json:"actual_cost"`
	TotalCost    float64 `json:"total_cost"`
	ImageCount   int64   `json:"image_count"`
	VideoCount   int64   `json:"video_count"`
}

type PhoneAdminModelBreakdown struct {
	Model         string  `json:"model"`
	Category      string  `json:"category"` // chat | image | video
	Users         int64   `json:"users"`
	Requests      int64   `json:"requests"`
	InputTokens   int64   `json:"input_tokens"`
	OutputTokens  int64   `json:"output_tokens"`
	CacheTokens   int64   `json:"cache_tokens"`
	TotalTokens   int64   `json:"total_tokens"`
	ActualCost    float64 `json:"actual_cost"`
	TotalCost     float64 `json:"total_cost"`
	ImageCount    int64   `json:"image_count"`
	VideoCount    int64   `json:"video_count"`
	AvgDurationMs float64 `json:"avg_duration_ms"`
}

type PhoneAdminStoragePlan struct {
	PlanGB    int   `json:"plan_gb"`
	Users     int64 `json:"users"`
	UsedBytes int64 `json:"used_bytes"`
}

type PhoneAdminUserItem struct {
	UserID              int64      `json:"user_id"`
	Email               string     `json:"email"`
	Username            string     `json:"username"`
	Role                string     `json:"role"`
	Status              string     `json:"status"`
	Balance             float64    `json:"balance"`
	Stage               string     `json:"stage"` // browsing | engaged | active_ai | paid_storage
	Revision            int64      `json:"revision"`
	UsedBytes           int64      `json:"used_bytes"`
	PlanGB              int        `json:"plan_gb"`
	PaidUntil           *time.Time `json:"paid_until"`
	StorageOrdersCount  int64      `json:"storage_orders_count"`
	StorageSpentCents   int64      `json:"storage_spent_cents"`
	ChatModel           string     `json:"chat_model"`
	ImageModel          string     `json:"image_model"`
	ImageMode           string     `json:"image_mode"`
	VideoModel          string     `json:"video_model"`
	GroupID             int64      `json:"group_id"`
	ImageGroupID        int64      `json:"image_group_id"`
	VideoGroupID        int64      `json:"video_group_id"`
	Requests            int64      `json:"requests"`
	InputTokens         int64      `json:"input_tokens"`
	OutputTokens        int64      `json:"output_tokens"`
	CacheCreationTokens int64      `json:"cache_creation_tokens"`
	CacheReadTokens     int64      `json:"cache_read_tokens"`
	TotalTokens         int64      `json:"total_tokens"`
	ActualCost          float64    `json:"actual_cost"`
	TotalCost           float64    `json:"total_cost"`
	AccountCost         float64    `json:"account_cost"`
	ImageCount          int64      `json:"image_count"`
	VideoCount          int64      `json:"video_count"`
	AvgDurationMs       float64    `json:"avg_duration_ms"`
	LastCallAt          *time.Time `json:"last_call_at"`
	LastSeenAt          time.Time  `json:"last_seen_at"`
	CreatedAt           time.Time  `json:"created_at"`
}

type PhoneAdminUsersResult struct {
	Items    []PhoneAdminUserItem `json:"items"`
	Total    int64                `json:"total"`
	Page     int                  `json:"page"`
	PageSize int                  `json:"page_size"`
	Pages    int                  `json:"pages"`
}

func normalizePhoneAdminUsersQuery(query PhoneAdminUsersQuery) PhoneAdminUsersQuery {
	query.Search = strings.TrimSpace(query.Search)
	if len(query.Search) > 120 {
		query.Search = query.Search[:120]
	}

	switch strings.ToLower(strings.TrimSpace(query.Stage)) {
	case "browsing", "engaged", "active_ai", "paid_storage":
		query.Stage = strings.ToLower(strings.TrimSpace(query.Stage))
	default:
		query.Stage = "all"
	}

	switch strings.ToLower(strings.TrimSpace(query.SortBy)) {
	case "actual_cost", "total_tokens", "requests", "used_bytes", "revision", "last_call_at", "last_seen_at", "created_at":
		query.SortBy = strings.ToLower(strings.TrimSpace(query.SortBy))
	default:
		query.SortBy = "actual_cost"
	}

	if strings.EqualFold(strings.TrimSpace(query.SortOrder), "asc") {
		query.SortOrder = "asc"
	} else {
		query.SortOrder = "desc"
	}

	if query.Page < 1 {
		query.Page = 1
	}
	if query.PageSize < 1 {
		query.PageSize = 20
	} else if query.PageSize > 100 {
		query.PageSize = 100
	}
	return query
}

func (s *PhoneService) AdminOverview(ctx context.Context, query PhoneAnalyticsQuery) (PhoneAdminOverview, error) {
	if query.Timezone == "" {
		query.Timezone = "Asia/Shanghai"
	}
	if !query.EndTime.After(query.StartTime) {
		return PhoneAdminOverview{}, ErrPhoneInvalid
	}
	return s.repo.AdminOverview(ctx, query)
}

func (s *PhoneService) AdminUsers(ctx context.Context, query PhoneAdminUsersQuery) (PhoneAdminUsersResult, error) {
	if query.StartTime != nil && query.EndTime != nil && !query.EndTime.After(*query.StartTime) {
		return PhoneAdminUsersResult{}, ErrPhoneInvalid
	}
	return s.repo.AdminUsers(ctx, normalizePhoneAdminUsersQuery(query))
}
