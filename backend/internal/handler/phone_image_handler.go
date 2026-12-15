package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"net/http/httptest"
	"slices"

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
		// Commit the single-use receipt immediately before submission. An
		// ambiguous gateway outcome must never cause a second paid request.
		if response.ErrorFrom(c, h.phone.SubmitImage(ctx, uid, input, models)) {
			return
		}
		var result struct {
			Data []struct {
				Base64 string `json:"b64_json"`
			} `json:"data"`
		}
		err = phoneGatewayJSON(engine, req, 32<<20, &result)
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
