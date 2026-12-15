package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

type PhoneHandler struct {
	phone *service.PhoneService
	keys  *APIKeyHandler
}

func NewPhoneHandler(phone *service.PhoneService, keys *APIKeyHandler) *PhoneHandler {
	return &PhoneHandler{phone: phone, keys: keys}
}

// The asserted owner is only a stale-tab check. Database ownership always comes
// from the authenticated subject, never a request body, query, or header.
func PhoneSession(c *gin.Context) {
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 || c.GetString("auth_method") == service.AuditAuthMethodUserAPIKey ||
		c.GetHeader("Sec-Fetch-Site") == "cross-site" ||
		c.GetHeader("X-Phone-Owner") != strconv.FormatInt(subject.UserID, 10) {
		c.Abort()
		response.Forbidden(c, "请使用当前登录账号重新打开幻境空间")
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Next()
}
func phoneOwner(c *gin.Context) int64 {
	subject, _ := middleware.GetAuthSubjectFromContext(c)
	return subject.UserID
}
func phoneInput(c *gin.Context, payload any) bool {
	d := json.NewDecoder(c.Request.Body)
	d.DisallowUnknownFields()
	if d.Decode(payload) != nil || d.Decode(new(any)) != io.EOF {
		response.ErrorFrom(c, service.ErrPhoneInvalid)
		return false
	}
	return true
}
func phoneResult(c *gin.Context, data any, err error) {
	if !response.ErrorFrom(c, err) {
		response.Success(c, data)
	}
}
func phoneStateView(s service.PhoneState) any {
	type planView struct {
		service.PhonePlan
		Due int `json:"due_cents"`
	}
	plans := make([]planView, 0, 4)
	now := time.Now()
	for _, p := range service.PhonePlans() {
		plans = append(plans, planView{p, s.Quote(p.GB, now)})
	}
	return struct {
		service.PhoneState
		Plans []planView `json:"plans"`
	}{s, plans}
}
func (h *PhoneHandler) State(c *gin.Context) {
	state, err := h.phone.State(c.Request.Context(), phoneOwner(c))
	phoneResult(c, phoneStateView(state), err)
}
func (h *PhoneHandler) Manifest(c *gin.Context) {
	after, err := strconv.ParseInt(c.DefaultQuery("after", "0"), 10, 64)
	if err != nil {
		response.ErrorFrom(c, service.ErrPhoneInvalid)
		return
	}
	entries, err := h.phone.Manifest(c.Request.Context(), phoneOwner(c), after)
	phoneResult(c, entries, err)
}
func (h *PhoneHandler) Read(c *gin.Context) {
	var request struct {
		Names []string `json:"names"`
	}
	if !phoneInput(c, &request) {
		return
	}
	entries, err := h.phone.Read(c.Request.Context(), phoneOwner(c), request.Names)
	phoneResult(c, entries, err)
}
func (h *PhoneHandler) Save(c *gin.Context) {
	var request struct {
		Changes []service.PhoneEntry `json:"changes"`
	}
	if !phoneInput(c, &request) {
		return
	}
	state, err := h.phone.Save(c.Request.Context(), phoneOwner(c), request.Changes)
	phoneResult(c, phoneStateView(state), err)
}
func (h *PhoneHandler) Purchase(c *gin.Context) {
	var order service.PhonePurchase
	if !phoneInput(c, &order) {
		return
	}
	state, err := h.phone.Purchase(c.Request.Context(), phoneOwner(c), order)
	phoneResult(c, phoneStateView(state), err)
}
func (h *PhoneHandler) SelectGroup(c *gin.Context) {
	h.selectGroup(c, false)
}

func (h *PhoneHandler) SelectImageGroup(c *gin.Context) {
	h.selectGroup(c, true)
}

func (h *PhoneHandler) selectGroup(c *gin.Context, image bool) {
	var req struct {
		GroupID      int64                      `json:"group_id"`
		Verification *apiKeyVerificationRequest `json:"verification"`
	}
	if !phoneInput(c, &req) {
		return
	}
	uid := phoneOwner(c)
	selectGroup := h.phone.SelectGroup
	if image {
		selectGroup = h.phone.SelectImageGroup
	}
	err := selectGroup(c.Request.Context(), uid, req.GroupID, func() error {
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
func (h *PhoneHandler) SetModel(c *gin.Context) {
	var req struct {
		GroupID     int64   `json:"group_id"`
		Model       string  `json:"model"`
		Temperature float64 `json:"temperature"`
	}
	if !phoneInput(c, &req) {
		return
	}
	err := h.phone.SetModel(c.Request.Context(), phoneOwner(c), req.GroupID, req.Model, req.Temperature)
	if !response.ErrorFrom(c, err) {
		h.State(c)
	}
}

// Forward only the supported chat shape to two fixed, in-process routes. Never
// dial a host taken from a browser header or follow a caller-supplied URL.
func (h *PhoneHandler) Gateway(engine http.Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		uid := phoneOwner(c)
		ctx := c.Request.Context()
		state, err := h.phone.State(ctx, uid)
		if response.ErrorFrom(c, err) {
			return
		}
		path := "/v1/models"
		var body []byte
		if c.Request.Method == http.MethodPost {
			var input struct {
				GroupID  int64             `json:"group_id"`
				Model    string            `json:"model"`
				Messages []json.RawMessage `json:"messages"`
			}
			if !phoneInput(c, &input) {
				return
			}
			if input.GroupID != state.GroupID || !h.phone.ChatModelAllowed(state.Model) || input.Model != state.Model {
				response.ErrorFrom(c, service.ErrPhoneConflict)
				return
			}
			if len(input.Messages) == 0 || len(input.Messages) > 1024 {
				response.ErrorFrom(c, service.ErrPhoneInvalid)
				return
			}
			path = "/v1/chat/completions"
			body, err = json.Marshal(gin.H{"model": state.Model, "messages": input.Messages, "temperature": state.Temperature, "stream": false})
			if response.ErrorFrom(c, err) {
				return
			}
		}
		key, err := h.phone.GatewayKey(ctx, uid, state.GroupID)
		if response.ErrorFrom(c, err) {
			return
		}
		req := phoneGatewayRequest(c, path, key, body)
		if path == "/v1/models" {
			var catalog phoneModelList
			if err := phoneGatewayJSON(engine, req, 4<<20, &catalog); err != nil {
				response.ErrorFrom(c, service.ErrPhoneKey)
				return
			}
			choices := make([]phoneModel, 0, len(catalog.Data))
			for _, model := range catalog.Data {
				if h.phone.ChatModelAllowed(model.ID) {
					choices = append(choices, model)
				}
			}
			c.JSON(http.StatusOK, gin.H{"object": "list", "data": choices})
			return
		}
		req = req.WithContext(context.WithValue(req.Context(), phoneChatContextKey{}, h.phone))
		engine.ServeHTTP(c.Writer, req)
		c.Abort()
	}
}

// Only the in-process chat bridge supplies this marker. Check both channel
// and selected account mappings since either can turn a chat alias into media.
type phoneChatContextKey struct{}

func phoneChatMediaBlocked(c *gin.Context, requested string, mapping service.ChannelMappingResult, selection *service.AccountSelectionResult) bool {
	phone, ok := c.Request.Context().Value(phoneChatContextKey{}).(*service.PhoneService)
	if !ok {
		return false
	}
	model := requested
	if mapping.MappedModel != "" {
		model = mapping.MappedModel
	}
	if !phone.ChatModelAllowed(model) {
		return true
	}
	return selection != nil && selection.Account != nil && !phone.ChatModelAllowed(selection.Account.GetMappedModel(model))
}

type phoneModel struct {
	ID string `json:"id"`
}

type phoneModelList struct {
	Data []phoneModel `json:"data"`
}

func phoneGatewayRequest(c *gin.Context, path, key string, body []byte) *http.Request {
	req := c.Request.Clone(c.Request.Context())
	req.URL = &url.URL{Path: path}
	req.RequestURI = path
	req.Header = make(http.Header)
	for _, header := range []string{"User-Agent", "X-Forwarded-For", "X-Real-IP", "X-Forwarded-Proto", "Cf-Connecting-Ip"} {
		if value := c.GetHeader(header); value != "" {
			req.Header.Set(header, value)
		}
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.ContentLength = int64(len(body))
	req.TransferEncoding = nil
	req.GetBody = nil
	req.Form, req.PostForm, req.MultipartForm = nil, nil, nil
	if len(body) == 0 {
		req.Method = http.MethodGet
		req.Body = http.NoBody
	} else {
		req.Method = http.MethodPost
		req.Body = io.NopCloser(bytes.NewReader(body))
	}
	return req
}
