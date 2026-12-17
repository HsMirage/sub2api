package service

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type staticGeminiUpstream struct {
	resp *http.Response
	err  error
}

func (u *staticGeminiUpstream) Do(_ *http.Request, _ string, _ int64, _ int) (*http.Response, error) {
	if u.err != nil {
		return nil, u.err
	}
	return u.resp, nil
}

func (u *staticGeminiUpstream) DoWithTLS(_ *http.Request, _ string, _ int64, _ int, _ *tlsfingerprint.Profile) (*http.Response, error) {
	if u.err != nil {
		return nil, u.err
	}
	return u.resp, nil
}

func newTestGeminiAPIKeyAccount() *Account {
	return &Account{
		ID:       101,
		Name:     "test-gemini-apikey",
		Platform: PlatformGemini,
		Type:     AccountTypeAPIKey,
		Status:   StatusActive,
		Credentials: map[string]any{
			"api_key":  "test-key",
			"base_url": "https://generativelanguage.googleapis.com",
		},
	}
}

func TestGeminiChatCompletions_PreContentInlineErrorTriggersFailoverWithoutFakeStop(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamSSE := `data: {"error":{"code":503,"message":"The service is busy. Please retry later.","status":"UNAVAILABLE"}}` + "\n\n"
	svc := &GeminiMessagesCompatService{
		httpUpstream: &staticGeminiUpstream{
			resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(upstreamSSE)),
			},
		},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	reqBody := []byte(`{"model":"gemini-4-neon","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(reqBody))

	res, err := svc.ForwardAsChatCompletions(context.Background(), c, newTestGeminiAPIKeyAccount(), reqBody)
	require.Nil(t, res)
	require.Error(t, err)

	var failoverErr *UpstreamFailoverError
	require.True(t, errors.As(err, &failoverErr), "expected UpstreamFailoverError, got %T: %v", err, err)
	require.Equal(t, http.StatusServiceUnavailable, failoverErr.StatusCode)
	require.Empty(t, rec.Body.String(), "must not emit fake 200 SSE frames before failover")
	require.False(t, c.Writer.Written(), "must not commit HTTP 200 headers on pre-content upstream error")
	_, hasRequestLevelSLAErr := c.Get(OpsStreamErrorKey)
	require.False(t, hasRequestLevelSLAErr, "retryable failover attempt must not poison gin.Context with request-level SLA error")
}

func TestGeminiChatCompletions_EmptyStreamEOFTriggersFailoverWithoutFakeStop(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name string
		sse  string
	}{
		{name: "pure EOF", sse: ""},
		{name: "bare empty STOP candidate", sse: `data: {"candidates":[{"finishReason":"STOP"}]}` + "\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &GeminiMessagesCompatService{
				httpUpstream: &staticGeminiUpstream{
					resp: &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
						Body:       io.NopCloser(strings.NewReader(tc.sse)),
					},
				},
			}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			reqBody := []byte(`{"model":"gemini-4-carbon","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(reqBody))

			res, err := svc.ForwardAsChatCompletions(context.Background(), c, newTestGeminiAPIKeyAccount(), reqBody)
			require.Nil(t, res)
			require.Error(t, err)

			var failoverErr *UpstreamFailoverError
			require.True(t, errors.As(err, &failoverErr), "expected UpstreamFailoverError, got %T: %v", err, err)
			require.Equal(t, http.StatusBadGateway, failoverErr.StatusCode)
			require.NotContains(t, rec.Body.String(), `"finish_reason":"stop"`)
			require.NotContains(t, rec.Body.String(), "data: [DONE]")
		})
	}
}

func TestGeminiChatCompletions_MidStreamErrorEmitsSSEErrorWithoutDone(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamSSE := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"partial answer"}]}}]}`,
		`data: {"error":{"code":503,"message":"The service is busy. Please retry later.","status":"UNAVAILABLE"}}`,
	}, "\n\n") + "\n\n"

	svc := &GeminiMessagesCompatService{}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstreamSSE)),
	}

	res, err := svc.handleChatCompletionsStreamingResponseFromGemini(c, resp, time.Now(), "gemini-4-neon", false, true)
	require.Error(t, err)
	require.NotNil(t, res)
	require.True(t, res.incompleteStream)

	body := rec.Body.String()
	require.Contains(t, body, "partial answer")
	require.Contains(t, body, `"error"`)
	require.NotContains(t, body, `"finish_reason":"stop"`)
	require.NotContains(t, body, "data: [DONE]")
}

func TestGeminiChatCompletions_PolicyBlockStillCompletesNormally(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamSSE := `data: {"promptFeedback":{"blockReason":"SAFETY"},"usageMetadata":{"promptTokenCount":12,"totalTokenCount":12}}` + "\n\n"
	svc := &GeminiMessagesCompatService{}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
		Body:       io.NopCloser(strings.NewReader(upstreamSSE)),
	}

	res, err := svc.handleChatCompletionsStreamingResponseFromGemini(c, resp, time.Now(), "gemini-4-neon", false, true)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.True(t, res.policyRefusalBilled)
	require.Contains(t, rec.Body.String(), "data: [DONE]")
}

func TestGeminiChatCompletions_MidStreamErrorPreservesPartialUsageThroughForward(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamSSE := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"partial answer"}]}}],"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":15,"totalTokenCount":135}}`,
		`data: {"error":{"code":503,"message":"The service is busy. Please retry later.","status":"UNAVAILABLE"}}`,
	}, "\n\n") + "\n\n"

	svc := &GeminiMessagesCompatService{
		httpUpstream: &staticGeminiUpstream{
			resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(upstreamSSE)),
			},
		},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	reqBody := []byte(`{"model":"gemini-4-neon","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(reqBody))

	res, err := svc.ForwardAsChatCompletions(context.Background(), c, newTestGeminiAPIKeyAccount(), reqBody)
	require.Error(t, err)
	var failoverErr *UpstreamFailoverError
	require.False(t, errors.As(err, &failoverErr), "mid-stream error after committed output must not trigger failover")
	require.NotNil(t, res, "must retain partial ForwardResult for usage settlement")
	require.True(t, res.IncompleteStream)
	require.Equal(t, 120, res.Usage.InputTokens)
	require.Equal(t, 15, res.Usage.OutputTokens)

	body := rec.Body.String()
	require.Contains(t, body, "partial answer")
	require.Contains(t, body, `"error"`)
	require.NotContains(t, body, `"finish_reason":"stop"`)
	require.NotContains(t, body, "data: [DONE]")
}

func TestGeminiChatCompletions_NonStreamingEmptyOrInlineErrorTriggersFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, tc := range []struct {
		name       string
		body       string
		wantStatus int
	}{
		{
			name:       "inline error in 200 body",
			body:       `{"error":{"code":503,"message":"The service is busy.","status":"UNAVAILABLE"}}`,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "empty candidates body",
			body:       `{"candidates":[]}`,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "bare empty STOP candidate body",
			body:       `{"candidates":[{"finishReason":"STOP"}]}`,
			wantStatus: http.StatusBadGateway,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &GeminiMessagesCompatService{
				httpUpstream: &staticGeminiUpstream{
					resp: &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": []string{"application/json"}},
						Body:       io.NopCloser(strings.NewReader(tc.body)),
					},
				},
			}

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			reqBody := []byte(`{"model":"gemini-4-neon","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(reqBody))

			res, err := svc.ForwardAsChatCompletions(context.Background(), c, newTestGeminiAPIKeyAccount(), reqBody)
			require.Nil(t, res)
			require.Error(t, err)

			var failoverErr *UpstreamFailoverError
			require.True(t, errors.As(err, &failoverErr), "expected UpstreamFailoverError, got %T: %v", err, err)
			require.Equal(t, tc.wantStatus, failoverErr.StatusCode)
			require.Empty(t, rec.Body.String())
		})
	}
}
