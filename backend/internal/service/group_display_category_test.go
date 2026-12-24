//go:build unit

package service

import (
	"context"
	"net/http"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

func TestNormalizeGroupDisplayCategory(t *testing.T) {
	cases := []struct {
		raw  string
		want string
		ok   bool
	}{
		{"", "", true},
		{"   ", "", true},
		{"image", "image", true},
		{" IMAGE ", "image", true},
		{"video", "video", true},
		{"Video", "video", true},
		{"audio", "", false},
		{"openai", "", false},
	}
	for _, tc := range cases {
		got, ok := NormalizeGroupDisplayCategory(tc.raw)
		require.Equal(t, tc.ok, ok, "raw=%q", tc.raw)
		require.Equal(t, tc.want, got, "raw=%q", tc.raw)
	}
}

func TestInferAndResolveGroupDisplayCategory(t *testing.T) {
	require.Equal(t, "", InferGroupDisplayCategoryFromModels(nil))

	videoModels := []PlazaModel{
		{Name: "custom-v1", Pricing: &ChannelModelPricing{BillingMode: BillingModeVideo}},
		{Name: "meta-v2", Metadata: &ModelMetadata{OutputModalities: []string{"Video"}}},
		{Name: "seedance-1.5"},
		{Name: "happywan-2.2"},
		{Name: "grok-imagine-video"},
	}
	require.Equal(t, GroupDisplayCategoryVideo, InferGroupDisplayCategoryFromModels(videoModels))

	imageModels := []PlazaModel{
		{Name: "custom-img", Pricing: &ChannelModelPricing{BillingMode: BillingModeImage}},
		{Name: "meta-img", Metadata: &ModelMetadata{OutputModalities: []string{"image"}}},
		{Name: "gemini-2.5-flash-image"},
		{Name: "gpt-image-1"},
		{Name: "seedream-3.0"},
		{Name: "flux-pro"},
	}
	require.Equal(t, GroupDisplayCategoryImage, InferGroupDisplayCategoryFromModels(imageModels))

	// Mixed video + image stays default.
	require.Equal(t, "", InferGroupDisplayCategoryFromModels([]PlazaModel{
		{Name: "gpt-image-1"},
		{Name: "seedance-1.5"},
	}))
	// Mixed chat + image stays default.
	require.Equal(t, "", InferGroupDisplayCategoryFromModels([]PlazaModel{
		{Name: "gpt-4o"},
		{Name: "gpt-image-1"},
	}))

	// Explicit manual override wins even for mixed/chat/empty groups.
	require.Equal(t, GroupDisplayCategoryVideo, ResolvePlazaGroupDisplayCategory(&PlazaGroup{
		DisplayCategory: " VIDEO ",
		Models:          []PlazaModel{{Name: "gpt-4o"}},
	}))
	require.Equal(t, GroupDisplayCategoryImage, ResolvePlazaGroupDisplayCategory(&PlazaGroup{
		DisplayCategory: GroupDisplayCategoryImage,
		Models:          nil,
	}))
	// Video guard in isLikelyImageModel prevents "grok-imagine" substring mismatch.
	require.False(t, isLikelyImageModel("grok-imagine-video"))
	require.True(t, isLikelyImageModel("grok-imagine-image"))

	// Explicit billing mode and output modality override video name prefixes.
	require.Equal(t, GroupDisplayCategoryImage, InferGroupDisplayCategoryFromModels([]PlazaModel{
		{Name: "jimeng-image", Pricing: &ChannelModelPricing{BillingMode: BillingModeImage}},
	}))
	require.Equal(t, GroupDisplayCategoryImage, InferGroupDisplayCategoryFromModels([]PlazaModel{
		{Name: "jimeng-image", Metadata: &ModelMetadata{OutputModalities: []string{"image"}}},
	}))
	require.Equal(t, GroupDisplayCategoryVideo, InferGroupDisplayCategoryFromModels([]PlazaModel{
		{Name: "jimeng-2.0"},
	}))
	// Ambiguous dual output modalities fall back to name heuristics or default.
	require.Equal(t, GroupDisplayCategoryDefault, InferGroupDisplayCategoryFromModels([]PlazaModel{
		{Name: "omni-model", Metadata: &ModelMetadata{OutputModalities: []string{"image", "video"}}},
	}))
}

func TestModelPlazaService_EffectiveDisplayCategoriesByGroupID(t *testing.T) {
	groups := []Group{
		{ID: 1, Name: "PureVideo", Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 1},
		{ID: 2, Name: "PureImage", Platform: PlatformGemini, Status: StatusActive, RateMultiplier: 1},
		{ID: 3, Name: "Mixed", Platform: PlatformOpenAI, Status: StatusActive, RateMultiplier: 1},
		{ID: 4, Name: "ManualVideo", Platform: PlatformOpenAI, DisplayCategory: GroupDisplayCategoryVideo, Status: StatusActive, RateMultiplier: 1},
	}
	channels := []Channel{
		{
			ID: 10, Name: "ch-video", Status: StatusActive, GroupIDs: []int64{1},
			ModelPricing: []ChannelModelPricing{{
				Platform: PlatformOpenAI, Models: []string{"seedance-1.0"}, BillingMode: BillingModeVideo,
			}},
		},
		{
			ID: 11, Name: "ch-image", Status: StatusActive, GroupIDs: []int64{2},
			ModelPricing: []ChannelModelPricing{{
				Platform: PlatformGemini, Models: []string{"gemini-2.5-flash-image"}, BillingMode: BillingModeImage,
			}},
		},
		{
			ID: 12, Name: "ch-mixed", Status: StatusActive, GroupIDs: []int64{3, 4},
			ModelPricing: []ChannelModelPricing{
				{Platform: PlatformOpenAI, Models: []string{"gpt-5"}, BillingMode: BillingModeToken},
				{Platform: PlatformOpenAI, Models: []string{"gpt-image-1"}, BillingMode: BillingModeImage},
			},
		},
	}
	svc := newPlazaService(channels, groups, nil)
	got, err := svc.ListGroups(context.Background())
	require.NoError(t, err)
	byID := make(map[int64]PlazaGroup, len(got))
	for _, g := range got {
		byID[g.ID] = g
	}
	require.Equal(t, GroupDisplayCategoryVideo, byID[1].EffectiveDisplayCategory)
	require.Equal(t, "", byID[1].DisplayCategory)
	require.Equal(t, GroupDisplayCategoryImage, byID[2].EffectiveDisplayCategory)
	require.Equal(t, "", byID[3].EffectiveDisplayCategory)
	require.Equal(t, GroupDisplayCategoryVideo, byID[4].DisplayCategory)
	require.Equal(t, GroupDisplayCategoryVideo, byID[4].EffectiveDisplayCategory)

	catMap := svc.EffectiveDisplayCategoriesByGroupID(context.Background())
	require.Equal(t, map[int64]string{
		1: GroupDisplayCategoryVideo,
		2: GroupDisplayCategoryImage,
		4: GroupDisplayCategoryVideo,
	}, catMap)
}

func TestAdminService_CreateAndUpdateGroupDisplayCategory(t *testing.T) {
	repo := &groupRepoStubForAdmin{}
	svc := &adminServiceImpl{groupRepo: repo}

	// Invalid value rejected on create.
	_, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
		Name: "bad-cat", Platform: PlatformOpenAI, DisplayCategory: "audio", RateMultiplier: 1,
	})
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
	require.Equal(t, "INVALID_DISPLAY_CATEGORY", infraerrors.Reason(err))

	// Valid value persisted & normalized on create.
	created, err := svc.CreateGroup(context.Background(), &CreateGroupInput{
		Name: "img-group", Platform: PlatformGemini, DisplayCategory: " IMAGE ", RateMultiplier: 1,
	})
	require.NoError(t, err)
	require.Equal(t, GroupDisplayCategoryImage, created.DisplayCategory)
	require.Equal(t, GroupDisplayCategoryImage, repo.created.DisplayCategory)

	// Update to video, reject invalid, and reset back to default ("").
	repo.getByID = &Group{ID: created.ID, Name: created.Name, Platform: created.Platform, DisplayCategory: GroupDisplayCategoryImage, RateMultiplier: 1, Status: StatusActive}
	invalid := "invalid"
	_, err = svc.UpdateGroup(context.Background(), created.ID, &UpdateGroupInput{DisplayCategory: &invalid})
	require.Error(t, err)
	require.Equal(t, "INVALID_DISPLAY_CATEGORY", infraerrors.Reason(err))

	video := "video"
	updated, err := svc.UpdateGroup(context.Background(), created.ID, &UpdateGroupInput{DisplayCategory: &video})
	require.NoError(t, err)
	require.Equal(t, GroupDisplayCategoryVideo, updated.DisplayCategory)

	empty := ""
	reset, err := svc.UpdateGroup(context.Background(), created.ID, &UpdateGroupInput{DisplayCategory: &empty})
	require.NoError(t, err)
	require.Equal(t, GroupDisplayCategoryDefault, reset.DisplayCategory)
}
