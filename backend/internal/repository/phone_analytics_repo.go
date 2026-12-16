package repository

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

func resolvePhoneAnalyticsTimezone(raw string) (string, *time.Location) {
	candidates := []string{strings.TrimSpace(raw), timezone.Name(), "Asia/Shanghai", "UTC"}
	for _, candidate := range candidates {
		if candidate == "" || strings.EqualFold(candidate, "Local") {
			continue
		}
		if loc, err := time.LoadLocation(candidate); err == nil {
			return candidate, loc
		}
	}
	return "UTC", time.UTC
}

func (r *phoneRepository) nowTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *phoneRepository) AdminOverview(ctx context.Context, query service.PhoneAnalyticsQuery) (service.PhoneAdminOverview, error) {
	tzName, loc := resolvePhoneAnalyticsTimezone(query.Timezone)
	now := r.nowTime().In(loc)
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	todayEnd := todayStart.AddDate(0, 0, 1)
	wauStart := now.AddDate(0, 0, -7)
	mauStart := now.AddDate(0, 0, -30)

	overview := service.PhoneAdminOverview{
		Trend:        make([]service.PhoneAdminTrendPoint, 0),
		Models:       make([]service.PhoneAdminModelBreakdown, 0),
		StoragePlans: make([]service.PhoneAdminStoragePlan, 0),
		GeneratedAt:  now,
	}

	// 1. Account, storage, funnel, and all-time AI summary.
	const accountSummarySQL = `
WITH scoped_accounts AS (
	SELECT pa.user_id, pa.revision, pa.used_bytes, pa.plan_gb, pa.paid_until,
	       pa.group_id, pa.image_group_id, pa.video_group_id,
	       pa.created_at, pa.last_seen_at
	FROM phone_accounts pa
	JOIN users u ON u.id = pa.user_id AND u.deleted_at IS NULL
	WHERE ($1::boolean = FALSE OR u.role <> 'admin')
),
phone_keys AS (
	SELECT pgk.user_id, pgk.api_key_id
	FROM phone_group_keys pgk
	JOIN scoped_accounts sa ON sa.user_id = pgk.user_id
),
all_time_ai_by_user AS (
	SELECT pk.user_id,
	       COUNT(l.id) AS requests,
	       COALESCE(SUM(l.input_tokens::bigint + l.output_tokens + l.cache_creation_tokens + l.cache_read_tokens), 0)::bigint AS total_tokens,
	       COALESCE(SUM(l.actual_cost), 0)::double precision AS actual_cost,
	       COALESCE(SUM(l.total_cost), 0)::double precision AS total_cost,
	       COALESCE(SUM(COALESCE(l.account_stats_cost, l.total_cost) * COALESCE(l.account_rate_multiplier, 1)), 0)::double precision AS account_cost,
	       COALESCE(SUM(CASE WHEN COALESCE(l.video_count, 0) > 0 OR l.billing_mode = 'video' THEN 0 ELSE COALESCE(l.image_count, 0) END), 0)::bigint AS image_count,
	       COALESCE(SUM(COALESCE(l.video_count, 0)), 0)::bigint AS video_count
	FROM phone_keys pk
	JOIN usage_logs l ON l.api_key_id = pk.api_key_id
	GROUP BY pk.user_id
),
storage_orders_agg AS (
	SELECT COUNT(*)::bigint AS total_orders,
	       COUNT(DISTINCT o.user_id)::bigint AS ever_paid_users,
	       COALESCE(SUM(o.amount_cents), 0)::bigint AS total_revenue_cents,
	       COALESCE(SUM(CASE WHEN o.created_at >= $2 AND o.created_at < $3 THEN o.amount_cents ELSE 0 END), 0)::bigint AS range_revenue_cents
	FROM phone_storage_orders o
	JOIN scoped_accounts sa ON sa.user_id = o.user_id
)
SELECT
	COUNT(*)::bigint AS total_users,
	COUNT(*) FILTER (WHERE sa.created_at >= $4 AND sa.created_at < $5)::bigint AS new_users_today,
	COUNT(*) FILTER (WHERE sa.created_at >= $2 AND sa.created_at < $3)::bigint AS new_users_in_range,
	COUNT(*) FILTER (WHERE sa.last_seen_at >= $2 AND sa.last_seen_at < $3)::bigint AS active_seen_users_in_range,
	COUNT(*) FILTER (
		WHERE sa.revision <= 8
		  AND sa.group_id IS NULL
		  AND sa.image_group_id IS NULL
		  AND sa.video_group_id IS NULL
		  AND COALESCE(ai.requests, 0) = 0
	)::bigint AS browsing_only_users,
	COUNT(*) FILTER (
		WHERE sa.revision > 8
		   OR sa.group_id IS NOT NULL
		   OR sa.image_group_id IS NOT NULL
		   OR sa.video_group_id IS NOT NULL
		   OR COALESCE(ai.requests, 0) > 0
	)::bigint AS engaged_users,
	COUNT(*) FILTER (WHERE sa.revision > 8 OR sa.used_bytes > 2048)::bigint AS edited_users,
	COUNT(*) FILTER (WHERE sa.group_id IS NOT NULL OR sa.image_group_id IS NOT NULL OR sa.video_group_id IS NOT NULL)::bigint AS bound_group_users,
	COUNT(*) FILTER (WHERE COALESCE(ai.requests, 0) > 0)::bigint AS ai_caller_users,
	COUNT(*) FILTER (WHERE sa.group_id IS NOT NULL)::bigint AS chat_bound_users,
	COUNT(*) FILTER (WHERE sa.image_group_id IS NOT NULL)::bigint AS image_bound_users,
	COUNT(*) FILTER (WHERE sa.video_group_id IS NOT NULL)::bigint AS video_bound_users,
	COUNT(*) FILTER (WHERE sa.paid_until > $6)::bigint AS paid_storage_users,
	COALESCE(SUM(sa.used_bytes), 0)::bigint AS total_used_bytes,
	COALESCE(SUM((CASE WHEN sa.paid_until > $6 THEN sa.plan_gb ELSE 1 END)::bigint * $7::bigint), 0)::bigint AS total_quota_bytes,
	COALESCE(SUM(COALESCE(ai.requests, 0)), 0)::bigint AS all_time_requests,
	COALESCE(SUM(COALESCE(ai.total_tokens, 0)), 0)::bigint AS all_time_total_tokens,
	COALESCE(SUM(COALESCE(ai.actual_cost, 0)), 0)::double precision AS all_time_actual_cost,
	COALESCE(SUM(COALESCE(ai.total_cost, 0)), 0)::double precision AS all_time_total_cost,
	COALESCE(SUM(COALESCE(ai.account_cost, 0)), 0)::double precision AS all_time_account_cost,
	COALESCE(SUM(COALESCE(ai.image_count, 0)), 0)::bigint AS all_time_image_count,
	COALESCE(SUM(COALESCE(ai.video_count, 0)), 0)::bigint AS all_time_video_count,
	(SELECT total_orders FROM storage_orders_agg),
	(SELECT ever_paid_users FROM storage_orders_agg),
	(SELECT total_revenue_cents FROM storage_orders_agg),
	(SELECT range_revenue_cents FROM storage_orders_agg)
FROM scoped_accounts sa
LEFT JOIN all_time_ai_by_user ai ON ai.user_id = sa.user_id`

	var (
		editedUsers     int64
		boundGroupUsers int64
		everPaidUsers   int64
	)
	s := &overview.Summary
	err := r.db.QueryRowContext(
		ctx,
		accountSummarySQL,
		query.ExcludeAdmins,
		query.StartTime,
		query.EndTime,
		todayStart,
		todayEnd,
		now,
		service.PhoneGB,
	).Scan(
		&s.TotalUsers,
		&s.NewUsersToday,
		&s.NewUsersInRange,
		&s.ActiveSeenUsersInRange,
		&s.BrowsingOnlyUsers,
		&s.EngagedUsers,
		&editedUsers,
		&boundGroupUsers,
		&s.AICallerUsers,
		&s.ChatBoundUsers,
		&s.ImageBoundUsers,
		&s.VideoBoundUsers,
		&s.PaidStorageUsers,
		&s.TotalUsedBytes,
		&s.TotalQuotaBytes,
		&s.AllTimeRequests,
		&s.AllTimeTotalTokens,
		&s.AllTimeActualCost,
		&s.AllTimeTotalCost,
		&s.AllTimeAccountCost,
		&s.AllTimeImageCount,
		&s.AllTimeVideoCount,
		&s.TotalStorageOrders,
		&everPaidUsers,
		&s.StorageRevenueCents,
		&s.StorageRevenueRangeCents,
	)
	if err != nil {
		return service.PhoneAdminOverview{}, err
	}

	overview.Funnel = service.PhoneAdminFunnel{
		EnteredUsers:     s.TotalUsers,
		EditedUsers:      editedUsers,
		BoundGroupUsers:  boundGroupUsers,
		AICallerUsers:    s.AICallerUsers,
		PaidStorageUsers: everPaidUsers,
	}

	// 2. Range AI totals + DAU / WAU / MAU (driven from phone_group_keys -> usage_logs index).
	const rangeUsageSQL = `
WITH phone_keys AS (
	SELECT pgk.user_id, pgk.api_key_id
	FROM phone_group_keys pgk
	JOIN phone_accounts pa ON pa.user_id = pgk.user_id
	JOIN users u ON u.id = pa.user_id AND u.deleted_at IS NULL
	WHERE ($1::boolean = FALSE OR u.role <> 'admin')
),
range_logs AS (
	SELECT pk.user_id, l.input_tokens, l.output_tokens, l.cache_creation_tokens, l.cache_read_tokens,
	       l.actual_cost, l.total_cost, l.account_stats_cost, l.account_rate_multiplier,
	       l.duration_ms, l.image_count, l.video_count, l.billing_mode
	FROM phone_keys pk
	JOIN usage_logs l ON l.api_key_id = pk.api_key_id
	WHERE l.created_at >= $2 AND l.created_at < $3
),
active_windows AS (
	SELECT
		COUNT(DISTINCT CASE WHEN l.created_at >= $4 AND l.created_at < $5 THEN pk.user_id END)::bigint AS dau_ai,
		COUNT(DISTINCT CASE WHEN l.created_at >= $6 THEN pk.user_id END)::bigint AS wau_ai,
		COUNT(DISTINCT CASE WHEN l.created_at >= $7 THEN pk.user_id END)::bigint AS mau_ai
	FROM phone_keys pk
	JOIN usage_logs l ON l.api_key_id = pk.api_key_id
	WHERE l.created_at >= LEAST($4, $7)
)
SELECT
	(SELECT COUNT(DISTINCT user_id)::bigint FROM range_logs),
	(SELECT COUNT(*)::bigint FROM range_logs),
	(SELECT COUNT(*) FILTER (WHERE COALESCE(video_count, 0) = 0 AND billing_mode IS DISTINCT FROM 'video' AND COALESCE(image_count, 0) = 0 AND billing_mode IS DISTINCT FROM 'image')::bigint FROM range_logs),
	(SELECT COALESCE(SUM(CASE WHEN COALESCE(video_count, 0) > 0 OR billing_mode = 'video' THEN 0 ELSE COALESCE(image_count, 0) END), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(COALESCE(video_count, 0)), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(input_tokens::bigint), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(output_tokens::bigint), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(cache_creation_tokens::bigint), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(cache_read_tokens::bigint), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(input_tokens::bigint + output_tokens + cache_creation_tokens + cache_read_tokens), 0)::bigint FROM range_logs),
	(SELECT COALESCE(SUM(actual_cost), 0)::double precision FROM range_logs),
	(SELECT COALESCE(SUM(total_cost), 0)::double precision FROM range_logs),
	(SELECT COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)), 0)::double precision FROM range_logs),
	(SELECT COALESCE(AVG(duration_ms), 0)::double precision FROM range_logs WHERE duration_ms IS NOT NULL AND duration_ms > 0),
	aw.dau_ai,
	aw.wau_ai,
	aw.mau_ai
FROM active_windows aw`

	err = r.db.QueryRowContext(
		ctx,
		rangeUsageSQL,
		query.ExcludeAdmins,
		query.StartTime,
		query.EndTime,
		todayStart,
		todayEnd,
		wauStart,
		mauStart,
	).Scan(
		&s.ActiveAIUsersInRange,
		&s.RangeRequests,
		&s.RangeChatRequests,
		&s.RangeImageCount,
		&s.RangeVideoCount,
		&s.RangeInputTokens,
		&s.RangeOutputTokens,
		&s.RangeCacheCreationTokens,
		&s.RangeCacheReadTokens,
		&s.RangeTotalTokens,
		&s.RangeActualCost,
		&s.RangeTotalCost,
		&s.RangeAccountCost,
		&s.RangeAvgDurationMs,
		&s.DAUAI,
		&s.WAUAI,
		&s.MAUAI,
	)
	if err != nil {
		return service.PhoneAdminOverview{}, err
	}

	// 3. Daily trend (capped to at most 366 days to protect against unbounded series).
	trendStart := query.StartTime.In(loc)
	trendEndExclusive := query.EndTime.In(loc)
	maxSpanStart := trendEndExclusive.AddDate(0, 0, -366)
	if trendStart.Before(maxSpanStart) {
		trendStart = maxSpanStart
	}
	seriesStartDate := time.Date(trendStart.Year(), trendStart.Month(), trendStart.Day(), 0, 0, 0, 0, loc)
	lastIncluded := trendEndExclusive.Add(-time.Nanosecond)
	seriesEndDate := time.Date(lastIncluded.Year(), lastIncluded.Month(), lastIncluded.Day(), 0, 0, 0, 0, loc)
	if seriesEndDate.Before(seriesStartDate) {
		seriesEndDate = seriesStartDate
	}

	const trendSQL = `
WITH days AS (
	SELECT d::date AS day
	FROM generate_series($1::date, $2::date, INTERVAL '1 day') AS d
),
scoped_accounts AS (
	SELECT pa.user_id, pa.created_at
	FROM phone_accounts pa
	JOIN users u ON u.id = pa.user_id AND u.deleted_at IS NULL
	WHERE ($3::boolean = FALSE OR u.role <> 'admin')
),
daily_new AS (
	SELECT (sa.created_at AT TIME ZONE $6)::date AS day, COUNT(*)::bigint AS new_users
	FROM scoped_accounts sa
	WHERE sa.created_at >= $4 AND sa.created_at < $5
	GROUP BY 1
),
phone_keys AS (
	SELECT pgk.user_id, pgk.api_key_id
	FROM phone_group_keys pgk
	JOIN scoped_accounts sa ON sa.user_id = pgk.user_id
),
daily_ai AS (
	SELECT (l.created_at AT TIME ZONE $6)::date AS day,
	       COUNT(DISTINCT pk.user_id)::bigint AS active_users,
	       COUNT(l.id)::bigint AS requests,
	       COALESCE(SUM(l.input_tokens::bigint), 0)::bigint AS input_tokens,
	       COALESCE(SUM(l.output_tokens::bigint), 0)::bigint AS output_tokens,
	       COALESCE(SUM(l.cache_creation_tokens::bigint + l.cache_read_tokens), 0)::bigint AS cache_tokens,
	       COALESCE(SUM(l.input_tokens::bigint + l.output_tokens + l.cache_creation_tokens + l.cache_read_tokens), 0)::bigint AS total_tokens,
	       COALESCE(SUM(l.actual_cost), 0)::double precision AS actual_cost,
	       COALESCE(SUM(l.total_cost), 0)::double precision AS total_cost,
	       COALESCE(SUM(CASE WHEN COALESCE(l.video_count, 0) > 0 OR l.billing_mode = 'video' THEN 0 ELSE COALESCE(l.image_count, 0) END), 0)::bigint AS image_count,
	       COALESCE(SUM(COALESCE(l.video_count, 0)), 0)::bigint AS video_count
	FROM phone_keys pk
	JOIN usage_logs l ON l.api_key_id = pk.api_key_id
	WHERE l.created_at >= $4 AND l.created_at < $5
	GROUP BY 1
)
SELECT
	to_char(days.day, 'YYYY-MM-DD') AS date,
	COALESCE(dn.new_users, 0)::bigint,
	COALESCE(da.active_users, 0)::bigint,
	COALESCE(da.requests, 0)::bigint,
	COALESCE(da.input_tokens, 0)::bigint,
	COALESCE(da.output_tokens, 0)::bigint,
	COALESCE(da.cache_tokens, 0)::bigint,
	COALESCE(da.total_tokens, 0)::bigint,
	COALESCE(da.actual_cost, 0)::double precision,
	COALESCE(da.total_cost, 0)::double precision,
	COALESCE(da.image_count, 0)::bigint,
	COALESCE(da.video_count, 0)::bigint
FROM days
LEFT JOIN daily_new dn ON dn.day = days.day
LEFT JOIN daily_ai da ON da.day = days.day
ORDER BY days.day ASC`

	trendRows, err := r.db.QueryContext(
		ctx,
		trendSQL,
		seriesStartDate.Format("2006-01-02"),
		seriesEndDate.Format("2006-01-02"),
		query.ExcludeAdmins,
		trendStart,
		query.EndTime,
		tzName,
	)
	if err != nil {
		return service.PhoneAdminOverview{}, err
	}
	defer func() { _ = trendRows.Close() }()
	for trendRows.Next() {
		var pt service.PhoneAdminTrendPoint
		if err := trendRows.Scan(
			&pt.Date,
			&pt.NewUsers,
			&pt.ActiveUsers,
			&pt.Requests,
			&pt.InputTokens,
			&pt.OutputTokens,
			&pt.CacheTokens,
			&pt.TotalTokens,
			&pt.ActualCost,
			&pt.TotalCost,
			&pt.ImageCount,
			&pt.VideoCount,
		); err != nil {
			return service.PhoneAdminOverview{}, err
		}
		overview.Trend = append(overview.Trend, pt)
	}
	if err := trendRows.Err(); err != nil {
		return service.PhoneAdminOverview{}, err
	}

	// 4. Model breakdown in range (top 20).
	const modelSQL = `
WITH phone_keys AS (
	SELECT pgk.user_id, pgk.api_key_id
	FROM phone_group_keys pgk
	JOIN phone_accounts pa ON pa.user_id = pgk.user_id
	JOIN users u ON u.id = pa.user_id AND u.deleted_at IS NULL
	WHERE ($1::boolean = FALSE OR u.role <> 'admin')
)
SELECT
	COALESCE(NULLIF(btrim(l.requested_model), ''), l.model) AS model_name,
	CASE
		WHEN COALESCE(l.video_count, 0) > 0 OR l.billing_mode = 'video' THEN 'video'
		WHEN COALESCE(l.image_count, 0) > 0 OR l.billing_mode = 'image' THEN 'image'
		ELSE 'chat'
	END AS category,
	COUNT(DISTINCT pk.user_id)::bigint AS users,
	COUNT(l.id)::bigint AS requests,
	COALESCE(SUM(l.input_tokens::bigint), 0)::bigint AS input_tokens,
	COALESCE(SUM(l.output_tokens::bigint), 0)::bigint AS output_tokens,
	COALESCE(SUM(l.cache_creation_tokens::bigint + l.cache_read_tokens), 0)::bigint AS cache_tokens,
	COALESCE(SUM(l.input_tokens::bigint + l.output_tokens + l.cache_creation_tokens + l.cache_read_tokens), 0)::bigint AS total_tokens,
	COALESCE(SUM(l.actual_cost), 0)::double precision AS actual_cost,
	COALESCE(SUM(l.total_cost), 0)::double precision AS total_cost,
	COALESCE(SUM(CASE WHEN COALESCE(l.video_count, 0) > 0 OR l.billing_mode = 'video' THEN 0 ELSE COALESCE(l.image_count, 0) END), 0)::bigint AS image_count,
	COALESCE(SUM(COALESCE(l.video_count, 0)), 0)::bigint AS video_count,
	COALESCE(AVG(l.duration_ms) FILTER (WHERE l.duration_ms IS NOT NULL AND l.duration_ms > 0), 0)::double precision AS avg_duration_ms
FROM phone_keys pk
JOIN usage_logs l ON l.api_key_id = pk.api_key_id
WHERE l.created_at >= $2 AND l.created_at < $3
GROUP BY 1, 2
ORDER BY actual_cost DESC, requests DESC
LIMIT 20`

	modelRows, err := r.db.QueryContext(ctx, modelSQL, query.ExcludeAdmins, query.StartTime, query.EndTime)
	if err != nil {
		return service.PhoneAdminOverview{}, err
	}
	defer func() { _ = modelRows.Close() }()
	for modelRows.Next() {
		var m service.PhoneAdminModelBreakdown
		if err := modelRows.Scan(
			&m.Model,
			&m.Category,
			&m.Users,
			&m.Requests,
			&m.InputTokens,
			&m.OutputTokens,
			&m.CacheTokens,
			&m.TotalTokens,
			&m.ActualCost,
			&m.TotalCost,
			&m.ImageCount,
			&m.VideoCount,
			&m.AvgDurationMs,
		); err != nil {
			return service.PhoneAdminOverview{}, err
		}
		overview.Models = append(overview.Models, m)
	}
	if err := modelRows.Err(); err != nil {
		return service.PhoneAdminOverview{}, err
	}

	// 5. Storage plan distribution.
	const planSQL = `
SELECT
	CASE WHEN pa.paid_until > $2 THEN pa.plan_gb ELSE 1 END AS effective_plan_gb,
	COUNT(*)::bigint AS users,
	COALESCE(SUM(pa.used_bytes), 0)::bigint AS used_bytes
FROM phone_accounts pa
JOIN users u ON u.id = pa.user_id AND u.deleted_at IS NULL
WHERE ($1::boolean = FALSE OR u.role <> 'admin')
GROUP BY 1
ORDER BY 1 ASC`

	planRows, err := r.db.QueryContext(ctx, planSQL, query.ExcludeAdmins, now)
	if err != nil {
		return service.PhoneAdminOverview{}, err
	}
	defer func() { _ = planRows.Close() }()
	for planRows.Next() {
		var p service.PhoneAdminStoragePlan
		if err := planRows.Scan(&p.PlanGB, &p.Users, &p.UsedBytes); err != nil {
			return service.PhoneAdminOverview{}, err
		}
		overview.StoragePlans = append(overview.StoragePlans, p)
	}
	if err := planRows.Err(); err != nil {
		return service.PhoneAdminOverview{}, err
	}

	return overview, nil
}

func (r *phoneRepository) AdminUsers(ctx context.Context, query service.PhoneAdminUsersQuery) (service.PhoneAdminUsersResult, error) {
	now := r.nowTime()

	var searchID *int64
	if query.Search != "" {
		if parsed, err := strconv.ParseInt(query.Search, 10, 64); err == nil && parsed > 0 {
			searchID = &parsed
		}
	}
	searchPattern := ""
	if query.Search != "" {
		escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(query.Search)
		searchPattern = "%" + escaped + "%"
	}

	orderDir := "DESC"
	if query.SortOrder == "asc" {
		orderDir = "ASC"
	}
	var orderExpr string
	switch query.SortBy {
	case "total_tokens":
		orderExpr = fmt.Sprintf("total_tokens %s, actual_cost DESC, revision DESC, user_id ASC", orderDir)
	case "requests":
		orderExpr = fmt.Sprintf("requests %s, actual_cost DESC, revision DESC, user_id ASC", orderDir)
	case "used_bytes":
		orderExpr = fmt.Sprintf("used_bytes %s, revision DESC, user_id ASC", orderDir)
	case "revision":
		orderExpr = fmt.Sprintf("revision %s, used_bytes DESC, user_id ASC", orderDir)
	case "last_call_at":
		orderExpr = fmt.Sprintf("last_call_at %s NULLS LAST, last_seen_at DESC, user_id ASC", orderDir)
	case "last_seen_at":
		orderExpr = fmt.Sprintf("last_seen_at %s, revision DESC, user_id ASC", orderDir)
	case "created_at":
		orderExpr = fmt.Sprintf("created_at %s, user_id ASC", orderDir)
	default:
		orderExpr = fmt.Sprintf("actual_cost %s, total_tokens DESC, revision DESC, user_id ASC", orderDir)
	}

	usersSQL := fmt.Sprintf(`
WITH scoped_accounts AS (
	SELECT pa.user_id, pa.revision, pa.used_bytes, pa.plan_gb, pa.paid_until,
	       COALESCE(pa.group_id, 0) AS group_id,
	       COALESCE(pa.image_group_id, 0) AS image_group_id,
	       COALESCE(pa.video_group_id, 0) AS video_group_id,
	       pa.model AS chat_model,
	       pa.image_model,
	       pa.image_mode,
	       pa.video_model,
	       pa.created_at,
	       pa.last_seen_at,
	       u.email,
	       COALESCE(u.username, '') AS username,
	       u.role,
	       u.status,
	       COALESCE(u.balance, 0)::double precision AS balance
	FROM phone_accounts pa
	JOIN users u ON u.id = pa.user_id AND u.deleted_at IS NULL
	WHERE ($1::boolean = FALSE OR u.role <> 'admin')
	  AND (
		$2::text = ''
		OR u.email ILIKE $3 ESCAPE '\'
		OR COALESCE(u.username, '') ILIKE $3 ESCAPE '\'
		OR ($4::bigint IS NOT NULL AND u.id = $4::bigint)
	  )
),
phone_keys AS (
	SELECT pgk.user_id, pgk.api_key_id
	FROM phone_group_keys pgk
	JOIN scoped_accounts sa ON sa.user_id = pgk.user_id
),
usage_agg AS (
	SELECT pk.user_id,
	       COUNT(l.id)::bigint AS requests,
	       COALESCE(SUM(l.input_tokens::bigint), 0)::bigint AS input_tokens,
	       COALESCE(SUM(l.output_tokens::bigint), 0)::bigint AS output_tokens,
	       COALESCE(SUM(l.cache_creation_tokens::bigint), 0)::bigint AS cache_creation_tokens,
	       COALESCE(SUM(l.cache_read_tokens::bigint), 0)::bigint AS cache_read_tokens,
	       COALESCE(SUM(l.input_tokens::bigint + l.output_tokens + l.cache_creation_tokens + l.cache_read_tokens), 0)::bigint AS total_tokens,
	       COALESCE(SUM(l.actual_cost), 0)::double precision AS actual_cost,
	       COALESCE(SUM(l.total_cost), 0)::double precision AS total_cost,
	       COALESCE(SUM(COALESCE(l.account_stats_cost, l.total_cost) * COALESCE(l.account_rate_multiplier, 1)), 0)::double precision AS account_cost,
	       COALESCE(SUM(CASE WHEN COALESCE(l.video_count, 0) > 0 OR l.billing_mode = 'video' THEN 0 ELSE COALESCE(l.image_count, 0) END), 0)::bigint AS image_count,
	       COALESCE(SUM(COALESCE(l.video_count, 0)), 0)::bigint AS video_count,
	       COALESCE(AVG(l.duration_ms) FILTER (WHERE l.duration_ms IS NOT NULL AND l.duration_ms > 0), 0)::double precision AS avg_duration_ms,
	       MAX(l.created_at) AS last_call_at
	FROM phone_keys pk
	JOIN usage_logs l ON l.api_key_id = pk.api_key_id
	WHERE ($5::timestamptz IS NULL OR l.created_at >= $5::timestamptz)
	  AND ($6::timestamptz IS NULL OR l.created_at < $6::timestamptz)
	GROUP BY pk.user_id
),
storage_agg AS (
	SELECT o.user_id,
	       COUNT(*)::bigint AS orders_count,
	       COALESCE(SUM(o.amount_cents), 0)::bigint AS spent_cents
	FROM phone_storage_orders o
	JOIN scoped_accounts sa ON sa.user_id = o.user_id
	GROUP BY o.user_id
),
combined AS (
	SELECT
		sa.user_id,
		sa.email,
		sa.username,
		sa.role,
		sa.status,
		sa.balance,
		CASE
			WHEN sa.paid_until > $7 THEN 'paid_storage'
			WHEN COALESCE(ua.requests, 0) > 0 THEN 'active_ai'
			WHEN sa.revision > 8 OR sa.group_id > 0 OR sa.image_group_id > 0 OR sa.video_group_id > 0 THEN 'engaged'
			ELSE 'browsing'
		END AS stage,
		sa.revision,
		sa.used_bytes,
		CASE WHEN sa.paid_until > $7 THEN sa.plan_gb ELSE 1 END AS plan_gb,
		sa.paid_until,
		COALESCE(st.orders_count, 0)::bigint AS storage_orders_count,
		COALESCE(st.spent_cents, 0)::bigint AS storage_spent_cents,
		sa.chat_model,
		sa.image_model,
		sa.image_mode,
		sa.video_model,
		sa.group_id,
		sa.image_group_id,
		sa.video_group_id,
		COALESCE(ua.requests, 0)::bigint AS requests,
		COALESCE(ua.input_tokens, 0)::bigint AS input_tokens,
		COALESCE(ua.output_tokens, 0)::bigint AS output_tokens,
		COALESCE(ua.cache_creation_tokens, 0)::bigint AS cache_creation_tokens,
		COALESCE(ua.cache_read_tokens, 0)::bigint AS cache_read_tokens,
		COALESCE(ua.total_tokens, 0)::bigint AS total_tokens,
		COALESCE(ua.actual_cost, 0)::double precision AS actual_cost,
		COALESCE(ua.total_cost, 0)::double precision AS total_cost,
		COALESCE(ua.account_cost, 0)::double precision AS account_cost,
		COALESCE(ua.image_count, 0)::bigint AS image_count,
		COALESCE(ua.video_count, 0)::bigint AS video_count,
		COALESCE(ua.avg_duration_ms, 0)::double precision AS avg_duration_ms,
		ua.last_call_at,
		sa.last_seen_at,
		sa.created_at
	FROM scoped_accounts sa
	LEFT JOIN usage_agg ua ON ua.user_id = sa.user_id
	LEFT JOIN storage_agg st ON st.user_id = sa.user_id
),
filtered AS (
	SELECT *, COUNT(*) OVER () AS total_rows
	FROM combined
	WHERE (
		$8::text = 'all'
		OR ($8::text = 'paid_storage' AND paid_until > $7)
		OR ($8::text = 'active_ai' AND requests > 0)
		OR ($8::text = 'engaged' AND requests = 0 AND (revision > 8 OR group_id > 0 OR image_group_id > 0 OR video_group_id > 0))
		OR ($8::text = 'browsing' AND requests = 0 AND revision <= 8 AND group_id = 0 AND image_group_id = 0 AND video_group_id = 0 AND (paid_until IS NULL OR paid_until <= $7))
	)
)
SELECT
	total_rows,
	user_id, email, username, role, status, balance, stage,
	revision, used_bytes, plan_gb, paid_until, storage_orders_count, storage_spent_cents,
	chat_model, image_model, image_mode, video_model,
	group_id, image_group_id, video_group_id,
	requests, input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens, total_tokens,
	actual_cost, total_cost, account_cost, image_count, video_count, avg_duration_ms,
	last_call_at, last_seen_at, created_at
FROM filtered
ORDER BY %s
LIMIT $9 OFFSET $10`, orderExpr)

	offset := (query.Page - 1) * query.PageSize
	rows, err := r.db.QueryContext(
		ctx,
		usersSQL,
		query.ExcludeAdmins,
		query.Search,
		searchPattern,
		searchID,
		query.StartTime,
		query.EndTime,
		now,
		query.Stage,
		query.PageSize,
		offset,
	)
	if err != nil {
		return service.PhoneAdminUsersResult{}, err
	}
	defer func() { _ = rows.Close() }()

	result := service.PhoneAdminUsersResult{
		Items:    make([]service.PhoneAdminUserItem, 0),
		Page:     query.Page,
		PageSize: query.PageSize,
	}
	for rows.Next() {
		var (
			totalRows  int64
			item       service.PhoneAdminUserItem
			paidUntil  sql.NullTime
			lastCallAt sql.NullTime
		)
		if err := rows.Scan(
			&totalRows,
			&item.UserID,
			&item.Email,
			&item.Username,
			&item.Role,
			&item.Status,
			&item.Balance,
			&item.Stage,
			&item.Revision,
			&item.UsedBytes,
			&item.PlanGB,
			&paidUntil,
			&item.StorageOrdersCount,
			&item.StorageSpentCents,
			&item.ChatModel,
			&item.ImageModel,
			&item.ImageMode,
			&item.VideoModel,
			&item.GroupID,
			&item.ImageGroupID,
			&item.VideoGroupID,
			&item.Requests,
			&item.InputTokens,
			&item.OutputTokens,
			&item.CacheCreationTokens,
			&item.CacheReadTokens,
			&item.TotalTokens,
			&item.ActualCost,
			&item.TotalCost,
			&item.AccountCost,
			&item.ImageCount,
			&item.VideoCount,
			&item.AvgDurationMs,
			&lastCallAt,
			&item.LastSeenAt,
			&item.CreatedAt,
		); err != nil {
			return service.PhoneAdminUsersResult{}, err
		}
		if paidUntil.Valid {
			t := paidUntil.Time
			item.PaidUntil = &t
		}
		if lastCallAt.Valid {
			t := lastCallAt.Time
			item.LastCallAt = &t
		}
		result.Total = totalRows
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return service.PhoneAdminUsersResult{}, err
	}
	if result.Total > 0 {
		result.Pages = int(math.Ceil(float64(result.Total) / float64(query.PageSize)))
	}
	return result, nil
}
