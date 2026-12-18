package service

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestImageBilling15KAndResolutionParsing(t *testing.T) {
	tier, ok := ClassifyImageBillingTier("1.5K")
	require.True(t, ok)
	require.Equal(t, ImageBillingSize15K, tier)

	tier, ok = ClassifyImageBillingTier("1.5k")
	require.True(t, ok)
	require.Equal(t, ImageBillingSize15K, tier)

	// Output pixel size in 1.5K band (1025..1600) preserves 1.5K when requested explicitly.
	res := ResolveImageBillingSize("1.5K", []string{"1536x1536"})
	require.Equal(t, ImageBillingSize15K, res.BillingSize)
	require.Equal(t, ImageSizeSourceOutput, res.Source)

	// If upstream actually returned 2048x2048 despite 1.5K input, charge 2K.
	res2k := ResolveImageBillingSize("1.5K", []string{"2048x2048"})
	require.Equal(t, ImageBillingSize2K, res2k.BillingSize)

	// Non-1.5K input with 1536x1024 output stays 2K (preserving GPT Image behavior).
	resLegacy := ResolveImageBillingSize("auto", []string{"1536x1024"})
	require.Equal(t, ImageBillingSize2K, resLegacy.BillingSize)

	// Empty output sizes (e.g. response_format=url without size metadata) uses input 1.5K.
	resURL := ResolveImageBillingSize("1.5K", nil)
	require.Equal(t, ImageBillingSize15K, resURL.BillingSize)
	require.Equal(t, ImageSizeSourceInput, resURL.Source)
}

func TestParseOpenAIImagesRequest_ResolutionAndCount(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &OpenAIGatewayService{
		cfg: &config.Config{
			Gateway: config.GatewayConfig{
				OpenAIImagesExtraModelPrefixes: []string{"denebola-", "achernar-"},
			},
		},
	}

	// JSON with size="16:9" and resolution="4K" + count=3
	body := []byte(`{"model":"achernar-seedream-5.5","prompt":"cat","size":"16:9","resolution":"4K","count":3}`)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")

	parsed, err := svc.ParseOpenAIImagesRequest(c, body)
	require.NoError(t, err)
	require.Equal(t, 3, parsed.N)
	require.Equal(t, "4K", parsed.Resolution)
	require.Equal(t, ImageBillingSize4K, parsed.SizeTier)
	require.Equal(t, "4K", parsed.EffectiveBillingSizeInput())

	// JSON with resolution="1.5K"
	body15 := []byte(`{"model":"denebola-seedream-5-5","prompt":"dog","size":"16:9","resolution":"1.5K"}`)
	c2, _ := gin.CreateTestContext(httptest.NewRecorder())
	c2.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(body15))
	c2.Request.Header.Set("Content-Type", "application/json")

	parsed15, err := svc.ParseOpenAIImagesRequest(c2, body15)
	require.NoError(t, err)
	require.Equal(t, ImageBillingSize15K, parsed15.SizeTier)
	require.Equal(t, "1.5K", parsed15.EffectiveBillingSizeInput())

	// Multipart with resolution="1K" and count="2" (and explicit n overrides count)
	var mbuf bytes.Buffer
	mw := multipart.NewWriter(&mbuf)
	require.NoError(t, mw.WriteField("model", "denebola-seedream-5-5"))
	require.NoError(t, mw.WriteField("prompt", "bird"))
	require.NoError(t, mw.WriteField("size", "1:1"))
	require.NoError(t, mw.WriteField("resolution", "1K"))
	require.NoError(t, mw.WriteField("count", "2"))
	require.NoError(t, mw.Close())

	c3, _ := gin.CreateTestContext(httptest.NewRecorder())
	c3.Request = httptest.NewRequest(http.MethodPost, "/v1/images/generations", bytes.NewReader(mbuf.Bytes()))
	c3.Request.Header.Set("Content-Type", mw.FormDataContentType())
	parsedMP, err := svc.ParseOpenAIImagesRequest(c3, mbuf.Bytes())
	require.NoError(t, err)
	require.Equal(t, 2, parsedMP.N)
	require.Equal(t, ImageBillingSize1K, parsedMP.SizeTier)
}

func TestCalculateOpenAIImageCost_15KAndMidjourneyPerRequest(t *testing.T) {
	p1k := 0.06
	p15k := 0.07
	p2k := 0.10
	mjPrice := 0.16
	gid := int64(801)
	group := &Group{
		ID:             gid,
		Platform:       PlatformOpenAI,
		RateMultiplier: 1.0,
		ModelPricing: []ChannelModelPricing{
			{
				Platform:        PlatformOpenAI,
				Models:          []string{"denebola-seedream-5-5"},
				BillingMode:     BillingModeImage,
				PerRequestPrice: &p2k,
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &p1k},
					{TierLabel: "1.5K", PerRequestPrice: &p15k},
					{TierLabel: "2K", PerRequestPrice: &p2k},
				},
			},
			{
				Platform:        PlatformOpenAI,
				Models:          []string{"castor-midjourney-v7"},
				BillingMode:     BillingModePerRequest,
				PerRequestPrice: &mjPrice,
				Intervals: []PricingInterval{
					{TierLabel: "1K", PerRequestPrice: &mjPrice},
				},
			},
		},
	}
	apiKey := &APIKey{ID: 1, UserID: 1, GroupID: &gid, Group: group}
	bs := &BillingService{}
	svc := &OpenAIGatewayService{
		billingService: bs,
		resolver:       NewModelPricingResolver(nil, bs),
	}

	// denebola-seedream-5-5: 1K=0.06, 1.5K=0.07, 2K=0.10, multiplied by imageCount
	c1k := svc.calculateOpenAIImageCost(context.Background(), "denebola-seedream-5-5", apiKey, &OpenAIForwardResult{ImageSize: "1K", ImageCount: 1}, 1.0)
	require.InDelta(t, 0.06, c1k.ActualCost, 1e-9)

	c15k := svc.calculateOpenAIImageCost(context.Background(), "denebola-seedream-5-5", apiKey, &OpenAIForwardResult{ImageSize: "1.5K", ImageCount: 2}, 1.0)
	require.InDelta(t, 0.14, c15k.ActualCost, 1e-9)

	c2k := svc.calculateOpenAIImageCost(context.Background(), "denebola-seedream-5-5", apiKey, &OpenAIForwardResult{ImageSize: "2K", ImageCount: 1}, 1.0)
	require.InDelta(t, 0.10, c2k.ActualCost, 1e-9)

	// castor-midjourney-v7: returns 4 candidate images, billed once per request at 0.16 (NOT 0.64)
	cMJ := svc.calculateOpenAIImageCost(context.Background(), "castor-midjourney-v7", apiKey, &OpenAIForwardResult{ImageSize: "1K", ImageCount: 4}, 1.0)
	require.InDelta(t, 0.16, cMJ.ActualCost, 1e-9)
}

func TestCalculateSeedAudioCost_AllModes(t *testing.T) {
	step15 := 0.08
	step10 := 0.06
	dub := 0.18
	trans := 0.30
	sep := 0.12

	card15 := &ChannelAudioPricing{
		StepCharacters:            800,
		StepPrice:                 &step15,
		DubbingPricePerMinute:     &dub,
		TranslationPricePerMinute: &trans,
		SeparationPricePerMinute:  &sep,
	}
	card10 := &ChannelAudioPricing{
		StepCharacters:            800,
		StepPrice:                 &step10,
		DubbingPricePerMinute:     &dub,
		TranslationPricePerMinute: &trans,
		SeparationPricePerMinute:  &sep,
	}
	require.NoError(t, ValidateChannelAudioPricing(card15))
	require.NoError(t, ValidateChannelAudioPricing(card10))

	// Rolling 800-char ceiling for Seed Audio 1.5
	for _, tc := range []struct {
		chars int
		want  float64
	}{
		{1, 0.08},
		{100, 0.08},
		{800, 0.08},
		{801, 0.16},
		{1600, 0.16},
		{1601, 0.24},
		{3200, 0.32},
		{3201, 0.40},
	} {
		got, err := CalculateSeedAudioCost(card15, SeedAudioModeAudioGeneration, tc.chars, 0, 0)
		require.NoError(t, err)
		require.InDelta(t, tc.want, got, 1e-9, "chars=%d", tc.chars)
	}

	// Rolling 800-char ceiling for Seed Audio 1.0
	got10, err := CalculateSeedAudioCost(card10, "text-to-audio", 801, 0, 0)
	require.NoError(t, err)
	require.InDelta(t, 0.12, got10, 1e-9)

	// video_dubbing: ceil(durationMs / 60000) * 0.18
	gotDub1, err := CalculateSeedAudioCost(card15, SeedAudioModeVideoDubbing, 0, 60000, 0)
	require.NoError(t, err)
	require.InDelta(t, 0.18, gotDub1, 1e-9)

	gotDub2, err := CalculateSeedAudioCost(card15, SeedAudioModeVideoDubbing, 0, 60001, 0)
	require.NoError(t, err)
	require.InDelta(t, 0.36, gotDub2, 1e-9)

	// fail-closed when duration is unknown
	_, err = CalculateSeedAudioCost(card15, SeedAudioModeVideoDubbing, 0, 0, 0)
	require.Error(t, err)

	// video_translation_dubbing: ceil(durationMs / 60000) * targetLangs * 0.30
	gotTrans, err := CalculateSeedAudioCost(card15, SeedAudioModeVideoTranslationDubbing, 0, 60001, 2)
	require.NoError(t, err)
	require.InDelta(t, 1.20, gotTrans, 1e-9)

	_, err = CalculateSeedAudioCost(card15, SeedAudioModeVideoTranslationDubbing, 0, 60001, 0)
	require.Error(t, err)
	_, err = CalculateSeedAudioCost(card15, SeedAudioModeVideoTranslationDubbing, 0, 60001, 5)
	require.Error(t, err)

	// audio_separation: ceil(durationMs / 60000) * 0.12
	gotSep, err := CalculateSeedAudioCost(card15, SeedAudioModeAudioSeparation, 0, 90000, 0)
	require.NoError(t, err)
	require.InDelta(t, 0.24, gotSep, 1e-9)

	_, err = CalculateSeedAudioCost(card15, SeedAudioModeAudioSeparation, 0, 0, 0)
	require.Error(t, err)

	// unknown mode rejected
	_, err = CalculateSeedAudioCost(card15, "unknown_mode", 100, 60000, 1)
	require.Error(t, err)
}

func TestParseSeedAudioRequestsAndSanitize(t *testing.T) {
	// OpenAI /v1/audio/speech parser
	speechBody := []byte(`{"model":"seed-audio-1.5","input":"你好世界","response_format":"opus","speed":1.25,"sample_rate":44100}`)
	req, err := ParseSeedAudioSpeechRequest(speechBody)
	require.NoError(t, err)
	require.Equal(t, "seed-audio-1.5", req.Model)
	require.Equal(t, 4, req.CharCount)
	require.Equal(t, "ogg_opus", req.Format)
	require.NotNil(t, req.SpeechRate)
	require.Equal(t, 25, *req.SpeechRate)

	// 801 Chinese runes
	longInput := strings.Repeat("测", 801)
	reqLong, err := ParseSeedAudioSpeechRequest([]byte(`{"model":"seed-audio-1.0","input":"` + longInput + `"}`))
	require.NoError(t, err)
	require.Equal(t, 801, reqLong.CharCount)

	// Async task parser
	taskInfo, err := ParseSeedAudioTaskCreateRequest([]byte(`{"model":"seed-audio-1.5","mode":"video_translation_dubbing","prompt":"","parameters":{"targetLanguages":["en","ja"]}}`))
	require.NoError(t, err)
	require.Equal(t, SeedAudioModeVideoTranslationDubbing, taskInfo.Mode)
	require.Equal(t, 2, taskInfo.TargetLanguageCount)

	// Sanitize strips upstream credits and rewrites echo- model name back to public name
	raw := []byte(`{"id":"tsk_1","model":"echo-seed-audio-1.5","status":"success","credits":{"charged":4,"refunded":0},"outputs":[{"type":"audio","url":"https://cdn.example.com/a.mp3"}]}`)
	sanitized := sanitizeSeedAudioTaskBody(raw, "seed-audio-1.5")
	require.False(t, gjson.GetBytes(sanitized, "credits").Exists())
	require.Equal(t, "seed-audio-1.5", gjson.GetBytes(sanitized, "model").String())
}
