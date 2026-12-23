//go:build unit

package handler

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	middleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/Wei-Shaw/sub2api/internal/testutil"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type miniMaxH3StubHTTPUpstream struct {
	requests      []*http.Request
	requestBodies []string
	responses     []*http.Response
}

func (s *miniMaxH3StubHTTPUpstream) Do(req *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	s.requests = append(s.requests, req)
	var bodyStr string
	if req.Body != nil {
		if raw, err := io.ReadAll(req.Body); err == nil {
			bodyStr = string(raw)
			req.Body = io.NopCloser(bytes.NewReader(raw))
		}
	}
	s.requestBodies = append(s.requestBodies, bodyStr)
	if len(s.responses) == 0 {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": {"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{}`)),
		}, nil
	}
	resp := s.responses[0]
	s.responses = s.responses[1:]
	return resp, nil
}

func (s *miniMaxH3StubHTTPUpstream) DoWithTLS(req *http.Request, proxyURL string, accountID int64, accountConcurrency int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	return s.Do(req, proxyURL, accountID, accountConcurrency)
}

func TestMiniMaxH3VideosContentTypeGate(t *testing.T) {
	gin.SetMode(gin.TestMode)
	h := &OpenAIGatewayHandler{}

	// Unsupported media type is rejected with 415.
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader("plain"))
	c.Request.Header.Set("Content-Type", "text/plain")
	h.MiniMaxH3Videos(c)
	require.Equal(t, http.StatusUnsupportedMediaType, w.Code)

	// multipart/form-data passes the Content-Type gate (reaches auth check, returning 401 instead of 415).
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	require.NoError(t, mw.WriteField("model", "h3-video"))
	require.NoError(t, mw.WriteField("prompt", "ocean waves"))
	require.NoError(t, mw.WriteField("seconds", "30"))
	require.NoError(t, mw.Close())

	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", bytes.NewReader(body.Bytes()))
	c2.Request.Header.Set("Content-Type", mw.FormDataContentType())
	h.MiniMaxH3Videos(c2)
	require.Equal(t, http.StatusUnauthorized, w2.Code)
}

func TestCompositeGroupVideoLookupDelegatesMiniMaxH3(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		RunMode: config.RunModeSimple,
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false, AllowInsecureHTTP: true, AllowPrivateHosts: true},
		},
	}
	account := &service.Account{
		ID:          1115,
		Name:        "minimax-h3-relay",
		Platform:    service.PlatformMiniMax,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		Credentials: map[string]any{
			"api_key":      "test-h3-key",
			"base_url":     "https://relay.example/v1",
			"account_mode": service.AccountModePayG,
		},
	}
	groupID := int64(57)
	user := &service.User{ID: 36, Balance: 100, Status: service.StatusActive}
	group := &service.Group{
		ID:       groupID,
		Name:     "composite-h3",
		Platform: service.PlatformComposite,
		Status:   service.StatusActive,
		VideoModelPrices: map[string]map[string]float64{
			service.MiniMaxH3PriceFamily: {service.MiniMaxH3PerRequest: 0.5},
		},
	}
	apiKey := &service.APIKey{ID: 142, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
	taskKey := service.MiniMaxH3TaskKey("video_42")
	baseCost := 0.5

	upstream := &miniMaxH3StubHTTPUpstream{
		responses: []*http.Response{
			{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"video_42","object":"video","status":"in_progress","progress":50,"seconds":"30"}`)),
			},
			{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"video/mp4"}},
				Body:       io.NopCloser(strings.NewReader("mp4-bytes")),
			},
		},
	}
	cache := &videoRouteBillingCache{
		bindings: map[string]int64{},
		pending:  map[string][]byte{},
		billed:   map[string]bool{},
	}
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	gateway := service.NewOpenAIGatewayService(
		coldVideoLookupAccountRepo{account: account},
		nil, nil, nil, nil, nil,
		cache, cfg, nil, nil,
		service.NewBillingService(cfg, nil),
		nil, billingCache, upstream, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil,
	)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	require.NoError(t, gateway.BindGrokMediaVideoRequestAccount(context.Background(), &groupID, taskKey, user.ID, apiKey.ID, account.ID))
	require.NoError(t, gateway.StoreGrokVideoPendingBilling(context.Background(), taskKey, user.ID, apiKey.ID, service.GrokVideoPendingBilling{
		Provider:             service.VideoProviderMiniMaxH3,
		MiniMaxH3BaseCost:    &baseCost,
		GroupID:              groupID,
		BindingGroupID:       groupID,
		Model:                "h3-video",
		BillingModel:         "h3-video",
		UpstreamModel:        "dmad_30",
		VideoResolution:      "768p",
		VideoDurationSeconds: 30,
	}))

	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(testutil.StubConcurrencyCache{}), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)

	newCtx := func(path string) (*gin.Context, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, path, nil)
		c.Params = gin.Params{{Key: "request_id", Value: "video_42"}}
		c.Set(string(middleware.ContextKeyAPIKey), apiKey)
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID, Concurrency: 10})
		return c, w
	}

	// 1. GET /v1/videos/video_42 on composite group routes to MiniMax-H3 status endpoint.
	cStatus, wStatus := newCtx("/v1/videos/video_42")
	h.GrokVideoStatus(cStatus)
	require.Equal(t, http.StatusOK, wStatus.Code)
	require.Contains(t, wStatus.Body.String(), `"in_progress"`)
	require.Len(t, upstream.requests, 1)
	require.Equal(t, "https://relay.example/v1/videos/video_42", upstream.requests[0].URL.String())

	// 2. GET /v1/videos/video_42/content on composite group routes to MiniMax-H3 content endpoint.
	cContent, wContent := newCtx("/v1/videos/video_42/content")
	h.GrokVideoContent(cContent)
	require.Equal(t, http.StatusOK, wContent.Code)
	require.Equal(t, "mp4-bytes", wContent.Body.String())
	require.Len(t, upstream.requests, 2)
	require.Equal(t, "https://relay.example/v1/videos/video_42/content", upstream.requests[1].URL.String())
}

func TestMiniMaxH3VideosRejectsUnsupportedReferenceFieldsWithoutUpstreamCall(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		RunMode: config.RunModeSimple,
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false, AllowInsecureHTTP: true, AllowPrivateHosts: true},
		},
	}
	groupID := int64(101)
	user := &service.User{ID: 1, Balance: 100, Status: service.StatusActive}
	group := &service.Group{
		ID:       groupID,
		Name:     "video-group",
		Platform: service.PlatformMiniMax,
		Status:   service.StatusActive,
	}
	apiKey := &service.APIKey{ID: 11, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
	upstream := &miniMaxH3StubHTTPUpstream{}
	billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
	t.Cleanup(billingCache.Stop)
	gateway := service.NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil,
		nil, cfg, nil, nil,
		service.NewBillingService(cfg, nil),
		nil, billingCache, upstream, &service.DeferredService{},
		nil, nil, nil, nil, nil, nil, nil,
	)
	t.Cleanup(gateway.CloseOpenAIWSPool)
	h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(testutil.StubConcurrencyCache{}), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)

	for _, tc := range []struct {
		name       string
		body       string
		wantSubstr string
	}{
		{"image_url", `{"model":"muse-video-2.0","prompt":"wave","seconds":5,"image_url":"https://example.com/a.png"}`, `unsupported field \"image_url\"`},
		{"top_level_content", `{"model":"muse-video-2.0","prompt":"wave","seconds":5,"content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}`, `top-level \"content\"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(tc.body))
			c.Request.Header.Set("Content-Type", "application/json")
			c.Set(string(middleware.ContextKeyAPIKey), apiKey)
			c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID, Concurrency: 10})
			h.MiniMaxH3Videos(c)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Contains(t, w.Body.String(), `"invalid_request_error"`)
			require.Contains(t, w.Body.String(), tc.wantSubstr)
			require.Empty(t, upstream.requests)
		})
	}
}

type unifiedMiniMaxH3AccountRepo struct {
	service.AccountRepository
	accounts []service.Account
}

func (r unifiedMiniMaxH3AccountRepo) GetByID(_ context.Context, id int64) (*service.Account, error) {
	for i := range r.accounts {
		if r.accounts[i].ID == id {
			acc := r.accounts[i]
			return &acc, nil
		}
	}
	return nil, service.ErrAccountNotFound
}

func (r unifiedMiniMaxH3AccountRepo) ListSchedulableByGroupIDAndPlatform(_ context.Context, _ int64, platform string) ([]service.Account, error) {
	var out []service.Account
	for _, acc := range r.accounts {
		if acc.Platform == platform && acc.IsSchedulable() {
			out = append(out, acc)
		}
	}
	return out, nil
}

func (r unifiedMiniMaxH3AccountRepo) ListSchedulableByPlatform(_ context.Context, platform string) ([]service.Account, error) {
	var out []service.Account
	for _, acc := range r.accounts {
		if acc.Platform == platform && acc.IsSchedulable() {
			out = append(out, acc)
		}
	}
	return out, nil
}

func (r unifiedMiniMaxH3AccountRepo) ListSchedulableByGroupID(_ context.Context, _ int64) ([]service.Account, error) {
	var out []service.Account
	for _, acc := range r.accounts {
		if acc.IsSchedulable() {
			out = append(out, acc)
		}
	}
	return out, nil
}

func (r unifiedMiniMaxH3AccountRepo) ListSchedulable(ctx context.Context) ([]service.Account, error) {
	return r.ListSchedulableByGroupID(ctx, 0)
}

func TestUnifiedOpenAIAccountServesMiniMaxH3CreateAndLookup(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		RunMode: config.RunModeSimple,
		Security: config.SecurityConfig{
			URLAllowlist: config.URLAllowlistConfig{Enabled: false, AllowInsecureHTTP: true, AllowPrivateHosts: true},
		},
	}

	plainOpenAI := service.Account{
		ID:          2001,
		Name:        "plain-openai",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		Priority:    1,
		Credentials: map[string]any{
			"api_key":  "plain-key",
			"base_url": "https://plain.example",
		},
	}
	unified := service.Account{
		ID:          2002,
		Name:        "unified-openai-video",
		Platform:    service.PlatformOpenAI,
		Type:        service.AccountTypeAPIKey,
		Status:      service.StatusActive,
		Schedulable: true,
		Concurrency: 10,
		Priority:    10,
		Credentials: map[string]any{
			"api_key":             "unified-key",
			"base_url":            "https://unified.example",
			"openai_capabilities": []string{"seedance", "minimax_h3"},
			"model_mapping":       map[string]any{"happywan-video": "antares-happywan"},
		},
	}
	repo := unifiedMiniMaxH3AccountRepo{accounts: []service.Account{plainOpenAI, unified}}

	for _, tc := range []struct {
		name             string
		groupPlatform    string
		resolvedPlatform string
	}{
		{"openai group", service.PlatformOpenAI, ""},
		{"composite resolved to openai", service.PlatformComposite, service.PlatformOpenAI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			groupID := int64(71)
			user := &service.User{ID: 88, Balance: 100, Status: service.StatusActive}
			group := &service.Group{
				ID:       groupID,
				Name:     "unified-video",
				Platform: tc.groupPlatform,
				Status:   service.StatusActive,
				Hydrated: true,
				VideoModelPrices: map[string]map[string]float64{
					service.MiniMaxH3PriceFamily: {service.MiniMaxH3PerRequest: 0.5},
				},
			}
			apiKey := &service.APIKey{ID: 880, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
			upstream := &miniMaxH3StubHTTPUpstream{
				responses: []*http.Response{
					{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"id":"vid_99","object":"video","status":"queued"}`)),
					},
					{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"application/json"}},
						Body:       io.NopCloser(strings.NewReader(`{"id":"vid_99","object":"video","status":"in_progress","progress":40}`)),
					},
					{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"video/mp4"}},
						Body:       io.NopCloser(strings.NewReader("ok-mp4")),
					},
				},
			}
			cache := &videoRouteBillingCache{
				bindings: map[string]int64{},
				pending:  map[string][]byte{},
				billed:   map[string]bool{},
			}
			billingCache := service.NewBillingCacheService(nil, nil, nil, nil, nil, nil, cfg, nil)
			t.Cleanup(billingCache.Stop)
			gateway := service.NewOpenAIGatewayService(
				repo, nil, nil, nil, nil, nil,
				cache, cfg, nil, nil,
				service.NewBillingService(cfg, nil),
				nil, billingCache, upstream, &service.DeferredService{},
				nil, nil, nil, nil, nil, nil, nil,
			)
			t.Cleanup(gateway.CloseOpenAIWSPool)
			h := NewOpenAIGatewayHandler(gateway, service.NewConcurrencyService(testutil.StubConcurrencyCache{}), billingCache, &service.APIKeyService{}, nil, nil, nil, nil, cfg)

			// Create must select account 2002 (with minimax_h3) and ignore plain account 2001 (higher priority).
			wCreate := httptest.NewRecorder()
			cCreate, _ := gin.CreateTestContext(wCreate)
			cCreate.Request = httptest.NewRequest(http.MethodPost, "/v1/videos", strings.NewReader(`{"model":"happywan-video","prompt":"waves","seconds":"5"}`))
			cCreate.Request.Header.Set("Content-Type", "application/json")
			if tc.resolvedPlatform != "" {
				cCreate.Request = cCreate.Request.WithContext(service.WithResolvedTargetPlatform(cCreate.Request.Context(), tc.resolvedPlatform))
			}
			cCreate.Set(string(middleware.ContextKeyAPIKey), apiKey)
			cCreate.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID, Concurrency: 10})
			h.MiniMaxH3Videos(cCreate)
			require.Equal(t, http.StatusOK, wCreate.Code, wCreate.Body.String())
			require.Len(t, upstream.requests, 1)
			require.Equal(t, "https://unified.example/v1/videos", upstream.requests[0].URL.String())
			require.Equal(t, "Bearer unified-key", upstream.requests[0].Header.Get("Authorization"))
			require.Contains(t, upstream.requestBodies[0], `"antares-happywan"`)

			// Status lookup (via GrokVideoStatus for composite, direct MiniMaxH3Videos for OpenAI group).
			wStatus := httptest.NewRecorder()
			cStatus, _ := gin.CreateTestContext(wStatus)
			cStatus.Request = httptest.NewRequest(http.MethodGet, "/v1/videos/vid_99", nil)
			cStatus.Params = gin.Params{{Key: "request_id", Value: "vid_99"}}
			cStatus.Set(string(middleware.ContextKeyAPIKey), apiKey)
			cStatus.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID, Concurrency: 10})
			if tc.groupPlatform == service.PlatformComposite {
				h.GrokVideoStatus(cStatus)
			} else {
				h.MiniMaxH3Videos(cStatus)
			}
			require.Equal(t, http.StatusOK, wStatus.Code, wStatus.Body.String())
			require.Len(t, upstream.requests, 2)
			require.Equal(t, "https://unified.example/v1/videos/vid_99", upstream.requests[1].URL.String())

			// Content download.
			wContent := httptest.NewRecorder()
			cContent, _ := gin.CreateTestContext(wContent)
			cContent.Request = httptest.NewRequest(http.MethodGet, "/v1/videos/vid_99/content", nil)
			cContent.Params = gin.Params{{Key: "request_id", Value: "vid_99"}}
			cContent.Set(string(middleware.ContextKeyAPIKey), apiKey)
			cContent.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: user.ID, Concurrency: 10})
			if tc.groupPlatform == service.PlatformComposite {
				h.GrokVideoContent(cContent)
			} else {
				h.MiniMaxH3Videos(cContent)
			}
			require.Equal(t, http.StatusOK, wContent.Code, wContent.Body.String())
			require.Equal(t, "ok-mp4", wContent.Body.String())
			require.Len(t, upstream.requests, 3)
			require.Equal(t, "https://unified.example/v1/videos/vid_99/content", upstream.requests[2].URL.String())
		})
	}
}
