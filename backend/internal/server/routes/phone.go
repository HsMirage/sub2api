package routes

import (
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func phoneSubsiteAccessGuard(subsiteService *service.SubsiteService) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		subject, ok := middleware.GetAuthSubjectFromContext(c)
		if !ok || subject.UserID <= 0 {
			c.Abort()
			response.Forbidden(c, "当前站点未开启幻境空间功能")
			return
		}
		if tenant, hasTenant := service.SubsiteTenantFromContext(ctx); hasTenant && tenant != nil && tenant.IsActive() {
			if subsiteService != nil {
				userSubID, err := subsiteService.GetUserSubsiteIDCached(ctx, subject.UserID)
				if err != nil || (userSubID != nil && *userSubID > 0 && *userSubID != tenant.ID) {
					c.Abort()
					response.Forbidden(c, "当前站点未开启幻境空间功能")
					return
				}
			}
			enabled := tenant.ShouldEnablePhone()
			if tenant.PhoneEnabled == nil && subsiteService != nil {
				enabled = subsiteService.IsPhoneEnabledForSubsite(ctx, tenant.ID)
			}
			if !enabled {
				c.Abort()
				response.Forbidden(c, "当前站点未开启幻境空间功能")
				return
			}
			c.Next()
			return
		}
		// Main-site host: still enforce the user's bound subsite toggle so subsite
		// users cannot bypass a disabled phone_enabled switch via the main domain.
		if subsiteService != nil {
			userSubID, err := subsiteService.GetUserSubsiteIDCached(ctx, subject.UserID)
			if err != nil {
				c.Abort()
				response.Forbidden(c, "当前站点未开启幻境空间功能")
				return
			}
			if userSubID != nil && *userSubID > 0 && !subsiteService.IsPhoneEnabledForSubsite(ctx, *userSubID) {
				c.Abort()
				response.Forbidden(c, "当前站点未开启幻境空间功能")
				return
			}
		}
		c.Next()
	}
}

func RegisterPhoneRoutes(v1 *gin.RouterGroup, engine http.Handler, h *handler.PhoneHandler, jwt middleware.JWTAuthMiddleware, settings *service.SettingService, subsiteService *service.SubsiteService, limit *middleware.PanelRateLimiter, audit middleware.AuditLogMiddleware) {
	if h == nil {
		return
	}
	phone := v1.Group("/phone", gin.HandlerFunc(jwt), middleware.BackendModeUserGuard(settings), handler.PhoneSession, phoneSubsiteAccessGuard(subsiteService), limit.Global())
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
