//go:build unit

package handler

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestPrepareGrokVideoCompletionBillingDurationCeilings(t *testing.T) {
	t.Parallel()
	baseCost := 0.8
	groupID := int64(9)
	cases := []struct {
		name           string
		pending        *service.GrokVideoPendingBilling
		status         *service.OpenAIForwardResult
		wantDuration   int
		wantResolution string
	}{
		{
			name: "extended /v1/videos card preserves 60s and 4k",
			pending: &service.GrokVideoPendingBilling{
				GroupID:              groupID,
				Provider:             service.VideoProviderMiniMaxH3,
				BillingModel:         "atria-seedance-2.6-full",
				VideoResolution:      "4k",
				VideoDurationSeconds: 60,
			},
			status: &service.OpenAIForwardResult{
				VideoCount:           1,
				VideoProvider:        service.VideoProviderMiniMaxH3,
				VideoDurationSeconds: 60,
			},
			wantDuration:   60,
			wantResolution: service.VideoBillingResolution4K,
		},
		{
			name: "seedance ark preserves 60s and 2k",
			pending: &service.GrokVideoPendingBilling{
				GroupID:              groupID,
				Provider:             service.VideoProviderSeedance,
				BillingModel:         "procyon-seedance-2.5-full",
				VideoResolution:      "2k",
				VideoDurationSeconds: 60,
			},
			status: &service.OpenAIForwardResult{
				VideoCount:           1,
				VideoProvider:        service.VideoProviderSeedance,
				VideoDurationSeconds: 60,
			},
			wantDuration:   60,
			wantResolution: service.VideoBillingResolution2K,
		},
		{
			name: "legacy MiniMax H3 remains capped at 30s",
			pending: &service.GrokVideoPendingBilling{
				GroupID:              groupID,
				Provider:             service.VideoProviderMiniMaxH3,
				MiniMaxH3BaseCost:    &baseCost,
				BillingModel:         "minimax-h3",
				VideoResolution:      "768p",
				VideoDurationSeconds: 30,
			},
			status: &service.OpenAIForwardResult{
				VideoCount:           1,
				VideoProvider:        service.VideoProviderMiniMaxH3,
				VideoDurationSeconds: 45,
			},
			wantDuration:   30,
			wantResolution: service.VideoBillingResolution480P,
		},
		{
			name: "grok remains capped at 15s",
			pending: &service.GrokVideoPendingBilling{
				GroupID:              groupID,
				Provider:             "",
				BillingModel:         "grok-imagine-video",
				VideoResolution:      "720p",
				VideoDurationSeconds: 15,
			},
			status: &service.OpenAIForwardResult{
				VideoCount:           1,
				VideoProvider:        "",
				VideoDurationSeconds: 30,
			},
			wantDuration:   15,
			wantResolution: service.VideoBillingResolution720P,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cache := &videoRouteBillingCache{billed: map[string]bool{}}
			gateway := service.NewOpenAIGatewayService(
				nil, nil, nil, nil, nil, nil, cache, &config.Config{}, nil, nil,
				nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
			)
			h := &OpenAIGatewayHandler{gatewayService: gateway}
			apiKey := &service.APIKey{
				ID:      101,
				UserID:  42,
				GroupID: &groupID,
				Group:   &service.Group{ID: groupID},
			}
			merged := prepareGrokVideoCompletionBilling(
				context.Background(),
				h,
				zap.NewNop(),
				apiKey,
				middleware2.AuthSubject{UserID: 42},
				"task-1",
				tc.status,
				tc.pending,
			)
			require.NotNil(t, merged)
			require.Equal(t, tc.wantDuration, merged.VideoDurationSeconds)
			require.Equal(t, tc.wantResolution, merged.VideoResolution)
		})
	}
}

func TestGrokMediaInflightEstimateUsesCardDefaultForOmittedDuration(t *testing.T) {
	t.Parallel()
	omittedBody := []byte(`{"model":"muse-default-5s","prompt":"waves","resolution":"720p"}`)
	omittedInfo := service.ParseGrokMediaRequest("application/json", omittedBody)
	require.True(t, omittedInfo.DurationOmitted)
	estOmitted := grokMediaInflightEstimate(service.GrokMediaEndpointVideosGenerations, "muse-default-5s", omittedInfo, omittedBody)
	require.Equal(t, 0, estOmitted.VideoDurationSeconds)

	explicitBody := []byte(`{"model":"muse-default-5s","prompt":"waves","resolution":"720p","duration":4}`)
	explicitInfo := service.ParseGrokMediaRequest("application/json", explicitBody)
	require.False(t, explicitInfo.DurationOmitted)
	estExplicit := grokMediaInflightEstimate(service.GrokMediaEndpointVideosGenerations, "muse-default-5s", explicitInfo, explicitBody)
	require.Equal(t, 4, estExplicit.VideoDurationSeconds)

	// Verify frozen create-time duration (5s) wins over mutated completion-time card default (10s).
	groupID := int64(515)
	price := 1.0
	cache := &videoRouteBillingCache{billed: map[string]bool{}}
	gateway := service.NewOpenAIGatewayService(
		nil, nil, nil, nil, nil, nil, cache, &config.Config{}, nil, nil,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	h := &OpenAIGatewayHandler{gatewayService: gateway}
	apiKey := &service.APIKey{
		ID:      101,
		UserID:  42,
		GroupID: &groupID,
		Group: &service.Group{
			ID:       groupID,
			Platform: service.PlatformGrok,
			ModelPricing: []service.ChannelModelPricing{{
				Models:          []string{"muse-default-5s"},
				Platform:        service.PlatformGrok,
				BillingMode:     service.BillingModeVideo,
				PerRequestPrice: &price,
				VideoPricing:    &service.ChannelVideoPricing{Unit: service.ChannelVideoUnitPerSecond, DefaultDurationSeconds: 10},
			}},
		},
	}
	merged := prepareGrokVideoCompletionBilling(
		context.Background(),
		h,
		zap.NewNop(),
		apiKey,
		middleware2.AuthSubject{UserID: 42},
		"task-frozen-default",
		&service.OpenAIForwardResult{VideoCount: 1, VideoDurationSeconds: 0},
		&service.GrokVideoPendingBilling{
			GroupID:              groupID,
			Model:                "muse-default-5s",
			BillingModel:         "muse-default-5s",
			VideoResolution:      "720p",
			VideoDurationSeconds: 5,
		},
	)
	require.NotNil(t, merged)
	require.Equal(t, 5, merged.VideoDurationSeconds)
}
