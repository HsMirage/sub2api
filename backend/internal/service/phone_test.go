package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestPhoneModelCapabilities(t *testing.T) {
	cfg := &config.Config{}
	cfg.Gateway.OpenAIImagesExtraModelPrefixes = []string{"provider-art-"}
	s := &PhoneService{keys: &APIKeyService{cfg: cfg}}
	group := &Group{Platform: PlatformOpenAI, AllowImageGeneration: true}
	for _, id := range []string{"gpt-image-1", "provider-art-model"} {
		require.True(t, s.ImageModelAllowed(group, id))
		require.False(t, s.ChatModelAllowed(id))
	}
	for _, id := range []string{"gpt-image-*", "grok-imagine-video", "grok-imagine-edit", "gemini-3-pro-image"} {
		require.False(t, s.ImageModelAllowed(group, id))
		require.False(t, s.ChatModelAllowed(id))
	}
	require.True(t, s.ChatModelAllowed("chat-test"))
	require.False(t, s.ImageModelAllowed(group, "chat-test"))
	group.Platform = PlatformGrok
	require.True(t, s.ImageModelAllowed(group, "grok-imagine-image"))
	require.False(t, s.ImageModelAllowed(group, "grok-imagine-edit"))
	require.False(t, s.ImageModelAllowed(group, "provider-art-model"))
	group.Platform = PlatformComposite
	require.True(t, s.ImageModelAllowed(group, "gpt-image-1"))
	require.True(t, s.ImageModelAllowed(group, "grok-imagine-image"))
	group.AllowImageGeneration = false
	require.False(t, s.ImageModelAllowed(group, "gpt-image-1"))
}

func TestPhoneStoragePricing(t *testing.T) {
	now := time.Now()
	until := now.Add(time.Hour)
	require.Equal(t, []PhonePlan{{1, 0}, {5, 1000}, {10, 2000}, {100, 18800}}, PhonePlans())
	for _, tc := range []struct {
		current int
		due     []int
	}{
		{1, []int{0, 1000, 2000, 18800}},
		{5, []int{0, 0, 1000, 17800}},
		{10, []int{0, 0, 0, 16800}},
		{100, []int{0, 0, 0, 0}},
	} {
		state := PhoneState{PlanGB: tc.current, PaidUntil: &until}
		for i, plan := range PhonePlans() {
			require.Equal(t, tc.due[i], state.Quote(plan.GB, now))
			require.Equal(t, plan.Cents, state.Quote(plan.GB, until))
		}
		require.Zero(t, state.Quote(99, now))
	}
}

func TestPhoneInvalidChanges(t *testing.T) {
	ctx := context.Background()
	s := &PhoneService{}
	name := strings.Repeat("a", 64)
	full := strings.Repeat("x", PhoneMaxRecord)
	oversize, empty := full+"x", ""
	for _, batch := range [][]PhoneEntry{
		nil,
		make([]PhoneEntry, PhoneMaxItems+1),
		{{Name: "invalid"}},
		{{Name: name, Revision: -1}},
		{{Name: name}, {Name: name}},
		{{Name: name, Value: &empty}},
		{{Name: name, Value: &oversize}},
		{{Name: name, Value: &full}, {Name: strings.Repeat("b", 64), Value: &full}, {Name: strings.Repeat("c", 64), Value: &name}},
	} {
		_, err := s.Save(ctx, 1, batch)
		require.ErrorIs(t, err, ErrPhoneInvalid)
	}
	_, err := s.Manifest(ctx, 1, -1)
	require.ErrorIs(t, err, ErrPhoneInvalid)
	_, err = s.Read(ctx, 1, []string{"invalid"})
	require.ErrorIs(t, err, ErrPhoneInvalid)
	_, err = s.Purchase(ctx, 1, PhonePurchase{ID: "invalid", GB: 5, Cents: 1000})
	require.ErrorIs(t, err, ErrPhoneInvalid)
}

type phonePurchaseStub struct {
	PhoneRepository
	spendable float64
}

func (r phonePurchaseStub) Purchase(context.Context, int64, PhonePurchase) (*float64, error) {
	return &r.spendable, nil
}

func (r phonePurchaseStub) State(context.Context, int64) (PhoneState, error) {
	return PhoneState{PlanGB: 5}, nil
}

func TestPhonePurchaseCacheFillOrder(t *testing.T) {
	ctx := context.Background()
	cfg := &config.Config{Billing: config.BillingConfig{BalanceMergeSettlementEnabled: true}}
	order := PhonePurchase{ID: "737d53fa-49d8-4de2-9e92-bdab4140d629", GB: 5, Cents: 1000}
	for _, tc := range []struct{ cached, spendable, want float64 }{
		{20, 10, 10}, // Fill before commit.
		{10, 10, 10}, // Fill after commit already reflects the purchase.
		{10, 7, 7},   // Three units of unsettled usage.
		{6, 7, 6},    // A later charge has already lowered the balance.
	} {
		cache := &liveBalanceAdjustmentCacheStub{cachedBalances: map[int64]float64{1: tc.cached}}
		s := &PhoneService{repo: phonePurchaseStub{spendable: tc.spendable}, billing: &BillingCacheService{cache: cache, cfg: cfg}}
		_, err := s.Purchase(ctx, 1, order)
		require.NoError(t, err)
		require.NoError(t, cache.SetUserBalanceIfAbsent(ctx, 1, 20))
		require.Equal(t, tc.want, cache.cachedBalances[1])
		require.Zero(t, cache.deductCalls)
		require.Zero(t, cache.adjustCalls)
	}
}

func TestPhoneVideoCapabilitiesAndValidation(t *testing.T) {
	s := &PhoneService{}
	grok := &Group{Platform: PlatformGrok, AllowImageGeneration: true}
	require.Equal(t, PhoneVideoProtocolGrok, s.VideoProtocol(grok, "grok-imagine-video-1.5"))
	require.Empty(t, s.VideoProtocol(grok, "grok-4"))
	grok.AllowImageGeneration = false
	require.Empty(t, s.VideoProtocol(grok, "grok-imagine-video-1.5"))

	openai := &Group{Platform: PlatformOpenAI}
	require.Equal(t, PhoneVideoProtocolSeedance, s.VideoProtocol(openai, "doubao-seedance-1-5-pro"))
	require.Empty(t, s.VideoProtocol(openai, "gpt-5"))

	minimax := &Group{Platform: PlatformMiniMax}
	require.Equal(t, PhoneVideoProtocolOpenAIVideos, s.VideoProtocol(minimax, "minimax-h3"))
	require.Equal(t, PhoneVideoProtocolOpenAIVideos, s.VideoProtocol(minimax, "hailuo-02"))

	composite := &Group{Platform: PlatformComposite}
	require.Equal(t, PhoneVideoProtocolGrok, s.VideoProtocol(composite, "grok-imagine-video"))
	require.Equal(t, PhoneVideoProtocolSeedance, s.VideoProtocol(composite, "seedance-2.0"))
	require.Equal(t, PhoneVideoProtocolOpenAIVideos, s.VideoProtocol(composite, "h3-video"))

	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))))
	validRef := "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())

	req := PhoneVideoRequest{
		GroupID:         1,
		Model:           "grok-imagine-video-1.5",
		Prompt:          "0-3秒：微风拂过，3-8秒：微笑特写",
		Resolution:      "720p",
		Duration:        8,
		AspectRatio:     "16:9",
		ReferenceImages: []string{validRef},
	}
	require.NoError(t, req.Validate())

	badRef := req
	badRef.ReferenceImages = []string{"https://example.invalid/ssrf.png"}
	require.ErrorIs(t, badRef.Validate(), ErrPhoneInvalid)

	tooManyRefs := req
	tooManyRefs.ReferenceImages = []string{validRef, validRef, validRef, validRef}
	require.ErrorIs(t, tooManyRefs.Validate(), ErrPhoneInvalid)

	badRes := req
	badRes.Resolution = "4k"
	require.ErrorIs(t, badRes.Validate(), ErrPhoneInvalid)

	badDur := req
	badDur.Duration = 0
	require.ErrorIs(t, badDur.Validate(), ErrPhoneInvalid)
}
