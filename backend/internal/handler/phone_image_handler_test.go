package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type phoneImageUsers struct{ service.UserRepository }
type phoneImageGroups struct{ service.GroupRepository }
type phoneImageSubs struct {
	service.UserSubscriptionRepository
}

func (phoneImageUsers) GetByID(context.Context, int64) (*service.User, error) {
	return &service.User{ID: 7, Status: service.StatusActive}, nil
}

func (phoneImageGroups) ListActive(context.Context) ([]service.Group, error) {
	return []service.Group{{ID: 3, Status: service.StatusActive, Platform: service.PlatformOpenAI, AllowImageGeneration: true}}, nil
}

func (phoneImageSubs) ListActiveByUserID(context.Context, int64) ([]service.UserSubscription, error) {
	return nil, nil
}

type phoneImageRepoStub struct {
	phoneGatewayRepo
	state        service.PhoneState
	submitted    map[string]bool
	released     []string
	releaseFails int
}

func (r *phoneImageRepoStub) State(context.Context, int64) (service.PhoneState, error) {
	return r.state, nil
}

func (r *phoneImageRepoStub) ImageSettings(_ context.Context, _ int64, settings service.PhoneImageSettings) error {
	r.state.ImageMode, r.state.ImageModel = settings.Mode, settings.Model
	return nil
}

func (r *phoneImageRepoStub) SubmitImage(_ context.Context, _ int64, request service.PhoneImageRequest) error {
	if r.submitted == nil {
		r.submitted = make(map[string]bool)
	}
	if r.submitted[request.RequestID] {
		return service.ErrPhoneImageDuplicate
	}
	r.submitted[request.RequestID] = true
	return nil
}

func (r *phoneImageRepoStub) ReleaseImage(_ context.Context, _ int64, requestID string) error {
	if r.releaseFails > 0 {
		r.releaseFails--
		return errors.New("transient db timeout")
	}
	delete(r.submitted, requestID)
	r.released = append(r.released, requestID)
	return nil
}

func TestPhoneImageData(t *testing.T) {
	for _, encoded := range []string{
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1Pe",
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIW2P4//8/AwAI/AL+KDv3VAAAAABJRU5ErkJggg==",
	} {
		_, err := phoneImageData(encoded)
		require.ErrorIs(t, err, service.ErrPhoneImageGateway)
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, 8193, 1))))
	_, err := phoneImageData(base64.StdEncoding.EncodeToString(buf.Bytes()))
	require.ErrorIs(t, err, service.ErrPhoneImageGateway)
}

func TestPhoneImageGateway(t *testing.T) {
	keys := service.NewAPIKeyService(phoneGatewayKeys{}, phoneImageUsers{}, phoneImageGroups{}, phoneImageSubs{}, nil, nil, nil)
	repo := &phoneImageRepoStub{}
	repo.state.ImageGroupID = 3
	repo.state.ImageMode = "off"
	h := NewPhoneHandler(service.NewPhoneService(repo, keys, phoneGatewaySeal{}, nil), nil)
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	pngBase64 := base64.StdEncoding.EncodeToString(buf.Bytes())
	const image = `{"group_id":3,"model":"gpt-image-1","prompt":"test","trigger":"request","request_id":"c86b56e5-5ac8-4df3-8eb2-cb5c092263e5"}`
	const settings = `{"group_id":3,"model":"gpt-image-1","mode":"request","daily_limit":3}`
	result := `{"data":[{"b64_json":"` + pngBase64 + `"}]}`
	resultStatus := http.StatusOK
	models := `{"data":[{"id":"gpt-image-1"},{"id":"gpt-image-1"},{"id":"gpt-4"},{"id":"grok-imagine-video"},{"id":"gpt-image-*"}]}`
	submitted := 0
	engine := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer phone-test", r.Header.Get("Authorization"))
		require.Empty(t, r.Header.Get("Cookie"))
		require.Empty(t, r.URL.Host)
		require.Empty(t, r.URL.RawQuery)
		switch r.RequestURI {
		case "/v1/models":
			require.Equal(t, "GET", r.Method)
			_, err := io.WriteString(w, models)
			require.NoError(t, err)
		case "/v1/images/generations":
			submitted++
			require.Equal(t, "POST", r.Method)
			require.True(t, isPhoneInternalImageRequest(r.Context()))
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"gpt-image-1","prompt":"test","n":1,"response_format":"b64_json"}`, string(body))
			w.WriteHeader(resultStatus)
			_, err = io.WriteString(w, result)
			require.NoError(t, err)
		case "/v1/images/edits":
			submitted++
			require.Equal(t, "POST", r.Method)
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"gpt-image-1","prompt":"test","n":1,"response_format":"b64_json","images":[{"image_url":"data:image/png;base64,`+pngBase64+`"}]}`, string(body))
			_, err = io.WriteString(w, result)
			require.NoError(t, err)
		default:
			t.Fatal("unexpected gateway route")
		}
	})
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
	}, PhoneSession)
	router.GET("/models", h.ImageModels(engine))
	router.PUT("/settings", h.ImageSettings(engine))
	router.POST("/image", h.Image(engine))
	request := func(method, path, body string, status int) string {
		t.Helper()
		req := httptest.NewRequest(method, path+"?base_url=https://example.invalid", strings.NewReader(body))
		req.Header.Set("X-Phone-Owner", "7")
		req.Header.Set("Cookie", "test=1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		require.NotContains(t, w.Body.String(), "phone-test")
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &envelope))
		return string(envelope.Data)
	}
	require.JSONEq(t, `{"models":["gpt-image-1"]}`, request("GET", "/models", "", 200))
	request("POST", "/image", image, 403)
	request("PUT", "/settings", strings.Replace(settings, "gpt-image-1", "gpt-image-2", 1), 400)
	request("PUT", "/settings", strings.Replace(settings, `"daily_limit":3`, `"daily_limit":101`, 1), 400)
	request("PUT", "/settings", settings, 200)
	request("POST", "/image", strings.Replace(image, `"trigger":"request"`, `"trigger":"auto"`, 1), 403)
	request("POST", "/image", `{"base_url":"https://example.invalid",`+image[1:], 400)
	request("POST", "/image", `{"n":2,`+image[1:], 400)
	models = `{"data":[]}`
	request("POST", "/image", image, 400)
	require.Empty(t, repo.submitted)
	require.Zero(t, submitted)
	models = `{"data":[{"id":"gpt-image-1"}]}`
	require.JSONEq(t, `{"image":"data:image/png;base64,`+pngBase64+`"}`, request("POST", "/image", image, 200))
	request("POST", "/image", image, 409)
	require.Equal(t, 1, submitted)
	result = `{"data":[{"url":"https://example.invalid/image"}]}`
	next := strings.Replace(image, "c86b56e5", "c86b56e6", 1)
	request("POST", "/image", next, 502)
	request("POST", "/image", next, 409)
	require.Equal(t, 2, submitted)
	result = `{"data":[{"b64_json":"` + pngBase64 + `"}]}`
	withRef := `{"group_id":3,"model":"gpt-image-1","prompt":"test","trigger":"request","request_id":"c86b56ea-5ac8-4df3-8eb2-cb5c092263e5","reference_images":["data:image/png;base64,` + pngBase64 + `"]}`
	require.JSONEq(t, `{"image":"data:image/png;base64,`+pngBase64+`"}`, request("POST", "/image", withRef, 200))
	require.Equal(t, 3, submitted)
	badRef := `{"group_id":3,"model":"gpt-image-1","prompt":"test","trigger":"request","request_id":"c86b56eb-5ac8-4df3-8eb2-cb5c092263e5","reference_images":["https://example.invalid/x.png"]}`
	request("POST", "/image", badRef, 400)
	require.Equal(t, 3, submitted)

	// Upstream 400 content moderation rejection returns a clear message and releases the daily count
	// (even if the first ReleaseImage attempt encounters a transient DB error).
	blockedID := "c86b56e7-5ac8-4df3-8eb2-cb5c092263e5"
	blockedBody := strings.Replace(image, "c86b56e5-5ac8-4df3-8eb2-cb5c092263e5", blockedID, 1)
	repo.releaseFails = 1
	resultStatus = http.StatusBadRequest
	result = `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"非常抱歉，生成的图片可能违反了关于裸露、色情或情色内容的防护限制。"}}`
	req := httptest.NewRequest("POST", "/image", strings.NewReader(blockedBody))
	req.Header.Set("X-Phone-Owner", "7")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "PHONE_IMAGE_BLOCKED")
	require.Contains(t, w.Body.String(), "画面描述触发了生图模型的安全限制，请调整场景描述后重试")
	require.NotContains(t, w.Body.String(), "裸露")
	require.Equal(t, []string{blockedID}, repo.released)
	require.False(t, repo.submitted[blockedID])

	// Late moderation error appended after keepalive whitespace on HTTP 200 is still classified and refunded.
	lateID := "c86b56e9-5ac8-4df3-8eb2-cb5c092263e5"
	lateBody := strings.Replace(image, "c86b56e5-5ac8-4df3-8eb2-cb5c092263e5", lateID, 1)
	resultStatus = http.StatusOK
	result = "   \n" + `{"error":{"type":"invalid_request_error","code":"content_policy_violation","message":"guardrails around nudity"}}`
	reqLate := httptest.NewRequest("POST", "/image", strings.NewReader(lateBody))
	reqLate.Header.Set("X-Phone-Owner", "7")
	wLate := httptest.NewRecorder()
	router.ServeHTTP(wLate, reqLate)
	require.Equal(t, http.StatusBadRequest, wLate.Code, wLate.Body.String())
	require.Contains(t, wLate.Body.String(), "PHONE_IMAGE_BLOCKED")
	require.False(t, repo.submitted[lateID])
	require.Equal(t, []string{blockedID, lateID}, repo.released)

	// Non-moderation 400 (e.g. insufficient balance or bad parameter) stays 502 and keeps quota consumed.
	balanceID := "c86b56e8-5ac8-4df3-8eb2-cb5c092263e5"
	balanceBody := strings.Replace(image, "c86b56e5-5ac8-4df3-8eb2-cb5c092263e5", balanceID, 1)
	resultStatus = http.StatusBadRequest
	result = `{"error":{"type":"invalid_request_error","code":"insufficient_balance","message":"balance not enough"}}`
	request("POST", "/image", balanceBody, 502)
	require.True(t, repo.submitted[balanceID])
	require.Equal(t, []string{blockedID, lateID}, repo.released)

	resultStatus = http.StatusOK
	result = `{"data":[{"b64_json":"` + pngBase64 + `"}]}`
	require.JSONEq(t, `{"image":"data:image/png;base64,`+pngBase64+`"}`, request("POST", "/image", blockedBody, 200))
	request("PUT", "/settings", `{"group_id":3,"model":"","mode":"off","daily_limit":3}`, 200)
}

func TestIsPhoneImageModerationBlock(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   bool
	}{
		{
			name:   "chinese guardrail 400",
			status: http.StatusBadRequest,
			body:   `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"非常抱歉，生成的图片可能违反了关于裸露、色情或情色内容的防护限制。如果你认为此判断有误，请重试或修改提示语。"}}`,
			want:   true,
		},
		{
			name:   "english guardrail 400",
			status: http.StatusBadRequest,
			body:   `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"We’re so sorry, but the image we created may violate our guardrails around nudity, sexuality, or erotic content."}}`,
			want:   true,
		},
		{
			name:   "openai content policy violation",
			status: http.StatusBadRequest,
			body:   `{"error":{"type":"invalid_request_error","code":"content_policy_violation","message":"Your request was rejected."}}`,
			want:   true,
		},
		{
			name:   "moderation_blocked 422",
			status: http.StatusUnprocessableEntity,
			body:   `{"error":{"code":"moderation_blocked","message":"rejected"}}`,
			want:   true,
		},
		{
			name:   "insufficient balance 400 is not moderation",
			status: http.StatusBadRequest,
			body:   `{"error":{"code":"insufficient_balance","message":"safety balance check failed"}}`,
			want:   false,
		},
		{
			name:   "generic 400 bad size is not moderation",
			status: http.StatusBadRequest,
			body:   `{"error":{"type":"invalid_request_error","code":"unsupported_parameter","message":"unsupported size"}}`,
			want:   false,
		},
		{
			name:   "502 gateway error is not moderation",
			status: http.StatusBadGateway,
			body:   `{"error":{"code":"content_policy_violation","message":"guardrails"}}`,
			want:   false,
		},
		{
			name:   "429 rate limit is not moderation",
			status: http.StatusTooManyRequests,
			body:   `{"error":{"code":"rate_limit_exceeded","message":"too many requests"}}`,
			want:   false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, isPhoneImageModerationBlock(tc.status, []byte(tc.body)))
		})
	}
}
