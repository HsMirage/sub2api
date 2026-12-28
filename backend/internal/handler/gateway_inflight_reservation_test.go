package handler

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRequestMaxOutputTokens(t *testing.T) {
	require.Equal(t, 1024, requestMaxOutputTokens(nil, []byte(`{"max_tokens":1024}`)))
	require.Equal(t, 2048, requestMaxOutputTokens(nil, []byte(`{"max_completion_tokens":2048}`)))
	require.Equal(t, 4096, requestMaxOutputTokens(nil, []byte(`{"max_output_tokens":4096}`)))
	require.Equal(t, 512, requestMaxOutputTokens(nil, []byte(`{"generationConfig":{"maxOutputTokens":512}}`)))
	require.Equal(t, 0, requestMaxOutputTokens(nil, []byte(`{"max_tokens":"x"}`)))
	require.Equal(t, 0, requestMaxOutputTokens(nil, []byte(`{}`)))
}

type countingEstimator struct {
	calls  int
	cost   float64
	priced bool
}

func (e *countingEstimator) EstimateInflightReservation(context.Context, *service.APIKey, service.InflightEstimateRequest) (float64, bool) {
	e.calls++
	return e.cost, e.priced
}

func newInflightTestGinContext() *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	return c
}

func TestReserveInflightBalance_SkipsWhenDisabledOrSubscription(t *testing.T) {
	cfg := &config.Config{}
	billing := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	est := &countingEstimator{cost: 1, priced: true}
	apiKey := &service.APIKey{User: &service.User{ID: 1}}

	done, err := reserveInflightBalance(newInflightTestGinContext(), billing, est, apiKey, nil, tokenInflightEstimate(nil, "m", []byte(`{}`)))
	require.NoError(t, err)
	done()
	require.Equal(t, 0, est.calls, "disabled switch must not even estimate")

	cfg.Billing.InflightReservation.Enabled = true
	apiKey.Group = &service.Group{SubscriptionType: service.SubscriptionTypeSubscription}
	done, err = reserveInflightBalance(newInflightTestGinContext(), billing, est, apiKey, &service.UserSubscription{}, tokenInflightEstimate(nil, "m", []byte(`{}`)))
	require.NoError(t, err)
	done()
	require.Equal(t, 0, est.calls, "subscription mode must be unaffected")
}

func TestReserveInflightBalance_UnpricedFailOpenByDefaultFailClosedOptIn(t *testing.T) {
	cache := newHandlerInflightCache(10)
	cfg := &config.Config{}
	cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
	billing := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	apiKey := &service.APIKey{User: &service.User{ID: 1}}
	est := &countingEstimator{priced: false}

	done, err := reserveInflightBalance(newInflightTestGinContext(), billing, est, apiKey, nil, tokenInflightEstimate(nil, "unknown", nil))
	require.NoError(t, err)
	done()

	cfg.Billing.InflightReservation.FailClosedOnUnpriced = true
	_, err = reserveInflightBalance(newInflightTestGinContext(), billing, est, apiKey, nil, tokenInflightEstimate(nil, "unknown", nil))
	require.ErrorIs(t, err, service.ErrInsufficientBalance)
}

// handlerInflightCache 内存版余额缓存 + 在途预留（语义同 Redis Lua）。
type handlerInflightCache struct {
	service.BillingCache
	mu      sync.Mutex
	balance float64
	res     map[string]float64
}

func newHandlerInflightCache(balance float64) *handlerInflightCache {
	return &handlerInflightCache{balance: balance, res: map[string]float64{}}
}

func (m *handlerInflightCache) GetUserBalance(context.Context, int64) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.balance, nil
}

func (m *handlerInflightCache) GetUserPlatformQuotaCache(context.Context, int64, string) (*service.UserPlatformQuotaCacheEntry, bool, error) {
	return nil, false, nil
}

func (m *handlerInflightCache) ReserveInflightBalance(_ context.Context, _ int64, id string, amount, balance float64, _ time.Duration) (bool, float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sum := 0.0
	for _, v := range m.res {
		sum += v
	}
	if len(m.res) > 0 && balance-sum < amount {
		return false, sum, nil
	}
	m.res[id] = amount
	return true, sum, nil
}

func (m *handlerInflightCache) ReleaseInflightBalance(_ context.Context, _ int64, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.res, id)
	return nil
}

func (m *handlerInflightCache) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.res)
}

func TestWrapUsageRecordTaskContext_HandsReservationToBillingTask(t *testing.T) {
	cache := newHandlerInflightCache(1)
	cfg := &config.Config{}
	cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
	billing := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	apiKey := &service.APIKey{User: &service.User{ID: 5}}

	c := newInflightTestGinContext()
	done, err := reserveInflightBalance(c, billing, &countingEstimator{cost: 0.9, priced: true}, apiKey, nil, tokenInflightEstimate(nil, "m", nil))
	require.NoError(t, err)
	require.Equal(t, 1, cache.count())

	ran := false
	task, abandon := wrapUsageRecordTaskContext(c.Request.Context(), func(context.Context) { ran = true })
	done() // handler returns; billing still pending
	require.Equal(t, 1, cache.count(), "reservation held until the billing task finishes")
	task(context.Background())
	require.True(t, ran)
	require.Equal(t, 0, cache.count())
	abandon() // idempotent with the task's own done

	// Dropped task: the submitter abandons it and the reservation is released.
	c2 := newInflightTestGinContext()
	done2, err := reserveInflightBalance(c2, billing, &countingEstimator{cost: 0.9, priced: true}, apiKey, nil, tokenInflightEstimate(nil, "m", nil))
	require.NoError(t, err)
	_, abandon2 := wrapUsageRecordTaskContext(c2.Request.Context(), func(context.Context) {})
	done2()
	require.Equal(t, 1, cache.count())
	abandon2()
	require.Equal(t, 0, cache.count())
}

// 新接入的端点（独立 web_search）：在途预留超过余额时拒绝，且不残留预留。
func TestWebSearch_RejectsWhenInflightExceedsBalance(t *testing.T) {
	cache := newHandlerInflightCache(1.5)
	cfg := &config.Config{}
	cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
	billingCache := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	billing := service.NewBillingService(cfg, nil)
	gw := service.NewGatewayService(
		nil, nil, nil, nil, nil, nil, nil, nil, cfg, nil, nil, billing, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, service.NewModelPricingResolver(nil, billing), nil, nil, nil,
	)
	h := &GatewayHandler{gatewayService: gw, billingCacheService: billingCache}

	groupID := int64(3)
	perK := 1000.0 // $1 per search
	apiKey := &service.APIKey{
		ID: 9, User: &service.User{ID: 42, Balance: 1.5}, GroupID: &groupID,
		Group: &service.Group{ID: groupID, Platform: service.PlatformGrok, RateMultiplier: 1, SearchPricePer1k: &perK},
	}

	// Another in-flight request of this user already holds $1.
	held, err := billingCache.ReserveInflight(context.Background(), apiKey.User, apiKey.Group, nil, 1.0)
	require.NoError(t, err)
	defer held.HandlerDone()

	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/web_search", bytes.NewBufferString(`{"query":"sub2api"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set(string(middleware2.ContextKeyAPIKey), apiKey)

	h.WebSearch(c)

	require.NotEqual(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "balance")
	require.Equal(t, 1, cache.count(), "rejected request must not leave a reservation behind")
}

type refDurationEstimator struct {
	calls     int
	lastRef   int
	baseCost  float64
	refPerSec float64
}

func (e *refDurationEstimator) EstimateInflightReservation(_ context.Context, _ *service.APIKey, req service.InflightEstimateRequest) (float64, bool) {
	e.calls++
	e.lastRef = req.VideoReferenceDurationSeconds
	return e.baseCost + float64(req.VideoReferenceDurationSeconds)*e.refPerSec, true
}

func (m *handlerInflightCache) totalReserved() float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	sum := 0.0
	for _, v := range m.res {
		sum += v
	}
	return sum
}

func TestTopUpInflightReservationForVideoReference(t *testing.T) {
	cfg := &config.Config{}
	cfg.Billing.InflightReservation = config.InflightReservationConfig{Enabled: true, TTLSeconds: 60}
	apiKey := &service.APIKey{User: &service.User{ID: 88, Balance: 10}}

	// refDurationSeconds == 0 is a strict no-op.
	cache := newHandlerInflightCache(10)
	billing := service.NewBillingCacheService(cache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billing.Stop)
	est := &refDurationEstimator{baseCost: 3.25, refPerSec: 0.60}
	c := newInflightTestGinContext()
	done, err := reserveInflightBalance(c, billing, est, apiKey, nil, service.InflightEstimateRequest{
		Model: "vid", Kind: service.InflightEstimateVideo, VideoDurationSeconds: 5,
	})
	require.NoError(t, err)
	defer done()
	require.Equal(t, 1, est.calls)
	require.InDelta(t, 3.25, cache.totalReserved(), 1e-9)

	_, rbNoop, err := topUpInflightReservationForVideoReference(c.Request.Context(), c, billing, est, apiKey, nil, 0)
	require.NoError(t, err)
	require.Nil(t, rbNoop)
	require.Equal(t, 1, est.calls)

	// refDurationSeconds == 8 tops up delta (8.05 - 3.25 = 4.80), and rollback releases delta cleanly.
	_, rb, err := topUpInflightReservationForVideoReference(c.Request.Context(), c, billing, est, apiKey, nil, 8)
	require.NoError(t, err)
	require.NotNil(t, rb)
	require.Equal(t, 8, est.lastRef)
	require.InDelta(t, 8.05, cache.totalReserved(), 1e-9)
	require.InDelta(t, 8.05, service.InflightReservationFromContext(c.Request.Context()).Amount(), 1e-9)

	rb()
	require.InDelta(t, 3.25, cache.totalReserved(), 1e-9)
	require.InDelta(t, 3.25, service.InflightReservationFromContext(c.Request.Context()).Amount(), 1e-9)
	rawState, ok := c.Get(inflightRouteReservationStateKey)
	require.True(t, ok)
	state, ok := rawState.(*inflightRouteReservationState)
	require.True(t, ok)
	require.Equal(t, 0, state.req.VideoReferenceDurationSeconds)
	require.InDelta(t, 3.25, state.reservedBalance, 1e-9)

	// Insufficient balance for the reference surcharge rejects with ErrInsufficientBalance.
	lowCache := newHandlerInflightCache(5.0)
	lowBilling := service.NewBillingCacheService(lowCache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(lowBilling.Stop)
	cLow := newInflightTestGinContext()
	lowKey := &service.APIKey{User: &service.User{ID: 89, Balance: 5.0}}
	doneLow, err := reserveInflightBalance(cLow, lowBilling, est, lowKey, nil, service.InflightEstimateRequest{
		Model: "vid", Kind: service.InflightEstimateVideo, VideoDurationSeconds: 5,
	})
	require.NoError(t, err)
	defer doneLow()
	_, _, err = topUpInflightReservationForVideoReference(cLow.Request.Context(), cLow, lowBilling, est, lowKey, nil, 8)
	require.ErrorIs(t, err, service.ErrInsufficientBalance)
	require.InDelta(t, 3.25, lowCache.totalReserved(), 1e-9)

	// When initial reservation had no primary handle, top-up installs delta as primary and syncs request context;
	// rollback restores both c.Request and UsageInflightRequestContextKey so snapshots do not expose released handles.
	emptyCache := newHandlerInflightCache(10)
	emptyBilling := service.NewBillingCacheService(emptyCache, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(emptyBilling.Stop)
	cEmpty := newInflightTestGinContext()
	cEmpty.Set(inflightRouteReservationStateKey, &inflightRouteReservationState{
		req: service.InflightEstimateRequest{Model: "vid", Kind: service.InflightEstimateVideo, VideoDurationSeconds: 5},
	})
	_, rbEmpty, err := topUpInflightReservationForVideoReference(cEmpty.Request.Context(), cEmpty, emptyBilling, est, apiKey, nil, 8)
	require.NoError(t, err)
	require.NotNil(t, rbEmpty)
	require.InDelta(t, 8.05, emptyCache.totalReserved(), 1e-9)
	require.NotNil(t, service.InflightReservationFromContext(cEmpty.Request.Context()))
	usageCtxRaw, ok := cEmpty.Get(service.UsageInflightRequestContextKey)
	require.True(t, ok)
	usageCtx, ok := usageCtxRaw.(context.Context)
	require.True(t, ok)
	require.InDelta(t, 8.05, service.InflightReservationFromContext(usageCtx).Amount(), 1e-9)
	rbEmpty()
	require.InDelta(t, 0, emptyCache.totalReserved(), 1e-9)
	require.Nil(t, service.InflightReservationFromContext(cEmpty.Request.Context()))
	usageCtxAfter, ok := cEmpty.Get(service.UsageInflightRequestContextKey)
	require.True(t, ok)
	usageCtxAfterVal, ok := usageCtxAfter.(context.Context)
	require.True(t, ok)
	require.Nil(t, service.InflightReservationFromContext(usageCtxAfterVal))
}
