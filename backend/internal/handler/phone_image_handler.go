package handler

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	_ "golang.org/x/image/webp"
)

// Buffer only the internal gateway's JSON. No upstream headers, redirects,
// error bodies, image URLs or credentials are exposed to the browser.
type phoneGatewayResult struct {
	*httptest.ResponseRecorder
	limit int
}

func (w *phoneGatewayResult) Write(p []byte) (int, error) {
	if w.Body.Len()+len(p) > w.limit {
		w.limit = -1
		return 0, http.ErrContentLength
	}
	return w.ResponseRecorder.Write(p)
}

func (w *phoneGatewayResult) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *phoneGatewayResult) CloseNotify() <-chan bool { return make(chan bool) }

func phoneGatewayJSON(engine http.Handler, req *http.Request, limit int, out any) error {
	result := &phoneGatewayResult{ResponseRecorder: httptest.NewRecorder(), limit: limit}
	engine.ServeHTTP(result, req)
	if result.limit < 0 || result.Code != http.StatusOK || json.Unmarshal(result.Body.Bytes(), out) != nil {
		return service.ErrPhoneImageGateway
	}
	return nil
}

type phoneInternalImageContextKey struct{}

func isPhoneInternalImageRequest(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(phoneInternalImageContextKey{}).(bool)
	return v
}

type phoneImageGatewayPayload struct {
	Data []struct {
		Base64 string `json:"b64_json"`
	} `json:"data"`
	Error json.RawMessage `json:"error"`
}

func phoneGatewayImageJSON(engine http.Handler, req *http.Request, limit int, out *phoneImageGatewayPayload) error {
	result := &phoneGatewayResult{ResponseRecorder: httptest.NewRecorder(), limit: limit}
	engine.ServeHTTP(result, req)
	if result.limit < 0 {
		return service.ErrPhoneImageGateway
	}
	body := bytes.TrimSpace(result.Body.Bytes())
	if result.Code != http.StatusOK {
		if isPhoneImageModerationBlock(result.Code, body) {
			return service.ErrPhoneImageBlocked
		}
		return service.ErrPhoneImageGateway
	}
	if json.Unmarshal(body, out) != nil {
		return service.ErrPhoneImageGateway
	}
	// Defense in depth: if any upstream relay or keepalive wrapper flushed HTTP 200
	// before appending a JSON error envelope, still classify moderation rejections.
	if len(out.Data) == 0 && len(bytes.TrimSpace(out.Error)) > 0 && isPhoneImageModerationBlock(http.StatusBadRequest, body) {
		return service.ErrPhoneImageBlocked
	}
	return nil
}

func (h *PhoneHandler) releasePhoneImageQuota(ctx context.Context, uid int64, requestID string) {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = h.phone.ReleaseImage(releaseCtx, uid, requestID); err == nil {
			return
		}
		if attempt < 2 {
			select {
			case <-releaseCtx.Done():
				log.Printf("[WARN] failed to release phone image quota user_id=%d request_id=%s: %v", uid, requestID, err)
				return
			case <-time.After(time.Duration(attempt+1) * 50 * time.Millisecond):
			}
		}
	}
	log.Printf("[WARN] failed to release phone image quota user_id=%d request_id=%s: %v", uid, requestID, err)
}

var (
	phoneImageNonModerationCodes = []string{
		"insufficient_quota",
		"insufficient_balance",
		"billing_hard_limit_reached",
		"model_not_found",
		"invalid_api_key",
	}
	phoneImageModerationCodes = []string{
		"moderation_blocked",
		"content_policy_violation",
		"content_filter",
		"safety_blocked",
		"safety_filter",
		"prohibited_content",
		"content_moderation_blocked",
	}
	phoneImageModerationPhrases = []string{
		"safety system",
		"content policy",
		"content_policy",
		"moderation",
		"guardrails",
		"nudity",
		"erotic",
		"sexually explicit",
		"nsfw",
		"prohibited content",
		"sensitive content",
		"inappropriate content",
		"harmful content",
		"blocked by safety",
		"violate our",
		"violates our",
		"safety filter",
		"安全限制",
		"防护限制",
		"内容安全",
		"内容审核",
		"内容政策",
		"违规内容",
		"敏感内容",
		"裸露",
		"色情",
		"情色",
		"安全策略",
		"安全过滤",
		"未能通过审核",
		"审核未通过",
	}
)

// Distinguish upstream safety/moderation rejections from gateway, model or
// balance failures without ever forwarding raw upstream error bodies.
func isPhoneImageModerationBlock(status int, body []byte) bool {
	if status != http.StatusBadRequest && status != http.StatusUnprocessableEntity && status != http.StatusUnavailableForLegalReasons {
		return false
	}
	var payload struct {
		Error struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	var errType, errCode, errMsg string
	if json.Unmarshal(body, &payload) == nil {
		errType = strings.ToLower(strings.TrimSpace(payload.Error.Type))
		if errType == "" {
			errType = strings.ToLower(strings.TrimSpace(payload.Type))
		}
		errCode = strings.ToLower(strings.TrimSpace(payload.Error.Code))
		if errCode == "" {
			errCode = strings.ToLower(strings.TrimSpace(payload.Code))
		}
		errMsg = strings.ToLower(strings.TrimSpace(payload.Error.Message))
		if errMsg == "" {
			errMsg = strings.ToLower(strings.TrimSpace(payload.Message))
		}
	} else {
		errMsg = strings.ToLower(strings.TrimSpace(string(body)))
	}
	if slices.Contains(phoneImageNonModerationCodes, errCode) || slices.Contains(phoneImageNonModerationCodes, errType) {
		return false
	}
	if slices.Contains(phoneImageModerationCodes, errCode) || slices.Contains(phoneImageModerationCodes, errType) {
		return true
	}
	for _, phrase := range phoneImageModerationPhrases {
		if strings.Contains(errMsg, phrase) {
			return true
		}
	}
	return false
}

// Always query the authenticated group catalog, both on selection and again
// at use time. A previously saved model may have become unavailable.
func (h *PhoneHandler) imageCatalog(c *gin.Context, engine http.Handler, gid int64) ([]string, string, error) {
	key, group, err := h.phone.ImageGateway(c.Request.Context(), phoneOwner(c), gid)
	if err != nil {
		return nil, "", err
	}
	var catalog phoneModelList
	req := phoneGatewayRequest(c, "/v1/models", key, nil)
	if err := phoneGatewayJSON(engine, req, 4<<20, &catalog); err != nil {
		return nil, "", err
	}
	models := make([]string, 0)
	for _, item := range catalog.Data {
		if h.phone.ImageModelAllowed(group, item.ID) && !slices.Contains(models, item.ID) {
			models = append(models, item.ID)
		}
	}
	return models, key, nil
}

func (h *PhoneHandler) ImageModels(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		state, err := h.phone.State(c.Request.Context(), phoneOwner(c))
		if response.ErrorFrom(c, err) {
			return
		}
		models := []string{}
		if state.ImageGroupID != 0 {
			models, _, err = h.imageCatalog(c, engine, state.ImageGroupID)
		}
		phoneResult(c, gin.H{"models": models}, err)
	}
}

func (h *PhoneHandler) ImageSettings(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input service.PhoneImageSettings
		if !phoneInput(c, &input) {
			return
		}
		var models []string
		if input.Model != "" {
			var err error
			models, _, err = h.imageCatalog(c, engine, input.GroupID)
			if response.ErrorFrom(c, err) {
				return
			}
		}
		err := h.phone.SetImageSettings(c.Request.Context(), phoneOwner(c), input, models)
		if !response.ErrorFrom(c, err) {
			h.State(c)
		}
	}
}

func (h *PhoneHandler) Image(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input service.PhoneImageRequest
		if !phoneInput(c, &input) || response.ErrorFrom(c, input.Validate()) {
			return
		}
		ctx, uid := c.Request.Context(), phoneOwner(c)
		state, err := h.phone.State(ctx, uid)
		if response.ErrorFrom(c, err) || response.ErrorFrom(c, state.Allows(input)) {
			return
		}
		models, key, err := h.imageCatalog(c, engine, input.GroupID)
		if response.ErrorFrom(c, err) {
			return
		}
		gatewayPath := "/v1/images/generations"
		payload := gin.H{"model": input.Model, "prompt": input.Prompt, "n": 1, "response_format": "b64_json"}
		if len(input.ReferenceImages) > 0 {
			gatewayPath = "/v1/images/edits"
			images := make([]gin.H, 0, len(input.ReferenceImages))
			for _, ref := range input.ReferenceImages {
				images = append(images, gin.H{"image_url": ref})
			}
			payload["images"] = images
		}
		body, err := json.Marshal(payload)
		if response.ErrorFrom(c, err) {
			return
		}
		req := phoneGatewayRequest(c, gatewayPath, key, body)
		req = req.WithContext(context.WithValue(req.Context(), phoneInternalImageContextKey{}, true))
		// Commit the single-use receipt immediately before submission. An
		// ambiguous gateway outcome must never cause a second paid request.
		if response.ErrorFrom(c, h.phone.SubmitImage(ctx, uid, input, models)) {
			return
		}
		var result phoneImageGatewayPayload
		err = phoneGatewayImageJSON(engine, req, 32<<20, &result)
		if errors.Is(err, service.ErrPhoneImageBlocked) {
			h.releasePhoneImageQuota(ctx, uid, input.RequestID)
			response.ErrorFrom(c, service.ErrPhoneImageBlocked)
			return
		}
		if err != nil || len(result.Data) != 1 {
			response.ErrorFrom(c, service.ErrPhoneImageGateway)
			return
		}
		data, err := phoneImageData(result.Data[0].Base64)
		phoneResult(c, gin.H{"image": data}, err)
	}
}

func phoneImageData(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", service.ErrPhoneImageGateway
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") {
		return "", service.ErrPhoneImageGateway
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > 8192 || config.Height > 8192 || config.Width*config.Height > 16<<20 {
		return "", service.ErrPhoneImageGateway
	}
	if _, _, err := image.Decode(bytes.NewReader(raw)); err != nil {
		return "", service.ErrPhoneImageGateway
	}
	return "data:image/" + format + ";base64," + encoded, nil
}
