package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestStripDeepSeekUnsupportedImages(t *testing.T) {
	gin.SetMode(gin.TestMode)

	endpoints := []struct {
		name string
		body string
	}{
		{
			name: "chat_completions",
			body: `{"model":"placeholder","messages":[{"role":"user","content":[{"type":"text","text":"describe"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AQID"}}]}]}`,
		},
		{
			name: "responses",
			body: `{"model":"placeholder","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"describe"},{"type":"input_image","image_url":"data:image/png;base64,AQID"}]}]}`,
		},
		{
			name: "messages",
			body: `{"model":"placeholder","messages":[{"role":"user","content":[{"type":"text","text":"describe"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"AQID"}}]}]}`,
		},
	}

	cases := []struct {
		name             string
		groupPlatform    string
		resolvedPlatform string
		model            string
		wantRemoved      int
	}{
		{
			name:          "deepseek_group_qwen4_max_preserves_image",
			groupPlatform: service.PlatformDeepseek,
			model:         "qwen4-max",
			wantRemoved:   0,
		},
		{
			name:          "deepseek_group_v4_1_flash_preserves_image",
			groupPlatform: service.PlatformDeepseek,
			model:         "deepseek-v4.1-flash",
			wantRemoved:   0,
		},
		{
			name:          "deepseek_group_v4_pro_strips_image",
			groupPlatform: service.PlatformDeepseek,
			model:         "deepseek-v4-pro",
			wantRemoved:   1,
		},
		{
			name:          "deepseek_group_chat_strips_image",
			groupPlatform: service.PlatformDeepseek,
			model:         "deepseek-chat",
			wantRemoved:   1,
		},
		{
			name:             "composite_resolved_deepseek_qwen4_max_preserves_image",
			groupPlatform:    service.PlatformComposite,
			resolvedPlatform: service.PlatformDeepseek,
			model:            "qwen4-max",
			wantRemoved:      0,
		},
		{
			name:             "composite_resolved_deepseek_v4_pro_strips_image",
			groupPlatform:    service.PlatformComposite,
			resolvedPlatform: service.PlatformDeepseek,
			model:            "deepseek-v4-pro",
			wantRemoved:      1,
		},
	}

	for _, ep := range endpoints {
		for _, tc := range cases {
			t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
				rec := httptest.NewRecorder()
				c, _ := gin.CreateTestContext(rec)
				ctx := context.Background()
				if tc.resolvedPlatform != "" {
					ctx = service.WithResolvedTargetPlatform(ctx, tc.resolvedPlatform)
				}
				c.Request = httptest.NewRequest(http.MethodPost, "/", nil).WithContext(ctx)

				apiKey := &service.APIKey{
					Group: &service.Group{
						Platform: tc.groupPlatform,
					},
				}
				input := []byte(ep.body)
				got, removed := stripDeepSeekUnsupportedImages(c, apiKey, tc.model, input, ep.name)
				require.Equal(t, tc.wantRemoved, removed)
				if tc.wantRemoved == 0 {
					require.Equal(t, string(input), string(got))
				} else {
					require.NotContains(t, string(got), "AQID")
					require.Contains(t, string(got), "describe")
				}
			})
		}
	}
}
