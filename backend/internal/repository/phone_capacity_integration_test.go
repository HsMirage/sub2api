//go:build integration

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestPhoneCapacitySaveAndImage(t *testing.T) {
	ctx := context.Background()
	uid := phoneUser(t, 0)
	t.Setenv("PHONE_STORAGE_VOLUME", "")
	plain := NewPhoneRepository(integrationDB)
	change := []service.PhoneEntry{phoneEntry("a", "original", 0)}
	_, err := plain.Save(ctx, uid, change)
	require.NoError(t, err)
	t.Setenv("PHONE_STORAGE_VOLUME", t.TempDir()+"/missing")
	guarded := NewPhoneRepository(integrationDB)
	_, err = guarded.Save(ctx, uid, change)
	require.NoError(t, err)
	_, err = guarded.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", "larger data", 1)})
	require.ErrorIs(t, err, errPhoneCapacity)
	for _, batch := range [][]service.PhoneEntry{
		{phoneEntry("a", "x", 1)},
		{phoneEntry("a", "replaced", 1)},
		{phoneEntry("b", "original", 0), phoneEntry("a", "", 1)},
	} {
		_, err = guarded.Save(ctx, uid, batch)
		require.ErrorIs(t, err, errPhoneCapacity)
	}
	_, err = guarded.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", "", 1)})
	require.NoError(t, err)
	group := mustCreateGroup(t, testEntClient(t), &service.Group{Name: uuid.NewString()})
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, group.ID)
		require.NoError(t, err)
	})
	_, err = integrationDB.Exec(`UPDATE phone_accounts SET image_mode='auto',image_group_id=$2,image_model='gpt-image-1' WHERE user_id=$1`, uid, group.ID)
	require.NoError(t, err)
	input := service.PhoneImageRequest{GroupID: group.ID, Model: "gpt-image-1", Trigger: "auto", RequestID: uuid.NewString()}
	require.ErrorIs(t, guarded.SubmitImage(ctx, uid, input), errPhoneCapacity)
	state, err := guarded.State(ctx, uid)
	require.NoError(t, err)
	require.Zero(t, state.ImageUsedToday)
	require.Zero(t, state.UsedBytes)
}

func TestPhoneCapacityPurchase(t *testing.T) {
	ctx := context.Background()
	// Far less than one plan's maximum, but sufficient to store actual records.
	free := uint64(phoneDiskReserve + 1024)
	r := &phoneRepository{db: integrationDB, freeBytes: func(context.Context) (uint64, error) { return free, nil }}
	users := []int64{phoneUser(t, 200), phoneUser(t, 200)}
	order := service.PhonePurchase{ID: uuid.NewString(), GB: 100, Cents: 18800}
	for _, uid := range users {
		spendable, err := r.Purchase(ctx, uid, order)
		require.NoError(t, err)
		require.NotNil(t, spendable)
		state, err := r.State(ctx, uid)
		require.NoError(t, err)
		require.Equal(t, 100, state.PlanGB)
		require.Zero(t, state.UsedBytes)
		state, err = r.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", "x", 0)})
		require.NoError(t, err)
		require.Equal(t, int64(65), state.UsedBytes)
	}
	free = phoneDiskReserve + 1
	_, err := r.Save(ctx, users[0], []service.PhoneEntry{phoneEntry("a", "xyz", 1)})
	require.ErrorIs(t, err, errPhoneCapacity)
	free = phoneDiskReserve
	spendable, err := r.Purchase(ctx, users[0], order)
	require.NoError(t, err)
	require.Nil(t, spendable)
	other := phoneUser(t, 200)
	_, err = r.Purchase(ctx, other, order)
	require.ErrorIs(t, err, errPhoneCapacity)
	var balance int
	require.NoError(t, integrationDB.QueryRow(`SELECT balance::int FROM users WHERE id=$1`, other).Scan(&balance))
	require.Equal(t, 200, balance)
}

func TestPhoneCapacityLockEndsWithTransaction(t *testing.T) {
	ctx := context.Background()
	r := &phoneRepository{db: integrationDB, freeBytes: func(context.Context) (uint64, error) { return phoneDiskReserve + 128, nil }}
	for _, commit := range []bool{true, false} {
		tx, err := integrationDB.BeginTx(ctx, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = tx.Rollback() })
		require.NoError(t, r.checkCapacity(ctx, tx, 100))
		const probe = `SELECT pg_try_advisory_xact_lock(hashtextextended('phone_storage_volume',0))`
		var acquired bool
		require.NoError(t, integrationDB.QueryRowContext(ctx, probe).Scan(&acquired))
		require.False(t, acquired)
		if commit {
			require.NoError(t, tx.Commit())
		} else {
			require.NoError(t, tx.Rollback())
		}
		require.NoError(t, integrationDB.QueryRowContext(ctx, probe).Scan(&acquired))
		require.True(t, acquired)
	}
}

func TestPhoneVolumeWaitCrossesExpiryAndMidnight(t *testing.T) {
	ctx := context.Background()
	group := mustCreateGroup(t, testEntClient(t), &service.Group{Name: uuid.NewString()})
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, group.ID)
		require.NoError(t, err)
	})
	uid := phoneUser(t, 0)
	midnight := time.Now().UTC().AddDate(0, 0, 2).Truncate(24 * time.Hour).Add(16 * time.Hour)
	_, err := integrationDB.Exec(`INSERT INTO phone_accounts(user_id,plan_gb,paid_until,used_bytes,image_group_id,image_mode,image_model,image_daily_limit)
		VALUES($1,5,$2,$3,$4,'auto','gpt-image-1',1)`, uid, midnight, service.PhoneGB, group.ID)
	require.NoError(t, err)
	now := midnight.Add(-time.Second)
	r := &phoneRepository{db: integrationDB, now: func() time.Time { return now }, freeBytes: func(context.Context) (uint64, error) {
		now = midnight
		return phoneDiskReserve + 64<<20, nil
	}}
	_, err = r.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", "x", 0)})
	require.ErrorIs(t, err, service.ErrPhoneQuota)
	now = midnight.Add(-time.Second)
	input := service.PhoneImageRequest{GroupID: group.ID, Model: "gpt-image-1", Trigger: "auto", RequestID: uuid.NewString()}
	require.ErrorIs(t, r.SubmitImage(ctx, uid, input), service.ErrPhoneQuota)
	_, err = integrationDB.Exec(`UPDATE phone_accounts SET used_bytes=0 WHERE user_id=$1`, uid)
	require.NoError(t, err)
	now = midnight.Add(-time.Second)
	require.NoError(t, r.SubmitImage(ctx, uid, input))
	input.RequestID = uuid.NewString()
	require.ErrorIs(t, r.SubmitImage(ctx, uid, input), service.ErrPhoneImageLimit)
}
