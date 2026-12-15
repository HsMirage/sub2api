package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

var phoneVideoTaskIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

func parsePhoneVideoTaskHandle(handle string) (protocol, rawID string, ok bool) {
	handle = strings.TrimSpace(handle)
	parts := strings.SplitN(handle, ":", 2)
	if len(parts) != 2 {
		return "", "", false
	}
	protocol = strings.TrimSpace(parts[0])
	rawID = strings.TrimSpace(parts[1])
	switch protocol {
	case service.PhoneVideoProtocolGrok, service.PhoneVideoProtocolSeedance, service.PhoneVideoProtocolOpenAIVideos:
	default:
		return "", "", false
	}
	if !phoneVideoTaskIDPattern.MatchString(rawID) || strings.Contains(rawID, "..") {
		return "", "", false
	}
	return protocol, rawID, true
}

func phoneVideoLookupPath(protocol, rawID string, content bool) string {
	escaped := url.PathEscape(rawID)
	suffix := ""
	if content {
		suffix = "/content"
	}
	if protocol == service.PhoneVideoProtocolSeedance {
		return "/api/v3/contents/generations/tasks/" + escaped + suffix
	}
	return "/v1/videos/" + escaped + suffix
}

func phoneGatewayRawJSON(engine http.Handler, req *http.Request, limit int) ([]byte, int, error) {
	result := &phoneGatewayResult{ResponseRecorder: httptest.NewRecorder(), limit: limit}
	engine.ServeHTTP(result, req)
	if result.limit < 0 {
		return nil, result.Code, service.ErrPhoneVideoGateway
	}
	body := result.Body.Bytes()
	if result.Code < 200 || result.Code >= 300 {
		return body, result.Code, service.ErrPhoneVideoGateway
	}
	if !gjson.ValidBytes(body) {
		return nil, result.Code, service.ErrPhoneVideoGateway
	}
	return body, result.Code, nil
}

func (h *PhoneHandler) videoCatalog(c *gin.Context, engine http.Handler, gid int64) ([]string, string, *service.Group, error) {
	key, group, err := h.phone.VideoGateway(c.Request.Context(), phoneOwner(c), gid)
	if err != nil {
		return nil, "", nil, err
	}
	var catalog phoneModelList
	req := phoneGatewayRequest(c, "/v1/models", key, nil)
	if err := phoneGatewayJSON(engine, req, 4<<20, &catalog); err != nil {
		return nil, "", nil, service.ErrPhoneVideoGateway
	}
	models := make([]string, 0)
	for _, item := range catalog.Data {
		if h.phone.VideoModelAllowed(group, item.ID) && !slices.Contains(models, item.ID) {
			models = append(models, item.ID)
		}
	}
	return models, key, group, nil
}

func (h *PhoneHandler) SelectVideoGroup(c *gin.Context) {
	var req struct {
		GroupID      int64                      `json:"group_id"`
		Verification *apiKeyVerificationRequest `json:"verification"`
	}
	if !phoneInput(c, &req) {
		return
	}
	uid := phoneOwner(c)
	err := h.phone.SelectVideoGroup(c.Request.Context(), uid, req.GroupID, func() error {
		if h.keys == nil || h.keys.verificationService == nil {
			return service.ErrAPIKeyVerificationUnavailable
		}
		method, err := h.keys.keyVerificationGuard(c, uid, 0, req.Verification)
		if err == nil {
			annotateKeyShowVerification(c, method)
		}
		return err
	})
	if !response.ErrorFrom(c, err) {
		h.State(c)
	}
}

func (h *PhoneHandler) VideoModels(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		state, err := h.phone.State(c.Request.Context(), phoneOwner(c))
		if response.ErrorFrom(c, err) {
			return
		}
		models := []string{}
		if state.VideoGroupID != 0 {
			models, _, _, err = h.videoCatalog(c, engine, state.VideoGroupID)
		}
		phoneResult(c, gin.H{"models": models}, err)
	}
}

func (h *PhoneHandler) VideoSettings(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input service.PhoneVideoSettings
		if !phoneInput(c, &input) {
			return
		}
		var models []string
		if strings.TrimSpace(input.Model) != "" {
			var err error
			models, _, _, err = h.videoCatalog(c, engine, input.GroupID)
			if response.ErrorFrom(c, err) {
				return
			}
		}
		err := h.phone.SetVideoSettings(c.Request.Context(), phoneOwner(c), input, models)
		if !response.ErrorFrom(c, err) {
			h.State(c)
		}
	}
}

func buildPhoneVideoPayload(protocol string, input service.PhoneVideoRequest) (path string, body []byte, err error) {
	resolution := strings.ToLower(strings.TrimSpace(input.Resolution))
	aspectRatio := strings.TrimSpace(input.AspectRatio)
	prompt := strings.TrimSpace(input.Prompt)
	switch protocol {
	case service.PhoneVideoProtocolSeedance:
		content := make([]gin.H, 0, 1+len(input.ReferenceImages))
		content = append(content, gin.H{"type": "text", "text": prompt})
		for _, ref := range input.ReferenceImages {
			content = append(content, gin.H{
				"type":      "image_url",
				"image_url": gin.H{"url": ref},
				"role":      "reference_image",
			})
		}
		payload := gin.H{
			"model":    input.Model,
			"content":  content,
			"duration": input.Duration,
		}
		if resolution != "" {
			payload["resolution"] = resolution
		}
		if aspectRatio != "" {
			payload["ratio"] = aspectRatio
		}
		raw, err := json.Marshal(payload)
		return "/api/v3/contents/generations/tasks", raw, err
	case service.PhoneVideoProtocolGrok:
		payload := gin.H{
			"model":    input.Model,
			"prompt":   prompt,
			"duration": input.Duration,
		}
		if resolution != "" {
			payload["resolution"] = resolution
		}
		if aspectRatio != "" {
			payload["aspect_ratio"] = aspectRatio
		}
		if len(input.ReferenceImages) == 1 {
			payload["image"] = gin.H{"url": input.ReferenceImages[0]}
		} else if len(input.ReferenceImages) > 1 {
			imgs := make([]gin.H, 0, len(input.ReferenceImages))
			for _, ref := range input.ReferenceImages {
				imgs = append(imgs, gin.H{"url": ref})
			}
			payload["image"] = imgs[0]
			payload["images"] = imgs
		}
		raw, err := json.Marshal(payload)
		return "/v1/videos/generations", raw, err
	default:
		payload := gin.H{
			"model":   input.Model,
			"prompt":  prompt,
			"seconds": strconv.Itoa(input.Duration),
		}
		if resolution != "" {
			payload["resolution"] = resolution
		}
		if aspectRatio != "" {
			payload["aspect_ratio"] = aspectRatio
		}
		if len(input.ReferenceImages) > 0 {
			payload["reference_images"] = input.ReferenceImages
		}
		raw, err := json.Marshal(payload)
		return "/v1/videos", raw, err
	}
}

func (h *PhoneHandler) Video(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input service.PhoneVideoRequest
		if !phoneInput(c, &input) || response.ErrorFrom(c, input.Validate()) {
			return
		}
		ctx, uid := c.Request.Context(), phoneOwner(c)
		state, err := h.phone.State(ctx, uid)
		if response.ErrorFrom(c, err) {
			return
		}
		if state.VideoGroupID != input.GroupID {
			response.ErrorFrom(c, service.ErrPhoneConflict)
			return
		}
		models, key, group, err := h.videoCatalog(c, engine, input.GroupID)
		if response.ErrorFrom(c, err) {
			return
		}
		if !slices.Contains(models, input.Model) {
			response.ErrorFrom(c, service.ErrPhoneVideoModel)
			return
		}
		protocol := h.phone.VideoProtocol(group, input.Model)
		if protocol == "" {
			response.ErrorFrom(c, service.ErrPhoneVideoModel)
			return
		}
		path, body, err := buildPhoneVideoPayload(protocol, input)
		if response.ErrorFrom(c, err) {
			return
		}
		req := phoneGatewayRequest(c, path, key, body)
		respBody, _, err := phoneGatewayRawJSON(engine, req, 4<<20)
		if err != nil {
			response.ErrorFrom(c, service.ErrPhoneVideoGateway)
			return
		}
		rawID := strings.TrimSpace(gjson.GetBytes(respBody, "request_id").String())
		if rawID == "" {
			rawID = strings.TrimSpace(gjson.GetBytes(respBody, "id").String())
		}
		if rawID == "" {
			rawID = strings.TrimSpace(gjson.GetBytes(respBody, "task_id").String())
		}
		if !phoneVideoTaskIDPattern.MatchString(rawID) || strings.Contains(rawID, "..") {
			response.ErrorFrom(c, service.ErrPhoneVideoGateway)
			return
		}
		phoneResult(c, gin.H{
			"task_id": protocol + ":" + rawID,
			"status":  normalizePhoneVideoStatus(gjson.GetBytes(respBody, "status").String()),
		}, nil)
	}
}

func normalizePhoneVideoStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done", "succeeded", "success", "completed", "finished":
		return "succeeded"
	case "failed", "error", "cancelled", "canceled", "expired", "rejected":
		return "failed"
	case "running", "in_progress", "processing":
		return "running"
	default:
		return "queued"
	}
}

func (h *PhoneHandler) VideoStatus(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		protocol, rawID, ok := parsePhoneVideoTaskHandle(c.Param("task_id"))
		if !ok {
			response.ErrorFrom(c, service.ErrPhoneInvalid)
			return
		}
		ctx, uid := c.Request.Context(), phoneOwner(c)
		state, err := h.phone.State(ctx, uid)
		if response.ErrorFrom(c, err) {
			return
		}
		key, _, err := h.phone.VideoGateway(ctx, uid, state.VideoGroupID)
		if response.ErrorFrom(c, err) {
			return
		}
		path := phoneVideoLookupPath(protocol, rawID, false)
		req := phoneGatewayRequest(c, path, key, nil)
		respBody, _, err := phoneGatewayRawJSON(engine, req, 4<<20)
		if err != nil {
			response.ErrorFrom(c, service.ErrPhoneVideoGateway)
			return
		}
		status := normalizePhoneVideoStatus(gjson.GetBytes(respBody, "status").String())
		out := gin.H{
			"task_id": protocol + ":" + rawID,
			"status":  status,
		}
		if progress := gjson.GetBytes(respBody, "progress"); progress.Exists() && progress.Type == gjson.Number {
			out["progress"] = progress.Int()
		}
		if dur := gjson.GetBytes(respBody, "duration"); dur.Exists() && dur.Type == gjson.Number {
			out["duration"] = dur.Int()
		} else if dur := gjson.GetBytes(respBody, "video.duration"); dur.Exists() && dur.Type == gjson.Number {
			out["duration"] = dur.Int()
		}
		if res := strings.TrimSpace(gjson.GetBytes(respBody, "resolution").String()); res != "" {
			out["resolution"] = res
		}
		if status == "failed" {
			out["error"] = "视频生成未能完成，请调整提示词或稍后重试。"
		}
		phoneResult(c, out, nil)
	}
}

func (h *PhoneHandler) VideoContent(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		protocol, rawID, ok := parsePhoneVideoTaskHandle(c.Param("task_id"))
		if !ok {
			response.ErrorFrom(c, service.ErrPhoneInvalid)
			return
		}
		ctx, uid := c.Request.Context(), phoneOwner(c)
		state, err := h.phone.State(ctx, uid)
		if response.ErrorFrom(c, err) {
			return
		}
		key, _, err := h.phone.VideoGateway(ctx, uid, state.VideoGroupID)
		if response.ErrorFrom(c, err) {
			return
		}
		path := phoneVideoLookupPath(protocol, rawID, true)
		req := phoneGatewayRequest(c, path, key, nil)
		req.Header.Set("Accept", "video/*,application/octet-stream")
		if r := strings.TrimSpace(c.GetHeader("Range")); r != "" {
			req.Header.Set("Range", r)
		}
		c.Header("Cache-Control", "private, no-store")
		engine.ServeHTTP(c.Writer, req)
		c.Abort()
	}
}
