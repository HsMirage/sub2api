package handler

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type phoneVideoGroups struct{ service.GroupRepository }

func (phoneVideoGroups) ListActive(context.Context) ([]service.Group, error) {
	return []service.Group{{ID: 3, Status: service.StatusActive, Platform: service.PlatformComposite}}, nil
}

type phoneVideoRepoStub struct {
	phoneGatewayRepo
	state service.PhoneState
}

func (r *phoneVideoRepoStub) State(context.Context, int64) (service.PhoneState, error) {
	return r.state, nil
}

func (r *phoneVideoRepoStub) VideoSettings(_ context.Context, _ int64, settings service.PhoneVideoSettings) error {
	r.state.VideoModel = settings.Model
	return nil
}

func TestPhoneVideoGatewayProtocols(t *testing.T) {
	keys := service.NewAPIKeyService(phoneGatewayKeys{}, phoneImageUsers{}, phoneVideoGroups{}, phoneImageSubs{}, nil, nil, nil)
	repo := &phoneVideoRepoStub{}
	repo.state.VideoGroupID = 3
	h := NewPhoneHandler(service.NewPhoneService(repo, keys, phoneGatewaySeal{}, nil), nil)

	models := `{"data":[{"id":"grok-imagine-video-1.5"},{"id":"doubao-seedance-1-5-pro"},{"id":"h3-video"},{"id":"gpt-5"}]}`
	engine := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer phone-test", r.Header.Get("Authorization"))
		switch r.RequestURI {
		case "/v1/models":
			_, _ = io.WriteString(w, models)
		case "/v1/videos/generations":
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"grok-imagine-video-1.5","prompt":"0-3秒：海风","duration":8,"resolution":"720p","aspect_ratio":"16:9"}`, string(body))
			_, _ = io.WriteString(w, `{"request_id":"req_grok_1","status":"pending"}`)
		case "/api/v3/contents/generations/tasks":
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"doubao-seedance-1-5-pro","content":[{"type":"text","text":"0-3秒：街灯"}],"duration":5,"resolution":"1080p","ratio":"9:16"}`, string(body))
			_, _ = io.WriteString(w, `{"id":"task_sd_1","status":"queued"}`)
		case "/v1/videos":
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			require.JSONEq(t, `{"model":"h3-video","prompt":"0-3秒：微光","seconds":"6","resolution":"720p"}`, string(body))
			_, _ = io.WriteString(w, `{"id":"vid_h3_1","status":"queued"}`)
		case "/v1/videos/req_grok_1":
			_, _ = io.WriteString(w, `{"status":"done","video":{"duration":8}}`)
		case "/api/v3/contents/generations/tasks/task_sd_1":
			_, _ = io.WriteString(w, `{"status":"succeeded","duration":5,"resolution":"1080p"}`)
		case "/v1/videos/req_grok_1/content":
			w.Header().Set("Content-Type", "video/mp4")
			_, _ = w.Write([]byte("MP4BYTES"))
		default:
			t.Fatalf("unexpected gateway route: %s", r.RequestURI)
		}
	})

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(string(middleware.ContextKeyUser), middleware.AuthSubject{UserID: 7})
	}, PhoneSession)
	router.GET("/video-models", h.VideoModels(engine))
	router.PUT("/video-settings", h.VideoSettings(engine))
	router.POST("/video", h.Video(engine))
	router.GET("/video/:task_id", h.VideoStatus(engine))
	router.GET("/video/:task_id/content", h.VideoContent(engine))

	do := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Phone-Owner", "7")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		return w
	}
	dataOf := func(w *httptest.ResponseRecorder) string {
		var env struct {
			Data json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
		return string(env.Data)
	}

	require.JSONEq(t, `{"models":["grok-imagine-video-1.5","doubao-seedance-1-5-pro","h3-video"]}`, dataOf(do("GET", "/video-models", "", 200)))
	do("PUT", "/video-settings", `{"group_id":3,"model":"grok-imagine-video-1.5"}`, 200)
	require.Equal(t, "grok-imagine-video-1.5", repo.state.VideoModel)

	require.JSONEq(t, `{"task_id":"grok:req_grok_1","status":"queued"}`, dataOf(do("POST", "/video", `{"group_id":3,"model":"grok-imagine-video-1.5","prompt":"0-3秒：海风","resolution":"720p","duration":8,"aspect_ratio":"16:9"}`, 200)))
	require.JSONEq(t, `{"task_id":"seedance:task_sd_1","status":"queued"}`, dataOf(do("POST", "/video", `{"group_id":3,"model":"doubao-seedance-1-5-pro","prompt":"0-3秒：街灯","resolution":"1080p","duration":5,"aspect_ratio":"9:16"}`, 200)))
	require.JSONEq(t, `{"task_id":"videos:vid_h3_1","status":"queued"}`, dataOf(do("POST", "/video", `{"group_id":3,"model":"h3-video","prompt":"0-3秒：微光","resolution":"720p","duration":6}`, 200)))

	require.JSONEq(t, `{"task_id":"grok:req_grok_1","status":"succeeded","duration":8}`, dataOf(do("GET", "/video/grok:req_grok_1", "", 200)))
	require.JSONEq(t, `{"task_id":"seedance:task_sd_1","status":"succeeded","duration":5,"resolution":"1080p"}`, dataOf(do("GET", "/video/seedance:task_sd_1", "", 200)))

	contentResp := do("GET", "/video/grok:req_grok_1/content", "", 200)
	require.Equal(t, "video/mp4", contentResp.Header().Get("Content-Type"))
	require.Equal(t, "MP4BYTES", contentResp.Body.String())

	// Reject malformed / traversal task handles.
	do("GET", "/video/grok:..bad", "", 400)
	do("GET", "/video/unknown:abc", "", 400)
}
