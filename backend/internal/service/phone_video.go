package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/xai"
	_ "golang.org/x/image/webp"
)

const (
	PhoneVideoProtocolGrok         = "grok"
	PhoneVideoProtocolSeedance     = "seedance"
	PhoneVideoProtocolOpenAIVideos = "videos"

	phoneMaxReferenceImages      = 3
	phoneMaxReferenceImageBytes  = 4 << 20
	phoneMaxVideoPromptRunes     = 16000
	phoneMaxVideoDurationSeconds = 60
)

var (
	ErrPhoneVideoModel   = infraerrors.BadRequest("PHONE_VIDEO_MODEL", "请选择支持视频生成的站内分组和可用模型")
	ErrPhoneVideoGateway = infraerrors.New(http.StatusBadGateway, "PHONE_VIDEO_GATEWAY", "站内视频生成服务暂时无法完成请求，请检查模型和账户余额")
)

type PhoneVideoState struct {
	VideoGroupID int64  `json:"video_group_id"`
	VideoModel   string `json:"video_model"`
}

type PhoneVideoSettings struct {
	GroupID int64  `json:"group_id"`
	Model   string `json:"model"`
}

type PhoneVideoRequest struct {
	GroupID         int64    `json:"group_id"`
	Model           string   `json:"model"`
	Prompt          string   `json:"prompt"`
	Resolution      string   `json:"resolution"`
	Duration        int      `json:"duration"`
	AspectRatio     string   `json:"aspect_ratio,omitempty"`
	ReferenceImages []string `json:"reference_images,omitempty"`
}

func phoneVideoGroup(group *Group) bool {
	if group == nil {
		return false
	}
	switch group.Platform {
	case PlatformGrok:
		return GroupAllowsImageGeneration(group)
	case PlatformMiniMax, PlatformOpenAI, PlatformComposite:
		return true
	default:
		return false
	}
}

func isSeedanceVideoModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(lower, "seedance")
}

func isLikelyVideoModel(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return false
	}
	if xai.IsGrokImagineVideoModel(lower) || isSeedanceVideoModel(lower) {
		return true
	}
	for _, prefix := range []string{
		"minimax-h3", "h3-video", "hailuo", "minimax-hailuo", "video-01",
		"kling", "wan2", "wanx", "wan-", "cogvideo", "vidu", "jimeng",
		"sora", "veo", "luma", "runway", "pika", "pixverse",
	} {
		if strings.HasPrefix(lower, prefix) || strings.Contains(lower, "/"+prefix) {
			return true
		}
	}
	for _, token := range []string{"-video", "_video", "t2v", "i2v", "s2v", "text2video", "img2video"} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

func groupHasExplicitVideoModel(group *Group, model string) bool {
	if group == nil {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	for family := range group.VideoModelPrices {
		f := strings.ToLower(strings.TrimSpace(family))
		if f == "" {
			continue
		}
		if f == lower || strings.HasPrefix(lower, f) {
			return true
		}
		if f == MiniMaxH3PriceFamily && (group.Platform == PlatformMiniMax || group.Platform == PlatformOpenAI) {
			return true
		}
	}
	return false
}

// VideoProtocol resolves the concrete internal gateway protocol for a video model in a group.
// Empty string means the model cannot be routed through a supported video endpoint on this group.
func (s *PhoneService) VideoProtocol(group *Group, model string) string {
	model = strings.TrimSpace(model)
	if !phoneVideoGroup(group) || !group.AllowsModel(model) ||
		model == "" || utf8.RuneCountInString(model) > 200 || strings.ContainsAny(model, "*?/: \x00\r\n\t") {
		return ""
	}
	if isSeedanceVideoModel(model) {
		if group.Platform == PlatformOpenAI || group.Platform == PlatformComposite {
			return PhoneVideoProtocolSeedance
		}
		return ""
	}
	if xai.IsGrokImagineVideoModel(model) {
		if group.Platform == PlatformGrok || group.Platform == PlatformComposite {
			return PhoneVideoProtocolGrok
		}
		return ""
	}
	if isLikelyVideoModel(model) || groupHasExplicitVideoModel(group, model) {
		if group.Platform == PlatformMiniMax || group.Platform == PlatformOpenAI || group.Platform == PlatformComposite {
			return PhoneVideoProtocolOpenAIVideos
		}
		if group.Platform == PlatformGrok {
			return PhoneVideoProtocolGrok
		}
	}
	return ""
}

func (s *PhoneService) VideoModelAllowed(group *Group, model string) bool {
	return s.VideoProtocol(group, model) != ""
}

func (s *PhoneService) SelectVideoGroup(ctx context.Context, uid, gid int64, verify func() error) error {
	return s.selectGroupTarget(ctx, uid, gid, verify, phoneBindVideo)
}

func (s *PhoneService) VideoGateway(ctx context.Context, uid, gid int64) (string, *Group, error) {
	state, err := s.State(ctx, uid)
	if err != nil {
		return "", nil, err
	}
	if state.VideoGroupID != gid || gid <= 0 {
		return "", nil, ErrPhoneConflict
	}
	groups, err := s.keys.GetAvailableGroups(ctx, uid)
	if err != nil {
		return "", nil, err
	}
	for i := range groups {
		group := &groups[i]
		if group.ID == gid && phoneVideoGroup(group) {
			key, err := s.GatewayKey(ctx, uid, gid)
			return key, group, err
		}
	}
	return "", nil, ErrPhoneVideoModel
}

func (s *PhoneService) SetVideoSettings(ctx context.Context, uid int64, input PhoneVideoSettings, models []string) error {
	input.Model = strings.TrimSpace(input.Model)
	if input.GroupID < 0 {
		return ErrPhoneInvalid
	}
	if input.Model != "" {
		if input.GroupID == 0 || !slices.Contains(models, input.Model) {
			return ErrPhoneVideoModel
		}
	}
	return s.repo.VideoSettings(ctx, uid, input)
}

func (r PhoneVideoRequest) Validate() error {
	if r.GroupID <= 0 || strings.TrimSpace(r.Model) == "" ||
		strings.TrimSpace(r.Prompt) == "" || utf8.RuneCountInString(r.Prompt) > phoneMaxVideoPromptRunes {
		return ErrPhoneInvalid
	}
	if r.Duration < 1 || r.Duration > phoneMaxVideoDurationSeconds {
		return ErrPhoneInvalid
	}
	switch strings.ToLower(strings.TrimSpace(r.Resolution)) {
	case "", "480p", "540p", "720p", "768p", "1080p":
	default:
		return ErrPhoneInvalid
	}
	switch strings.TrimSpace(r.AspectRatio) {
	case "", "16:9", "9:16", "1:1", "4:3", "3:4":
	default:
		return ErrPhoneInvalid
	}
	return ValidatePhoneReferenceImages(r.ReferenceImages, phoneMaxReferenceImages)
}

// ValidatePhoneReferenceImages ensures reference images are strictly inline base64 data URIs
// containing decodable PNG/JPEG/WebP images within safe size/dimension limits (never external URLs).
func ValidatePhoneReferenceImages(images []string, maxCount int) error {
	if len(images) > maxCount {
		return ErrPhoneInvalid
	}
	for _, raw := range images {
		if err := validatePhoneReferenceImageDataURI(raw); err != nil {
			return err
		}
	}
	return nil
}

func validatePhoneReferenceImageDataURI(value string) error {
	var encoded string
	switch {
	case strings.HasPrefix(value, "data:image/png;base64,"):
		encoded = strings.TrimPrefix(value, "data:image/png;base64,")
	case strings.HasPrefix(value, "data:image/jpeg;base64,"):
		encoded = strings.TrimPrefix(value, "data:image/jpeg;base64,")
	case strings.HasPrefix(value, "data:image/webp;base64,"):
		encoded = strings.TrimPrefix(value, "data:image/webp;base64,")
	default:
		return ErrPhoneInvalid
	}
	if encoded == "" || len(encoded) > base64.StdEncoding.EncodedLen(phoneMaxReferenceImageBytes) {
		return ErrPhoneInvalid
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(decoded) == 0 || len(decoded) > phoneMaxReferenceImageBytes {
		return ErrPhoneInvalid
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(decoded))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp") {
		return ErrPhoneInvalid
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > 16<<20 {
		return ErrPhoneInvalid
	}
	return nil
}
