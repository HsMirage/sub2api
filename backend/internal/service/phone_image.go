package service

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

var (
	ErrPhoneImageDisabled  = infraerrors.Forbidden("PHONE_IMAGE_DISABLED", "当前设置不允许这种生图请求")
	ErrPhoneImageModel     = infraerrors.BadRequest("PHONE_IMAGE_MODEL", "请选择支持生图的站内分组和可用模型")
	ErrPhoneImageLimit     = infraerrors.TooManyRequests("PHONE_IMAGE_LIMIT", "已达到每日生图次数上限，北京时间零点重置")
	ErrPhoneImageDuplicate = infraerrors.Conflict("PHONE_IMAGE_DUPLICATE", "此生图请求已提交，请勿重复发送")
	ErrPhoneImageBlocked   = infraerrors.BadRequest("PHONE_IMAGE_BLOCKED", "画面描述触发了生图模型的安全限制，请调整场景描述后重试")
	ErrPhoneImageGateway   = infraerrors.New(http.StatusBadGateway, "PHONE_IMAGE_GATEWAY", "站内生图服务未返回可用结果，请检查模型和账户余额")
)

type PhoneImageState struct {
	ImageGroupID    int64  `json:"image_group_id"`
	ImageModel      string `json:"image_model"`
	ImageMode       string `json:"image_mode"`
	ImageDailyLimit int    `json:"image_daily_limit"`
	ImageUsedToday  int    `json:"image_used_today"`
}

type PhoneImageSettings struct {
	GroupID    int64  `json:"group_id"`
	Model      string `json:"model"`
	Mode       string `json:"mode"`
	DailyLimit int    `json:"daily_limit"`
}

type PhoneImageRequest struct {
	GroupID         int64    `json:"group_id"`
	Model           string   `json:"model"`
	Prompt          string   `json:"prompt"`
	RequestID       string   `json:"request_id"`
	Trigger         string   `json:"trigger"`
	ReferenceImages []string `json:"reference_images,omitempty"`
}

func phoneImageGroup(group *Group) bool {
	return group != nil && GroupAllowsImageGeneration(group) &&
		(group.Platform == PlatformOpenAI || group.Platform == PlatformGrok || group.Platform == PlatformComposite)
}

// The models list can include chat, video, editing and wildcard entries.
// Only expose concrete generation models served by the native images route.
func (s *PhoneService) ImageModelAllowed(group *Group, model string) bool {
	if !phoneImageGroup(group) || !group.AllowsModel(model) ||
		utf8.RuneCountInString(model) > 200 || strings.ContainsAny(model, "*?/: \x00\r\n\t") {
		return false
	}
	if isGrokImageGenerationModel(model) {
		return group.Platform != PlatformOpenAI && !strings.EqualFold(model, "grok-imagine-edit")
	}
	if IsGPTImageGenerationModel(model) || s.extraImageModel(model) {
		return group.Platform != PlatformGrok
	}
	return false
}

func (s *PhoneService) extraImageModel(model string) bool {
	return s.keys != nil && s.keys.cfg != nil && imagesModelMatchesExtraPrefix(model, s.keys.cfg.Gateway.OpenAIImagesExtraModelPrefixes)
}

func (s *PhoneService) SelectImageGroup(ctx context.Context, uid, gid int64, verify func() error) error {
	return s.selectGroup(ctx, uid, gid, verify, true)
}

func (s *PhoneService) ImageGateway(ctx context.Context, uid, gid int64) (string, *Group, error) {
	state, err := s.State(ctx, uid)
	if err != nil {
		return "", nil, err
	}
	if state.ImageGroupID != gid || gid <= 0 {
		return "", nil, ErrPhoneConflict
	}
	groups, err := s.keys.GetAvailableGroups(ctx, uid)
	if err != nil {
		return "", nil, err
	}
	for i := range groups {
		group := &groups[i]
		if group.ID == gid && phoneImageGroup(group) {
			key, err := s.GatewayKey(ctx, uid, gid)
			return key, group, err
		}
	}
	return "", nil, ErrPhoneImageModel
}

func (s *PhoneService) SetImageSettings(ctx context.Context, uid int64, input PhoneImageSettings, models []string) error {
	if input.GroupID < 0 || input.DailyLimit < 1 || input.DailyLimit > 100 ||
		(input.Mode != "off" && input.Mode != "request" && input.Mode != "auto") {
		return ErrPhoneInvalid
	}
	if input.Mode != "off" || input.Model != "" {
		if input.GroupID == 0 || !slices.Contains(models, input.Model) {
			return ErrPhoneImageModel
		}
	}
	return s.repo.ImageSettings(ctx, uid, input)
}

func (r PhoneImageRequest) Validate() error {
	id, err := uuid.Parse(r.RequestID)
	if err != nil || id == uuid.Nil || id.String() != strings.ToLower(r.RequestID) ||
		r.GroupID <= 0 || r.Model == "" || strings.TrimSpace(r.Prompt) == "" ||
		(r.Trigger != "request" && r.Trigger != "auto") {
		return ErrPhoneInvalid
	}
	return ValidatePhoneReferenceImages(r.ReferenceImages, phoneMaxReferenceImages)
}

// Recheck under the account lock so a concurrent change of group, model or
// automatic generation preference cannot authorize a stale request.
func (state PhoneImageState) Allows(r PhoneImageRequest) error {
	if state.ImageMode != "auto" && (state.ImageMode != "request" || r.Trigger != "request") {
		return ErrPhoneImageDisabled
	}
	if state.ImageGroupID != r.GroupID || state.ImageModel != r.Model {
		return ErrPhoneConflict
	}
	return nil
}

func (s *PhoneService) SubmitImage(ctx context.Context, uid int64, request PhoneImageRequest, models []string) error {
	if !slices.Contains(models, request.Model) {
		return ErrPhoneImageModel
	}
	return s.repo.SubmitImage(ctx, uid, request)
}

func (s *PhoneService) ReleaseImage(ctx context.Context, uid int64, requestID string) error {
	return s.repo.ReleaseImage(ctx, uid, requestID)
}
