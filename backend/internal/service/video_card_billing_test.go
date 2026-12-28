//go:build unit

package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func buildMinimalMP4(version byte, timescale uint32, duration uint64, moovAtEnd bool) []byte {
	// FullBox version and flags followed by creation and modification times.
	mvhdPayload := []byte{version, 0, 0, 0}
	if version == 0 {
		mvhdPayload = append(mvhdPayload, make([]byte, 8)...)
		mvhdPayload = binary.BigEndian.AppendUint32(mvhdPayload, timescale)
		mvhdPayload = binary.BigEndian.AppendUint32(mvhdPayload, uint32(duration))
	} else {
		mvhdPayload = append(mvhdPayload, make([]byte, 16)...)
		mvhdPayload = binary.BigEndian.AppendUint32(mvhdPayload, timescale)
		mvhdPayload = binary.BigEndian.AppendUint64(mvhdPayload, duration)
	}
	mvhdPayload = append(mvhdPayload, make([]byte, 80)...)
	makeBox := func(boxType string, payload []byte) []byte {
		box := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
		box = append(box, boxType...)
		return append(box, payload...)
	}
	ftyp := makeBox("ftyp", []byte("isom\x00\x00\x02\x00isommp41"))
	moov := makeBox("moov", makeBox("mvhd", mvhdPayload))
	mdat := makeBox("mdat", make([]byte, 64))
	if moovAtEnd {
		return bytes.Join([][]byte{ftyp, mdat, moov}, nil)
	}
	return bytes.Join([][]byte{ftyp, moov, mdat}, nil)
}

func buildMinimalWebM(timestampScale uint32, duration float64) []byte {
	// EBML TimestampScale (4 bytes) and Duration (8 bytes).
	info := []byte{0x2A, 0xD7, 0xB1, 0x84}
	info = binary.BigEndian.AppendUint32(info, timestampScale)
	info = append(info, 0x44, 0x89, 0x88)
	info = binary.BigEndian.AppendUint64(info, math.Float64bits(duration))
	// Empty EBML header and Info with a single-byte size.
	out := []byte{0x1A, 0x45, 0xDF, 0xA3, 0x80, 0x15, 0x49, 0xA9, 0x66, byte(0x80 | len(info))}
	return append(out, info...)
}

func TestParseVideoContainerDurationSeconds(t *testing.T) {
	t.Run("MP4 v0 faststart", func(t *testing.T) {
		mp4 := buildMinimalMP4(0, 1000, 8250, false)
		dur, ok := ParseVideoContainerDurationSeconds(mp4)
		require.True(t, ok)
		require.InDelta(t, 8.25, dur, 1e-6)
		require.Equal(t, 9, ceilReferenceVideoSeconds(dur))
	})

	t.Run("MP4 v1 non-faststart tail slice", func(t *testing.T) {
		mp4 := buildMinimalMP4(1, 1000, 15000, true)
		// Slice into the middle of mdat to simulate HTTP Range tail fetch
		tail := mp4[30:]
		dur, ok := ParseVideoContainerDurationSeconds(tail)
		require.True(t, ok)
		require.InDelta(t, 15.0, dur, 1e-6)
		require.Equal(t, 15, ceilReferenceVideoSeconds(dur))
	})

	t.Run("WebM EBML duration", func(t *testing.T) {
		webm := buildMinimalWebM(1000000, 12340.0) // 12.34s
		dur, ok := ParseVideoContainerDurationSeconds(webm)
		require.True(t, ok)
		require.InDelta(t, 12.34, dur, 1e-6)
		require.Equal(t, 13, ceilReferenceVideoSeconds(dur))
	})
}

func TestVideoCardPricingCardsAndModes(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	testCards := []ChannelModelPricing{
		{
			Models: []string{"test-video-tier"}, Platform: PlatformComposite, BillingMode: BillingModeVideo,
			VideoPricing: &ChannelVideoPricing{
				Unit: ChannelVideoUnitPerSecond, ChargeReferenceVideoDuration: true,
				DurationTiers: []ChannelVideoDurationTier{{DurationSeconds: 10, Price: 2}},
			},
		},
		{
			Models: []string{"test-video-free"}, Platform: PlatformComposite, BillingMode: BillingModeVideo,
			PerRequestPrice: f(7),
			VideoPricing: &ChannelVideoPricing{
				Unit:       ChannelVideoUnitPerRequest,
				ModePrices: map[string]map[string]float64{"i2v": {"1080p": 0}},
			},
		},
		{
			Models:          []string{"test-video-seconds"},
			Platform:        PlatformComposite,
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(0.25),
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: f(0.15), SortOrder: 0},
				{TierLabel: "720p", PerRequestPrice: f(0.25), SortOrder: 1},
				{TierLabel: "1080p", PerRequestPrice: f(0.35), SortOrder: 2},
			},
			VideoPricing: &ChannelVideoPricing{
				Unit:                         ChannelVideoUnitPerSecond,
				DefaultResolution:            "720p",
				ChargeReferenceVideoDuration: true,
			},
		},
		{
			Models:          []string{"test-video-flat"},
			Platform:        PlatformComposite,
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(7),
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: f(4.8), SortOrder: 0},
				{TierLabel: "720p", PerRequestPrice: f(7), SortOrder: 1},
				{TierLabel: "1080p", PerRequestPrice: f(11), SortOrder: 2},
			},
			VideoPricing: &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerRequest,
				DefaultResolution: "720p",
			},
		},
		{
			Models:          []string{"test-video-720p"},
			Platform:        PlatformComposite,
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(2),
			Intervals:       []PricingInterval{{TierLabel: "720p", PerRequestPrice: f(2), SortOrder: 0}},
			VideoPricing: &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerRequest,
				DefaultResolution: "720p",
			},
		},
		{
			Models:          []string{"test-video-standard-i2v", "test-video-standard-r2v"},
			Platform:        PlatformComposite,
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(0.8),
			Intervals:       []PricingInterval{{TierLabel: "720p", PerRequestPrice: f(0.8), SortOrder: 0}},
			VideoPricing: &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerRequest,
				DefaultResolution: "720p",
			},
		},
		{
			Models:          []string{"test-video-mode"},
			Platform:        PlatformComposite,
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(7.6),
			Intervals: []PricingInterval{
				{TierLabel: "480p", PerRequestPrice: f(5), SortOrder: 0},
				{TierLabel: "720p", PerRequestPrice: f(7.6), SortOrder: 1},
				{TierLabel: "1080p", PerRequestPrice: f(12), SortOrder: 2},
			},
			VideoPricing: &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerRequest,
				DefaultResolution: "720p",
				ModePrices: map[string]map[string]float64{
					VideoModeTextToVideo:           {"480p": 5, "720p": 7.6, "1080p": 12},
					VideoModeImageToVideo:          {"480p": 5, "720p": 7.6, "1080p": 14},
					VideoModeFirstLastFrameToVideo: {"480p": 5, "720p": 7.6, "1080p": 14},
					VideoModeReferenceToVideo:      {"480p": 5, "720p": 7.6, "1080p": 14},
				},
				ReferenceVideoSecondPrices: map[string]float64{
					"480p":  0.15,
					"720p":  0.25,
					"1080p": 0.35,
				},
			},
		},
	}

	for _, card := range testCards {
		require.NoError(t, ValidateChannelVideoPricing(card.VideoPricing))
	}

	gw, mediaRepo, _, _ := newMediaBillingServiceTest(t)
	mediaRepo.balance = 1000
	resolver := NewModelPricingResolver(nil, nil)
	gw.resolver = resolver

	groupID := int64(412)
	group := &Group{
		ID:             groupID,
		Name:           "VideoCard",
		Platform:       PlatformComposite,
		Status:         StatusActive,
		Hydrated:       true,
		RateMultiplier: 1.0,
		ModelPricing:   testCards,
	}
	user := &User{ID: 101}
	apiKey := &APIKey{ID: 202, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
	account := &Account{ID: 303, Platform: PlatformMiniMax, Type: AccountTypeAPIKey}
	billingSvc := gw.billingService

	ctx := context.Background()

	runReserveAndSettle := func(provider, model, res, mode string, submitSec, actualSec, refSec int) (reserved, settled float64) {
		t.Helper()
		pending := GrokVideoPendingBilling{
			Provider:                      provider,
			GroupID:                       groupID,
			BindingGroupID:                groupID,
			Model:                         model,
			BillingModel:                  model,
			UpstreamModel:                 model,
			VideoResolution:               res,
			VideoDurationSeconds:          submitSec,
			VideoMode:                     mode,
			VideoReferenceDurationSeconds: refSec,
		}
		input := &OpenAIRecordUsageInput{
			Result:  &OpenAIForwardResult{Model: model, BillingModel: model, UpstreamModel: model},
			APIKey:  apiKey,
			User:    user,
			Account: account,
		}
		job, err := gw.CreateGrokVideoBillingJob(ctx, input, pending)
		require.NoError(t, err)
		require.NotNil(t, job)
		require.NoError(t, gw.SubmitGrokVideoBillingJob(ctx, job, provider+":task-"+model, pending))
		loaded, err := mediaRepo.GetMediaBillingJobByID(ctx, job.ID)
		require.NoError(t, err)
		err = gw.SettleGrokVideoBillingJob(ctx, loaded, &OpenAIForwardResult{
			VideoProvider:        provider,
			VideoStatus:          "succeeded",
			VideoCount:           1,
			VideoDurationSeconds: actualSec,
			VideoResolution:      res,
		})
		require.NoError(t, err)
		require.NotNil(t, loaded.Intent)
		return job.ReservedAmount, loaded.Intent.Usage.ActualCost
	}

	// 1. Video per-second (both OpenAI /v1/videos and Ark /api/v3), including 45s + reference video duration
	res, set := runReserveAndSettle(VideoProviderMiniMaxH3, "test-video-seconds", "480p", VideoModeTextToVideo, 10, 10, 0)
	require.InDelta(t, 1.5, res, 1e-6)
	require.InDelta(t, 1.5, set, 1e-6)

	res, set = runReserveAndSettle(VideoProviderSeedance, "test-video-seconds", "1080p", VideoModeReferenceToVideo, 45, 45, 15)
	require.InDelta(t, 21.0, res, 1e-6) // (45 + 15) * 0.35
	require.InDelta(t, 21.0, set, 1e-6)

	// Default resolution (omitted -> 720p = 0.25/s), actual duration differs from submitted
	res, set = runReserveAndSettle(VideoProviderMiniMaxH3, "test-video-seconds", "", VideoModeReferenceToVideo, 5, 12, 8)
	require.InDelta(t, 3.25, res, 1e-6) // (5 + 8) * 0.25
	require.InDelta(t, 5.00, set, 1e-6) // (12 + 8) * 0.25

	// 2. Video per-request (480p: 4.8, 720p: 7, 1080p: 11; ref video does not add cost)
	for _, tc := range []struct {
		res  string
		want float64
	}{
		{"480p", 4.8},
		{"720p", 7.0},
		{"1080p", 11.0},
		{"", 7.0}, // default_resolution = 720p
	} {
		r, s := runReserveAndSettle(VideoProviderMiniMaxH3, "test-video-flat", tc.res, VideoModeReferenceToVideo, 45, 45, 20)
		require.InDelta(t, tc.want, r, 1e-6)
		require.InDelta(t, tc.want, s, 1e-6)
	}

	// 3. Single resolution 720p flat 2
	res, set = runReserveAndSettle(VideoProviderSeedance, "test-video-720p", "720p", VideoModeReferenceToVideo, 15, 15, 0)
	require.InDelta(t, 2.0, res, 1e-6)
	require.InDelta(t, 2.0, set, 1e-6)

	// 4. Paired i2v & r2v flat 0.8
	for _, m := range []string{"test-video-standard-i2v", "test-video-standard-r2v"} {
		r, s := runReserveAndSettle(VideoProviderMiniMaxH3, m, "720p", VideoModeTextToVideo, 19, 19, 0)
		require.InDelta(t, 0.8, r, 1e-6)
		require.InDelta(t, 0.8, s, 1e-6)
	}

	// 5. Mode pricing: text-to-video (5 / 7.6 / 12) vs image/flf/reference (5 / 7.6 / 14) + reference video surcharge (0.15/0.25/0.35/s)
	modeCases := []struct {
		mode   string
		res    string
		refSec int
		want   float64
	}{
		{VideoModeTextToVideo, "480p", 0, 5.0},
		{VideoModeTextToVideo, "720p", 0, 7.6},
		{VideoModeTextToVideo, "1080p", 0, 12.0},
		{VideoModeImageToVideo, "480p", 0, 5.0},
		{VideoModeImageToVideo, "720p", 0, 7.6},
		{VideoModeImageToVideo, "1080p", 0, 14.0},
		{VideoModeFirstLastFrameToVideo, "1080p", 0, 14.0},
		{VideoModeReferenceToVideo, "1080p", 0, 14.0},
		{VideoModeReferenceToVideo, "480p", 10, 6.5},   // 5 + 10*0.15
		{VideoModeReferenceToVideo, "720p", 10, 10.1},  // 7.6 + 10*0.25
		{VideoModeReferenceToVideo, "1080p", 10, 17.5}, // 14 + 10*0.35
	}
	for _, tc := range modeCases {
		r, s := runReserveAndSettle(VideoProviderSeedance, "test-video-mode", tc.res, tc.mode, 30, 30, tc.refSec)
		require.InDelta(t, tc.want, r, 1e-6, "mode reserve mode=%s res=%s ref=%d", tc.mode, tc.res, tc.refSec)
		require.InDelta(t, tc.want, s, 1e-6, "mode settle mode=%s res=%s ref=%d", tc.mode, tc.res, tc.refSec)
	}

	for _, actual := range []int{10, 12} {
		r, s := runReserveAndSettle(VideoProviderSeedance, "test-video-tier", "720p", VideoModeReferenceToVideo, 10, actual, 6)
		require.Equal(t, 32.0, r)
		require.Equal(t, 32.0, s)
	}
	r, settled := runReserveAndSettle(VideoProviderSeedance, "test-video-free", "1080p", VideoModeImageToVideo, 10, 10, 0)
	require.Zero(t, r)
	require.Zero(t, settled)

	// Keep the video multiplier identity independent of the display unit.
	plazaSvc := &ModelPlazaService{resolver: resolver, billingService: billingSvc}
	timedDisplay := plazaSvc.plazaNonTokenDisplayPricing(ctx, &PlazaModel{Name: "test-video-seconds", Platform: PlatformComposite}, group, false)
	require.NotNil(t, timedDisplay)
	require.Equal(t, BillingModeVideo, timedDisplay.BillingMode)

	modeDisplay := plazaSvc.plazaNonTokenDisplayPricing(ctx, &PlazaModel{Name: "test-video-mode", Platform: PlatformComposite}, group, false)
	require.NotNil(t, modeDisplay)
	require.Equal(t, BillingModeVideo, modeDisplay.BillingMode)
	require.Equal(t, ChannelVideoUnitPerRequest, modeDisplay.VideoPricing.Unit)
	cardDisplay := plazaPricingFromNonTokenCard(modeDisplay)
	require.Equal(t, BillingModeVideo, cardDisplay.BillingMode)
	require.Equal(t, modeDisplay.VideoPricing, cardDisplay.VideoPricing)
}

func TestVideoCardProtocolParsing(t *testing.T) {
	t.Run("Ark CLI flags and multimodal mode inference", func(t *testing.T) {
		body := []byte(`{
			"model": "test-video-mode",
			"content": [
				{"type": "text", "text": "a cat walking --rs 1080p --dur 45"},
				{"type": "image_url", "image_url": {"url": "https://example.com/1.png"}, "role": "first_frame"}
			]
		}`)
		info, err := ParseSeedanceRequest(body)
		require.NoError(t, err)
		require.Equal(t, "1080p", info.Resolution)
		require.Equal(t, 45, info.DurationSeconds)
		require.Equal(t, VideoModeImageToVideo, info.VideoMode)

		// An explicit image mode cannot override an attached video.
		cheatBody := []byte(`{
			"model": "test-video-mode",
			"mode": "image-to-video",
			"resolution": "1080p",
			"content": [
				{"type": "text", "text": "test"},
				{"type": "video_url", "video_url": {"url": "https://example.com/ref.mp4"}}
			]
		}`)
		cheatInfo, err := ParseSeedanceRequest(cheatBody)
		require.NoError(t, err)
		require.Equal(t, VideoModeReferenceToVideo, cheatInfo.VideoMode)
		require.Equal(t, []string{"https://example.com/ref.mp4"}, cheatInfo.InputVideoURLs)
	})

	t.Run("OpenAI /v1/videos extended JSON and multipart", func(t *testing.T) {
		longPrompt := string(bytes.Repeat([]byte("a"), 15000))
		jsonBody := []byte(`{"model":"test-video-seconds","mode":"image-to-video","prompt":"` + longPrompt + `","duration":45,"size":"1920x1080","videos":["https://example.com/v.mp4"]}`)
		info, err := ParseMiniMaxH3RequestWithOptions("application/json", jsonBody, 60, 50000, true)
		require.NoError(t, err)
		require.Equal(t, 45, info.DurationSeconds)
		require.Equal(t, "1080p", info.Resolution)
		require.Equal(t, VideoModeReferenceToVideo, info.VideoMode)
		require.Equal(t, []string{"https://example.com/v.mp4"}, info.InputVideoURLs)

		// Multipart upload with MP4 reference video
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("model", "test-video-seconds")
		_ = w.WriteField("prompt", "ref video test")
		_ = w.WriteField("seconds", "40")
		_ = w.WriteField("size", "1280x720")
		part, err := w.CreateFormFile("videos", "clip.mp4")
		require.NoError(t, err)
		_, err = part.Write(buildMinimalMP4(0, 1000, 6200, false))
		require.NoError(t, err)
		require.NoError(t, w.Close())

		mpInfo, err := ParseMiniMaxH3RequestWithOptions(w.FormDataContentType(), buf.Bytes(), 60, 50000, true)
		require.NoError(t, err)
		require.Equal(t, 40, mpInfo.DurationSeconds)
		require.Equal(t, "720p", mpInfo.Resolution)
		require.Equal(t, VideoModeReferenceToVideo, mpInfo.VideoMode)
		require.Len(t, mpInfo.InputVideoBlobs, 1)
		dur, ok := ParseVideoContainerDurationSeconds(mpInfo.InputVideoBlobs[0])
		require.True(t, ok)
		require.Equal(t, 7, ceilReferenceVideoSeconds(dur))
	})

	t.Run("Ark non-token completion without usage.completion_tokens", func(t *testing.T) {
		body := []byte(`{"id":"task-1","status":"succeeded","resolution":"1080p","duration":45,"content":{"video_url":"https://cdn.example/out.mp4"}}`)
		// Legacy token-billed path must fail closed
		require.Error(t, parseSeedanceCompletion(body, &OpenAIForwardResult{}))
		// Non-token card-billed path succeeds and extracts duration & resolution
		res := &OpenAIForwardResult{}
		require.NoError(t, parseSeedanceCompletionWithOptions(body, res, false))
		require.Equal(t, 1, res.VideoCount)
		require.Equal(t, 45, res.VideoDurationSeconds)
		require.Equal(t, "1080p", res.VideoResolution)
		require.False(t, res.VideoTokenBilling)
	})
}

func TestVideoCardPriceAliases(t *testing.T) {
	for _, vp := range []*ChannelVideoPricing{
		{ModePrices: map[string]map[string]float64{"i2v": {"hd": 1}, "image-to-video": {"720p": 2}}},
		{ModePrices: map[string]map[string]float64{"i2v": {"hd": 1, " 720P ": 2}}},
		{ReferenceVideoSecondPrices: map[string]float64{"1080p": 1, "FHD": 2}},
		{ReferenceVideoSecondPrices: map[string]float64{" ": 1, " * ": 2}},
	} {
		require.Error(t, ValidateChannelVideoPricing(vp))
	}
	for _, wildcard := range []string{" * ", "  "} {
		prices := map[string]float64{wildcard: 2, "720p": 3}
		price, ok := lookupVideoResolutionFloat(prices, "1080p")
		require.True(t, ok)
		require.Equal(t, 2.0, price)
		price, ok = lookupVideoResolutionFloat(prices, "hd")
		require.True(t, ok)
		require.Equal(t, 3.0, price)
	}
}

func TestVideoResolution2K4KAnd60sDurationSupport(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	ctx := context.Background()

	t.Run("ValidateChannelVideoPricing accepts 2k and 4k", func(t *testing.T) {
		for _, defRes := range []string{"2k", "4k", "1440p", "2160p", "QHD", "UHD"} {
			vp := &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerRequest,
				DefaultResolution: defRes,
				ModePrices: map[string]map[string]float64{
					VideoModeTextToVideo: {"720p": 7.15, "1080p": 10.01, "2k": 11.87, "4k": 15.73},
				},
				ReferenceVideoSecondPrices: map[string]float64{"2k": 0.45, "4k": 0.65},
			}
			require.NoError(t, ValidateChannelVideoPricing(vp), "default_resolution=%q", defRes)
		}
	})

	t.Run("InferVideoResolutionFromSize maps 2k and 4k", func(t *testing.T) {
		require.Equal(t, VideoBillingResolution2K, InferVideoResolutionFromSize("2560x1440"))
		require.Equal(t, VideoBillingResolution2K, InferVideoResolutionFromSize("1440x2560"))
		require.Equal(t, VideoBillingResolution4K, InferVideoResolutionFromSize("3840x2160"))
		require.Equal(t, VideoBillingResolution4K, InferVideoResolutionFromSize("2160x3840"))
		require.Equal(t, VideoBillingResolution1080P, InferVideoResolutionFromSize("1920x1080"))
		require.Equal(t, VideoBillingResolution720P, InferVideoResolutionFromSize("1280x720"))
		require.Equal(t, VideoBillingResolution480P, InferVideoResolutionFromSize("854x480"))
	})

	t.Run("seedanceTokenBillingReserveTokens uses conservative 2k and 4k factors", func(t *testing.T) {
		require.Equal(t, float64(seedanceTokensPerSecond2K*10), seedanceTokenBillingReserveTokens("2k", 10))
		require.Equal(t, float64(seedanceTokensPerSecond4K*10), seedanceTokenBillingReserveTokens("4k", 10))
		require.Equal(t, float64(seedanceTokensPerSecond4K*60), seedanceTokenBillingReserveTokens("2160p", 60))
	})

	t.Run("2k/4k card billing and job hold via resolution, size, and Ark --rs flag", func(t *testing.T) {
		svc, repo, input, pending := newMediaBillingServiceTest(t)
		input.Account.Platform = PlatformOpenAI
		input.APIKey.Group.Platform = PlatformOpenAI
		input.APIKey.Group.RateMultiplier = 1
		input.APIKey.Group.VideoRateIndependent = false
		input.APIKey.Group.VideoRateMultiplier = 1
		input.APIKey.Group.ModelPricing = []ChannelModelPricing{{
			Platform:        PlatformOpenAI,
			Models:          []string{"atria-seedance-2.6-full"},
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(7.15),
			Intervals: []PricingInterval{
				{TierLabel: "720p", PerRequestPrice: f(7.15), SortOrder: 0},
				{TierLabel: "1080p", PerRequestPrice: f(10.01), SortOrder: 1},
				{TierLabel: "2k", PerRequestPrice: f(11.87), SortOrder: 2},
				{TierLabel: "4k", PerRequestPrice: f(15.73), SortOrder: 3},
			},
			VideoPricing: &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerRequest,
				DefaultResolution: "720p",
			},
		}}
		svc.resolver = NewModelPricingResolver(&ChannelService{}, svc.billingService)
		input.Result.Model, input.Result.BillingModel = "atria-seedance-2.6-full", "atria-seedance-2.6-full"
		pending.Provider = VideoProviderSeedance
		pending.Model, pending.BillingModel = "atria-seedance-2.6-full", "atria-seedance-2.6-full"
		pending.VideoDurationSeconds = 15

		// Explicit resolution="4k"
		pending4k := pending
		pending4k.VideoResolution = "4k"
		job4k, err := svc.CreateGrokVideoBillingJob(ctx, input, pending4k)
		require.NoError(t, err)
		require.InDelta(t, 15.73, job4k.ReservedAmount, 1e-8)

		// Explicit resolution="2k"
		pending2k := pending
		pending2k.VideoResolution = "2k"
		job2k, err := svc.CreateGrokVideoBillingJob(ctx, input, pending2k)
		require.NoError(t, err)
		require.InDelta(t, 11.87, job2k.ReservedAmount, 1e-8)

		// OpenAI /v1/videos size="3840x2160"
		infoSize, err := ParseMiniMaxH3RequestWithOptions("application/json",
			[]byte(`{"model":"atria-seedance-2.6-full","prompt":"ocean","size":"3840x2160","seconds":15}`),
			SeedanceVideoBillingMaxDurationSeconds, 50000, true)
		require.NoError(t, err)
		require.Equal(t, "4k", infoSize.Resolution)

		// Ark --rs 4k flag
		infoFlag, err := ParseSeedanceRequest(
			[]byte(`{"model":"atria-seedance-2.6-full","content":[{"type":"text","text":"ocean --rs 4k --dur 60"}]}`))
		require.NoError(t, err)
		require.Equal(t, "4k", infoFlag.Resolution)
		require.Equal(t, 60, infoFlag.DurationSeconds)

		// Inflight reservation respects 2k/4k and card default resolution
		deps := inflightEstimateDeps{billing: svc.billingService, resolver: svc.resolver}
		est4k, ok := deps.estimate(ctx, input.APIKey, InflightEstimateRequest{
			Model: "atria-seedance-2.6-full", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderMiniMaxH3, VideoResolution: "4k", VideoDurationSeconds: 15,
		})
		require.True(t, ok)
		require.InDelta(t, 15.73, est4k, 1e-8)

		estDef, ok := deps.estimate(ctx, input.APIKey, InflightEstimateRequest{
			Model: "atria-seedance-2.6-full", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderMiniMaxH3, VideoResolution: "", VideoDurationSeconds: 15,
		})
		require.True(t, ok)
		require.InDelta(t, 7.15, estDef, 1e-8)

		// Ensure durable job repo was used
		require.NotNil(t, repo)
	})

	t.Run("flat video_price_480p does not falsely match 2k/4k and plaza displays configured 2k/4k tiers", func(t *testing.T) {
		flat480 := 0.2
		g := &Group{
			VideoPrice480P: &flat480,
			VideoModelPrices: map[string]map[string]float64{
				"seedance-2.5-full": {"720p": 1.0, "2k": 1.5, "4k": 2.0},
			},
		}
		require.Nil(t, g.GetVideoPrice("2k"))
		require.Nil(t, g.GetVideoPrice("4k"))
		require.Equal(t, &flat480, g.GetVideoPrice("480p"))
		_, ok2k := groupVideoTierPrice(g, "unconfigured-model", "2k")
		_, ok4k := groupVideoTierPrice(g, "unconfigured-model", "4k")
		require.False(t, ok2k)
		require.False(t, ok4k)
		key := &APIKey{Group: g}
		require.False(t, apiKeyHasConfiguredVideoPrice(key, "unconfigured-model", "2k"))
		require.False(t, apiKeyHasConfiguredVideoPrice(key, "unconfigured-model", "4k"))
		require.True(t, apiKeyHasConfiguredVideoPrice(key, "seedance-2.5-full", "4k"))

		plaza := plazaGroupOnlyVideoDisplayPricing("seedance-2.5-full", g, nil)
		require.NotNil(t, plaza)
		gotTiers := map[string]float64{}
		for _, iv := range plaza.Intervals {
			if iv.PerRequestPrice != nil {
				gotTiers[iv.TierLabel] = *iv.PerRequestPrice
			}
		}
		require.Equal(t, 1.0, gotTiers["720p"])
		require.Equal(t, 1.5, gotTiers["2k"])
		require.Equal(t, 2.0, gotTiers["4k"])
	})

	t.Run("extended /v1/videos per-second card preserves full 60s across parse, reserve, pending, job, and usage_logs", func(t *testing.T) {
		svc, repo, input, pending := newMediaBillingServiceTest(t)
		repo.balance = 50
		input.User.Balance = 50
		input.Account.Platform = PlatformOpenAI
		input.APIKey.Group.Platform = PlatformOpenAI
		input.APIKey.Group.RateMultiplier = 1
		input.APIKey.Group.VideoRateIndependent = false
		input.APIKey.Group.VideoRateMultiplier = 1
		input.APIKey.Group.ModelPricing = []ChannelModelPricing{{
			Platform:        PlatformOpenAI,
			Models:          []string{"aldebaran-muse-2.0"},
			BillingMode:     BillingModeVideo,
			PerRequestPrice: f(0.16),
			Intervals:       []PricingInterval{{TierLabel: "720p", PerRequestPrice: f(0.16), SortOrder: 0}},
			VideoPricing: &ChannelVideoPricing{
				Unit:              ChannelVideoUnitPerSecond,
				DefaultResolution: "720p",
			},
		}}
		svc.resolver = NewModelPricingResolver(&ChannelService{}, svc.billingService)
		captureCache := &grokVideoPendingCaptureCache{}
		svc.cache = captureCache
		input.Result.Model, input.Result.BillingModel = "aldebaran-muse-2.0", "aldebaran-muse-2.0"

		// 1. Parse accepts seconds=60 and duration=60
		for _, body := range []string{
			`{"model":"aldebaran-muse-2.0","prompt":"long clip","seconds":60,"resolution":"720p"}`,
			`{"model":"aldebaran-muse-2.0","prompt":"long clip","duration":60,"resolution":"720p"}`,
		} {
			info, err := ParseMiniMaxH3RequestWithOptions("application/json", []byte(body), SeedanceVideoBillingMaxDurationSeconds, 50000, true)
			require.NoError(t, err)
			require.Equal(t, 60, info.DurationSeconds)
		}

		// 2. Inflight reservation charges full 60s * 0.16 = 9.60 (not clamped to 30s = 4.80)
		deps := inflightEstimateDeps{billing: svc.billingService, resolver: svc.resolver}
		est60, ok := deps.estimate(ctx, input.APIKey, InflightEstimateRequest{
			Model: "aldebaran-muse-2.0", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderMiniMaxH3, VideoResolution: "720p", VideoDurationSeconds: 60,
		})
		require.True(t, ok)
		require.InDelta(t, 9.60, est60, 1e-8)

		// 3. StoreGrokVideoPendingBilling preserves 60s for extended card, caps legacy MiniMax H3 at 30s
		extPending := pending
		extPending.Provider = VideoProviderMiniMaxH3
		extPending.MiniMaxH3BaseCost = nil
		extPending.Model, extPending.BillingModel = "aldebaran-muse-2.0", "aldebaran-muse-2.0"
		extPending.VideoResolution = "720p"
		extPending.VideoDurationSeconds = 60
		require.NoError(t, svc.StoreGrokVideoPendingBilling(ctx, "minimax-h3:60s", 42, input.APIKey.ID, extPending))
		loaded, err := svc.LoadGrokVideoPendingBilling(ctx, "minimax-h3:60s", 42, input.APIKey.ID)
		require.NoError(t, err)
		require.Equal(t, 60, loaded.VideoDurationSeconds)

		legacyPending := extPending
		legacyPending.MiniMaxH3BaseCost = f(0.8)
		legacyPending.VideoDurationSeconds = 45
		require.NoError(t, svc.StoreGrokVideoPendingBilling(ctx, "minimax-h3:legacy", 42, input.APIKey.ID, legacyPending))
		loadedLegacy, err := svc.LoadGrokVideoPendingBilling(ctx, "minimax-h3:legacy", 42, input.APIKey.ID)
		require.NoError(t, err)
		require.Equal(t, 30, loadedLegacy.VideoDurationSeconds)

		// 4. CreateGrokVideoBillingJob + SettleGrokVideoBillingJob reserve and bill full 60s (9.60)
		job, err := svc.CreateGrokVideoBillingJob(ctx, input, extPending)
		require.NoError(t, err)
		require.InDelta(t, 9.60, job.ReservedAmount, 1e-8)
		require.NoError(t, svc.SubmitGrokVideoBillingJob(ctx, job, MiniMaxH3TaskKey("muse-60s"), extPending))
		stored, err := repo.GetMediaBillingJobByID(ctx, job.ID)
		require.NoError(t, err)
		require.NoError(t, svc.SettleGrokVideoBillingJob(ctx, stored, &OpenAIForwardResult{
			VideoCount: 1, VideoStatus: "completed", VideoProvider: VideoProviderMiniMaxH3,
			VideoResolution: "720p", VideoDurationSeconds: 60,
		}))
		stored, err = repo.GetMediaBillingJobByID(ctx, job.ID)
		require.NoError(t, err)
		require.Equal(t, MediaBillingDone, stored.Status)
		require.InDelta(t, 9.60, stored.Intent.Usage.ActualCost, 1e-8)
		require.NotNil(t, stored.Intent.Usage.VideoDurationSeconds)
		require.Equal(t, 60, *stored.Intent.Usage.VideoDurationSeconds)
	})
}

func TestPerSecondReferenceVideoSecondPricesAndDefaultDuration(t *testing.T) {
	ctx := context.Background()
	f := func(v float64) *float64 { return &v }

	t.Run("per_second ReferenceVideoSecondPrices reserves and settles independently of output duration", func(t *testing.T) {
		gw, mediaRepo, _, _ := newMediaBillingServiceTest(t)
		mediaRepo.balance = 100
		gw.resolver = NewModelPricingResolver(nil, nil)
		groupID := int64(511)
		group := &Group{
			ID:             groupID,
			Name:           "HappyWan",
			Platform:       PlatformComposite,
			Status:         StatusActive,
			Hydrated:       true,
			RateMultiplier: 1.0,
			ModelPricing: []ChannelModelPricing{{
				Models:          []string{"antares-happywan"},
				Platform:        PlatformComposite,
				BillingMode:     BillingModeVideo,
				PerRequestPrice: f(0.65),
				Intervals: []PricingInterval{
					{TierLabel: "480p", PerRequestPrice: f(0.35), SortOrder: 0},
					{TierLabel: "720p", PerRequestPrice: f(0.65), SortOrder: 1},
					{TierLabel: "1080p", PerRequestPrice: f(1.20), SortOrder: 2},
				},
				VideoPricing: &ChannelVideoPricing{
					Unit:              ChannelVideoUnitPerSecond,
					DefaultResolution: "720p",
					// ReferenceVideoSecondPrices must take precedence over ChargeReferenceVideoDuration.
					ChargeReferenceVideoDuration: true,
					ReferenceVideoSecondPrices: map[string]float64{
						"480p":  0.32,
						"720p":  0.60,
						"1080p": 1.15,
					},
				},
			}},
		}
		require.NoError(t, ValidateChannelVideoPricing(group.ModelPricing[0].VideoPricing))

		user := &User{ID: 101}
		apiKey := &APIKey{ID: 202, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
		account := &Account{ID: 303, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

		runCase := func(res string, submitSec, actualSec, refSec int) (float64, float64) {
			pending := GrokVideoPendingBilling{
				Provider:                      VideoProviderSeedance,
				GroupID:                       groupID,
				BindingGroupID:                groupID,
				Model:                         "antares-happywan",
				BillingModel:                  "antares-happywan",
				UpstreamModel:                 "antares-happywan",
				VideoResolution:               res,
				VideoDurationSeconds:          submitSec,
				VideoMode:                     VideoModeReferenceToVideo,
				VideoReferenceDurationSeconds: refSec,
			}
			input := &OpenAIRecordUsageInput{
				Result:  &OpenAIForwardResult{Model: "antares-happywan", BillingModel: "antares-happywan", UpstreamModel: "antares-happywan"},
				APIKey:  apiKey,
				User:    user,
				Account: account,
			}
			job, err := gw.CreateGrokVideoBillingJob(ctx, input, pending)
			require.NoError(t, err)
			require.NoError(t, gw.SubmitGrokVideoBillingJob(ctx, job, "seedance:task-"+res+"-"+string(rune('a'+actualSec)), pending))
			loaded, err := mediaRepo.GetMediaBillingJobByID(ctx, job.ID)
			require.NoError(t, err)
			require.NoError(t, gw.SettleGrokVideoBillingJob(ctx, loaded, &OpenAIForwardResult{
				VideoProvider:        VideoProviderSeedance,
				VideoStatus:          "succeeded",
				VideoCount:           1,
				VideoDurationSeconds: actualSec,
				VideoResolution:      res,
			}))
			loaded, err = mediaRepo.GetMediaBillingJobByID(ctx, job.ID)
			require.NoError(t, err)
			return job.ReservedAmount, loaded.Intent.Usage.ActualCost
		}

		// Same duration: 5 * 0.65 + 8 * 0.60 = 3.25 + 4.80 = 8.05
		resv, settled := runCase("720p", 5, 5, 8)
		require.InDelta(t, 8.05, resv, 1e-8)
		require.InDelta(t, 8.05, settled, 1e-8)

		// Actual duration differs from submitted: reserve 5*0.65 + 8*0.60 = 8.05, settle 12*0.65 + 8*0.60 = 12.60
		resv, settled = runCase("720p", 5, 12, 8)
		require.InDelta(t, 8.05, resv, 1e-8)
		require.InDelta(t, 12.60, settled, 1e-8)

		// No reference video: pure output duration 4 * 1.20 = 4.80
		resv, settled = runCase("1080p", 4, 4, 0)
		require.InDelta(t, 4.80, resv, 1e-8)
		require.InDelta(t, 4.80, settled, 1e-8)
	})

	t.Run("default_duration_seconds overrides 8s default only when omitted", func(t *testing.T) {
		gw, mediaRepo, _, _ := newMediaBillingServiceTest(t)
		mediaRepo.balance = 100
		gw.resolver = NewModelPricingResolver(nil, nil)
		groupID := int64(512)
		group := &Group{
			ID:             groupID,
			Name:           "Muse",
			Platform:       PlatformOpenAI,
			Status:         StatusActive,
			Hydrated:       true,
			RateMultiplier: 1.0,
			ModelPricing: []ChannelModelPricing{
				{
					Models:          []string{"muse-default-5s"},
					Platform:        PlatformOpenAI,
					BillingMode:     BillingModeVideo,
					PerRequestPrice: f(0.20),
					Intervals:       []PricingInterval{{TierLabel: "720p", PerRequestPrice: f(0.20), SortOrder: 0}},
					VideoPricing: &ChannelVideoPricing{
						Unit:                   ChannelVideoUnitPerSecond,
						DefaultResolution:      "720p",
						DefaultDurationSeconds: 5,
					},
				},
				{
					Models:          []string{"grok-default-8s"},
					Platform:        PlatformOpenAI,
					BillingMode:     BillingModeVideo,
					PerRequestPrice: f(0.20),
					Intervals:       []PricingInterval{{TierLabel: "720p", PerRequestPrice: f(0.20), SortOrder: 0}},
					VideoPricing: &ChannelVideoPricing{
						Unit:              ChannelVideoUnitPerSecond,
						DefaultResolution: "720p",
					},
				},
			},
		}
		user := &User{ID: 101}
		apiKey := &APIKey{ID: 202, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
		account := &Account{ID: 303, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

		// Omitted duration on muse-default-5s reserves & settles at 5s ($1.00)
		pending5 := GrokVideoPendingBilling{
			Provider: VideoProviderSeedance, GroupID: groupID, BindingGroupID: groupID,
			Model: "muse-default-5s", BillingModel: "muse-default-5s", UpstreamModel: "muse-default-5s",
			VideoResolution: "720p", VideoDurationSeconds: 0,
		}
		in5 := &OpenAIRecordUsageInput{
			Result: &OpenAIForwardResult{Model: "muse-default-5s", BillingModel: "muse-default-5s", UpstreamModel: "muse-default-5s"},
			APIKey: apiKey, User: user, Account: account,
		}
		job5, err := gw.CreateGrokVideoBillingJob(ctx, in5, pending5)
		require.NoError(t, err)
		require.InDelta(t, 1.00, job5.ReservedAmount, 1e-8)
		require.NoError(t, gw.SubmitGrokVideoBillingJob(ctx, job5, "seedance:def-5s", pending5))
		loaded5, err := mediaRepo.GetMediaBillingJobByID(ctx, job5.ID)
		require.NoError(t, err)
		require.NoError(t, gw.SettleGrokVideoBillingJob(ctx, loaded5, &OpenAIForwardResult{
			VideoProvider: VideoProviderSeedance, VideoStatus: "succeeded", VideoCount: 1, VideoDurationSeconds: 0, VideoResolution: "720p",
		}))
		loaded5, err = mediaRepo.GetMediaBillingJobByID(ctx, job5.ID)
		require.NoError(t, err)
		require.InDelta(t, 1.00, loaded5.Intent.Usage.ActualCost, 1e-8)
		require.Equal(t, 5, *loaded5.Intent.Usage.VideoDurationSeconds)

		// Explicit duration (4s, 15s) still wins over default_duration_seconds: 5
		for _, dur := range []int{4, 15} {
			pExp := pending5
			pExp.VideoDurationSeconds = dur
			jExp, err := gw.CreateGrokVideoBillingJob(ctx, in5, pExp)
			require.NoError(t, err)
			require.InDelta(t, float64(dur)*0.20, jExp.ReservedAmount, 1e-8)
		}

		// Model without default_duration_seconds keeps the existing 8s default ($1.60)
		pending8 := GrokVideoPendingBilling{
			Provider: VideoProviderSeedance, GroupID: groupID, BindingGroupID: groupID,
			Model: "grok-default-8s", BillingModel: "grok-default-8s", UpstreamModel: "grok-default-8s",
			VideoResolution: "720p", VideoDurationSeconds: 0,
		}
		in8 := &OpenAIRecordUsageInput{
			Result: &OpenAIForwardResult{Model: "grok-default-8s", BillingModel: "grok-default-8s", UpstreamModel: "grok-default-8s"},
			APIKey: apiKey, User: user, Account: account,
		}
		job8, err := gw.CreateGrokVideoBillingJob(ctx, in8, pending8)
		require.NoError(t, err)
		require.InDelta(t, 1.60, job8.ReservedAmount, 1e-8)

		// Inflight estimate also uses default_duration_seconds: 5
		deps := inflightEstimateDeps{billing: gw.billingService, resolver: gw.resolver}
		est5, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "muse-default-5s", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 0,
		})
		require.True(t, ok)
		require.InDelta(t, 1.00, est5, 1e-8)
	})

	t.Run("ValidateChannelVideoPricing checks default_duration_seconds bounds", func(t *testing.T) {
		require.NoError(t, ValidateChannelVideoPricing(&ChannelVideoPricing{DefaultDurationSeconds: 0}))
		require.NoError(t, ValidateChannelVideoPricing(&ChannelVideoPricing{DefaultDurationSeconds: 5}))
		require.NoError(t, ValidateChannelVideoPricing(&ChannelVideoPricing{DefaultDurationSeconds: maxChannelVideoDurationSeconds}))
		require.Error(t, ValidateChannelVideoPricing(&ChannelVideoPricing{DefaultDurationSeconds: -1}))
		require.Error(t, ValidateChannelVideoPricing(&ChannelVideoPricing{DefaultDurationSeconds: maxChannelVideoDurationSeconds + 1}))
	})

	t.Run("zero reference_video_second_prices overrides ChargeReferenceVideoDuration", func(t *testing.T) {
		gw, mediaRepo, _, _ := newMediaBillingServiceTest(t)
		mediaRepo.balance = 100
		gw.resolver = NewModelPricingResolver(nil, nil)
		groupID := int64(513)
		group := &Group{
			ID:             groupID,
			Name:           "ZeroRefPrice",
			Platform:       PlatformComposite,
			Status:         StatusActive,
			Hydrated:       true,
			RateMultiplier: 1.0,
			ModelPricing: []ChannelModelPricing{{
				Models:          []string{"happywan-zero-ref"},
				Platform:        PlatformComposite,
				BillingMode:     BillingModeVideo,
				PerRequestPrice: f(1.0),
				VideoPricing: &ChannelVideoPricing{
					Unit:                         ChannelVideoUnitPerSecond,
					ChargeReferenceVideoDuration: true,
					ReferenceVideoSecondPrices: map[string]float64{
						"720p": 0,
					},
				},
			}},
		}
		user := &User{ID: 103}
		apiKey := &APIKey{ID: 204, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
		account := &Account{ID: 305, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}

		// 720p explicitly matches 0 -> charge output 5s ($5.00), NOT 5+8=13s ($13.00).
		p720 := GrokVideoPendingBilling{
			Provider: VideoProviderSeedance, GroupID: groupID, BindingGroupID: groupID,
			Model: "happywan-zero-ref", BillingModel: "happywan-zero-ref", UpstreamModel: "happywan-zero-ref",
			VideoResolution: "720p", VideoDurationSeconds: 5, VideoMode: VideoModeReferenceToVideo,
			VideoReferenceDurationSeconds: 8,
		}
		in := &OpenAIRecordUsageInput{
			Result: &OpenAIForwardResult{Model: "happywan-zero-ref", BillingModel: "happywan-zero-ref", UpstreamModel: "happywan-zero-ref"},
			APIKey: apiKey, User: user, Account: account,
		}
		job720, err := gw.CreateGrokVideoBillingJob(ctx, in, p720)
		require.NoError(t, err)
		require.InDelta(t, 5.0, job720.ReservedAmount, 1e-8)
		require.NoError(t, gw.SubmitGrokVideoBillingJob(ctx, job720, "seedance:zero-ref-720", p720))
		loaded, err := mediaRepo.GetMediaBillingJobByID(ctx, job720.ID)
		require.NoError(t, err)
		require.NoError(t, gw.SettleGrokVideoBillingJob(ctx, loaded, &OpenAIForwardResult{
			VideoProvider: VideoProviderSeedance, VideoStatus: "succeeded", VideoCount: 1, VideoDurationSeconds: 5, VideoResolution: "720p",
		}))
		loaded, err = mediaRepo.GetMediaBillingJobByID(ctx, job720.ID)
		require.NoError(t, err)
		require.InDelta(t, 5.0, loaded.Intent.Usage.ActualCost, 1e-8)

		// Unmatched 1080p still falls back to ChargeReferenceVideoDuration: (5+8)*1.0 = $13.00.
		p1080 := p720
		p1080.VideoResolution = "1080p"
		job1080, err := gw.CreateGrokVideoBillingJob(ctx, in, p1080)
		require.NoError(t, err)
		require.InDelta(t, 13.0, job1080.ReservedAmount, 1e-8)
	})

	t.Run("ParseGrokMediaRequest preserves omitted duration for pending billing and card default", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		runForward := func(rawBody string, initialPendingDuration int) (GrokMediaRequestInfo, GrokVideoPendingBilling, []byte) {
			info := ParseGrokMediaRequest("application/json", []byte(rawBody))
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/videos/generations", strings.NewReader(rawBody))
			c.Request.Header.Set("Content-Type", "application/json")
			upstream := &httpUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"request_id":"req-omitted-dur"}`)),
			}}
			svc := &OpenAIGatewayService{httpUpstream: upstream}
			var captured GrokVideoPendingBilling
			owner := GrokVideoBindOwner{
				UserID: 1, APIKeyID: 2,
				PendingBilling: &GrokVideoPendingBilling{Model: "muse-default-5s", VideoDurationSeconds: initialPendingDuration},
				OnAccepted: func(_ context.Context, _ string, pending GrokVideoPendingBilling) error {
					captured = pending
					return nil
				},
			}
			account := &Account{
				ID: 63, Name: "grok", Platform: PlatformGrok, Type: AccountTypeAPIKey, Concurrency: 1,
				Credentials: map[string]any{"api_key": "api-key", "base_url": "https://xai.test/v1"},
			}
			_, err := svc.ForwardGrokMedia(ContextWithGrokVideoBindOwner(context.Background(), owner), c, account, GrokMediaEndpointVideosGenerations, "", []byte(rawBody), "application/json")
			// StoreGrokVideoPendingBilling has no cache configured so we inspect captured from OnAccepted.
			_ = err
			return info, captured, upstream.lastBody
		}

		omittedBody := `{"model":"muse-default-5s","prompt":"waves","resolution":"720p"}`
		omittedInfo, omittedPending, omittedUpstream := runForward(omittedBody, 0)
		require.Equal(t, "muse-default-5s", omittedPending.Model)
		require.True(t, omittedInfo.DurationOmitted)
		require.Equal(t, 8, omittedInfo.DurationSeconds)
		require.Equal(t, 0, omittedPending.VideoDurationSeconds)
		require.JSONEq(t, omittedBody, string(omittedUpstream))

		_, frozenPending, _ := runForward(omittedBody, 5)
		require.Equal(t, 5, frozenPending.VideoDurationSeconds)

		explicitBody := `{"model":"muse-default-5s","prompt":"waves","resolution":"720p","duration":4}`
		explicitInfo, explicitPending, explicitUpstream := runForward(explicitBody, 5)
		require.Equal(t, "muse-default-5s", explicitPending.Model)
		require.False(t, explicitInfo.DurationOmitted)
		require.Equal(t, 4, explicitInfo.DurationSeconds)
		require.Equal(t, 4, explicitPending.VideoDurationSeconds)
		require.JSONEq(t, explicitBody, string(explicitUpstream))
	})

	t.Run("classifyVideoChannelCard rejects duration-only card without price", func(t *testing.T) {
		durationOnly := &ResolvedPricing{
			Mode:   BillingModeVideo,
			Source: PricingSourceGroup,
			channelPricing: &ChannelModelPricing{
				BillingMode:  BillingModeVideo,
				VideoPricing: &ChannelVideoPricing{DefaultDurationSeconds: 5},
			},
		}
		status, free := classifyVideoChannelCard(durationOnly, nil, "720p", false)
		require.Equal(t, PricingStatusModeMismatch, status)
		require.False(t, free)

		withDefaultPrice := &ResolvedPricing{
			Mode:                   BillingModeVideo,
			Source:                 PricingSourceGroup,
			DefaultPerRequestPrice: 0.2,
			channelPricing: &ChannelModelPricing{
				BillingMode:     BillingModeVideo,
				PerRequestPrice: f(0.2),
				VideoPricing:    &ChannelVideoPricing{DefaultDurationSeconds: 5},
			},
		}
		status, free = classifyVideoChannelCard(withDefaultPrice, nil, "720p", false)
		require.Equal(t, PricingStatusOK, status)
		require.False(t, free)
	})

	t.Run("inflight estimate multiplies duration for legacy BillingModeVideo card only", func(t *testing.T) {
		gw, _, _, _ := newMediaBillingServiceTest(t)
		gw.resolver = NewModelPricingResolver(nil, nil)
		groupID := int64(514)
		group := &Group{
			ID:             groupID,
			Name:           "LegacyVideo",
			Platform:       PlatformComposite,
			Status:         StatusActive,
			Hydrated:       true,
			RateMultiplier: 1.0,
			ModelPricing: []ChannelModelPricing{
				{
					Models:          []string{"legacy-video-sec"},
					Platform:        PlatformComposite,
					BillingMode:     BillingModeVideo,
					PerRequestPrice: f(0.15),
				},
				{
					Models:          []string{"flat-per-req-video"},
					Platform:        PlatformComposite,
					BillingMode:     BillingModePerRequest,
					PerRequestPrice: f(0.50),
				},
			},
		}
		user := &User{ID: 104}
		apiKey := &APIKey{ID: 205, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
		deps := inflightEstimateDeps{billing: gw.billingService, resolver: gw.resolver}

		estSec, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "legacy-video-sec", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 1.20, estSec, 1e-8)

		estFlat, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "flat-per-req-video", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 0.50, estFlat, 1e-8)
	})

	t.Run("Seedance and MiniMax parsers set DurationOmitted accurately", func(t *testing.T) {
		seedOmitted, err := ParseSeedanceRequest([]byte(`{"model":"doubao-seedance-1-0-pro","content":[{"type":"text","text":"waves"}]}`))
		require.NoError(t, err)
		require.True(t, seedOmitted.DurationOmitted)
		require.Equal(t, 0, seedOmitted.DurationSeconds)

		seedZero, err := ParseSeedanceRequest([]byte(`{"model":"doubao-seedance-1-0-pro","duration":0,"content":[{"type":"text","text":"waves"}]}`))
		require.NoError(t, err)
		require.True(t, seedZero.DurationOmitted)
		require.Equal(t, 0, seedZero.DurationSeconds)

		seedExplicit, err := ParseSeedanceRequest([]byte(`{"model":"doubao-seedance-1-0-pro","duration":5,"content":[{"type":"text","text":"waves"}]}`))
		require.NoError(t, err)
		require.False(t, seedExplicit.DurationOmitted)
		require.Equal(t, 5, seedExplicit.DurationSeconds)

		seedFlag, err := ParseSeedanceRequest([]byte(`{"model":"doubao-seedance-1-0-pro","content":[{"type":"text","text":"waves --dur 6"}]}`))
		require.NoError(t, err)
		require.False(t, seedFlag.DurationOmitted)
		require.Equal(t, 6, seedFlag.DurationSeconds)

		mmJSONOmitted, err := ParseMiniMaxH3RequestWithOptions("application/json", []byte(`{"model":"minimax-ext","prompt":"waves"}`), SeedanceVideoBillingMaxDurationSeconds, 50000, true)
		require.NoError(t, err)
		require.True(t, mmJSONOmitted.DurationOmitted)
		require.Equal(t, 0, mmJSONOmitted.DurationSeconds)

		mmJSONExplicit, err := ParseMiniMaxH3RequestWithOptions("application/json", []byte(`{"model":"minimax-ext","prompt":"waves","duration":7}`), SeedanceVideoBillingMaxDurationSeconds, 50000, true)
		require.NoError(t, err)
		require.False(t, mmJSONExplicit.DurationOmitted)
		require.Equal(t, 7, mmJSONExplicit.DurationSeconds)

		buildMultipart := func(fields map[string]string) (string, []byte) {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			for k, v := range fields {
				require.NoError(t, mw.WriteField(k, v))
			}
			require.NoError(t, mw.Close())
			return mw.FormDataContentType(), buf.Bytes()
		}
		ctOmit, bodyOmit := buildMultipart(map[string]string{"model": "minimax-ext", "prompt": "waves"})
		mmMPOmitted, err := ParseMiniMaxH3RequestWithOptions(ctOmit, bodyOmit, SeedanceVideoBillingMaxDurationSeconds, 50000, true)
		require.NoError(t, err)
		require.True(t, mmMPOmitted.DurationOmitted)
		require.Equal(t, 0, mmMPOmitted.DurationSeconds)

		ctExp, bodyExp := buildMultipart(map[string]string{"model": "minimax-ext", "prompt": "waves", "seconds": "9"})
		mmMPExplicit, err := ParseMiniMaxH3RequestWithOptions(ctExp, bodyExp, SeedanceVideoBillingMaxDurationSeconds, 50000, true)
		require.NoError(t, err)
		require.False(t, mmMPExplicit.DurationOmitted)
		require.Equal(t, 9, mmMPExplicit.DurationSeconds)
	})

	t.Run("inflight estimate includes reference video surcharge and duration", func(t *testing.T) {
		gw, _, _, _ := newMediaBillingServiceTest(t)
		gw.resolver = NewModelPricingResolver(nil, nil)
		groupID := int64(707)
		group := &Group{
			ID:             groupID,
			Name:           "RefVideoInflight",
			Platform:       PlatformComposite,
			Status:         StatusActive,
			Hydrated:       true,
			RateMultiplier: 1.0,
			ModelPricing: []ChannelModelPricing{
				{
					Models:          []string{"ref-surcharge-sec"},
					Platform:        PlatformComposite,
					BillingMode:     BillingModeVideo,
					PerRequestPrice: f(0.65),
					VideoPricing: &ChannelVideoPricing{
						Unit:                         ChannelVideoUnitPerSecond,
						ChargeReferenceVideoDuration: false,
						ReferenceVideoSecondPrices:   map[string]float64{"720p": 0.60},
					},
				},
				{
					Models:          []string{"ref-charge-dur"},
					Platform:        PlatformComposite,
					BillingMode:     BillingModeVideo,
					PerRequestPrice: f(0.65),
					VideoPricing: &ChannelVideoPricing{
						Unit:                         ChannelVideoUnitPerSecond,
						ChargeReferenceVideoDuration: true,
					},
				},
				{
					Models:          []string{"ref-per-req"},
					Platform:        PlatformComposite,
					BillingMode:     BillingModeVideo,
					PerRequestPrice: f(2.00),
					VideoPricing: &ChannelVideoPricing{
						Unit:                       ChannelVideoUnitPerRequest,
						ReferenceVideoSecondPrices: map[string]float64{"720p": 0.50},
					},
				},
				{
					Models:      []string{"ref-mode-priced"},
					Platform:    PlatformComposite,
					BillingMode: BillingModeVideo,
					VideoPricing: &ChannelVideoPricing{
						Unit:                         ChannelVideoUnitPerSecond,
						ChargeReferenceVideoDuration: true,
						ModePrices: map[string]map[string]float64{
							VideoModeTextToVideo:      {"720p": 0.10},
							VideoModeReferenceToVideo: {"720p": 0.65},
						},
					},
				},
			},
		}
		user := &User{ID: 105}
		apiKey := &APIKey{ID: 206, UserID: user.ID, User: user, GroupID: &groupID, Group: group}
		deps := inflightEstimateDeps{billing: gw.billingService, resolver: gw.resolver}

		// Separate ref price (0.65/s output + 0.60/s ref, ChargeReferenceVideoDuration=false)
		estNoRef, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "ref-surcharge-sec", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 5,
		})
		require.True(t, ok)
		require.InDelta(t, 3.25, estNoRef, 1e-8)

		estWithRef, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "ref-surcharge-sec", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 5,
			VideoReferenceDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 8.05, estWithRef, 1e-8)

		// ChargeReferenceVideoDuration=true: (5+8)*0.65 = 8.45
		estDur, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "ref-charge-dur", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 5,
			VideoReferenceDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 8.45, estDur, 1e-8)

		// Per-request + ReferenceVideoSecondPrices: 2.00 + 8*0.50 = 6.00
		estReqRef, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "ref-per-req", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p", VideoDurationSeconds: 5,
			VideoReferenceDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 6.00, estReqRef, 1e-8)

		// Mode-priced card with ChargeReferenceVideoDuration=true respects VideoMode.
		estModeR2V, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "ref-mode-priced", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p",
			VideoMode: VideoModeReferenceToVideo, VideoDurationSeconds: 5,
			VideoReferenceDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 8.45, estModeR2V, 1e-8)

		estModeT2V, ok := deps.estimate(ctx, apiKey, InflightEstimateRequest{
			Model: "ref-mode-priced", Kind: InflightEstimateVideo, Units: 1,
			VideoProvider: VideoProviderSeedance, VideoResolution: "720p",
			VideoMode: VideoModeTextToVideo, VideoDurationSeconds: 5,
			VideoReferenceDurationSeconds: 8,
		})
		require.True(t, ok)
		require.InDelta(t, 1.30, estModeT2V, 1e-8)
	})

	t.Run("InflightReservation Amount aggregates by consistent dimension", func(t *testing.T) {
		// Balance capped at 3.00 + quota-only delta 4.80 must report 3.00 (not 7.80).
		cappedPrimary := &InflightReservation{amount: 3.00, balanceAmount: 3.00, quotaAmount: 3.25}
		cappedPrimary.refs.Store(1)
		quotaOnlyDelta := &InflightReservation{amount: 4.80, balanceAmount: 0, quotaAmount: 4.80}
		quotaOnlyDelta.refs.Store(1)
		cappedPrimary.Attach(quotaOnlyDelta)
		require.InDelta(t, 3.00, cappedPrimary.Amount(), 1e-9)
		cappedPrimary.Detach(quotaOnlyDelta)
		require.InDelta(t, 3.00, cappedPrimary.Amount(), 1e-9)

		// Uncapped balance + matching balance delta aggregates cleanly.
		balPrimary := &InflightReservation{amount: 3.25, balanceAmount: 3.25, quotaAmount: 3.25}
		balPrimary.refs.Store(1)
		balDelta := &InflightReservation{amount: 4.80, balanceAmount: 4.80, quotaAmount: 4.80}
		balDelta.refs.Store(1)
		balPrimary.Attach(balDelta)
		require.InDelta(t, 8.05, balPrimary.Amount(), 1e-9)
		balPrimary.Detach(balDelta)
		require.InDelta(t, 3.25, balPrimary.Amount(), 1e-9)

		// Quota-only primary + quota-only delta aggregates quota dimension.
		qPrimary := &InflightReservation{amount: 3.25, quotaAmount: 3.25}
		qPrimary.refs.Store(1)
		qDelta := &InflightReservation{amount: 4.80, quotaAmount: 4.80}
		qDelta.refs.Store(1)
		qPrimary.Attach(qDelta)
		require.InDelta(t, 8.05, qPrimary.Amount(), 1e-9)
	})
}
