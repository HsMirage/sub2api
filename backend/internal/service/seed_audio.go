package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	SeedAudioModeAudioGeneration         = "audio_generation"
	SeedAudioModeVideoDubbing            = "video_dubbing"
	SeedAudioModeVideoTranslationDubbing = "video_translation_dubbing"
	SeedAudioModeAudioSeparation         = "audio_separation"

	SeedAudioMaxPromptRunes          = 10000
	SeedAudioMaxTargetLanguages      = 4
	SeedAudioMaxUploadBytes    int64 = 200 << 20 // 200 MiB (matches upstream video limit)
	SeedAudioMaxAudioFetchSize int64 = 15 << 20  // 15 MiB (matches upstream audio ref limit)
	SeedAudioMaxOutputBytes    int64 = 100 << 20 // 100 MiB download cap for /v1/audio/speech
	SeedAudioSpeechPollTimeout       = 240 * time.Second
	SeedAudioMediaRecordTTL          = 7 * 24 * time.Hour
)

// ChannelAudioPricing configures structured audio billing on a ChannelModelPricing card
// (stored inside groups.model_pricing JSONB without requiring schema migrations).
type ChannelAudioPricing struct {
	StepCharacters            int      `json:"step_characters,omitempty"`
	StepPrice                 *float64 `json:"step_price,omitempty"`
	DubbingPricePerMinute     *float64 `json:"dubbing_price_per_minute,omitempty"`
	TranslationPricePerMinute *float64 `json:"translation_price_per_minute,omitempty"`
	SeparationPricePerMinute  *float64 `json:"separation_price_per_minute,omitempty"`
}

func (a *ChannelAudioPricing) Clone() *ChannelAudioPricing {
	if a == nil {
		return nil
	}
	return &ChannelAudioPricing{
		StepCharacters:            a.StepCharacters,
		StepPrice:                 clonePricingFloat64(a.StepPrice),
		DubbingPricePerMinute:     clonePricingFloat64(a.DubbingPricePerMinute),
		TranslationPricePerMinute: clonePricingFloat64(a.TranslationPricePerMinute),
		SeparationPricePerMinute:  clonePricingFloat64(a.SeparationPricePerMinute),
	}
}

func (a *ChannelAudioPricing) IsEmpty() bool {
	if a == nil {
		return true
	}
	return a.StepCharacters == 0 &&
		a.StepPrice == nil &&
		a.DubbingPricePerMinute == nil &&
		a.TranslationPricePerMinute == nil &&
		a.SeparationPricePerMinute == nil
}

func ValidateChannelAudioPricing(ap *ChannelAudioPricing) error {
	if ap == nil || ap.IsEmpty() {
		return nil
	}
	if ap.StepCharacters < 0 || ap.StepCharacters > 1_000_000 {
		return infraerrors.BadRequest("INVALID_AUDIO_PRICING", "audio_pricing.step_characters must be between 0 and 1000000")
	}
	if ap.StepPrice != nil {
		if ap.StepCharacters <= 0 {
			return infraerrors.BadRequest("INVALID_AUDIO_PRICING", "audio_pricing.step_characters is required when step_price is set")
		}
		if err := validateAudioPriceValue("step_price", *ap.StepPrice); err != nil {
			return err
		}
	}
	if ap.DubbingPricePerMinute != nil {
		if err := validateAudioPriceValue("dubbing_price_per_minute", *ap.DubbingPricePerMinute); err != nil {
			return err
		}
	}
	if ap.TranslationPricePerMinute != nil {
		if err := validateAudioPriceValue("translation_price_per_minute", *ap.TranslationPricePerMinute); err != nil {
			return err
		}
	}
	if ap.SeparationPricePerMinute != nil {
		if err := validateAudioPriceValue("separation_price_per_minute", *ap.SeparationPricePerMinute); err != nil {
			return err
		}
	}
	return nil
}

func validateAudioPriceValue(field string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > maxChannelPriceValue {
		return infraerrors.BadRequest("INVALID_AUDIO_PRICING", fmt.Sprintf("audio_pricing.%s must be between 0 and 1000000", field))
	}
	return nil
}

// NormalizeSeedAudioMode maps Seed Audio mode aliases onto canonical mode strings.
// Unknown values return "".
func NormalizeSeedAudioMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "audio_generation", "text-to-audio", "reference-to-audio":
		return SeedAudioModeAudioGeneration
	case "video_dubbing":
		return SeedAudioModeVideoDubbing
	case "video_translation_dubbing":
		return SeedAudioModeVideoTranslationDubbing
	case "audio_separation":
		return SeedAudioModeAudioSeparation
	default:
		return ""
	}
}

func ceilSeedAudioDurationMinutes(durationMs int64) int {
	if durationMs <= 0 {
		return 0
	}
	return int((durationMs + 60000 - 1) / 60000)
}

// CalculateSeedAudioCost computes the base (pre-group-multiplier) cost for a Seed Audio task.
// - audio_generation: rolling step ceiling ceil(max(charCount,1) / step_characters) * step_price
// - video_dubbing: ceil(durationMs / 60000) * dubbing_price_per_minute
// - video_translation_dubbing: ceil(durationMs / 60000) * targetLanguageCount * translation_price_per_minute
// - audio_separation: ceil(durationMs / 60000) * separation_price_per_minute
func CalculateSeedAudioCost(card *ChannelAudioPricing, mode string, charCount int, durationMs int64, targetLanguageCount int) (float64, error) {
	if card == nil || card.IsEmpty() {
		return 0, fmt.Errorf("audio pricing is not configured for this model")
	}
	canonical := NormalizeSeedAudioMode(mode)
	switch canonical {
	case SeedAudioModeAudioGeneration:
		if card.StepCharacters <= 0 || card.StepPrice == nil {
			return 0, fmt.Errorf("audio_generation pricing is not configured for this model")
		}
		chars := charCount
		if chars <= 0 {
			chars = 1
		}
		steps := (chars + card.StepCharacters - 1) / card.StepCharacters
		if steps < 1 {
			steps = 1
		}
		return float64(steps) * *card.StepPrice, nil
	case SeedAudioModeVideoDubbing:
		if card.DubbingPricePerMinute == nil {
			return 0, fmt.Errorf("video_dubbing mode is not enabled for this model")
		}
		if durationMs <= 0 {
			return 0, fmt.Errorf("source video duration could not be determined; upload via /v1/media or import with transfer=true")
		}
		mins := ceilSeedAudioDurationMinutes(durationMs)
		return float64(mins) * *card.DubbingPricePerMinute, nil
	case SeedAudioModeVideoTranslationDubbing:
		if card.TranslationPricePerMinute == nil {
			return 0, fmt.Errorf("video_translation_dubbing mode is not enabled for this model")
		}
		if durationMs <= 0 {
			return 0, fmt.Errorf("source video duration could not be determined; upload via /v1/media or import with transfer=true")
		}
		if targetLanguageCount < 1 || targetLanguageCount > SeedAudioMaxTargetLanguages {
			return 0, fmt.Errorf("parameters.targetLanguages must contain 1 to %d language codes", SeedAudioMaxTargetLanguages)
		}
		mins := ceilSeedAudioDurationMinutes(durationMs)
		return float64(mins) * float64(targetLanguageCount) * *card.TranslationPricePerMinute, nil
	case SeedAudioModeAudioSeparation:
		if card.SeparationPricePerMinute == nil {
			return 0, fmt.Errorf("audio_separation mode is not enabled for this model")
		}
		if durationMs <= 0 {
			return 0, fmt.Errorf("source audio duration could not be determined; upload via /v1/media")
		}
		mins := ceilSeedAudioDurationMinutes(durationMs)
		return float64(mins) * *card.SeparationPricePerMinute, nil
	default:
		return 0, fmt.Errorf("unsupported audio mode %q", mode)
	}
}

func SeedAudioTaskKey(id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "seed-audio:") {
		return trimmed
	}
	return "seed-audio:" + trimmed
}

func RawSeedAudioTaskID(id string) string {
	return strings.TrimPrefix(strings.TrimSpace(id), "seed-audio:")
}

// ResolveAudioPricingCard resolves structured ChannelAudioPricing from the group/channel pricing card.
func (s *OpenAIGatewayService) ResolveAudioPricingCard(ctx context.Context, billingModel string, apiKey *APIKey) *ChannelAudioPricing {
	if s == nil || apiKey == nil || apiKey.Group == nil {
		return nil
	}
	resolved := s.resolveOpenAIChannelPricing(ctx, billingModel, apiKey)
	if resolved == nil || resolved.channelPricing == nil {
		return nil
	}
	if resolved.channelPricing.AudioPricing != nil && !resolved.channelPricing.AudioPricing.IsEmpty() {
		return resolved.channelPricing.AudioPricing.Clone()
	}
	return nil
}

// SeedAudioMediaRecord binds an upstream mediaId to the creating user/API key and stores
// authoritative upstream-measured durationMs for minute-based audio/video modes.
type SeedAudioMediaRecord struct {
	MediaID    string `json:"media_id"`
	UserID     int64  `json:"user_id"`
	APIKeyID   int64  `json:"api_key_id"`
	AccountID  int64  `json:"account_id"`
	Type       string `json:"type"`
	DurationMs int64  `json:"duration_ms"`
	MimeType   string `json:"mime_type,omitempty"`
}

type seedAudioLocalMediaEntry struct {
	Record    SeedAudioMediaRecord
	ExpiresAt time.Time
}

var (
	seedAudioLocalMediaMu    sync.RWMutex
	seedAudioLocalMediaStore = map[string]seedAudioLocalMediaEntry{}
)

func seedAudioMediaCacheKey(userID, apiKeyID int64, mediaID string) string {
	id := strings.TrimSpace(mediaID)
	if userID <= 0 || apiKeyID <= 0 || id == "" {
		return ""
	}
	return fmt.Sprintf("seed-audio-media:%d:%d:%s", userID, apiKeyID, id)
}

func (s *OpenAIGatewayService) StoreSeedAudioMediaRecord(ctx context.Context, rec SeedAudioMediaRecord) error {
	key := seedAudioMediaCacheKey(rec.UserID, rec.APIKeyID, rec.MediaID)
	if key == "" {
		return fmt.Errorf("invalid seed audio media ownership record")
	}
	if s != nil && s.cache != nil {
		payload, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		return s.cache.SetGrokVideoPendingBilling(ctx, key, payload, SeedAudioMediaRecordTTL)
	}
	now := time.Now()
	seedAudioLocalMediaMu.Lock()
	for k, entry := range seedAudioLocalMediaStore {
		if now.After(entry.ExpiresAt) {
			delete(seedAudioLocalMediaStore, k)
		}
	}
	seedAudioLocalMediaStore[key] = seedAudioLocalMediaEntry{
		Record:    rec,
		ExpiresAt: now.Add(SeedAudioMediaRecordTTL),
	}
	seedAudioLocalMediaMu.Unlock()
	return nil
}

func (s *OpenAIGatewayService) LoadSeedAudioMediaRecord(ctx context.Context, userID, apiKeyID int64, mediaID string) (*SeedAudioMediaRecord, error) {
	key := seedAudioMediaCacheKey(userID, apiKeyID, mediaID)
	if key == "" {
		return nil, ErrStickySessionNotFound
	}
	if s != nil && s.cache != nil {
		raw, err := s.cache.GetGrokVideoPendingBilling(ctx, key)
		if err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			return nil, ErrStickySessionNotFound
		}
		var rec SeedAudioMediaRecord
		if unmarshalErr := json.Unmarshal(raw, &rec); unmarshalErr != nil || rec.MediaID == "" {
			return nil, ErrStickySessionNotFound
		}
		return &rec, nil
	}
	now := time.Now()
	seedAudioLocalMediaMu.RLock()
	entry, ok := seedAudioLocalMediaStore[key]
	seedAudioLocalMediaMu.RUnlock()
	if ok && !now.After(entry.ExpiresAt) {
		cp := entry.Record
		return &cp, nil
	}
	return nil, ErrStickySessionNotFound
}

// SeedAudioTaskResponse holds the sanitized upstream response and extracted status/outputs.
type SeedAudioTaskResponse struct {
	StatusCode   int
	Body         []byte
	TaskID       string
	Status       string
	ErrorMessage string
	Outputs      []SeedAudioOutput
}

type SeedAudioOutput struct {
	Type     string `json:"type"`
	URL      string `json:"url"`
	MimeType string `json:"mimeType"`
	Role     string `json:"role"`
}

func sanitizeSeedAudioTaskBody(body []byte, publicModel string) []byte {
	if !gjson.ValidBytes(body) {
		return body
	}
	out := body
	if gjson.GetBytes(out, "credits").Exists() {
		if stripped, err := sjson.DeleteBytes(out, "credits"); err == nil {
			out = stripped
		}
	}
	if pm := strings.TrimSpace(publicModel); pm != "" && gjson.GetBytes(out, "model").Exists() {
		if rewritten, err := sjson.SetBytes(out, "model", pm); err == nil {
			out = rewritten
		}
	}
	return out
}

func parseSeedAudioTaskResponse(statusCode int, body []byte, publicModel string) *SeedAudioTaskResponse {
	res := &SeedAudioTaskResponse{
		StatusCode: statusCode,
		Body:       sanitizeSeedAudioTaskBody(body, publicModel),
	}
	if !gjson.ValidBytes(body) {
		return res
	}
	res.TaskID = strings.TrimSpace(gjson.GetBytes(body, "id").String())
	res.Status = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "status").String()))
	res.ErrorMessage = strings.TrimSpace(gjson.GetBytes(body, "error.message").String())
	if outputs := gjson.GetBytes(body, "outputs"); outputs.IsArray() {
		for _, item := range outputs.Array() {
			res.Outputs = append(res.Outputs, SeedAudioOutput{
				Type:     strings.ToLower(strings.TrimSpace(item.Get("type").String())),
				URL:      strings.TrimSpace(item.Get("url").String()),
				MimeType: strings.TrimSpace(item.Get("mimeType").String()),
				Role:     strings.TrimSpace(item.Get("role").String()),
			})
		}
	}
	return res
}

func (s *OpenAIGatewayService) buildSeedAudioUpstreamRequest(
	ctx context.Context,
	account *Account,
	method string,
	endpoint string,
	body []byte,
	contentType string,
	idempotencyKey string,
) (*http.Request, error) {
	if account == nil {
		return nil, fmt.Errorf("upstream account is required")
	}
	baseURL := strings.TrimSpace(account.GetOpenAIBaseURL())
	if baseURL == "" {
		return nil, fmt.Errorf("upstream base_url is required for Seed Audio account")
	}
	validatedURL, err := s.validateUpstreamBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(validatedURL)), "https://") {
		return nil, fmt.Errorf("Seed Audio upstream base_url must use https")
	}
	targetURL := buildOpenAIEndpointURL(validatedURL, endpoint)
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil {
		return nil, err
	}
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	authHeaders, err := s.buildOpenAIAuthenticationHeaders(ctx, account, token)
	if err != nil {
		return nil, err
	}
	for k, vals := range authHeaders {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	if strings.TrimSpace(contentType) != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if strings.TrimSpace(idempotencyKey) != "" {
		req.Header.Set("Idempotency-Key", strings.TrimSpace(idempotencyKey))
	}
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	return req, nil
}

func (s *OpenAIGatewayService) doSeedAudioUpstream(
	ctx context.Context,
	account *Account,
	method string,
	endpoint string,
	body []byte,
	contentType string,
	idempotencyKey string,
) (int, []byte, string, error) {
	req, err := s.buildSeedAudioUpstreamRequest(ctx, account, method, endpoint, body, contentType, idempotencyKey)
	if err != nil {
		return 0, nil, "", err
	}
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return 0, nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, nil, "", err
	}
	return resp.StatusCode, respBody, resp.Header.Get("Content-Type"), nil
}

func (s *OpenAIGatewayService) SeedAudioUploadMedia(
	ctx context.Context,
	account *Account,
	userID, apiKeyID int64,
	body []byte,
	contentType string,
) (int, []byte, *SeedAudioMediaRecord, error) {
	status, respBody, _, err := s.doSeedAudioUpstream(ctx, account, http.MethodPost, "/v1/media", body, contentType, "")
	if err != nil {
		return 0, nil, nil, err
	}
	if status >= 200 && status < 300 {
		if !gjson.ValidBytes(respBody) {
			return http.StatusBadGateway, nil, nil, fmt.Errorf("upstream media upload returned invalid JSON")
		}
		mediaID := strings.TrimSpace(gjson.GetBytes(respBody, "id").String())
		if mediaID == "" {
			return http.StatusBadGateway, nil, nil, fmt.Errorf("upstream media upload returned empty media id")
		}
		rec := SeedAudioMediaRecord{
			MediaID:    mediaID,
			UserID:     userID,
			APIKeyID:   apiKeyID,
			AccountID:  account.ID,
			Type:       strings.ToLower(strings.TrimSpace(gjson.GetBytes(respBody, "type").String())),
			DurationMs: gjson.GetBytes(respBody, "durationMs").Int(),
			MimeType:   strings.TrimSpace(gjson.GetBytes(respBody, "mimeType").String()),
		}
		if storeErr := s.StoreSeedAudioMediaRecord(ctx, rec); storeErr != nil {
			return http.StatusServiceUnavailable, nil, nil, fmt.Errorf("failed to persist media ownership: %w", storeErr)
		}
		return status, respBody, &rec, nil
	}
	return status, respBody, nil, nil
}

func (s *OpenAIGatewayService) SeedAudioImportMedia(
	ctx context.Context,
	account *Account,
	userID, apiKeyID int64,
	body []byte,
) (int, []byte, *SeedAudioMediaRecord, error) {
	status, respBody, _, err := s.doSeedAudioUpstream(ctx, account, http.MethodPost, "/v1/media/import", body, "application/json", "")
	if err != nil {
		return 0, nil, nil, err
	}
	if status >= 200 && status < 300 {
		if !gjson.ValidBytes(respBody) {
			return http.StatusBadGateway, nil, nil, fmt.Errorf("upstream media import returned invalid JSON")
		}
		mediaID := strings.TrimSpace(gjson.GetBytes(respBody, "id").String())
		if mediaID == "" {
			return http.StatusBadGateway, nil, nil, fmt.Errorf("upstream media import returned empty media id")
		}
		rec := SeedAudioMediaRecord{
			MediaID:    mediaID,
			UserID:     userID,
			APIKeyID:   apiKeyID,
			AccountID:  account.ID,
			Type:       strings.ToLower(strings.TrimSpace(gjson.GetBytes(respBody, "type").String())),
			DurationMs: gjson.GetBytes(respBody, "durationMs").Int(),
			MimeType:   strings.TrimSpace(gjson.GetBytes(respBody, "mimeType").String()),
		}
		if storeErr := s.StoreSeedAudioMediaRecord(ctx, rec); storeErr != nil {
			return http.StatusServiceUnavailable, nil, nil, fmt.Errorf("failed to persist media ownership: %w", storeErr)
		}
		return status, respBody, &rec, nil
	}
	return status, respBody, nil, nil
}

// SeedAudioRegisterMediaURL registers a public URL as an upstream mediaId bound to the caller.
// For image/video it calls upstream POST /v1/media/import with transfer=true (so upstream probes durationMs).
// For audio it fetches via SSRF-safe public-hosts-only transport and uploads via POST /v1/media.
func (s *OpenAIGatewayService) SeedAudioRegisterMediaURL(
	ctx context.Context,
	account *Account,
	userID, apiKeyID int64,
	rawURL string,
	mediaType string,
) (*SeedAudioMediaRecord, error) {
	u := strings.TrimSpace(rawURL)
	if !validMiniMaxH3OutputURL(u) {
		return nil, fmt.Errorf("invalid public media URL")
	}
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	if mt == "image" || mt == "video" {
		payload, err := json.Marshal(map[string]any{
			"url":      u,
			"type":     mt,
			"transfer": true,
		})
		if err != nil {
			return nil, err
		}
		status, respBody, rec, err := s.SeedAudioImportMedia(ctx, account, userID, apiKeyID, payload)
		if err != nil {
			return nil, err
		}
		if status < 200 || status >= 300 || rec == nil {
			msg := sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(respBody))
			if msg == "" {
				msg = fmt.Sprintf("upstream media import failed (status %d)", status)
			}
			return nil, errors.New(msg)
		}
		return rec, nil
	}
	// Audio: fetch via SSRF-protected transport and upload to upstream /v1/media.
	fetchCtx := WithHTTPUpstreamRedirectsAllowed(WithHTTPUpstreamPublicHostsOnly(ctx))
	fetchCtx = WithSelfOperatedAccountOutboundGuard(fetchCtx, account)
	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("invalid audio URL")
	}
	req.Header.Set("Accept", "audio/*,application/octet-stream")
	proxyURL := ""
	if account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	resp, err := s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch reference audio URL")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("failed to fetch reference audio URL (status %d)", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, SeedAudioMaxAudioFetchSize+1))
	if err != nil {
		return nil, fmt.Errorf("failed to read reference audio URL")
	}
	if int64(len(data)) > SeedAudioMaxAudioFetchSize {
		return nil, fmt.Errorf("reference audio exceeds 15 MiB limit")
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("reference audio URL returned empty body")
	}
	parsedURL, _ := url.Parse(u)
	fileName := "reference.mp3"
	if parsedURL != nil {
		if base := path.Base(parsedURL.Path); base != "" && base != "." && base != "/" {
			fileName = base
		}
	}
	ct := strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	if ct == "" || ct == "application/octet-stream" {
		switch strings.ToLower(path.Ext(fileName)) {
		case ".wav":
			ct = "audio/wav"
		default:
			ct = "audio/mpeg"
		}
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, fileName))
	hdr.Set("Content-Type", ct)
	part, err := mw.CreatePart(hdr)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(data); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	status, respBody, rec, err := s.SeedAudioUploadMedia(ctx, account, userID, apiKeyID, buf.Bytes(), mw.FormDataContentType())
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 || rec == nil {
		msg := sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(respBody))
		if msg == "" {
			msg = fmt.Sprintf("upstream audio media upload failed (status %d)", status)
		}
		return nil, errors.New(msg)
	}
	return rec, nil
}

func (s *OpenAIGatewayService) SeedAudioCreateTask(
	ctx context.Context,
	account *Account,
	body []byte,
	upstreamModel string,
	publicModel string,
	canonicalMode string,
	idempotencyKey string,
) (*SeedAudioTaskResponse, error) {
	payload, err := sjson.SetBytes(body, "type", "audio")
	if err != nil {
		return nil, err
	}
	payload, err = sjson.SetBytes(payload, "model", upstreamModel)
	if err != nil {
		return nil, err
	}
	if canonicalMode != "" {
		payload, err = sjson.SetBytes(payload, "mode", canonicalMode)
		if err != nil {
			return nil, err
		}
		if gjson.GetBytes(payload, "parameters.mode").Exists() {
			payload, err = sjson.SetBytes(payload, "parameters.mode", canonicalMode)
			if err != nil {
				return nil, err
			}
		}
	}
	status, respBody, _, err := s.doSeedAudioUpstream(ctx, account, http.MethodPost, "/v1/tasks", payload, "application/json", idempotencyKey)
	if err != nil {
		return nil, err
	}
	return parseSeedAudioTaskResponse(status, respBody, publicModel), nil
}

func (s *OpenAIGatewayService) SeedAudioGetTask(
	ctx context.Context,
	account *Account,
	rawTaskID string,
	publicModel string,
) (*SeedAudioTaskResponse, error) {
	endpoint := "/v1/tasks/" + url.PathEscape(RawSeedAudioTaskID(rawTaskID))
	status, respBody, _, err := s.doSeedAudioUpstream(ctx, account, http.MethodGet, endpoint, nil, "", "")
	if err != nil {
		return nil, err
	}
	return parseSeedAudioTaskResponse(status, respBody, publicModel), nil
}

func (s *OpenAIGatewayService) SeedAudioCancelTask(
	ctx context.Context,
	account *Account,
	rawTaskID string,
	publicModel string,
) (*SeedAudioTaskResponse, error) {
	endpoint := "/v1/tasks/" + url.PathEscape(RawSeedAudioTaskID(rawTaskID)) + "/cancel"
	status, respBody, _, err := s.doSeedAudioUpstream(ctx, account, http.MethodPost, endpoint, []byte("{}"), "application/json", "")
	if err != nil {
		return nil, err
	}
	return parseSeedAudioTaskResponse(status, respBody, publicModel), nil
}

// SeedAudioDownloadOutputAudio downloads a completed audio output via SSRF-safe public-hosts-only transport.
func (s *OpenAIGatewayService) SeedAudioDownloadOutputAudio(
	ctx context.Context,
	account *Account,
	rawURL string,
) ([]byte, string, error) {
	if !validMiniMaxH3OutputURL(rawURL) {
		return nil, "", fmt.Errorf("audio provider returned an invalid output URL")
	}
	reqCtx := WithHTTPUpstreamRedirectsAllowed(WithHTTPUpstreamPublicHostsOnly(ctx))
	reqCtx = WithSelfOperatedAccountOutboundGuard(reqCtx, account)
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("invalid audio output request")
	}
	req.Header.Set("Accept", "audio/*,application/octet-stream")
	proxyURL := ""
	if account != nil && account.ProxyID != nil && account.Proxy != nil {
		proxyURL = account.Proxy.URL()
	}
	accountID := int64(0)
	concurrency := 0
	if account != nil {
		accountID = account.ID
		concurrency = account.Concurrency
	}
	resp, err := s.httpUpstream.Do(req, proxyURL, accountID, concurrency)
	if err != nil {
		return nil, "", fmt.Errorf("audio output download failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("audio output download returned status %d", resp.StatusCode)
	}
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mediaType != "" && !strings.HasPrefix(mediaType, "audio/") && mediaType != "application/octet-stream" {
		return nil, "", fmt.Errorf("audio output response is not audio data")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, SeedAudioMaxOutputBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("failed to read audio output")
	}
	if int64(len(data)) > SeedAudioMaxOutputBytes {
		return nil, "", fmt.Errorf("audio output exceeds size limit")
	}
	if mediaType == "" {
		mediaType = "audio/mpeg"
	}
	return data, mediaType, nil
}

// pollSeedAudioBillingJob reconciles an async Seed Audio MediaBillingJob in the background worker.
func (s *OpenAIGatewayService) pollSeedAudioBillingJob(ctx context.Context, account *Account, job *MediaBillingJob, pending *GrokVideoPendingBilling) error {
	resp, err := s.SeedAudioGetTask(ctx, account, job.UpstreamTaskID, pending.Model)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
		if job.Intent == nil && !job.CreatedAt.IsZero() && time.Since(job.CreatedAt) >= grokVideoMissingTaskGrace {
			switch job.Status {
			case MediaBillingSubmitted:
				return s.reconcileGrokVideoBillingJob(ctx, job, "upstream_task_missing")
			case MediaBillingReconciliation:
				return s.FailGrokVideoBillingJob(ctx, job)
			}
		}
		return fmt.Errorf("seed audio upstream status %d", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("seed audio upstream status %d", resp.StatusCode)
	}
	switch resp.Status {
	case "success", "succeeded", "completed":
		return s.SettleGrokVideoBillingJob(ctx, job, &OpenAIForwardResult{
			VideoStatus: "succeeded",
			VideoCount:  1,
		})
	case "failed", "canceled", "cancelled", "expired":
		return s.FailGrokVideoBillingJob(ctx, job)
	case "pending", "running", "queued", "in_progress", "":
		return nil
	default:
		return fmt.Errorf("unrecognized seed audio task status %q", resp.Status)
	}
}

// ParseSeedAudioSpeechRequest parses an OpenAI-compatible POST /v1/audio/speech payload
// and builds the corresponding Seed Audio task payload + character count.
type SeedAudioSpeechRequest struct {
	Model           string
	Input           string
	CharCount       int
	Format          string
	SampleRate      int
	SpeechRate      *int
	LoudnessRate    *int
	PitchRate       *int
	RawInputs       gjson.Result
}

func ParseSeedAudioSpeechRequest(body []byte) (SeedAudioSpeechRequest, error) {
	var req SeedAudioSpeechRequest
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return req, fmt.Errorf("request body must be a JSON object")
	}
	req.Model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if req.Model == "" {
		return req, fmt.Errorf("model is required")
	}
	inputVal := gjson.GetBytes(body, "input")
	if !inputVal.Exists() || inputVal.Type == gjson.Null {
		inputVal = gjson.GetBytes(body, "prompt")
	}
	if inputVal.Type != gjson.String {
		return req, fmt.Errorf("input is required")
	}
	req.Input = strings.TrimSpace(inputVal.String())
	if req.Input == "" {
		return req, fmt.Errorf("input must not be empty")
	}
	req.CharCount = utf8.RuneCountInString(req.Input)
	if req.CharCount > SeedAudioMaxPromptRunes {
		return req, fmt.Errorf("input exceeds maximum length of %d characters", SeedAudioMaxPromptRunes)
	}

	rawFormat := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "response_format").String()))
	if rawFormat == "" {
		rawFormat = strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "format").String()))
	}
	switch rawFormat {
	case "", "mp3":
		req.Format = "mp3"
	case "wav":
		req.Format = "wav"
	case "ogg_opus", "opus", "ogg":
		req.Format = "ogg_opus"
	case "pcm":
		req.Format = "pcm"
	default:
		return req, fmt.Errorf("unsupported response_format %q (supported: mp3, wav, ogg_opus, pcm)", rawFormat)
	}

	if sr := firstExistingJSON(body, "sample_rate", "sampleRate"); sr.Exists() && sr.Type == gjson.Number {
		req.SampleRate = int(sr.Int())
	}
	if sp := firstExistingJSON(body, "speech_rate", "speechRate"); sp.Exists() && sp.Type == gjson.Number {
		v := int(sp.Int())
		if v < -50 || v > 100 {
			return req, fmt.Errorf("speech_rate must be between -50 and 100")
		}
		req.SpeechRate = &v
	} else if speed := gjson.GetBytes(body, "speed"); speed.Exists() && speed.Type == gjson.Number {
		f := speed.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) || f < 0.5 || f > 2.0 {
			return req, fmt.Errorf("speed must be between 0.5 and 2.0")
		}
		v := int(math.Round((f - 1.0) * 100))
		if v < -50 {
			v = -50
		}
		if v > 100 {
			v = 100
		}
		req.SpeechRate = &v
	}
	if lr := firstExistingJSON(body, "loudness_rate", "loudnessRate"); lr.Exists() && lr.Type == gjson.Number {
		v := int(lr.Int())
		if v < -50 || v > 100 {
			return req, fmt.Errorf("loudness_rate must be between -50 and 100")
		}
		req.LoudnessRate = &v
	}
	if pr := firstExistingJSON(body, "pitch_rate", "pitchRate"); pr.Exists() && pr.Type == gjson.Number {
		v := int(pr.Int())
		if v < -12 || v > 12 {
			return req, fmt.Errorf("pitch_rate must be between -12 and 12")
		}
		req.PitchRate = &v
	}
	req.RawInputs = gjson.GetBytes(body, "inputs")
	return req, nil
}

func firstExistingJSON(body []byte, paths ...string) gjson.Result {
	for _, p := range paths {
		if r := gjson.GetBytes(body, p); r.Exists() && r.Type != gjson.Null {
			return r
		}
	}
	return gjson.Result{}
}

func SeedAudioContentTypeForFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "wav":
		return "audio/wav"
	case "ogg_opus", "opus", "ogg":
		return "audio/ogg"
	case "pcm":
		return "application/octet-stream"
	default:
		return "audio/mpeg"
	}
}

// SeedAudioTaskCreateInfo holds parsed billing/routing inputs for POST /v1/audio/tasks.
type SeedAudioTaskCreateInfo struct {
	Model               string
	Mode                string
	Prompt              string
	CharCount           int
	TargetLanguageCount int
}

func ParseSeedAudioTaskCreateRequest(body []byte) (SeedAudioTaskCreateInfo, error) {
	var info SeedAudioTaskCreateInfo
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return info, fmt.Errorf("request body must be a JSON object")
	}
	info.Model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
	if info.Model == "" {
		return info, fmt.Errorf("model is required")
	}
	rawMode := strings.TrimSpace(gjson.GetBytes(body, "mode").String())
	if rawMode == "" {
		rawMode = strings.TrimSpace(gjson.GetBytes(body, "parameters.mode").String())
	}
	mode := NormalizeSeedAudioMode(rawMode)
	if mode == "" {
		return info, fmt.Errorf("unsupported audio mode %q", rawMode)
	}
	info.Mode = mode
	info.Prompt = gjson.GetBytes(body, "prompt").String()
	// Count exact runes of the prompt forwarded upstream so local billing matches upstream character counting.
	info.CharCount = utf8.RuneCountInString(info.Prompt)
	if info.CharCount > SeedAudioMaxPromptRunes {
		return info, fmt.Errorf("prompt exceeds maximum length of %d characters", SeedAudioMaxPromptRunes)
	}
	if mode == SeedAudioModeAudioGeneration && strings.TrimSpace(info.Prompt) == "" {
		return info, fmt.Errorf("prompt is required for audio_generation")
	}
	if mode == SeedAudioModeVideoTranslationDubbing {
		langs := gjson.GetBytes(body, "parameters.targetLanguages")
		if !langs.IsArray() || len(langs.Array()) == 0 || len(langs.Array()) > SeedAudioMaxTargetLanguages {
			return info, fmt.Errorf("parameters.targetLanguages must contain 1 to %d language codes", SeedAudioMaxTargetLanguages)
		}
		info.TargetLanguageCount = len(langs.Array())
	}
	return info, nil
}

// WriteSeedAudioUpstreamError forwards a sanitized upstream error envelope to the client.
func WriteSeedAudioUpstreamError(c *gin.Context, statusCode int, respBody []byte) {
	if statusCode < 400 {
		statusCode = http.StatusBadGateway
	}
	msg := sanitizeUpstreamErrorMessage(extractUpstreamErrorMessage(respBody))
	if msg == "" {
		msg = fmt.Sprintf("Audio provider request failed (status %d)", statusCode)
	}
	errType := "upstream_error"
	if statusCode >= 400 && statusCode < 500 {
		errType = "invalid_request_error"
	}
	MarkResponseCommitted(c)
	c.JSON(statusCode, gin.H{
		"error": gin.H{
			"type":    errType,
			"message": msg,
		},
	})
}
