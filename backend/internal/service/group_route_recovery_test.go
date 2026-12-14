package service

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSmartRouteRecoverySameSession(t *testing.T) {
	const model = "gpt-5.5"
	groups := []*Group{routeTestGroup(1, PlatformOpenAI, 0.25), routeTestGroup(2, PlatformOpenAI, 1)}
	key := routeTestKey(groups...)
	ids := []int64{1, 2}
	now := time.Unix(1_700_000_000, 0)
	bindings := &fakeRouteBindings{}
	deps := routeTestDeps(groups, nil, bindings)
	tracker := NewRouteGroupHealthTracker()
	tracker.now = func() time.Time { return now }
	deps.health = tracker
	plan := func(session string) routeGroupPlan {
		return planRouteGroups(context.Background(), deps, key, ids, model, session)
	}
	first := plan("same")
	require.Equal(t, int64(1), first.Order[0])
	first.remember(context.Background(), 1)
	for i := 0; i < routeHealthConsecutiveTrip; i++ {
		tracker.RecordFailure(1, model)
	}
	backup := plan("same")
	require.Equal(t, int64(2), backup.Order[0])
	backup.remember(context.Background(), 2)
	now = now.Add(routeHealthCooldownBase)
	trial := plan("same")
	require.Equal(t, int64(1), trial.Order[0], "the existing backup binding must not suppress the first recovery probe")
	require.NotZero(t, trial.probeGenFor(1))
	require.Zero(t, trial.Bound)
	require.Equal(t, int64(2), plan("same").Order[0])
	tracker.RecordFailureWithProbeGen(1, model, trial.probeGenFor(1))
	now = now.Add(routeHealthCooldownBase)
	require.Equal(t, int64(2), plan("same").Order[0], "failed probe doubles the cooldown")
	now = now.Add(routeHealthCooldownBase)
	deps.quality = map[int64]GroupRouteQualitySnapshot{1: poorQuality(), 2: goodQuality()}
	probe := plan("same")
	require.Equal(t, int64(1), probe.Order[0], "a lagging monitor must not prevent a real probe")
	tracker.RecordSuccessWithProbeGen(1, model, probe.probeGenFor(1))
	tracker.RecordFailure(1, model)
	require.True(t, tracker.recentlyRecovered(1, model), "an isolated error must not cancel a verified recovery")
	bindings.bind(key.ID, model, "another", 2)
	for _, session := range []string{"same", "another", ""} {
		recovered := plan(session)
		require.Equal(t, int64(1), recovered.Order[0], "a verified recovery wins even for an existing session")
		recovered.remember(context.Background(), 1)
	}
	require.Equal(t, int64(1), bindings.bound(key.ID, model, "same"))
	require.Equal(t, int64(1), plan("same").Bound)
	require.Equal(t, []int64{1, 2}, ids)
	require.Equal(t, int64(2), planRouteGroups(context.Background(), deps, key, ids, "different-model", "same").Order[0])
	now = now.Add(groupRouteQualityWindow + groupRouteQualityTTL)
	require.Equal(t, int64(2), plan("same").Order[0], "live recovery cannot permanently mask a fresh monitor failure")
}

type routeRateRepository struct {
	UserGroupRateRepository
	prices map[int64]float64
	err    error
	reads  int
}

func (r *routeRateRepository) GetByUserID(context.Context, int64) (map[int64]float64, error) {
	r.reads++
	return r.prices, r.err
}

func (*routeRateRepository) GetRPMOverrideByUserAndGroup(context.Context, int64, int64) (*int, error) {
	return nil, nil
}

func TestSmartRouteAuthSnapshotColdPricing(t *testing.T) {
	ctx := context.Background()
	groups := []*Group{routeTestGroup(1, PlatformOpenAI, 0.25), routeTestGroup(2, PlatformOpenAI, 1)}
	key := routeTestKey(groups...)
	bindings := &fakeRouteBindings{}
	bindings.bind(key.ID, "m", "s", 2)
	repo := &routeRateRepository{prices: map[int64]float64{1: 2, 9: 5}}
	svc := &APIKeyService{userGroupRateRepo: repo}
	resolver := newUserGroupRateResolver(repo, nil, time.Minute, nil, "")
	plan := func() int64 {
		data, err := json.Marshal(svc.snapshotFromAPIKey(ctx, key))
		require.NoError(t, err)
		var snapshot APIKeyAuthSnapshot
		require.NoError(t, json.Unmarshal(data, &snapshot))
		require.NotContains(t, snapshot.RouteRates, int64(9))
		restored := svc.snapshotToAPIKey("test", &snapshot)
		deps := routeTestDeps(groups, nil, bindings)
		deps.rate = routeRateLookup(restored, resolver, nil)
		return planRouteGroups(ctx, deps, restored, []int64{1, 2}, "m", "s").Order[0]
	}
	require.Equal(t, int64(2), plan(), "higher user-specific price must not replace the backup")
	repo.prices = nil
	require.Equal(t, int64(1), plan(), "confirmed defaults survive the Redis round trip")
	repo.err = context.DeadlineExceeded
	require.Equal(t, int64(2), plan(), "an unknown user price must not replace the binding")
	teamID := int64(3)
	key.TeamID = &teamID
	require.Equal(t, int64(1), plan(), "main-site team rates ignore personal overrides")
	require.Equal(t, 3, repo.reads)
}

func TestSmartRouteRecoveryConcurrentBoundRequests(t *testing.T) {
	groups := []*Group{routeTestGroup(1, PlatformAnthropic, 0), routeTestGroup(2, PlatformAnthropic, 0.5)}
	key := routeTestKey(groups...)
	bindings := &fakeRouteBindings{}
	bindings.bind(key.ID, "model", "session", 2)
	deps := routeTestDeps(groups, nil, bindings)
	deps.health = NewRouteGroupHealthTracker()
	now := time.Unix(1_700_000_000, 0)
	deps.health.now = func() time.Time { return now }
	for i := 0; i < routeHealthConsecutiveTrip; i++ {
		deps.health.RecordFailure(1, "model")
	}
	now = now.Add(routeHealthCooldownBase)
	const requests = 24
	plans := make(chan routeGroupPlan, requests)
	var wg sync.WaitGroup
	for range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			plans <- planRouteGroups(context.Background(), deps, key, []int64{1, 2}, "model", "session")
		}()
	}
	wg.Wait()
	close(plans)
	count := 0
	for p := range plans {
		if p.Order[0] == 1 {
			count++
			require.NotZero(t, p.probeGenFor(1))
		} else {
			require.Zero(t, p.probeGenFor(1))
		}
	}
	require.Equal(t, 1, count)
}

func TestSmartRouteRecoveryUsesEffectivePriceAndEligibility(t *testing.T) {
	groups := []*Group{routeTestGroup(1, PlatformOpenAI, 0.2), routeTestGroup(2, PlatformOpenAI, 1)}
	key := routeTestKey(groups...)
	bindings := &fakeRouteBindings{}
	bindings.bind(key.ID, "m", "s", 2)
	deps := routeTestDeps(groups, nil, bindings)
	plan := func() routeGroupPlan {
		return planRouteGroups(context.Background(), deps, key, []int64{1, 2}, "m", "s")
	}
	for _, rate := range []float64{1, 1.1, 0.99, 0} {
		deps.rate = func(_, id int64, defaultRate float64) float64 {
			if id == 1 {
				return rate
			}
			return defaultRate
		}
		if rate < 1 {
			require.Equal(t, int64(1), plan().Order[0])
		} else {
			require.Equal(t, int64(2), plan().Order[0])
		}
	}
	groups[0].Hydrated = false
	require.Equal(t, int64(2), plan().Order[0])
	groups[0].Hydrated = true
	groups[0].Status = "inactive"
	require.Equal(t, int64(2), plan().Order[0])
}

func TestSmartRouteRecoveryNoSessionClosePrices(t *testing.T) {
	groups := []*Group{routeTestGroup(1, PlatformOpenAI, 1), routeTestGroup(2, PlatformOpenAI, 0.98), routeTestGroup(3, PlatformOpenAI, 0.99)}
	key := routeTestKey(groups...)
	deps := routeTestDeps(groups, map[int64]GroupRouteQualitySnapshot{1: goodQuality(), 2: poorQuality(), 3: poorQuality()}, nil)
	deps.health = NewRouteGroupHealthTracker()
	now := time.Unix(1_700_000_000, 0)
	deps.health.now = func() time.Time { return now }
	for i := 0; i < routeHealthConsecutiveTrip; i++ {
		deps.health.RecordFailure(2, "m")
		deps.health.RecordFailure(3, "m")
	}
	now = now.Add(routeHealthCooldownBase)
	plan := func() routeGroupPlan {
		return planRouteGroups(context.Background(), deps, key, []int64{1, 2, 3}, "m", "")
	}
	p := plan()
	require.Equal(t, []int64{2, 3, 1}, p.Order)
	p.releaseUnusedProbes(2)
	during := plan()
	require.Equal(t, int64(3), during.Order[0])
	during.releaseUnusedProbes(0)
	deps.health.RecordSuccessWithProbeGen(2, "m", p.probeGenFor(2))
	healed := plan()
	require.Equal(t, []int64{2, 3, 1}, healed.Order)
	healed.releaseUnusedProbes(0)
}

func TestSmartRouteRecoveryCheaperLocalMissKeepsWorkingBackup(t *testing.T) {
	f := newRouteSelectionFixture(t, 1.0, 0.25, 0.5)
	f.cache.bind(7, "gpt-5.5", "existing", 1)
	f.serves[2], f.serves[3] = false, false
	served, err := f.selectSession(context.Background(), "existing")
	require.NoError(t, err)
	require.Equal(t, int64(1), *served.GroupID)
	require.Equal(t, []int64{2, 3, 1}, f.tried)
	f.serves[3] = true
	served, err = f.selectSession(context.Background(), "existing")
	require.NoError(t, err)
	require.Equal(t, int64(3), *served.GroupID)
	require.Equal(t, []int64{2, 3}, f.tried)
	f.serves[2] = true
	served, err = f.selectSession(context.Background(), "existing")
	require.NoError(t, err)
	require.Equal(t, int64(2), *served.GroupID)
	require.Equal(t, int64(2), f.cache.bound(7, "gpt-5.5", "existing"))
}
