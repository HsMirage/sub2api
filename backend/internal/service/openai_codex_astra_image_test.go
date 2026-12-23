package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildCodexModelsManifestForGroupCorrectsOfficialAstraStaleModalities(t *testing.T) {
	t.Parallel()

	const groupID int64 = 780
	account := Account{
		ID:          1,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			"gpt-6-astra": {ID: "gpt-6-astra", InputModalities: []string{"text"}},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformOpenAI},
		"",
		[]string{"gpt-6-astra"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text", "image"}, models[0]["input_modalities"])
}

func TestBuildCodexModelsManifestForGroupPreservesCompatibleAstraTextOnlyMetadata(t *testing.T) {
	t.Parallel()

	const groupID int64 = 781
	account := Account{
		ID:          2,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://relay.example.test/v1"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			"gpt-6-astra": {ID: "gpt-6-astra", InputModalities: []string{"text"}},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformOpenAI},
		"",
		[]string{"gpt-6-astra"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text"}, models[0]["input_modalities"])
}

func TestBuildCodexModelsManifestForGroupPreservesAstraAudioModality(t *testing.T) {
	t.Parallel()

	const groupID int64 = 782
	account := Account{
		ID:          3,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key-must-not-leak", "base_url": "https://relay.example.test/v1"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {ID: "gpt-6.3-astra", InputModalities: []string{"text", "image", "audio"}},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformOpenAI},
		"",
		[]string{"gpt-6.3-astra"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text", "image", "audio"}, models[0]["input_modalities"])
}

func TestBuildCodexModelsManifestForGroupAnthropicAudioOnlyAstraFailsClosedToText(t *testing.T) {
	t.Parallel()

	const groupID int64 = 783
	account := Account{
		ID:          5,
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key-must-not-leak"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {ID: "gpt-6.3-astra", InputModalities: []string{"audio"}},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformAnthropic},
		"",
		[]string{"gpt-6.3-astra"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text"}, models[0]["input_modalities"])
}

func TestCompleteAPIKeyCodexModelsManifestPreservesOfficialAstraAudioModality(t *testing.T) {
	t.Parallel()

	account := &Account{
		ID:          4,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key-must-not-leak"},
	}

	raw := []byte(`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image","audio"]}]}`)
	completed, err := completeAPIKeyCodexModelsManifestMetadata(raw, true, account)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, completed)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text", "image", "audio"}, models[0]["input_modalities"])

	stale := []byte(`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text"]}]}`)
	repaired, err := completeAPIKeyCodexModelsManifestMetadata(stale, true, account)
	require.NoError(t, err)
	repairedModels := decodeCodexManifestModels(t, repaired)
	require.Len(t, repairedModels, 1)
	require.Equal(t, []any{"text", "image"}, repairedModels[0]["input_modalities"])
}

func TestBuildCodexModelsManifestForGroupAnthropicMissingMetadataFailsClosedWhilePreservingClaudeImageUpgrade(t *testing.T) {
	t.Parallel()

	const groupID int64 = 784
	accWithMeta := Account{
		ID:          11,
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
	}
	accWithMeta.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Models: map[string]UpstreamModelMetadata{
			"deepseek-v4-pro": {ID: "deepseek-v4-pro", InputModalities: []string{"text", "image", "audio"}},
		},
	})
	accMissingMeta := Account{
		ID:          12,
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key"},
	}

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {accWithMeta, accMissingMeta}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformAnthropic},
		"",
		[]string{"deepseek-v4-pro", "claude-sonnet-4-5"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 2)
	bySlug := map[string]map[string]any{}
	for _, m := range models {
		slug, _ := m["slug"].(string)
		bySlug[slug] = m
	}
	require.Equal(t, []any{"text"}, bySlug["deepseek-v4-pro"]["input_modalities"],
		"Anthropic non-Claude model with missingMetadata must fail closed to text-only instead of leaking builtin image/audio modalities")
	require.Equal(t, []any{"text", "image"}, bySlug["claude-sonnet-4-5"]["input_modalities"],
		"Anthropic Claude model with missingMetadata must still preserve imageInputModels upgrade")
}

func TestBuildCodexModelsManifestForGroupRestoresGPT63AstraAudioFromStaleModelsDevSnapshot(t *testing.T) {
	t.Parallel()

	const groupID int64 = 785
	account := Account{
		ID:          13,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example.test/v1"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: ModelMetadataSourceModelsDev,
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {ID: "gpt-6.3-astra", InputModalities: []string{"text", "image"}},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformOpenAI},
		"",
		[]string{"gpt-6.3-astra"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text", "image", "audio"}, models[0]["input_modalities"])
}

func TestBuildCodexModelsManifestForGroupPreservesExplicitUpstreamGPT63AstraModalities(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		groupID    int64
		modalities []string
		want       []any
	}{
		{
			name:       "text_and_image",
			groupID:    786,
			modalities: []string{"text", "image"},
			want:       []any{"text", "image"},
		},
		{
			name:       "text_only",
			groupID:    787,
			modalities: []string{"text"},
			want:       []any{"text"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			account := Account{
				ID:          tc.groupID,
				Platform:    PlatformOpenAI,
				Type:        AccountTypeAPIKey,
				Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example.test/v1"},
			}
			account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
				Source: "upstream",
				Models: map[string]UpstreamModelMetadata{
					"gpt-6.3-astra": {ID: "gpt-6.3-astra", InputModalities: tc.modalities},
				},
			})

			svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
				byGroup: map[int64][]Account{tc.groupID: {account}},
			}}

			body, err := svc.BuildCodexModelsManifestForGroup(
				context.Background(),
				&Group{ID: tc.groupID, Platform: PlatformOpenAI},
				"",
				[]string{"gpt-6.3-astra"},
			)
			require.NoError(t, err)
			models := decodeCodexManifestModels(t, body)
			require.Len(t, models, 1)
			require.Equal(t, tc.want, models[0]["input_modalities"])
		})
	}
}

func TestBuildCodexModelsManifestForGroupAnthropicModelsDevGPT63AstraExcludesAudio(t *testing.T) {
	t.Parallel()

	const groupID int64 = 788
	account := Account{
		ID:          14,
		Platform:    PlatformAnthropic,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example.test/v1"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: ModelMetadataSourceModelsDev,
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {ID: "gpt-6.3-astra", InputModalities: []string{"text", "image"}},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	body, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformAnthropic},
		"",
		[]string{"gpt-6.3-astra"},
	)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, body)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text", "image"}, models[0]["input_modalities"])
}

func TestApplySyncedAPIKeyCodexModelMetadataRestoresGPT63AstraAudioFromModelsDev(t *testing.T) {
	t.Parallel()

	account := &Account{
		ID:          15,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example.test/v1"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: ModelMetadataSourceModelsDev,
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {ID: "gpt-6.3-astra", InputModalities: []string{"text", "image"}},
		},
	})

	raw := []byte(`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image"]}]}`)
	updated, err := applySyncedAPIKeyCodexModelMetadata(raw, account, true)
	require.NoError(t, err)
	models := decodeCodexManifestModels(t, updated)
	require.Len(t, models, 1)
	require.Equal(t, []any{"text", "image", "audio"}, models[0]["input_modalities"])
}

func TestResolveModelMetadataRestoresGPT63AstraAudioFromModelsDev(t *testing.T) {
	t.Parallel()

	model := modelsDevModel{
		ID:   "gpt-6.3-astra",
		Name: "GPT-6.3 Astra",
		Modalities: struct {
			Input  []string `json:"input"`
			Output []string `json:"output"`
		}{
			Input:  []string{"text", "image"},
			Output: []string{"text"},
		},
	}
	index := map[string][]modelsDevModelIndexEntry{
		"gpt-6.3-astra": {{ProviderID: "openai", Model: model}},
	}

	emptyPlatform := resolveModelMetadata(index, nil, "gpt-6.3-astra", "", nil)
	require.Equal(t, []string{"text", "image", "audio"}, emptyPlatform.InputModalities)

	openAI := resolveModelMetadata(index, nil, "gpt-6.3-astra", PlatformOpenAI, nil)
	require.Equal(t, []string{"text", "image", "audio"}, openAI.InputModalities)

	anthropic := resolveModelMetadata(index, nil, "gpt-6.3-astra", PlatformAnthropic, nil)
	require.Equal(t, []string{"text", "image"}, anthropic.InputModalities)
}

func TestRestoreGPT63AstraAudioFromModelsDevPreservesExtraModalities(t *testing.T) {
	t.Parallel()

	restored := restoreGPT63AstraAudioFromModelsDev(
		PlatformOpenAI,
		"gpt-6.3-astra",
		ModelMetadataSourceModelsDev,
		[]string{"text", "image", "pdf"},
	)
	require.Equal(t, []string{"text", "image", "pdf", "audio"}, restored)
}

func TestCodexManifestPreservesPerFieldUpstreamModalityOriginWhenSnapshotIsModelsDev(t *testing.T) {
	t.Parallel()

	const groupID int64 = 789
	account := Account{
		ID:          16,
		Platform:    PlatformOpenAI,
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "test-key", "base_url": "https://relay.example.test/v1"},
	}
	account.SetUpstreamModelMetadataSnapshot(UpstreamModelMetadataSnapshot{
		Source: ModelMetadataSourceModelsDev,
		Models: map[string]UpstreamModelMetadata{
			"gpt-6.3-astra": {
				ID:                    "gpt-6.3-astra",
				InputModalities:       []string{"text", "image"},
				InputModalitiesSource: "upstream",
			},
		},
	})

	svc := &GatewayService{accountRepo: codexModelsVisibilityAccountRepo{
		byGroup: map[int64][]Account{groupID: {account}},
	}}

	groupBody, err := svc.BuildCodexModelsManifestForGroup(
		context.Background(),
		&Group{ID: groupID, Platform: PlatformOpenAI},
		"",
		[]string{"gpt-6.3-astra"},
	)
	require.NoError(t, err)
	groupModels := decodeCodexManifestModels(t, groupBody)
	require.Len(t, groupModels, 1)
	require.Equal(t, []any{"text", "image"}, groupModels[0]["input_modalities"])

	raw := []byte(`{"models":[{"slug":"gpt-6.3-astra","input_modalities":["text","image"]}]}`)
	apiKeyBody, err := applySyncedAPIKeyCodexModelMetadata(raw, &account, true)
	require.NoError(t, err)
	apiKeyModels := decodeCodexManifestModels(t, apiKeyBody)
	require.Len(t, apiKeyModels, 1)
	require.Equal(t, []any{"text", "image"}, apiKeyModels[0]["input_modalities"])
}
