package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"go.uber.org/zap"
)

// SeedAudioMediaUpload proxies multipart POST /v1/media to the upstream Seed Audio provider
// and records ownership + authoritative durationMs for subsequent task billing.
func (h *OpenAIGatewayHandler) SeedAudioMediaUpload(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	ingress, body, ok := h.prepareOpenAIIngress(c, openAIIngressOptions{
		component:        "handler.openai_gateway.seed_audio_media_upload",
		setInitialOpsCtx: true,
		writeErr:         h.errorResponse,
	})
	if !ok {
		return
	}
	apiKey := ingress.apiKey
	subject := ingress.subject

	contentType := strings.TrimSpace(c.GetHeader("Content-Type"))
	if !strings.HasPrefix(strings.ToLower(contentType), "multipart/form-data") {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "POST /v1/media requires multipart/form-data with a file field")
		return
	}
	if int64(len(body)) > service.SeedAudioMaxUploadBytes {
		h.errorResponse(c, http.StatusRequestEntityTooLarge, "invalid_request_error", "Uploaded media exceeds 200 MiB limit")
		return
	}
	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}
	sessionHash := h.gatewayService.GenerateExplicitSessionHash(c, []byte(fmt.Sprintf("seed-audio-media:%d:%d", subject.UserID, apiKey.ID)))
	requestCtx := service.WithOpenAIProfitControlSuppressed(c.Request.Context())
	selection, _, err := h.gatewayService.SelectAccountWithSchedulerForImages(
		requestCtx, apiKey.GroupID, sessionHash, "", nil, service.OpenAIImagesCapabilityAPIKey,
	)
	if err != nil || selection == nil || selection.Account == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "no_available_accounts", "No available upstream account for media upload")
		return
	}
	accountReleaseFunc, slotAcquired := h.acquireSeedAudioAccountSlot(c, apiKey.GroupID, sessionHash, selection, ingress.reqLog)
	if !slotAcquired {
		return
	}
	if accountReleaseFunc != nil {
		defer accountReleaseFunc()
	}
	status, respBody, _, err := h.gatewayService.SeedAudioUploadMedia(requestCtx, selection.Account, subject.UserID, apiKey.ID, body, contentType)
	if err != nil {
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to upload media to upstream provider")
		return
	}
	if status >= 400 {
		service.WriteSeedAudioUpstreamError(c, status, respBody)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(status, "application/json", respBody)
}

// SeedAudioMediaImport proxies JSON POST /v1/media/import to the upstream Seed Audio provider
// and records ownership + durationMs for subsequent task billing.
func (h *OpenAIGatewayHandler) SeedAudioMediaImport(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	ingress, body, ok := h.prepareOpenAIIngress(c, openAIIngressOptions{
		component:        "handler.openai_gateway.seed_audio_media_import",
		setInitialOpsCtx: true,
		writeErr:         h.errorResponse,
	})
	if !ok {
		return
	}
	apiKey := ingress.apiKey
	subject := ingress.subject

	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "request body must be a JSON object")
		return
	}
	rawURL := strings.TrimSpace(gjson.GetBytes(body, "url").String())
	mediaType := strings.ToLower(strings.TrimSpace(gjson.GetBytes(body, "type").String()))
	if rawURL == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "url is required")
		return
	}
	if mediaType != "image" && mediaType != "video" && mediaType != "audio" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "type must be image, video, or audio")
		return
	}
	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}
	sessionHash := h.gatewayService.GenerateExplicitSessionHash(c, []byte(fmt.Sprintf("seed-audio-media:%d:%d", subject.UserID, apiKey.ID)))
	requestCtx := service.WithOpenAIProfitControlSuppressed(c.Request.Context())
	selection, _, err := h.gatewayService.SelectAccountWithSchedulerForImages(
		requestCtx, apiKey.GroupID, sessionHash, "", nil, service.OpenAIImagesCapabilityAPIKey,
	)
	if err != nil || selection == nil || selection.Account == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "no_available_accounts", "No available upstream account for media import")
		return
	}
	accountReleaseFunc, slotAcquired := h.acquireSeedAudioAccountSlot(c, apiKey.GroupID, sessionHash, selection, ingress.reqLog)
	if !slotAcquired {
		return
	}
	if accountReleaseFunc != nil {
		defer accountReleaseFunc()
	}
	if mediaType == "audio" {
		rec, regErr := h.gatewayService.SeedAudioRegisterMediaURL(requestCtx, selection.Account, subject.UserID, apiKey.ID, rawURL, "audio")
		if regErr != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", regErr.Error())
			return
		}
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusOK, gin.H{
			"id":         rec.MediaID,
			"type":       rec.Type,
			"mimeType":   rec.MimeType,
			"durationMs": rec.DurationMs,
		})
		return
	}
	status, respBody, _, err := h.gatewayService.SeedAudioImportMedia(requestCtx, selection.Account, subject.UserID, apiKey.ID, body)
	if err != nil {
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to import media on upstream provider")
		return
	}
	if status >= 400 {
		service.WriteSeedAudioUpstreamError(c, status, respBody)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.Data(status, "application/json", respBody)
}

// resolveSeedAudioTaskInputs validates ownership of every referenced mediaId in inputs.{images,videos,audios},
// optionally auto-imports items supplied with a "url" field instead of "mediaId", and returns the authoritative
// durationMs of the primary source video/audio for duration-billed modes.
func (h *OpenAIGatewayHandler) resolveSeedAudioTaskInputs(
	ctx context.Context,
	account *service.Account,
	userID, apiKeyID int64,
	body []byte,
	mode string,
) ([]byte, int64, error) {
	inputsVal := gjson.GetBytes(body, "inputs")
	if !inputsVal.Exists() || inputsVal.Type == gjson.Null {
		if mode == service.SeedAudioModeVideoDubbing || mode == service.SeedAudioModeVideoTranslationDubbing {
			return nil, 0, fmt.Errorf("inputs.videos is required for %s", mode)
		}
		if mode == service.SeedAudioModeAudioSeparation {
			return nil, 0, fmt.Errorf("inputs.audios is required for audio_separation")
		}
		return body, 0, nil
	}
	if !inputsVal.IsObject() {
		return nil, 0, fmt.Errorf("inputs must be a JSON object")
	}

	outBody := body
	var sourceVideoDurationMs int64
	var sourceAudioDurationMs int64

	type mediaSection struct {
		field     string
		mediaType string
	}
	sections := []mediaSection{
		{field: "images", mediaType: "image"},
		{field: "videos", mediaType: "video"},
		{field: "audios", mediaType: "audio"},
	}

	for _, sec := range sections {
		arrPath := "inputs." + sec.field
		arr := gjson.GetBytes(outBody, arrPath)
		if !arr.Exists() || arr.Type == gjson.Null {
			continue
		}
		if !arr.IsArray() {
			return nil, 0, fmt.Errorf("%s must be an array", arrPath)
		}
		items := arr.Array()
		for i, item := range items {
			if !item.IsObject() {
				return nil, 0, fmt.Errorf("%s[%d] must be an object", arrPath, i)
			}
			mediaID := strings.TrimSpace(item.Get("mediaId").String())
			rawURL := strings.TrimSpace(item.Get("url").String())
			var rec *service.SeedAudioMediaRecord
			var err error
			if mediaID != "" {
				rec, err = h.gatewayService.LoadSeedAudioMediaRecord(ctx, userID, apiKeyID, mediaID)
				if err != nil {
					if errors.Is(err, service.ErrStickySessionNotFound) {
						return nil, 0, fmt.Errorf("mediaId %q was not uploaded by this API key or has expired", mediaID)
					}
					return nil, 0, fmt.Errorf("failed to verify mediaId ownership")
				}
				if rec.AccountID > 0 && account != nil && rec.AccountID != account.ID {
					return nil, 0, fmt.Errorf("mediaId %q belongs to a different upstream account", mediaID)
				}
			} else if rawURL != "" {
				rec, err = h.gatewayService.SeedAudioRegisterMediaURL(ctx, account, userID, apiKeyID, rawURL, sec.mediaType)
				if err != nil {
					return nil, 0, err
				}
				itemPath := fmt.Sprintf("%s.%d", arrPath, i)
				outBody, err = sjson.SetBytes(outBody, itemPath+".mediaId", rec.MediaID)
				if err != nil {
					return nil, 0, err
				}
				outBody, err = sjson.DeleteBytes(outBody, itemPath+".url")
				if err != nil {
					return nil, 0, err
				}
			} else {
				return nil, 0, fmt.Errorf("%s[%d] requires mediaId or url", arrPath, i)
			}

			if rec != nil {
				if sec.mediaType == "video" && i == 0 && rec.DurationMs > 0 {
					sourceVideoDurationMs = rec.DurationMs
				}
				if sec.mediaType == "audio" && i == 0 && rec.DurationMs > 0 {
					sourceAudioDurationMs = rec.DurationMs
				}
			}
		}
	}

	switch mode {
	case service.SeedAudioModeVideoDubbing, service.SeedAudioModeVideoTranslationDubbing:
		return outBody, sourceVideoDurationMs, nil
	case service.SeedAudioModeAudioSeparation:
		return outBody, sourceAudioDurationMs, nil
	default:
		return outBody, 0, nil
	}
}

// SeedAudioTaskCreate handles POST /v1/audio/tasks (async Seed Audio creation for all 4 modes).
func (h *OpenAIGatewayHandler) SeedAudioTaskCreate(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	ingress, body, ok := h.prepareOpenAIIngress(c, openAIIngressOptions{
		component:        "handler.openai_gateway.seed_audio_task_create",
		setInitialOpsCtx: true,
		writeErr:         h.errorResponse,
	})
	if !ok {
		return
	}
	apiKey := ingress.apiKey
	subject := ingress.subject
	reqLog := ingress.reqLog

	info, err := service.ParseSeedAudioTaskCreateRequest(body)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	publicModel := info.Model
	reqLog = reqLog.With(zap.String("model", publicModel), zap.String("audio_mode", info.Mode))
	setOpsRequestContext(c, publicModel, false)
	setOpsEndpointContext(c, "", int16(service.RequestTypeSync))

	if trimmedPrompt := strings.TrimSpace(info.Prompt); trimmedPrompt != "" {
		if auditBody, marshalErr := json.Marshal(map[string]string{"prompt": trimmedPrompt}); marshalErr == nil {
			if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIImages, publicModel, auditBody); decision != nil && !decision.AllowNextStage {
				h.openAISecurityAuditError(c, decision)
				return
			}
		}
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &streamStarted, reqLog)
	if !acquired {
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}

	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, publicModel)
	routingModel := publicModel
	if mapped := strings.TrimSpace(channelMapping.MappedModel); mapped != "" {
		routingModel = mapped
	}

	audioCard := h.gatewayService.ResolveAudioPricingCard(c.Request.Context(), routingModel, apiKey)
	if audioCard == nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Audio pricing is not configured for this model")
		return
	}

	sessionHash := h.gatewayService.GenerateExplicitSessionHash(c, []byte(fmt.Sprintf("seed-audio-media:%d:%d", subject.UserID, apiKey.ID)))
	requestCtx := service.WithOpenAIProfitControlSuppressed(c.Request.Context())
	account, accountReleaseFunc, ok := h.selectSeedAudioAccountForBody(c, requestCtx, apiKey, subject.UserID, sessionHash, routingModel, body, reqLog)
	if !ok {
		return
	}
	if accountReleaseFunc != nil {
		defer accountReleaseFunc()
	}
	setOpsSelectedAccount(c, account.ID, account.Platform)

	resolvedBody, durationMs, err := h.resolveSeedAudioTaskInputs(requestCtx, account, subject.UserID, apiKey.ID, body, info.Mode)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	baseCost, err := service.CalculateSeedAudioCost(audioCard, info.Mode, info.CharCount, durationMs, info.TargetLanguageCount)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	upstreamModel := account.GetMappedModel(routingModel)
	service.SetOpsUpstreamModel(c, upstreamModel)
	pricingAt := time.Now()
	pending := service.GrokVideoPendingBilling{
		Provider:             service.VideoProviderSeedAudio,
		MiniMaxH3BaseCost:    &baseCost,
		GroupID:              derefGroupID(apiKey.GroupID),
		BindingGroupID:       derefGroupID(apiKey.GroupID),
		Model:                publicModel,
		OriginalModel:        publicModel,
		BillingModel:         routingModel,
		UpstreamModel:        upstreamModel,
		CreatedAt:            service.GrokVideoPendingCreatedAtNow(),
		VideoMode:            info.Mode,
		VideoDurationSeconds: 1,
	}

	var createJob *service.MediaBillingJob
	if h.gatewayService.HasDurableMediaBilling() {
		createJob, err = h.gatewayService.CreateGrokVideoBillingJob(requestCtx, &service.OpenAIRecordUsageInput{
			Result:             &service.OpenAIForwardResult{Model: publicModel, BillingModel: routingModel, UpstreamModel: upstreamModel, VideoProvider: service.VideoProviderSeedAudio},
			APIKey:             apiKey,
			User:               apiKey.User,
			Account:            account,
			Subscription:       subscription,
			PricingAt:          pricingAt,
			APIKeyService:      h.apiKeyService,
			InboundEndpoint:    GetInboundEndpoint(c),
			UpstreamEndpoint:   "/v1/tasks",
			RequestPayloadHash: service.HashUsageRequestPayload(resolvedBody),
			QuotaPlatform:      service.PlatformOpenAI,
			ChannelUsageFields: service.ChannelUsageFields{OriginalModel: publicModel, ChannelMappedModel: routingModel},
		}, pending)
		if err != nil {
			h.handlePreauthorizationError(c, err, false)
			return
		}
		if createJob != nil {
			pending.DurableJobID = createJob.ID
		}
	}

	resp, err := h.gatewayService.SeedAudioCreateTask(requestCtx, account, resolvedBody, upstreamModel, publicModel, info.Mode, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if createJob != nil {
			_ = h.gatewayService.FailGrokVideoBillingJob(requestCtx, createJob)
		}
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to create audio task on upstream provider")
		return
	}
	if resp.StatusCode >= 400 || resp.TaskID == "" {
		if createJob != nil {
			_ = h.gatewayService.FailGrokVideoBillingJob(requestCtx, createJob)
		}
		service.WriteSeedAudioUpstreamError(c, resp.StatusCode, resp.Body)
		return
	}

	taskKey := service.SeedAudioTaskKey(resp.TaskID)
	storeCtx, cancel := context.WithTimeout(context.WithoutCancel(requestCtx), 5*time.Second)
	defer cancel()
	_ = h.gatewayService.BindGrokMediaVideoRequestAccount(storeCtx, apiKey.GroupID, taskKey, subject.UserID, apiKey.ID, account.ID)
	if createJob != nil {
		if submitErr := h.submitSeedAudioBillingJobWithRetry(storeCtx, createJob, taskKey, pending); submitErr != nil {
			reqLog.Error("seed_audio.submit_billing_job_failed", zap.String("task_id", resp.TaskID), zap.Error(submitErr))
			h.errorResponse(c, http.StatusServiceUnavailable, "billing_error", "Audio task was accepted upstream but billing persistence failed; contact support with task id "+resp.TaskID)
			return
		}
	}
	_ = h.gatewayService.StoreGrokVideoPendingBilling(storeCtx, taskKey, subject.UserID, apiKey.ID, pending)

	c.Header("Cache-Control", "no-store")
	c.Data(resp.StatusCode, "application/json", resp.Body)
}

// SeedAudioTaskGet handles GET /v1/audio/tasks/:task_id.
func (h *OpenAIGatewayHandler) SeedAudioTaskGet(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	ingress, _, ok := h.prepareOpenAIIngress(c, openAIIngressOptions{
		component:        "handler.openai_gateway.seed_audio_task_get",
		allowEmptyBody:   true,
		setInitialOpsCtx: true,
		writeErr:         h.errorResponse,
	})
	if !ok {
		return
	}
	apiKey := ingress.apiKey
	subject := ingress.subject
	rawTaskID := strings.TrimSpace(c.Param("task_id"))
	if rawTaskID == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "task_id is required")
		return
	}
	taskKey := service.SeedAudioTaskKey(rawTaskID)
	ctx := c.Request.Context()

	durableJob, pending, account, err := h.resolveSeedAudioTaskOwner(ctx, apiKey, subject.UserID, taskKey)
	if err != nil {
		if errors.Is(err, service.ErrStickySessionNotFound) {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "Audio task not found")
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "billing_error", "Audio task information is temporarily unavailable")
		return
	}
	publicModel := ""
	if pending != nil {
		publicModel = pending.Model
	}
	resp, err := h.gatewayService.SeedAudioGetTask(ctx, account, rawTaskID, publicModel)
	if err != nil {
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to query audio task status")
		return
	}
	if resp.StatusCode >= 400 {
		service.WriteSeedAudioUpstreamError(c, resp.StatusCode, resp.Body)
		return
	}
	if durableJob != nil {
		switch resp.Status {
		case "success", "succeeded", "completed":
			if settleErr := h.gatewayService.SettleGrokVideoBillingJob(ctx, durableJob, &service.OpenAIForwardResult{
				VideoStatus:   "succeeded",
				VideoCount:    1,
				VideoProvider: service.VideoProviderSeedAudio,
			}); settleErr != nil {
				ingress.reqLog.Warn("seed_audio.settle_failed", zap.String("task_id", rawTaskID), zap.Error(settleErr))
			}
		case "failed", "canceled", "cancelled", "expired":
			if failErr := h.gatewayService.FailGrokVideoBillingJob(ctx, durableJob); failErr != nil {
				ingress.reqLog.Warn("seed_audio.refund_failed", zap.String("task_id", rawTaskID), zap.Error(failErr))
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.Data(resp.StatusCode, "application/json", resp.Body)
}

// SeedAudioTaskCancel handles POST /v1/audio/tasks/:task_id/cancel.
func (h *OpenAIGatewayHandler) SeedAudioTaskCancel(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	ingress, _, ok := h.prepareOpenAIIngress(c, openAIIngressOptions{
		component:        "handler.openai_gateway.seed_audio_task_cancel",
		allowEmptyBody:   true,
		setInitialOpsCtx: true,
		writeErr:         h.errorResponse,
	})
	if !ok {
		return
	}
	apiKey := ingress.apiKey
	subject := ingress.subject
	rawTaskID := strings.TrimSpace(c.Param("task_id"))
	if rawTaskID == "" {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "task_id is required")
		return
	}
	taskKey := service.SeedAudioTaskKey(rawTaskID)
	ctx := c.Request.Context()

	durableJob, pending, account, err := h.resolveSeedAudioTaskOwner(ctx, apiKey, subject.UserID, taskKey)
	if err != nil {
		if errors.Is(err, service.ErrStickySessionNotFound) {
			h.errorResponse(c, http.StatusNotFound, "not_found_error", "Audio task not found")
			return
		}
		h.errorResponse(c, http.StatusServiceUnavailable, "billing_error", "Audio task information is temporarily unavailable")
		return
	}
	publicModel := ""
	if pending != nil {
		publicModel = pending.Model
	}
	resp, err := h.gatewayService.SeedAudioCancelTask(ctx, account, rawTaskID, publicModel)
	if err != nil {
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to cancel audio task")
		return
	}
	if resp.StatusCode >= 400 {
		service.WriteSeedAudioUpstreamError(c, resp.StatusCode, resp.Body)
		return
	}
	if durableJob != nil && (resp.Status == "canceled" || resp.Status == "cancelled" || resp.Status == "failed") {
		_ = h.gatewayService.FailGrokVideoBillingJob(ctx, durableJob)
	}
	c.Header("Cache-Control", "no-store")
	c.Data(resp.StatusCode, "application/json", resp.Body)
}

func (h *OpenAIGatewayHandler) resolveSeedAudioTaskOwner(
	ctx context.Context,
	apiKey *service.APIKey,
	userID int64,
	taskKey string,
) (*service.MediaBillingJob, *service.GrokVideoPendingBilling, *service.Account, error) {
	durableJob, err := h.gatewayService.LoadGrokVideoBillingJob(ctx, userID, apiKey.ID, taskKey)
	if err != nil {
		return nil, nil, nil, err
	}
	var pending *service.GrokVideoPendingBilling
	var accountID int64
	if durableJob != nil {
		pending, _ = service.GrokVideoBillingJobPending(durableJob)
		accountID = durableJob.AccountID
	} else {
		pending, _ = h.gatewayService.LoadGrokVideoPendingBilling(ctx, taskKey, userID, apiKey.ID)
		accountID, err = h.gatewayService.ResolveGrokMediaVideoRequestAccount(ctx, apiKey.GroupID, taskKey, userID, apiKey.ID)
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if accountID <= 0 {
		return nil, nil, nil, service.ErrStickySessionNotFound
	}
	account, err := h.gatewayService.GetVideoProviderBoundAccount(ctx, accountID, service.VideoProviderSeedAudio)
	if err != nil {
		return nil, nil, nil, err
	}
	return durableJob, pending, account, nil
}

// SeedAudioSpeech handles OpenAI-compatible synchronous POST /v1/audio/speech.
// It translates to upstream POST /v1/tasks (type=audio, mode=audio_generation),
// polls until completion, downloads the output audio safely, settles billing, and returns audio bytes.
func (h *OpenAIGatewayHandler) SeedAudioSpeech(c *gin.Context) {
	streamStarted := false
	defer h.recoverResponsesPanic(c, &streamStarted)

	ingress, body, ok := h.prepareOpenAIIngress(c, openAIIngressOptions{
		component:        "handler.openai_gateway.seed_audio_speech",
		setInitialOpsCtx: true,
		writeErr:         h.errorResponse,
	})
	if !ok {
		return
	}
	apiKey := ingress.apiKey
	subject := ingress.subject
	reqLog := ingress.reqLog

	parsed, err := service.ParseSeedAudioSpeechRequest(body)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	publicModel := parsed.Model
	reqLog = reqLog.With(zap.String("model", publicModel), zap.Int("char_count", parsed.CharCount))
	setOpsRequestContext(c, publicModel, false)
	setOpsEndpointContext(c, "", int16(service.RequestTypeSync))

	if auditBody, marshalErr := json.Marshal(map[string]string{"prompt": parsed.Input}); marshalErr == nil {
		if decision := h.checkSecurityAudit(c, reqLog, apiKey, subject, service.ContentModerationProtocolOpenAIImages, publicModel, auditBody); decision != nil && !decision.AllowNextStage {
			h.openAISecurityAuditError(c, decision)
			return
		}
	}

	subscription, _ := middleware2.GetSubscriptionFromContext(c)
	userReleaseFunc, acquired := h.acquireResponsesUserSlot(c, subject.UserID, subject.Concurrency, false, &streamStarted, reqLog)
	if !acquired {
		return
	}
	if userReleaseFunc != nil {
		defer userReleaseFunc()
	}

	if err := h.billingCacheService.CheckBillingEligibility(c.Request.Context(), apiKey.User, apiKey, apiKey.Group, subscription, service.QuotaPlatform(c.Request.Context(), apiKey)); err != nil {
		status, code, message, retryAfter := billingErrorDetails(err)
		if retryAfter > 0 {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
		}
		h.errorResponse(c, status, code, message)
		return
	}

	channelMapping, _ := h.gatewayService.ResolveChannelMappingAndRestrict(c.Request.Context(), apiKey.GroupID, publicModel)
	routingModel := publicModel
	if mapped := strings.TrimSpace(channelMapping.MappedModel); mapped != "" {
		routingModel = mapped
	}

	audioCard := h.gatewayService.ResolveAudioPricingCard(c.Request.Context(), routingModel, apiKey)
	if audioCard == nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "Audio pricing is not configured for this model")
		return
	}
	baseCost, err := service.CalculateSeedAudioCost(audioCard, service.SeedAudioModeAudioGeneration, parsed.CharCount, 0, 0)
	if err != nil {
		h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}

	sessionHash := h.gatewayService.GenerateExplicitSessionHash(c, []byte(fmt.Sprintf("seed-audio-media:%d:%d", subject.UserID, apiKey.ID)))
	requestCtx := service.WithOpenAIProfitControlSuppressed(c.Request.Context())
	account, accountReleaseFunc, ok := h.selectSeedAudioAccountForBody(c, requestCtx, apiKey, subject.UserID, sessionHash, routingModel, body, reqLog)
	if !ok {
		return
	}
	if accountReleaseFunc != nil {
		defer accountReleaseFunc()
	}
	setOpsSelectedAccount(c, account.ID, account.Platform)

	params := map[string]any{
		"format": parsed.Format,
	}
	if parsed.SampleRate > 0 {
		params["sampleRate"] = parsed.SampleRate
	}
	if parsed.SpeechRate != nil {
		params["speechRate"] = *parsed.SpeechRate
	}
	if parsed.LoudnessRate != nil {
		params["loudnessRate"] = *parsed.LoudnessRate
	}
	if parsed.PitchRate != nil {
		params["pitchRate"] = *parsed.PitchRate
	}
	taskMap := map[string]any{
		"type":       "audio",
		"model":      publicModel,
		"mode":       service.SeedAudioModeAudioGeneration,
		"prompt":     parsed.Input,
		"parameters": params,
	}
	taskPayload, err := json.Marshal(taskMap)
	if err != nil {
		h.errorResponse(c, http.StatusInternalServerError, "server_error", "Failed to build audio task payload")
		return
	}
	if parsed.RawInputs.Exists() && parsed.RawInputs.Type != gjson.Null {
		taskPayload, err = sjson.SetRawBytes(taskPayload, "inputs", []byte(parsed.RawInputs.Raw))
		if err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", "invalid inputs field")
			return
		}
		taskPayload, _, err = h.resolveSeedAudioTaskInputs(requestCtx, account, subject.UserID, apiKey.ID, taskPayload, service.SeedAudioModeAudioGeneration)
		if err != nil {
			h.errorResponse(c, http.StatusBadRequest, "invalid_request_error", err.Error())
			return
		}
	}

	upstreamModel := account.GetMappedModel(routingModel)
	service.SetOpsUpstreamModel(c, upstreamModel)
	pricingAt := time.Now()
	pending := service.GrokVideoPendingBilling{
		Provider:             service.VideoProviderSeedAudio,
		MiniMaxH3BaseCost:    &baseCost,
		GroupID:              derefGroupID(apiKey.GroupID),
		BindingGroupID:       derefGroupID(apiKey.GroupID),
		Model:                publicModel,
		OriginalModel:        publicModel,
		BillingModel:         routingModel,
		UpstreamModel:        upstreamModel,
		CreatedAt:            service.GrokVideoPendingCreatedAtNow(),
		VideoMode:            service.SeedAudioModeAudioGeneration,
		VideoDurationSeconds: 1,
	}

	var createJob *service.MediaBillingJob
	if h.gatewayService.HasDurableMediaBilling() {
		createJob, err = h.gatewayService.CreateGrokVideoBillingJob(requestCtx, &service.OpenAIRecordUsageInput{
			Result:             &service.OpenAIForwardResult{Model: publicModel, BillingModel: routingModel, UpstreamModel: upstreamModel, VideoProvider: service.VideoProviderSeedAudio},
			APIKey:             apiKey,
			User:               apiKey.User,
			Account:            account,
			Subscription:       subscription,
			PricingAt:          pricingAt,
			APIKeyService:      h.apiKeyService,
			InboundEndpoint:    GetInboundEndpoint(c),
			UpstreamEndpoint:   "/v1/tasks",
			RequestPayloadHash: service.HashUsageRequestPayload(taskPayload),
			QuotaPlatform:      service.PlatformOpenAI,
			ChannelUsageFields: service.ChannelUsageFields{OriginalModel: publicModel, ChannelMappedModel: routingModel},
		}, pending)
		if err != nil {
			h.handlePreauthorizationError(c, err, false)
			return
		}
		if createJob != nil {
			pending.DurableJobID = createJob.ID
		}
	}

	createResp, err := h.gatewayService.SeedAudioCreateTask(requestCtx, account, taskPayload, upstreamModel, publicModel, service.SeedAudioModeAudioGeneration, c.GetHeader("Idempotency-Key"))
	if err != nil {
		if createJob != nil {
			_ = h.gatewayService.FailGrokVideoBillingJob(requestCtx, createJob)
		}
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to create audio generation task")
		return
	}
	if createResp.StatusCode >= 400 || createResp.TaskID == "" {
		if createJob != nil {
			_ = h.gatewayService.FailGrokVideoBillingJob(requestCtx, createJob)
		}
		service.WriteSeedAudioUpstreamError(c, createResp.StatusCode, createResp.Body)
		return
	}

	taskKey := service.SeedAudioTaskKey(createResp.TaskID)
	storeCtx, cancelStore := context.WithTimeout(context.WithoutCancel(requestCtx), 5*time.Second)
	_ = h.gatewayService.BindGrokMediaVideoRequestAccount(storeCtx, apiKey.GroupID, taskKey, subject.UserID, apiKey.ID, account.ID)
	if createJob != nil {
		if submitErr := h.submitSeedAudioBillingJobWithRetry(storeCtx, createJob, taskKey, pending); submitErr != nil {
			cancelStore()
			reqLog.Error("seed_audio.speech_submit_billing_job_failed", zap.String("task_id", createResp.TaskID), zap.Error(submitErr))
			h.errorResponse(c, http.StatusServiceUnavailable, "billing_error", "Audio task was accepted upstream but billing persistence failed; contact support with task id "+createResp.TaskID)
			return
		}
	}
	_ = h.gatewayService.StoreGrokVideoPendingBilling(storeCtx, taskKey, subject.UserID, apiKey.ID, pending)
	cancelStore()

	// Poll upstream task until completion, failure, client disconnect, or timeout.
	pollCtx, cancelPoll := context.WithTimeout(requestCtx, service.SeedAudioSpeechPollTimeout)
	defer cancelPoll()

	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	var completed *service.SeedAudioTaskResponse
	for {
		select {
		case <-pollCtx.Done():
			if errors.Is(requestCtx.Err(), context.Canceled) {
				// Client disconnected; background media worker will settle or refund.
				return
			}
			c.JSON(http.StatusGatewayTimeout, gin.H{
				"error": gin.H{
					"type":    "task_timeout",
					"code":    "audio_task_timeout",
					"task_id": createResp.TaskID,
					"message": fmt.Sprintf("Audio generation is still running; query GET /v1/audio/tasks/%s for results", createResp.TaskID),
				},
			})
			return
		case <-ticker.C:
			pollResp, pollErr := h.gatewayService.SeedAudioGetTask(pollCtx, account, createResp.TaskID, publicModel)
			if pollErr != nil || pollResp.StatusCode >= 500 || pollResp.StatusCode == http.StatusTooManyRequests || pollResp.StatusCode == http.StatusRequestTimeout {
				continue
			}
			if pollResp.StatusCode >= 400 {
				// Do not refund on ambiguous non-terminal 4xx poll errors; leave durable job for background reconciliation.
				service.WriteSeedAudioUpstreamError(c, pollResp.StatusCode, pollResp.Body)
				return
			}
			switch pollResp.Status {
			case "success", "succeeded", "completed":
				completed = pollResp
			case "failed", "canceled", "cancelled", "expired":
				if createJob != nil {
					_ = h.gatewayService.FailGrokVideoBillingJob(context.Background(), createJob)
				}
				msg := pollResp.ErrorMessage
				if msg == "" {
					msg = "Audio generation failed"
				}
				h.errorResponse(c, http.StatusBadGateway, "upstream_error", msg)
				return
			}
		}
		if completed != nil {
			break
		}
	}

	var outputURL string
	var outputMime string
	for _, out := range completed.Outputs {
		if out.URL != "" && (out.Type == "audio" || strings.HasPrefix(strings.ToLower(out.MimeType), "audio/")) {
			outputURL = out.URL
			outputMime = out.MimeType
			break
		}
	}
	if outputURL == "" && len(completed.Outputs) > 0 {
		outputURL = completed.Outputs[0].URL
		outputMime = completed.Outputs[0].MimeType
	}
	if outputURL == "" {
		if createJob != nil {
			_ = h.gatewayService.FailGrokVideoBillingJob(context.Background(), createJob)
		}
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Audio generation succeeded without output URL")
		return
	}

	audioBytes, dlMime, err := h.gatewayService.SeedAudioDownloadOutputAudio(requestCtx, account, outputURL)
	if err != nil {
		reqLog.Warn("seed_audio.download_output_failed", zap.String("task_id", createResp.TaskID), zap.Error(err))
		h.errorResponse(c, http.StatusBadGateway, "upstream_error", "Failed to download generated audio")
		return
	}
	if createJob != nil {
		if settleErr := h.gatewayService.SettleGrokVideoBillingJob(context.Background(), createJob, &service.OpenAIForwardResult{
			VideoStatus:   "succeeded",
			VideoCount:    1,
			VideoProvider: service.VideoProviderSeedAudio,
		}); settleErr != nil {
			reqLog.Warn("seed_audio.speech_settle_failed", zap.String("task_id", createResp.TaskID), zap.Error(settleErr))
		}
	}
	contentType := strings.TrimSpace(outputMime)
	if !strings.HasPrefix(strings.ToLower(contentType), "audio/") {
		contentType = dlMime
	}
	if contentType == "" {
		contentType = service.SeedAudioContentTypeForFormat(parsed.Format)
	}
	c.Header("Cache-Control", "no-store")
	c.Header("X-Audio-Task-ID", createResp.TaskID)
	c.Data(http.StatusOK, contentType, audioBytes)
}

func (h *OpenAIGatewayHandler) acquireSeedAudioAccountSlot(
	c *gin.Context,
	groupID *int64,
	sessionHash string,
	selection *service.AccountSelectionResult,
	reqLog *zap.Logger,
) (func(), bool) {
	streamStarted := false
	releaseFunc, slotResult := h.acquireResponsesAccountSlotWithFailover(c, groupID, sessionHash, selection, false, &streamStarted, reqLog, nil, nil)
	if slotResult == openAISlotAcquireOK {
		return releaseFunc, true
	}
	if releaseFunc != nil {
		releaseFunc()
	}
	if !c.Writer.Written() {
		h.errorResponse(c, http.StatusTooManyRequests, "rate_limit_error", "Upstream audio account is currently at capacity; retry shortly")
	}
	return nil, false
}

// selectSeedAudioAccountForBody pins account selection to the owner account of any referenced mediaId
// when present, falling back to normal API-key scheduling otherwise, and acquires an upstream account slot.
func (h *OpenAIGatewayHandler) selectSeedAudioAccountForBody(
	c *gin.Context,
	ctx context.Context,
	apiKey *service.APIKey,
	userID int64,
	sessionHash string,
	routingModel string,
	body []byte,
	reqLog *zap.Logger,
) (*service.Account, func(), bool) {
	if pinnedID := h.findSeedAudioPinnedAccountID(ctx, userID, apiKey.ID, body); pinnedID > 0 {
		selection, _, err := h.gatewayService.SelectGrokMediaVideoRequestAccount(ctx, apiKey.GroupID, sessionHash, pinnedID, routingModel)
		if err == nil && selection != nil && selection.Account != nil {
			releaseFunc, acquired := h.acquireSeedAudioAccountSlot(c, apiKey.GroupID, sessionHash, selection, reqLog)
			if !acquired {
				return nil, nil, false
			}
			return selection.Account, releaseFunc, true
		}
	}
	selection, _, err := h.gatewayService.SelectAccountWithSchedulerForImages(
		ctx, apiKey.GroupID, sessionHash, routingModel, nil, service.OpenAIImagesCapabilityAPIKey,
	)
	if err != nil || selection == nil || selection.Account == nil {
		h.errorResponse(c, http.StatusServiceUnavailable, "no_available_accounts", "No available upstream account for Seed Audio")
		return nil, nil, false
	}
	releaseFunc, acquired := h.acquireSeedAudioAccountSlot(c, apiKey.GroupID, sessionHash, selection, reqLog)
	if !acquired {
		return nil, nil, false
	}
	return selection.Account, releaseFunc, true
}

func (h *OpenAIGatewayHandler) findSeedAudioPinnedAccountID(ctx context.Context, userID, apiKeyID int64, body []byte) int64 {
	for _, field := range []string{"inputs.videos", "inputs.audios", "inputs.images"} {
		arr := gjson.GetBytes(body, field)
		if !arr.IsArray() {
			continue
		}
		for _, item := range arr.Array() {
			mediaID := strings.TrimSpace(item.Get("mediaId").String())
			if mediaID == "" {
				continue
			}
			rec, err := h.gatewayService.LoadSeedAudioMediaRecord(ctx, userID, apiKeyID, mediaID)
			if err == nil && rec != nil && rec.AccountID > 0 {
				return rec.AccountID
			}
		}
	}
	return 0
}

func (h *OpenAIGatewayHandler) submitSeedAudioBillingJobWithRetry(
	ctx context.Context,
	job *service.MediaBillingJob,
	taskKey string,
	pending service.GrokVideoPendingBilling,
) error {
	var err error
	for attempt := 0; attempt < 2; attempt++ {
		err = h.gatewayService.SubmitGrokVideoBillingJob(ctx, job, taskKey, pending)
		if err == nil {
			job.UpstreamTaskID = taskKey
			job.Status = service.MediaBillingSubmitted
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return err
}
