//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetGroupAccountModels_PrefersConcreteMappingAndExcludesDefaultsAndWildcards(t *testing.T) {
	subsiteA := int64(7)
	subsiteB := int64(8)
	accountRepo := &accountRepoStubForCompositeModelsList{
		accounts: []Account{
			{
				ID:        1,
				Platform:  PlatformOpenAI,
				Status:    StatusActive,
				SubsiteID: &subsiteA,
				Credentials: map[string]any{
					"model_mapping": map[string]any{
						"gpt-mapped-b": "gpt-upstream-b",
						"gpt-mapped-a": "gpt-upstream-a",
						"gpt-*":        "gpt-wildcard",
					},
				},
				Extra: map[string]any{
					UpstreamModelMetadataExtraKey: map[string]any{
						"models": map[string]any{
							"gpt-mapped-a":           map[string]any{"id": "gpt-mapped-a"},
							"gpt-unselected-in-meta": map[string]any{"id": "gpt-unselected-in-meta"},
						},
					},
				},
			},
			{
				ID:        2,
				Platform:  PlatformOpenAI,
				Status:    StatusActive,
				SubsiteID: &subsiteA,
				// No concrete model_mapping keys -> falls back to upstream snapshot keys.
				Credentials: map[string]any{
					"model_mapping": map[string]any{
						"gpt-wild-*": "wildcard-only",
					},
				},
				Extra: map[string]any{
					UpstreamModelMetadataExtraKey: map[string]any{
						"models": map[string]any{
							"gpt-snapshot-only": map[string]any{"id": "gpt-snapshot-only"},
							"bad-*":             map[string]any{"id": "bad-*"},
							"GPT-MAPPED-A":      map[string]any{"id": "GPT-MAPPED-A"},
						},
					},
				},
			},
			{
				// Inactive account must be excluded.
				ID:        3,
				Platform:  PlatformOpenAI,
				Status:    StatusDisabled,
				SubsiteID: &subsiteA,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-disabled": "gpt-disabled"},
				},
			},
			{
				// Cross-tenant account must be excluded.
				ID:        4,
				Platform:  PlatformOpenAI,
				Status:    StatusActive,
				SubsiteID: &subsiteB,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-other-tenant": "gpt-other-tenant"},
				},
			},
			{
				// Mismatched platform must be excluded.
				ID:        5,
				Platform:  PlatformGemini,
				Status:    StatusActive,
				SubsiteID: &subsiteA,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gemini-wrong-platform": "gemini-wrong-platform"},
				},
			},
		},
	}
	groupRepo := &groupRepoStubForAdmin{
		getByIDByID: map[int64]*Group{
			42: {ID: 42, Platform: PlatformOpenAI, SubsiteID: &subsiteA},
		},
	}
	svc := &adminServiceImpl{accountRepo: accountRepo, groupRepo: groupRepo}

	models, err := svc.GetGroupAccountModels(context.Background(), 42, PlatformOpenAI)
	require.NoError(t, err)
	require.Equal(t, []string{"gpt-mapped-a", "gpt-mapped-b", "gpt-snapshot-only"}, models)
}

func TestGetGroupAccountModels_CompositeAndZeroID(t *testing.T) {
	accountRepo := &accountRepoStubForCompositeModelsList{
		accounts: []Account{
			{
				ID:       1,
				Platform: PlatformOpenAI,
				Status:   StatusActive,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gpt-custom": "gpt-5"},
				},
			},
			{
				ID:       2,
				Platform: PlatformGemini,
				Status:   StatusActive,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"gemini-custom": "gemini-2.5-flash"},
				},
			},
			{
				ID:       3,
				Platform: PlatformKimi,
				Status:   StatusActive,
				Credentials: map[string]any{
					"model_mapping": map[string]any{"kimi-custom": "kimi-k2"},
				},
			},
		},
	}
	groupRepo := &groupRepoStubForAdmin{
		getByIDByID: map[int64]*Group{
			99: {ID: 99, Platform: PlatformComposite},
		},
	}
	svc := &adminServiceImpl{accountRepo: accountRepo, groupRepo: groupRepo}

	// id=0 returns empty non-nil slice with zero static defaults.
	zeroModels, err := svc.GetGroupAccountModels(context.Background(), 0, PlatformOpenAI)
	require.NoError(t, err)
	require.NotNil(t, zeroModels)
	require.Empty(t, zeroModels)

	compositeModels, err := svc.GetGroupAccountModels(context.Background(), 99, PlatformComposite)
	require.NoError(t, err)
	// No hardcoded platform defaults such as gpt-5.5 or gemini-2.5-flash.
	require.Equal(t, []string{"gemini-custom", "gpt-custom", "kimi-custom"}, compositeModels)
}
