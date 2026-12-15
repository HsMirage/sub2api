package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func RegisterPhoneRoutes(v1 *gin.RouterGroup, engine http.Handler, h *handler.PhoneHandler, jwt middleware.JWTAuthMiddleware, settings *service.SettingService, limit *middleware.PanelRateLimiter, audit middleware.AuditLogMiddleware) {
	if h == nil {
		return
	}
	phone := v1.Group("/phone", gin.HandlerFunc(jwt), middleware.BackendModeUserGuard(settings), handler.PhoneSession, limit.Global())
	// Chat history, profiles and media are private. Never journal their contents
	// in the general console mutation audit log.
	phone.GET("/state", h.State)
	phone.GET("/manifest", h.Manifest)
	phone.POST("/read", middleware.RequestBodyLimit(32<<10), h.Read)
	phone.PUT("/data", middleware.RequestBodyLimit(18<<20), h.Save)
	phone.POST("/storage", middleware.RequestBodyLimit(4096), limit.KeyVerification(), gin.HandlerFunc(audit), h.Purchase)
	ai := phone.Group("", func(c *gin.Context) {
		enabled, err := settings.IsAIToolsEnabled(c.Request.Context())
		if err != nil || !enabled {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Next()
	})
	ai.POST("/group", middleware.RequestBodyLimit(8192), limit.KeyVerification(), h.SelectGroup)
	ai.PUT("/model", middleware.RequestBodyLimit(4096), h.SetModel)
	ai.GET("/models", h.Gateway(engine))
	ai.POST("/chat", middleware.RequestBodyLimit(16<<20), h.Gateway(engine))
	ai.POST("/image-group", middleware.RequestBodyLimit(8192), limit.KeyVerification(), h.SelectImageGroup)
	ai.GET("/image-models", h.ImageModels(engine))
	ai.PUT("/image-settings", middleware.RequestBodyLimit(4096), h.ImageSettings(engine))
	ai.POST("/image", middleware.RequestBodyLimit(16<<20), h.Image(engine))
	ai.POST("/video-group", middleware.RequestBodyLimit(8192), limit.KeyVerification(), h.SelectVideoGroup)
	ai.GET("/video-models", h.VideoModels(engine))
	ai.PUT("/video-settings", middleware.RequestBodyLimit(4096), h.VideoSettings(engine))
	ai.POST("/video", middleware.RequestBodyLimit(16<<20), h.Video(engine))
	ai.GET("/video/:task_id", h.VideoStatus(engine))
	ai.GET("/video/:task_id/content", h.VideoContent(engine))
}
