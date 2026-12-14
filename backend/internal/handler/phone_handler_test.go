package handler

import (
	"context"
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

func TestPhoneSession(t *testing.T) {
	for _, tc := range []struct {
		name, owner, method, site string
		uid                       int64
		want                      int
	}{
		{"signed out", "7", "", "", 0, 403},
		{"missing owner", "", "", "", 7, 403},
		{"stale tab", "8", "", "", 7, 403},
		{"personal API key", "7", service.AuditAuthMethodUserAPIKey, "", 7, 403},
		{"cross-site", "7", "", "cross-site", 7, 403},
		{"same origin", "7", "", "same-origin", 7, 200},
		{"signed in", "7", "", "", 7, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := gin.New()
			r.GET("/", func(c *gin.Context) {
				if tc.uid > 0 {
					c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: tc.uid})
				}
				c.Set("auth_method", tc.method)
			}, PhoneSession, func(c *gin.Context) {
				require.Equal(t, int64(7), phoneOwner(c))
				c.Status(http.StatusOK)
			})
			req := httptest.NewRequest(http.MethodGet, "/?user_id=8", nil)
			req.Header.Set("X-Phone-Owner", tc.owner)
			req.Header.Set("Sec-Fetch-Site", tc.site)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code)
			if tc.want == 200 {
				require.Equal(t, "private, no-store", w.Header().Get("Cache-Control"))
			}
		})
	}
}

type phoneGatewayRepo struct {
	service.PhoneRepository
}

func (phoneGatewayRepo) State(context.Context, int64) (service.PhoneState, error) {
	return service.PhoneState{GroupID: 3, Model: "test-model", Temperature: 0.6}, nil
}

func (phoneGatewayRepo) Binding(context.Context, int64, int64) (service.PhoneBinding, error) {
	return service.PhoneBinding{KeyID: 1, Sealed: "sealed"}, nil
}

type phoneGatewayKeys struct {
	service.APIKeyRepository
}

func (phoneGatewayKeys) GetByID(context.Context, int64) (*service.APIKey, error) {
	gid := int64(3)
	return &service.APIKey{ID: 1, UserID: 7, GroupID: &gid, Status: service.StatusActive, KeyHash: service.HashAPIKey("phone-test")}, nil
}

type phoneGatewaySeal struct {
	service.SecretEncryptor
}

func (phoneGatewaySeal) Decrypt(string) (string, error) { return "phone-test", nil }

func TestPhoneGatewayInternalOnly(t *testing.T) {
	keys := service.NewAPIKeyService(phoneGatewayKeys{}, nil, nil, nil, nil, nil, nil)
	h := NewPhoneHandler(service.NewPhoneService(phoneGatewayRepo{}, keys, phoneGatewaySeal{}, nil), nil)
	const chat = `{"group_id":3,"model":"test-model","messages":[{"role":"user","content":"hello"}]}`
	for _, tc := range []struct {
		name, method, body, path string
		want                     int
	}{
		{"models", "GET", "", "/v1/models", 200},
		{"chat", "POST", chat, "/v1/chat/completions", 200},
		{"different model", "POST", strings.Replace(chat, "test-model", "other", 1), "", 409},
		{"different group", "POST", strings.Replace(chat, ":3", ":4", 1), "", 409},
		{"extra endpoint", "POST", `{"url":"https://example.invalid/v1",` + chat[1:], "", 400},
		{"custom API base", "POST", `{"base_url":"https://example.invalid",` + chat[1:], "", 400},
		{"custom API key", "POST", `{"api_key":"browser",` + chat[1:], "", 400},
		{"extra owner", "POST", `{"user_id":9,` + chat[1:], "", 400},
		{"trailing data", "POST", chat + `{}`, "", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			gateway := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				called = true
				require.Equal(t, tc.path, r.RequestURI)
				require.Equal(t, tc.path, r.URL.String())
				require.Equal(t, "Bearer phone-test", r.Header.Get("Authorization"))
				require.Empty(t, r.Header.Get("Cookie"))
				require.Empty(t, r.Header.Get("X-Phone-Owner"))
				require.Empty(t, r.Header.Get("X-API-Key"))
				require.Empty(t, r.Header.Get("X-API-Base"))
				require.Empty(t, r.Header.Get("Origin"))
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				if tc.method == "POST" {
					ctx := &gin.Context{Request: r}
					require.True(t, phoneChatMediaBlocked(ctx, "test-model", service.ChannelMappingResult{MappedModel: "gpt-image-1", Mapped: true}, nil))
					selection := &service.AccountSelectionResult{Account: &service.Account{Credentials: map[string]any{
						"model_mapping": map[string]any{"art": "gemini-3-pro-image"},
					}}}
					require.True(t, phoneChatMediaBlocked(ctx, "art", service.ChannelMappingResult{}, selection))
					require.False(t, phoneChatMediaBlocked(ctx, "test-model", service.ChannelMappingResult{}, selection))
					require.False(t, phoneChatMediaBlocked(&gin.Context{Request: r.WithContext(context.Background())}, "art", service.ChannelMappingResult{}, selection))
					require.JSONEq(t, `{"model":"test-model","temperature":0.6,"stream":false,"messages":[{"role":"user","content":"hello"}]}`, string(body))
				} else {
					require.Empty(t, body)
					_, err := io.WriteString(w, `{"object":"list","data":[{"id":"test-model"},{"id":"gpt-image-1"},{"id":"gemini-3-pro-image"},{"id":"grok-imagine-video"}]}`)
					require.NoError(t, err)
				}
				w.WriteHeader(200)
			})
			router := gin.New()
			router.Handle(tc.method, "/phone", func(c *gin.Context) {
				c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
			}, PhoneSession, h.Gateway(gateway))
			req := httptest.NewRequest(tc.method, "/phone?base_url=https://example.invalid", strings.NewReader(tc.body))
			req.Header.Set("X-Phone-Owner", "7")
			req.Header.Set("Authorization", "Bearer console")
			req.Header.Set("Cookie", "console=test")
			req.Header.Set("X-API-Key", "browser")
			req.Header.Set("X-API-Base", "https://example.invalid")
			req.Header.Set("Origin", "https://example.invalid")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			require.Equal(t, tc.want, w.Code)
			require.Equal(t, tc.path != "", called)
			require.NotContains(t, w.Body.String(), "phone-test")
			if tc.method == "GET" {
				require.JSONEq(t, `{"object":"list","data":[{"id":"test-model"}]}`, w.Body.String())
			}
		})
	}
}
