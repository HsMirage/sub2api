package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type phoneAnalyticsStubRepo struct {
	PhoneRepository
	lastOverviewQuery PhoneAnalyticsQuery
	lastUsersQuery    PhoneAdminUsersQuery
	overviewResp      PhoneAdminOverview
	usersResp         PhoneAdminUsersResult
}

func (r *phoneAnalyticsStubRepo) AdminOverview(_ context.Context, query PhoneAnalyticsQuery) (PhoneAdminOverview, error) {
	r.lastOverviewQuery = query
	return r.overviewResp, nil
}

func (r *phoneAnalyticsStubRepo) AdminUsers(_ context.Context, query PhoneAdminUsersQuery) (PhoneAdminUsersResult, error) {
	r.lastUsersQuery = query
	return r.usersResp, nil
}

func TestPhoneServiceAdminOverviewValidation(t *testing.T) {
	repo := &phoneAnalyticsStubRepo{
		overviewResp: PhoneAdminOverview{
			Summary: PhoneAdminSummary{TotalUsers: 16},
		},
	}
	svc := NewPhoneService(repo, nil, nil, nil)

	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

	got, err := svc.AdminOverview(context.Background(), PhoneAnalyticsQuery{
		StartTime:     start,
		EndTime:       end,
		ExcludeAdmins: true,
	})
	require.NoError(t, err)
	require.Equal(t, int64(16), got.Summary.TotalUsers)
	require.Equal(t, "Asia/Shanghai", repo.lastOverviewQuery.Timezone)
	require.True(t, repo.lastOverviewQuery.ExcludeAdmins)

	_, err = svc.AdminOverview(context.Background(), PhoneAnalyticsQuery{
		StartTime: end,
		EndTime:   start,
	})
	require.ErrorIs(t, err, ErrPhoneInvalid)
}

func TestPhoneServiceAdminUsersNormalization(t *testing.T) {
	repo := &phoneAnalyticsStubRepo{}
	svc := NewPhoneService(repo, nil, nil, nil)

	_, err := svc.AdminUsers(context.Background(), PhoneAdminUsersQuery{
		Search:    "  alice@example.com  ",
		Stage:     "UNKNOWN_STAGE",
		SortBy:    "sql_injection; DROP TABLE users",
		SortOrder: "ASC",
		Page:      -3,
		PageSize:  999,
	})
	require.NoError(t, err)
	require.Equal(t, "alice@example.com", repo.lastUsersQuery.Search)
	require.Equal(t, "all", repo.lastUsersQuery.Stage)
	require.Equal(t, "actual_cost", repo.lastUsersQuery.SortBy)
	require.Equal(t, "asc", repo.lastUsersQuery.SortOrder)
	require.Equal(t, 1, repo.lastUsersQuery.Page)
	require.Equal(t, 100, repo.lastUsersQuery.PageSize)

	start := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	_, err = svc.AdminUsers(context.Background(), PhoneAdminUsersQuery{
		StartTime: &start,
		EndTime:   &end,
	})
	require.ErrorIs(t, err, ErrPhoneInvalid)
}
