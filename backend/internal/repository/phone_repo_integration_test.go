//go:build integration

package repository

import (
	"context"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// These tests use committed fixtures so different connections can race for
// the same account lock. Only delete users and groups created by this test.
func phoneUser(t *testing.T, balance float64) int64 {
	t.Helper()
	id := mustCreateUser(t, testEntClient(t), &service.User{Balance: balance}).ID
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM redeem_codes WHERE used_by=$1`, id)
		require.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM api_keys WHERE user_id=$1`, id)
		require.NoError(t, err)
		_, err = integrationDB.Exec(`DELETE FROM users WHERE id=$1`, id)
		require.NoError(t, err)
	})
	return id
}

func phoneService(t *testing.T) *service.PhoneService {
	return phoneServiceWithRepo(t, &phoneRepository{db: integrationDB})
}

func phoneServiceWithRepo(t *testing.T, repo *phoneRepository) *service.PhoneService {
	t.Helper()
	client := testEntClient(t)
	keys := service.NewAPIKeyService(NewAPIKeyRepository(client, integrationDB), NewUserRepository(client, integrationDB),
		NewGroupRepository(client, integrationDB), NewUserSubscriptionRepository(client), nil, nil, &config.Config{})
	seal := &AESEncryptor{key: make([]byte, 32)}
	_, err := rand.Read(seal.key)
	require.NoError(t, err)
	return service.NewPhoneService(repo, keys, seal, nil)
}

func phoneEntry(char, value string, revision int64) service.PhoneEntry {
	entry := service.PhoneEntry{Name: strings.Repeat(char, 64), Revision: revision}
	if value != "" {
		entry.Value = &value
	}
	return entry
}

func TestPhoneSyncAndIsolation(t *testing.T) {
	ctx := context.Background()
	first, second := phoneService(t), phoneService(t)
	uid, other := phoneUser(t, 0), phoneUser(t, 0)
	initial, err := first.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, service.PhoneState{PlanGB: 1, Temperature: 0.7, PhoneImageState: service.PhoneImageState{ImageMode: "off", ImageDailyLimit: 3}}, initial)

	entry := phoneEntry("a", "你好", 0)
	changes := []service.PhoneEntry{entry}
	saved, err := first.Save(ctx, uid, changes)
	require.NoError(t, err)
	require.Equal(t, int64(70), saved.UsedBytes)
	require.Equal(t, int64(1), saved.Written[entry.Name])
	retry, err := first.Save(ctx, uid, changes)
	require.NoError(t, err)
	require.Equal(t, saved, retry)

	manifest, err := second.Manifest(ctx, uid, 0)
	require.NoError(t, err)
	require.Equal(t, []service.PhoneEntry{{Name: entry.Name, Revision: 1, Size: 6}}, manifest)
	read, err := second.Read(ctx, uid, []string{entry.Name})
	require.NoError(t, err)
	require.Equal(t, []service.PhoneEntry{phoneEntry("a", "你好", 1)}, read)
	manifest, err = second.Manifest(ctx, other, 0)
	require.NoError(t, err)
	require.Empty(t, manifest)
	_, err = second.Read(ctx, other, []string{entry.Name})
	require.ErrorIs(t, err, service.ErrPhoneConflict)
	_, err = second.Save(ctx, other, []service.PhoneEntry{phoneEntry("a", "other", 0)})
	require.NoError(t, err)

	start := make(chan struct{})
	results := make(chan error, 2)
	for i, device := range []*service.PhoneService{first, second} {
		go func() {
			<-start
			_, err := device.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", []string{"one", "two"}[i], 1)})
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, service.ErrPhoneConflict)
	// A conflict at the end of a batch must roll back preceding writes.
	_, err = first.Save(ctx, uid, []service.PhoneEntry{phoneEntry("b", "extra", 0), phoneEntry("a", "stale", 1)})
	require.ErrorIs(t, err, service.ErrPhoneConflict)
	manifest, err = second.Manifest(ctx, uid, 1)
	require.NoError(t, err)
	require.Equal(t, []service.PhoneEntry{{Name: entry.Name, Revision: 2, Size: 3}}, manifest)
	for range 2 {
		deleted, err := first.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", "", 2)})
		require.NoError(t, err)
		require.Equal(t, int64(3), deleted.Revision)
		require.Zero(t, deleted.UsedBytes)
		require.Equal(t, int64(3), deleted.Written[entry.Name])
	}
	manifest, err = second.Manifest(ctx, uid, 0)
	require.NoError(t, err)
	require.Equal(t, []service.PhoneEntry{{Name: entry.Name, Revision: 3, Size: 0}}, manifest)
	_, err = first.Save(ctx, uid, changes)
	require.ErrorIs(t, err, service.ErrPhoneConflict)
	_, err = first.Read(ctx, uid, []string{entry.Name})
	require.ErrorIs(t, err, service.ErrPhoneConflict)
	recreated, err := second.Save(ctx, uid, []service.PhoneEntry{phoneEntry("a", "new", 3)})
	require.NoError(t, err)
	require.Equal(t, int64(67), recreated.UsedBytes)
	read, err = second.Read(ctx, other, []string{entry.Name})
	require.NoError(t, err)
	require.Equal(t, []service.PhoneEntry{phoneEntry("a", "other", 1)}, read)
}

func TestPhoneConcurrentQuotaAndExpiredCleanup(t *testing.T) {
	ctx := context.Background()
	s, uid := phoneService(t), phoneUser(t, 0)
	// Simulate previously stored bytes without allocating a gigabyte in CI.
	_, err := integrationDB.Exec(`INSERT INTO phone_accounts(user_id,used_bytes) VALUES($1,999999935)`, uid)
	require.NoError(t, err)
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"a", "b"} {
		go func() {
			<-start
			_, err := s.Save(ctx, uid, []service.PhoneEntry{phoneEntry(name, "x", 0)})
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, service.ErrPhoneQuota)
	state, err := s.State(ctx, uid)
	require.NoError(t, err)
	require.Equal(t, int64(1_000_000_000), state.UsedBytes)
	require.Equal(t, int64(1), state.Revision)

	_, err = integrationDB.Exec(`UPDATE phone_accounts SET plan_gb=5,paid_until=NOW()+interval '1 day' WHERE user_id=$1`, uid)
	require.NoError(t, err)
	extra := phoneEntry("c", "extra", 0)
	state, err = s.Save(ctx, uid, []service.PhoneEntry{extra, phoneEntry("d", "more", 0)})
	require.NoError(t, err)
	require.Equal(t, 5, state.PlanGB)
	_, err = integrationDB.Exec(`UPDATE phone_accounts SET paid_until=NOW()-interval '1 second' WHERE user_id=$1`, uid)
	require.NoError(t, err)
	_, err = s.Save(ctx, uid, []service.PhoneEntry{phoneEntry("e", "more", 0)})
	require.ErrorIs(t, err, service.ErrPhoneQuota)
	records, err := s.Read(ctx, uid, []string{extra.Name})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, "extra", *records[0].Value)
	state, err = s.Save(ctx, uid, []service.PhoneEntry{phoneEntry("c", "", state.Written[extra.Name])})
	require.NoError(t, err)
	require.Equal(t, 1, state.PlanGB)
	require.Equal(t, int64(1_000_000_068), state.UsedBytes)
}

func TestPhoneStorageOrders(t *testing.T) {
	ctx := context.Background()
	s, uid := phoneService(t), phoneUser(t, 200)
	order := service.PhonePurchase{ID: uuid.NewString(), GB: 5, Cents: 1000}
	type result struct {
		state service.PhoneState
		err   error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			state, err := s.Purchase(ctx, uid, order)
			results <- result{state, err}
		}()
	}
	close(start)
	first, retry := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, retry.err)
	require.Equal(t, first.state, retry.state)
	require.Equal(t, 5, first.state.PlanGB)
	require.Equal(t, int64(1), first.state.PlanVersion)
	require.NotNil(t, first.state.PaidUntil)
	var validMonth bool
	require.NoError(t, integrationDB.QueryRow(`SELECT paid_until=created_at+interval '1 month' FROM phone_storage_orders WHERE user_id=$1`, uid).Scan(&validMonth))
	require.True(t, validMonth)
	for _, invalid := range []service.PhonePurchase{
		{ID: order.ID, GB: 10, Cents: 1000, Version: 1},
		{ID: uuid.NewString(), GB: 5, Cents: 1000, Version: 1},
		{ID: uuid.NewString(), GB: 10, Cents: 1000, Version: 0},
		{ID: uuid.NewString(), GB: 10, Cents: 1, Version: 1},
		{ID: uuid.NewString(), GB: 10, Cents: 2000, Version: 1},
	} {
		_, err := s.Purchase(ctx, uid, invalid)
		require.ErrorIs(t, err, service.ErrPhoneConflict)
	}
	for _, upgrade := range []service.PhonePurchase{
		{ID: uuid.NewString(), GB: 10, Cents: 1000, Version: 1},
		{ID: uuid.NewString(), GB: 100, Cents: 16800, Version: 2},
	} {
		state, err := s.Purchase(ctx, uid, upgrade)
		require.NoError(t, err)
		require.Equal(t, upgrade.GB, state.PlanGB)
		require.Equal(t, first.state.PaidUntil, state.PaidUntil)
		require.Equal(t, upgrade.Version+1, state.PlanVersion)
	}
	_, err := integrationDB.Exec(`UPDATE phone_accounts SET paid_until=NOW()-interval '1 day' WHERE user_id=$1`, uid)
	require.NoError(t, err)
	expired, err := s.Purchase(ctx, uid, order)
	require.NoError(t, err)
	require.Equal(t, 1, expired.PlanGB)
	_, err = s.Purchase(ctx, uid, service.PhonePurchase{ID: uuid.NewString(), GB: 10, Cents: 2000, Version: 3})
	require.ErrorIs(t, err, service.ErrPhoneBalance)
	renewed, err := s.Purchase(ctx, uid, service.PhonePurchase{ID: uuid.NewString(), GB: 5, Cents: 1000, Version: 3})
	require.NoError(t, err)
	require.Equal(t, 5, renewed.PlanGB)
	require.Equal(t, int64(4), renewed.PlanVersion)
	require.True(t, renewed.PaidUntil.After(time.Now()))
	var balance, rows, delta int
	require.NoError(t, integrationDB.QueryRow(`SELECT balance::int FROM users WHERE id=$1`, uid).Scan(&balance))
	require.Equal(t, 2, balance)
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*),sum(value)::int FROM redeem_codes WHERE used_by=$1 AND type='phone_storage' AND status='used'`, uid).Scan(&rows, &delta))
	require.Equal(t, 4, rows)
	require.Equal(t, -198, delta)
}

func TestPhoneConcurrentStorageOrders(t *testing.T) {
	ctx := context.Background()
	s, uid := phoneService(t), phoneUser(t, 400)
	order := service.PhonePurchase{ID: uuid.NewString(), GB: 100, Cents: 18800}
	_, err := integrationDB.Exec(`INSERT INTO billing_balance_settlements
		(request_id,api_key_id,request_fingerprint,user_id,amount_usd,status)
		VALUES ($1,1,'phone-test',$2,213,3)`, uuid.NewString(), uid)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM billing_balance_settlements WHERE user_id=$1`, uid)
		require.NoError(t, err)
	})
	_, err = s.Purchase(ctx, uid, order)
	require.ErrorIs(t, err, service.ErrPhoneBalance)
	_, err = integrationDB.Exec(`DELETE FROM billing_balance_settlements WHERE user_id=$1`, uid)
	require.NoError(t, err)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			request := order
			request.ID = uuid.NewString()
			<-start
			_, err := s.Purchase(ctx, uid, request)
			results <- err
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	require.NoError(t, a)
	require.ErrorIs(t, b, service.ErrPhoneConflict)
	var balance int
	require.NoError(t, integrationDB.QueryRow(`SELECT balance::int FROM users WHERE id=$1`, uid).Scan(&balance))
	require.Equal(t, 212, balance)
}

func TestPhoneGroupKeyLifecycle(t *testing.T) {
	ctx := context.Background()
	s, repo := phoneService(t), NewPhoneRepository(integrationDB)
	makeGroup := func(exclusive bool) int64 {
		g := mustCreateGroup(t, testEntClient(t), &service.Group{Name: "phone-" + uuid.NewString(), IsExclusive: exclusive, RateMultiplier: 1})
		t.Cleanup(func() {
			_, err := integrationDB.Exec(`DELETE FROM groups WHERE id=$1`, g.ID)
			require.NoError(t, err)
		})
		return g.ID
	}
	group, another, restricted := makeGroup(false), makeGroup(false), makeGroup(true)
	user, other := phoneUser(t, 0), phoneUser(t, 0)
	calls := 0
	verify := func() error { calls++; return nil }
	require.ErrorIs(t, s.SelectGroup(ctx, user, restricted, verify), service.ErrGroupNotAllowed)
	require.Zero(t, calls)
	require.ErrorIs(t, s.SelectGroup(ctx, user, group, func() error { return service.ErrAPIKeyVerificationUnavailable }), service.ErrAPIKeyVerificationUnavailable)
	binding, err := repo.Binding(ctx, user, group)
	require.NoError(t, err)
	require.Zero(t, binding.KeyID)
	require.NoError(t, s.SelectGroup(ctx, user, group, verify))
	require.NoError(t, s.SetModel(ctx, user, group, "model-a", 0.8))
	require.NoError(t, s.SelectGroup(ctx, user, group, verify))
	require.Equal(t, 1, calls)
	state, err := s.State(ctx, user)
	require.NoError(t, err)
	require.Equal(t, "model-a", state.Model)
	key, err := s.GatewayKey(ctx, user, group)
	require.NoError(t, err)
	require.NotEmpty(t, key)
	binding, err = repo.Binding(ctx, user, group)
	require.NoError(t, err)
	require.NotEmpty(t, binding.Sealed)
	require.False(t, strings.Contains(binding.Sealed, key))
	_, err = s.GatewayKey(ctx, other, group)
	require.ErrorIs(t, err, service.ErrPhoneKey)
	require.ErrorIs(t, repo.Bind(ctx, other, group, binding, 0, false), service.ErrPhoneConflict)
	require.NoError(t, s.SelectGroup(ctx, other, group, verify))
	otherKey, err := s.GatewayKey(ctx, other, group)
	require.NoError(t, err)
	require.True(t, otherKey != key)
	require.NoError(t, s.SelectGroup(ctx, user, another, verify))
	require.ErrorIs(t, s.SetModel(ctx, user, group, "stale", 1), service.ErrPhoneConflict)
	state, err = s.State(ctx, user)
	require.NoError(t, err)
	require.Empty(t, state.Model)
	require.NoError(t, s.SelectGroup(ctx, user, group, verify))
	require.Equal(t, 3, calls)
	reused, err := s.GatewayKey(ctx, user, group)
	require.NoError(t, err)
	require.True(t, key == reused)
	for _, query := range []string{
		`UPDATE api_keys SET expires_at=NULL,quota=1,quota_used=1 WHERE id=$1`,
		`UPDATE api_keys SET quota=0,quota_used=0,status='inactive' WHERE id=$1`,
	} {
		_, err = integrationDB.Exec(query, binding.KeyID)
		require.NoError(t, err)
		_, err = s.GatewayKey(ctx, user, group)
		require.ErrorIs(t, err, service.ErrPhoneKey)
		require.ErrorIs(t, s.SelectGroup(ctx, user, group, verify), service.ErrPhoneKey)
		require.Equal(t, 3, calls)
	}
	_, err = integrationDB.Exec(`UPDATE api_keys SET status='active',expires_at=NOW()-interval '1 second' WHERE id=$1`, binding.KeyID)
	require.NoError(t, err)
	require.ErrorIs(t, s.SelectGroup(ctx, user, group, func() error { return service.ErrAPIKeyVerificationUnavailable }), service.ErrAPIKeyVerificationUnavailable)
	require.NoError(t, s.SelectGroup(ctx, user, group, verify))
	require.Equal(t, 4, calls)
	replacement, err := repo.Binding(ctx, user, group)
	require.NoError(t, err)
	require.NotEqual(t, binding.KeyID, replacement.KeyID)
	_, err = integrationDB.Exec(`UPDATE api_keys SET group_id=$2 WHERE id=$1`, replacement.KeyID, another)
	require.NoError(t, err)
	require.ErrorContains(t, s.SelectGroup(ctx, user, group, verify), "PHONE_KEY_CHANGED")
	require.Equal(t, 4, calls)
	var stillActive bool
	require.NoError(t, integrationDB.QueryRow(`SELECT deleted_at IS NULL FROM api_keys WHERE id=$1`, replacement.KeyID).Scan(&stillActive))
	require.True(t, stillActive)
}

func TestPhonePurchaseBlocksLiveHoldUntilDebitDelivered(t *testing.T) {
	ctx := context.Background()
	uid := phoneUser(t, 10)
	t.Cleanup(func() {
		for _, table := range []string{"billing_balance_settlements", "live_balance_adjustment_outbox", "live_balance_adjustment_heads"} {
			_, err := integrationDB.Exec(`DELETE FROM `+table+` WHERE user_id=$1`, uid)
			require.NoError(t, err)
		}
	})
	_, err := phoneService(t).Purchase(ctx, uid, service.PhonePurchase{ID: uuid.NewString(), GB: 5, Cents: 1000})
	require.NoError(t, err)
	var count int
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM live_balance_adjustment_outbox
		WHERE user_id=$1 AND delta=-10 AND delivered_at IS NULL`, uid).Scan(&count))
	require.Equal(t, 1, count)
	billing := &usageBillingRepository{db: integrationDB}
	cmd := &service.BalancePreauthorizationCommand{UserID: uid, RequestID: uuid.NewString(), APIKeyID: 1,
		AuthorizationFingerprint: "wallet-test", HoldAmount: 1, UseLiveWallet: true}
	_, err = billing.PrepareBalancePreauthorization(ctx, cmd)
	require.ErrorContains(t, err, "live wallet debit pending delivery")
	require.NoError(t, integrationDB.QueryRow(`SELECT count(*) FROM billing_balance_settlements WHERE user_id=$1`, uid).Scan(&count))
	require.Zero(t, count)
	// A worker may have abandoned a debit without reaching Redis. A timestamp
	// alone cannot release the wallet, even after the outbox row is purged.
	var eventID int64
	require.NoError(t, integrationDB.QueryRow(`UPDATE live_balance_adjustment_outbox SET delivered_at=NOW(),
		last_error='abandoned' WHERE user_id=$1 RETURNING id`, uid).Scan(&eventID))
	wallet, _ := newLiveBalanceTestCache(t)
	_, err = wallet.AuthorizeLiveBalance(ctx, uid, "existing", 10, 0)
	require.NoError(t, err)
	for range 2 {
		record, err := billing.PrepareBalancePreauthorization(ctx, cmd)
		require.NoError(t, err)
		require.Equal(t, eventID, record.RequiredWalletWatermark)
		result, err := wallet.AuthorizeLiveBalanceAtWatermarkIfSafe(ctx, uid, "new", 0, record.RequiredWalletWatermark, 1, false)
		require.NoError(t, err)
		require.Equal(t, service.LiveBalanceOutcomeConflict, result.Outcome)
		_, err = integrationDB.Exec(`DELETE FROM live_balance_adjustment_outbox WHERE user_id=$1`, uid)
		require.NoError(t, err)
	}
}

func TestPhoneUpgradeExpiresBeforeCharge(t *testing.T) {
	ctx := context.Background()
	uid := phoneUser(t, 30)
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	_, err := integrationDB.Exec(`INSERT INTO phone_accounts(user_id,plan_gb,paid_until,plan_version) VALUES($1,5,$2,1)`, uid, expiry)
	require.NoError(t, err)
	// Advance to the exact expiry while acquiring the volume lock.
	now := expiry.Add(-time.Second)
	r := &phoneRepository{db: integrationDB, now: func() time.Time { return now }, freeBytes: func(context.Context) (uint64, error) {
		now = expiry
		return phoneDiskReserve + 1024, nil
	}}
	order := service.PhonePurchase{ID: uuid.NewString(), GB: 10, Cents: 1000, Version: 1}
	_, err = r.Purchase(ctx, uid, order)
	require.ErrorIs(t, err, service.ErrPhoneConflict)
	order.Cents = 2000
	spendable, err := r.Purchase(ctx, uid, order)
	require.NoError(t, err)
	require.NotNil(t, spendable)
	var correct bool
	require.NoError(t, integrationDB.QueryRow(`SELECT u.balance=10 AND o.created_at=$2 AND o.paid_until=o.created_at+interval '1 month'
		FROM users u JOIN phone_storage_orders o ON o.user_id=u.id WHERE u.id=$1`, uid, expiry).Scan(&correct))
	require.True(t, correct)
}

func TestPhonePurchaseReportsSpendableBalance(t *testing.T) {
	ctx := context.Background()
	uid := phoneUser(t, 20)
	_, err := integrationDB.Exec(`INSERT INTO billing_balance_settlements
		(request_id,api_key_id,request_fingerprint,user_id,amount_usd,status)
		VALUES ($1,1,'phone-test',$2,3,3)`, uuid.NewString(), uid)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := integrationDB.Exec(`DELETE FROM billing_balance_settlements WHERE user_id=$1`, uid)
		require.NoError(t, err)
	})
	r := &phoneRepository{db: integrationDB}
	order := service.PhonePurchase{ID: uuid.NewString(), GB: 5, Cents: 1000}
	balance, err := r.Purchase(ctx, uid, order)
	require.NoError(t, err)
	require.NotNil(t, balance)
	require.Equal(t, 7.0, *balance)
	balance, err = r.Purchase(ctx, uid, order)
	require.NoError(t, err)
	require.Nil(t, balance)
}
