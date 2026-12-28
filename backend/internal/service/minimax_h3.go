// Adapted from ranxi2001/sub2api @ 9620d315, LGPL-3.0-or-later.
package service

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const (
	MiniMaxH3EndpointCreate           GrokMediaEndpoint        = "minimax_h3_create"
	MiniMaxH3EndpointStatus           GrokMediaEndpoint        = "minimax_h3_status"
	MiniMaxH3EndpointContent          GrokMediaEndpoint        = "minimax_h3_content"
	OpenAIEndpointCapabilityMiniMaxH3 OpenAIEndpointCapability = "minimax_h3"
	MiniMaxH3PriceFamily                                       = "minimax-h3"
	MiniMaxH3PerSecond                                         = "per_second"
	MiniMaxH3PerRequest                                        = "per_request"
	miniMaxH3MaxMultipartFieldBytes                            = 64 << 10
	miniMaxH3MultipartProbeBytes                               = 1024
)

var unsupportedOpenAIVideosMediaFields = []string{
	"image_url",
	"image_urls",
	"img_url",
	"img_urls",
	"reference_image",
	"ref_image",
	"ref_images",
	"input_references",
	"input_image",
	"input_images",
	"first_frame_image",
	"last_frame_image",
	"first_frame_url",
	"last_frame_url",
}

var unsupportedOpenAIVideosMediaFieldSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(unsupportedOpenAIVideosMediaFields))
	for _, field := range unsupportedOpenAIVideosMediaFields {
		set[field] = struct{}{}
	}
	return set
}()

func hasNonEmptyJSONMediaField(v gjson.Result) bool {
	if !v.Exists() || v.Type == gjson.Null {
		return false
	}
	switch {
	case v.Type == gjson.String:
		return strings.TrimSpace(v.String()) != ""
	case v.IsArray():
		return len(v.Array()) > 0
	case v.IsObject():
		return len(v.Map()) > 0
	default:
		return true
	}
}

func isUnsupportedImageURLObject(elem gjson.Result) bool {
	if !elem.IsObject() {
		return false
	}
	return hasNonEmptyJSONMediaField(elem.Get("image_url")) &&
		!hasNonEmptyJSONMediaField(elem.Get("url")) &&
		!hasNonEmptyJSONMediaField(elem.Get("mediaId"))
}

func validateMiniMaxH3JSONMediaFields(body []byte) error {
	if hasNonEmptyJSONMediaField(gjson.GetBytes(body, "content")) {
		return fmt.Errorf(`top-level "content" is not supported on /v1/videos; use /api/v3/contents/generations/tasks for Ark content arrays, or pass "metadata.content", "input_reference", or "images"`)
	}
	if hasNonEmptyJSONMediaField(gjson.GetBytes(body, "inputs")) {
		return fmt.Errorf(`top-level "inputs" is not supported on /v1/videos; pass "input_reference", "images", "videos", or "audios" at top level`)
	}
	for _, field := range unsupportedOpenAIVideosMediaFields {
		if hasNonEmptyJSONMediaField(gjson.GetBytes(body, field)) {
			return fmt.Errorf(`unsupported field %q on /v1/videos; use "input_reference", "images", "first_frame", "last_frame", "image", or "reference_images" (or "metadata.content") so reference images are not silently ignored`, field)
		}
	}
	for _, field := range []string{"input_reference", "first_frame", "last_frame", "image", "images", "reference_images", "metadata.images"} {
		val := gjson.GetBytes(body, field)
		if !val.Exists() || val.Type == gjson.Null {
			continue
		}
		if val.IsObject() && isUnsupportedImageURLObject(val) {
			return fmt.Errorf(`field %q uses unsupported "image_url" object format on /v1/videos; pass a URL/data-URI string or {"url": "..."} instead (or use /api/v3/contents/generations/tasks for {"type":"image_url","image_url":{"url":"..."}})`, field)
		}
		if val.IsArray() {
			for _, elem := range val.Array() {
				if isUnsupportedImageURLObject(elem) {
					return fmt.Errorf(`field %q uses unsupported "image_url" object format on /v1/videos; pass a URL/data-URI string or {"url": "..."} instead (or use /api/v3/contents/generations/tasks for {"type":"image_url","image_url":{"url":"..."}})`, field)
				}
			}
		}
	}
	return nil
}

func multipartPartHasNonWhitespace(part *multipart.Part) (bool, error) {
	reader := bufio.NewReaderSize(part, miniMaxH3MultipartProbeBytes)
	for {
		r, size, err := reader.ReadRune()
		if size > 0 && !unicode.IsSpace(r) {
			_, _ = io.Copy(io.Discard, reader)
			return true, nil
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}

func (e GrokMediaEndpoint) IsMiniMaxH3() bool {
	return e == MiniMaxH3EndpointCreate || e == MiniMaxH3EndpointStatus || e == MiniMaxH3EndpointContent
}

func MiniMaxH3TaskKey(id string) string { return "minimax-h3:" + strings.TrimSpace(id) }

type miniMaxH3ExtendedVideoKey struct{}

// WithMiniMaxH3ExtendedVideo marks a /v1/videos request handled by a group BillingModeVideo card
// (rather than legacy video_model_prices["minimax-h3"]), unlocking 60s duration, 50k prompt, and
// resolution/mode/reference-video parsing.
func WithMiniMaxH3ExtendedVideo(ctx context.Context) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, miniMaxH3ExtendedVideoKey{}, true)
}

func isMiniMaxH3ExtendedVideo(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	v, _ := ctx.Value(miniMaxH3ExtendedVideoKey{}).(bool)
	return v
}

func parseMiniMaxH3SecondsStringMax(raw string, maxSeconds int) (int, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, nil
	}
	duration, err := strconv.Atoi(trimmed)
	if err != nil || duration < 1 || duration > maxSeconds || trimmed != strconv.Itoa(duration) {
		return 0, fmt.Errorf("seconds must be an integer from 1 to %d", maxSeconds)
	}
	return duration, nil
}

// H3 uses the OpenAI Videos protocol (JSON or multipart/form-data), not MiniMax's
// native video API. Keep the original payload so frame/reference media and future
// fields survive untouched.
func ParseMiniMaxH3Request(body []byte) (GrokMediaRequestInfo, error) {
	return ParseMiniMaxH3RequestWithContentType("application/json", body)
}

func ParseMiniMaxH3RequestWithContentType(contentType string, body []byte) (GrokMediaRequestInfo, error) {
	return ParseMiniMaxH3RequestWithOptions(contentType, body, MiniMaxH3VideoBillingMaxDurationSeconds, 7000, false)
}

func ParseMiniMaxH3RequestWithOptions(contentType string, body []byte, maxSeconds int, maxPromptRunes int, extended bool) (GrokMediaRequestInfo, error) {
	if maxSeconds <= 0 {
		maxSeconds = MiniMaxH3VideoBillingMaxDurationSeconds
	}
	if maxPromptRunes <= 0 {
		maxPromptRunes = 7000
	}
	if mediaType, params, err := mime.ParseMediaType(contentType); err == nil && mediaType == "multipart/form-data" {
		return parseMiniMaxH3MultipartRequestWithOptions(params["boundary"], body, maxSeconds, maxPromptRunes, extended)
	}
	defaultRes := "768p"
	if extended {
		defaultRes = ""
	}
	info := GrokMediaRequestInfo{N: 1, Resolution: defaultRes}
	if !validJSON(body) || !gjson.ParseBytes(body).IsObject() {
		return info, fmt.Errorf("request body must be a JSON object")
	}
	model, prompt, seconds := gjson.GetBytes(body, "model"), gjson.GetBytes(body, "prompt"), gjson.GetBytes(body, "seconds")
	if (!seconds.Exists() || seconds.Type == gjson.Null) && extended {
		seconds = gjson.GetBytes(body, "duration")
	}
	if model.Type != gjson.String || strings.TrimSpace(model.String()) == "" {
		return info, fmt.Errorf("model is required")
	}
	if prompt.Type != gjson.String || strings.TrimSpace(prompt.String()) == "" || utf8.RuneCountInString(prompt.String()) > maxPromptRunes {
		return info, fmt.Errorf("prompt must contain 1 to %d characters", maxPromptRunes)
	}
	duration := 0
	if seconds.Exists() && seconds.Type != gjson.Null {
		switch seconds.Type {
		case gjson.String:
			if strings.TrimSpace(seconds.String()) == "" {
				return info, fmt.Errorf("seconds must be an integer from 1 to %d", maxSeconds)
			}
			parsed, err := parseMiniMaxH3SecondsStringMax(seconds.String(), maxSeconds)
			if err != nil {
				return info, err
			}
			duration = parsed
		case gjson.Number:
			f := seconds.Float()
			if math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < 1 || f > float64(maxSeconds) {
				return info, fmt.Errorf("seconds must be an integer from 1 to %d", maxSeconds)
			}
			duration = int(f)
		default:
			return info, fmt.Errorf("seconds must be an integer from 1 to %d", maxSeconds)
		}
	}
	// H3 creates one task/video. Reject batching fields rather than undercharge.
	if n := gjson.GetBytes(body, "n"); n.Exists() && (n.Type != gjson.Number || n.Float() != 1) {
		return info, fmt.Errorf("MiniMax-H3 supports one video per request")
	}
	if err := validateMiniMaxH3JSONMediaFields(body); err != nil {
		return info, err
	}
	info.Model, info.Prompt, info.DurationSeconds = strings.TrimSpace(model.String()), prompt.String(), duration
	info.DurationOmitted = duration <= 0
	info.Size = strings.TrimSpace(gjson.GetBytes(body, "size").String())
	if extended {
		if res := strings.TrimSpace(gjson.GetBytes(body, "resolution").String()); res != "" {
			info.Resolution = res
		} else if inferred := InferVideoResolutionFromSize(info.Size); inferred != "" {
			info.Resolution = inferred
		}
	}
	info.WithAudio = parseVideoWithAudioFlag(body)

	hasFirstLastFrame := false
	hasReferenceImageRole := false
	audioCount := 0
	appendMediaStrings := func(val gjson.Result, dst *[]string) {
		if !val.Exists() || val.Type == gjson.Null {
			return
		}
		switch {
		case val.Type == gjson.String:
			if s := strings.TrimSpace(val.String()); s != "" {
				*dst = append(*dst, s)
			}
		case val.IsArray():
			for _, elem := range val.Array() {
				if elem.Type == gjson.String {
					if s := strings.TrimSpace(elem.String()); s != "" {
						*dst = append(*dst, s)
					}
				} else if elem.IsObject() {
					if u := strings.TrimSpace(firstNonEmpty(elem.Get("url").String(), elem.Get("image_url.url").String(), elem.Get("video_url.url").String(), elem.Get("mediaId").String())); u != "" {
						*dst = append(*dst, u)
					}
				}
			}
		case val.IsObject():
			if u := strings.TrimSpace(firstNonEmpty(val.Get("url").String(), val.Get("mediaId").String())); u != "" {
				*dst = append(*dst, u)
			}
		}
	}
	countAudioEntries := func(val gjson.Result) int {
		if !val.Exists() || val.Type == gjson.Null {
			return 0
		}
		if val.IsArray() {
			return len(val.Array())
		}
		if val.Type == gjson.String && strings.TrimSpace(val.String()) != "" {
			return 1
		}
		if val.IsObject() {
			return 1
		}
		return 0
	}

	appendMediaStrings(gjson.GetBytes(body, "input_reference"), &info.InputImageURLs)
	appendMediaStrings(gjson.GetBytes(body, "first_frame"), &info.InputImageURLs)
	if lf := gjson.GetBytes(body, "last_frame"); lf.Exists() && lf.Type != gjson.Null && strings.TrimSpace(lf.String()) != "" {
		appendMediaStrings(lf, &info.InputImageURLs)
		hasFirstLastFrame = true
	}
	appendMediaStrings(gjson.GetBytes(body, "image"), &info.InputImageURLs)
	appendMediaStrings(gjson.GetBytes(body, "images"), &info.InputImageURLs)
	appendMediaStrings(gjson.GetBytes(body, "reference_images"), &info.InputImageURLs)
	appendMediaStrings(gjson.GetBytes(body, "metadata.images"), &info.InputImageURLs)
	if gjson.GetBytes(body, "images").Exists() || gjson.GetBytes(body, "reference_images").Exists() || gjson.GetBytes(body, "metadata.images").Exists() {
		if len(info.InputImageURLs) > 0 {
			hasReferenceImageRole = true
		}
	}
	appendMediaStrings(gjson.GetBytes(body, "videos"), &info.InputVideoURLs)
	appendMediaStrings(gjson.GetBytes(body, "video"), &info.InputVideoURLs)
	appendMediaStrings(gjson.GetBytes(body, "metadata.videos"), &info.InputVideoURLs)
	audioCount += countAudioEntries(gjson.GetBytes(body, "audios"))
	audioCount += countAudioEntries(gjson.GetBytes(body, "audio"))
	audioCount += countAudioEntries(gjson.GetBytes(body, "metadata.audios"))

	for _, item := range gjson.GetBytes(body, "metadata.content").Array() {
		switch item.Get("type").String() {
		case "image_url":
			info.InputImageURLs = append(info.InputImageURLs, item.Get("image_url.url").String())
			role := strings.ToLower(strings.TrimSpace(item.Get("role").String()))
			switch role {
			case "last_frame":
				hasFirstLastFrame = true
			case "reference_image":
				hasReferenceImageRole = true
			}
		case "video_url":
			if u := strings.TrimSpace(item.Get("video_url.url").String()); u != "" {
				info.InputVideoURLs = append(info.InputVideoURLs, u)
			}
		case "audio_url":
			audioCount++
		}
	}
	info.HasInputAudio = audioCount > 0
	info.VideoMode = InferVideoMode(
		gjson.GetBytes(body, "mode").String(),
		len(info.InputImageURLs),
		hasFirstLastFrame,
		hasReferenceImageRole,
		len(info.InputVideoURLs),
		audioCount,
	)
	return info, nil
}

func isMultipartVideoPart(fieldName, fileName, contentType string) bool {
	fn := strings.ToLower(strings.TrimSpace(fieldName))
	if strings.Contains(fn, "video") {
		return true
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "video/") {
		return true
	}
	lowerFile := strings.ToLower(strings.TrimSpace(fileName))
	for _, ext := range []string{".mp4", ".mov", ".webm", ".mkv", ".m4v"} {
		if strings.HasSuffix(lowerFile, ext) {
			return true
		}
	}
	return false
}

func isMultipartAudioPart(fieldName, fileName, contentType string) bool {
	fn := strings.ToLower(strings.TrimSpace(fieldName))
	if strings.Contains(fn, "audio") {
		return true
	}
	ct := strings.ToLower(strings.TrimSpace(contentType))
	if strings.HasPrefix(ct, "audio/") {
		return true
	}
	lowerFile := strings.ToLower(strings.TrimSpace(fileName))
	for _, ext := range []string{".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac"} {
		if strings.HasSuffix(lowerFile, ext) {
			return true
		}
	}
	return false
}

func parseMiniMaxH3MultipartRequestWithOptions(boundary string, body []byte, maxSeconds int, maxPromptRunes int, extended bool) (GrokMediaRequestInfo, error) {
	defaultRes := "768p"
	if extended {
		defaultRes = ""
	}
	info := GrokMediaRequestInfo{N: 1, Resolution: defaultRes}
	if strings.TrimSpace(boundary) == "" {
		return info, fmt.Errorf("invalid multipart/form-data boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	var modelVal, promptVal, secondsVal, durationVal, sizeVal, resolutionVal, modeVal, nVal string
	hasModel, hasPrompt, hasSeconds, hasDuration, hasN := false, false, false, false, false
	imageFileCount := 0
	audioCount := 0
	hasFirstLastFrame := false
	hasReferenceImageRole := false
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return info, fmt.Errorf("invalid multipart/form-data body")
		}
		name := part.FormName()
		baseFieldName := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), "[]")
		if part.FileName() != "" {
			if _, blocked := unsupportedOpenAIVideosMediaFieldSet[baseFieldName]; blocked {
				_, _ = io.Copy(io.Discard, part)
				_ = part.Close()
				return info, fmt.Errorf(`unsupported field %q on /v1/videos; use "input_reference", "images", "first_frame", "last_frame", "image", or "reference_images" (or "metadata.content") so reference images are not silently ignored`, name)
			}
			partCT := part.Header.Get("Content-Type")
			if extended && isMultipartVideoPart(name, part.FileName(), partCT) {
				blob, readErr := io.ReadAll(part)
				_ = part.Close()
				if readErr != nil {
					return info, fmt.Errorf("invalid multipart video upload")
				}
				info.InputVideoBlobs = append(info.InputVideoBlobs, blob)
				continue
			}
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			if isMultipartAudioPart(name, part.FileName(), partCT) {
				audioCount++
			} else {
				imageFileCount++
				lowerName := strings.ToLower(strings.TrimSpace(name))
				if lowerName == "last_frame" {
					hasFirstLastFrame = true
				} else if strings.HasPrefix(lowerName, "images") || strings.Contains(lowerName, "reference_image") {
					hasReferenceImageRole = true
				}
			}
			continue
		}
		if baseFieldName == "content" || baseFieldName == "inputs" {
			hasValue, readErr := multipartPartHasNonWhitespace(part)
			_ = part.Close()
			if readErr != nil {
				return info, fmt.Errorf("multipart field %q is invalid or too large", name)
			}
			if hasValue {
				if baseFieldName == "content" {
					return info, fmt.Errorf(`top-level "content" is not supported on /v1/videos; use /api/v3/contents/generations/tasks for Ark content arrays, or pass "metadata.content", "input_reference", or "images"`)
				}
				return info, fmt.Errorf(`top-level "inputs" is not supported on /v1/videos; pass "input_reference", "images", "videos", or "audios" at top level`)
			}
			continue
		}
		if _, blocked := unsupportedOpenAIVideosMediaFieldSet[baseFieldName]; blocked {
			hasValue, readErr := multipartPartHasNonWhitespace(part)
			_ = part.Close()
			if readErr != nil {
				return info, fmt.Errorf("multipart field %q is invalid or too large", name)
			}
			if hasValue {
				return info, fmt.Errorf(`unsupported field %q on /v1/videos; use "input_reference", "images", "first_frame", "last_frame", "image", or "reference_images" (or "metadata.content") so reference images are not silently ignored`, name)
			}
			continue
		}
		switch name {
		case "model", "prompt", "seconds", "duration", "size", "resolution", "mode", "n",
			"input_reference", "first_frame", "last_frame",
			"image", "images", "images[]", "reference_images", "reference_images[]",
			"videos", "video", "videos[]", "audios", "audio", "audios[]",
			"generate_audio", "with_audio":
			raw, readErr := io.ReadAll(io.LimitReader(part, miniMaxH3MaxMultipartFieldBytes+1))
			_ = part.Close()
			if readErr != nil || len(raw) > miniMaxH3MaxMultipartFieldBytes {
				return info, fmt.Errorf("multipart field %q is invalid or too large", name)
			}
			val := string(raw)
			switch name {
			case "model":
				trimmed := strings.TrimSpace(val)
				if hasModel && trimmed != modelVal {
					return info, ErrDuplicateModelField
				}
				modelVal, hasModel = trimmed, true
			case "prompt":
				if hasPrompt {
					return info, fmt.Errorf("duplicate prompt field is not allowed")
				}
				promptVal, hasPrompt = val, true
			case "seconds":
				if hasSeconds {
					return info, fmt.Errorf("duplicate seconds field is not allowed")
				}
				secondsVal, hasSeconds = val, true
			case "duration":
				if hasDuration {
					return info, fmt.Errorf("duplicate duration field is not allowed")
				}
				durationVal, hasDuration = val, true
			case "size":
				sizeVal = strings.TrimSpace(val)
			case "resolution":
				resolutionVal = strings.TrimSpace(val)
			case "mode":
				modeVal = strings.TrimSpace(val)
			case "n":
				if hasN {
					return info, fmt.Errorf("duplicate n field is not allowed")
				}
				nVal, hasN = strings.TrimSpace(val), true
			case "input_reference", "first_frame", "image":
				if trimmed := strings.TrimSpace(val); trimmed != "" {
					info.InputImageURLs = append(info.InputImageURLs, trimmed)
				}
			case "images", "images[]", "reference_images", "reference_images[]":
				if trimmed := strings.TrimSpace(val); trimmed != "" {
					info.InputImageURLs = append(info.InputImageURLs, trimmed)
					hasReferenceImageRole = true
				}
			case "last_frame":
				if trimmed := strings.TrimSpace(val); trimmed != "" {
					info.InputImageURLs = append(info.InputImageURLs, trimmed)
					hasFirstLastFrame = true
				}
			case "videos", "video", "videos[]":
				if trimmed := strings.TrimSpace(val); trimmed != "" {
					info.InputVideoURLs = append(info.InputVideoURLs, trimmed)
				}
			case "audios", "audio", "audios[]":
				if strings.TrimSpace(val) != "" {
					audioCount++
				}
			case "generate_audio", "with_audio":
				lower := strings.ToLower(strings.TrimSpace(val))
				info.WithAudio = lower == "true" || lower == "1" || lower == "yes"
			}
		default:
			// Unknown passthrough parts are streamed to io.Discard without buffering;
			// overall request size is enforced by RequestBodyLimit (MaxBodySize).
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
		}
	}
	if !hasModel || modelVal == "" {
		return info, fmt.Errorf("model is required")
	}
	if strings.TrimSpace(promptVal) == "" || utf8.RuneCountInString(promptVal) > maxPromptRunes {
		return info, fmt.Errorf("prompt must contain 1 to %d characters", maxPromptRunes)
	}
	duration := 0
	if hasSeconds {
		if strings.TrimSpace(secondsVal) == "" {
			return info, fmt.Errorf("seconds must be an integer from 1 to %d", maxSeconds)
		}
		parsed, err := parseMiniMaxH3SecondsStringMax(secondsVal, maxSeconds)
		if err != nil {
			return info, err
		}
		duration = parsed
	} else if extended && hasDuration && strings.TrimSpace(durationVal) != "" {
		parsed, err := parseMiniMaxH3SecondsStringMax(durationVal, maxSeconds)
		if err != nil {
			return info, err
		}
		duration = parsed
	}
	if hasN && nVal != "1" {
		return info, fmt.Errorf("MiniMax-H3 supports one video per request")
	}
	info.Model, info.Prompt, info.DurationSeconds, info.Size = modelVal, promptVal, duration, sizeVal
	info.DurationOmitted = duration <= 0
	if extended {
		if resolutionVal != "" {
			info.Resolution = resolutionVal
		} else if inferred := InferVideoResolutionFromSize(sizeVal); inferred != "" {
			info.Resolution = inferred
		}
	}
	info.HasInputAudio = audioCount > 0
	info.VideoMode = InferVideoMode(
		modeVal,
		len(info.InputImageURLs)+imageFileCount,
		hasFirstLastFrame,
		hasReferenceImageRole,
		len(info.InputVideoURLs)+len(info.InputVideoBlobs),
		audioCount,
	)
	return info, nil
}

func rewriteMiniMaxH3MultipartModel(contentType string, body []byte, newModel string) ([]byte, string, error) {
	mediaType, params, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType != "multipart/form-data" || strings.TrimSpace(params["boundary"]) == "" {
		return body, contentType, nil
	}
	reader := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	var out bytes.Buffer
	writer := multipart.NewWriter(&out)
	replaced := false
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, "", fmt.Errorf("invalid multipart/form-data body")
		}
		if part.FileName() == "" && part.FormName() == "model" {
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			if !replaced {
				if writeErr := writer.WriteField("model", newModel); writeErr != nil {
					return nil, "", writeErr
				}
				replaced = true
			}
			continue
		}
		dst, createErr := writer.CreatePart(part.Header)
		if createErr != nil {
			_ = part.Close()
			return nil, "", createErr
		}
		_, copyErr := io.Copy(dst, part)
		_ = part.Close()
		if copyErr != nil {
			return nil, "", copyErr
		}
	}
	if !replaced {
		if err := writer.WriteField("model", newModel); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return out.Bytes(), writer.FormDataContentType(), nil
}

// Reuse the group's versioned media JSONB: one per_second tariff, a flat
// per_request tariff (any duration up to 30s), or a fixed request_<seconds>s
// tariff. No currency conversion or resolution fallback.
func miniMaxH3RequestSeconds(key string) (int, bool) {
	if !strings.HasPrefix(key, "request_") || !strings.HasSuffix(key, "s") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(key, "request_"), "s"))
	return n, err == nil && n >= 1 && n <= MiniMaxH3VideoBillingMaxDurationSeconds && key == fmt.Sprintf("request_%ds", n)
}

func QuoteMiniMaxH3Video(prices map[string]map[string]float64, seconds int) (float64, error) {
	if seconds < 0 || seconds > MiniMaxH3VideoBillingMaxDurationSeconds {
		return 0, fmt.Errorf("seconds must be between 1 and %d", MiniMaxH3VideoBillingMaxDurationSeconds)
	}
	tariff := prices[MiniMaxH3PriceFamily]
	if len(tariff) != 1 {
		return 0, fmt.Errorf("MiniMax-H3 video is disabled or its group price is not configured")
	}
	for key, price := range tariff {
		if price < 0 || math.IsNaN(price) || math.IsInf(price, 0) {
			break
		}
		if key == MiniMaxH3PerRequest {
			return price, nil
		}
		if key == MiniMaxH3PerSecond {
			if seconds < 1 {
				return 0, fmt.Errorf("seconds must be between 1 and %d for per-second video pricing", MiniMaxH3VideoBillingMaxDurationSeconds)
			}
			total := price * float64(seconds)
			if !math.IsInf(total, 0) {
				return total, nil
			}
		}
		if duration, ok := miniMaxH3RequestSeconds(key); ok {
			if seconds != duration {
				return 0, fmt.Errorf("this group's per-request video price requires seconds=\"%d\"", duration)
			}
			return price, nil
		}
	}
	return 0, fmt.Errorf("invalid MiniMax-H3 group video price")
}

func buildMiniMaxH3URL(base string, endpoint GrokMediaEndpoint, taskID string) (string, error) {
	base = strings.TrimRight(base, "/")
	if !strings.HasSuffix(base, "/v1") {
		base += "/v1"
	}
	base += "/videos"
	if endpoint != MiniMaxH3EndpointCreate {
		if err := validateUpstreamPathSegment("MiniMax-H3 task ID", taskID); err != nil || strings.TrimSpace(taskID) == "" {
			return "", fmt.Errorf("invalid MiniMax-H3 task ID")
		}
		base += "/" + taskID
		if endpoint == MiniMaxH3EndpointContent {
			base += "/content"
		}
	}
	return base, nil
}

func validMiniMaxH3OutputURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil
}

func isMiniMaxH3ContentRedirect(statusCode int) bool {
	return statusCode == http.StatusFound || statusCode == http.StatusSeeOther || statusCode == http.StatusTemporaryRedirect
}

func (s *OpenAIGatewayService) ForwardMiniMaxH3(ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint, taskID string, body []byte) (*OpenAIForwardResult, error) {
	return s.ForwardMiniMaxH3WithContentType(ctx, c, account, endpoint, taskID, body, "")
}

func (s *OpenAIGatewayService) ForwardMiniMaxH3WithContentType(ctx context.Context, c *gin.Context, account *Account, endpoint GrokMediaEndpoint, taskID string, body []byte, contentType string) (*OpenAIForwardResult, error) {
	if account == nil || !endpoint.IsMiniMaxH3() || !account.SupportsOpenAIEndpointCapability(OpenAIEndpointCapabilityMiniMaxH3) {
		return nil, fmt.Errorf("MiniMax-H3 requires a MiniMax pay-as-you-go or OpenAI minimax_h3 API key account with a custom base URL")
	}
	base, err := s.validateUpstreamBaseURL(account.GetCredential("base_url"))
	if err != nil {
		return nil, err
	}
	target, err := buildMiniMaxH3URL(base, endpoint, strings.TrimPrefix(taskID, "minimax-h3:"))
	if err != nil {
		return nil, err
	}
	method := http.MethodGet
	upstreamContentType := "application/json"
	result := &OpenAIForwardResult{ResponseID: taskID}
	if endpoint == MiniMaxH3EndpointCreate {
		var info GrokMediaRequestInfo
		if isMiniMaxH3ExtendedVideo(ctx) {
			info, err = ParseMiniMaxH3RequestWithOptions(contentType, body, SeedanceVideoBillingMaxDurationSeconds, 50000, true)
		} else {
			info, err = ParseMiniMaxH3RequestWithContentType(contentType, body)
		}
		if err != nil {
			return nil, err
		}
		mediaType, _, _ := mime.ParseMediaType(contentType)
		isMultipart := mediaType == "multipart/form-data"
		effectiveModel := info.Model
		// compositeTargetPlatformMiddleware rewrites JSON bodies only; apply its
		// upstream_model alias here for multipart/form-data requests too (#720).
		if isMultipart {
			if resolved, ok := ResolvedUpstreamModelFromContext(ctx); ok && resolved != "" {
				effectiveModel = resolved
			}
		}
		upstreamModel := strings.TrimSpace(account.GetMappedModel(effectiveModel))
		if upstreamModel == "" {
			upstreamModel = effectiveModel
		}
		result.Model, result.BillingModel, result.UpstreamModel = info.Model, info.Model, upstreamModel
		result.VideoResolution, result.VideoDurationSeconds = info.Resolution, info.DurationSeconds
		if isMultipart {
			if upstreamModel != info.Model {
				body, upstreamContentType, err = rewriteMiniMaxH3MultipartModel(contentType, body, upstreamModel)
				if err != nil {
					return nil, err
				}
			} else {
				upstreamContentType = contentType
			}
		} else {
			body, err = sjson.SetBytes(body, "model", result.UpstreamModel)
			if err != nil {
				return nil, err
			}
		}
		method = http.MethodPost
	}
	token := strings.TrimSpace(account.GetCredential("api_key"))
	if token == "" {
		return nil, fmt.Errorf("MiniMax-H3 account missing api_key")
	}
	started := time.Now()
	// Never follow credential-bearing redirects, including same-host redirects.
	upstreamCtx, releaseCtx := detachUpstreamContext(ctx)
	defer releaseCtx()
	req, err := http.NewRequestWithContext(WithHTTPUpstreamRedirectsDisabled(upstreamCtx), method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	account.ApplyHeaderOverrides(req.Context(), req.Header)
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", upstreamContentType)
	req.Header.Set("Accept", "application/json")
	proxy, err := ResolveAccountProxyURL(ctx, account, s.proxyRepository())
	if err != nil {
		return nil, fmt.Errorf("resolve account proxy: %w", err)
	}
	if endpoint == MiniMaxH3EndpointCreate {
		if owner, ok := grokVideoBindOwnerFrom(ctx); ok && owner.OnRequestStarted != nil {
			owner.OnRequestStarted()
		}
	}
	SetActualOpenAIUpstreamEndpoint(c, "/v1/videos")
	req = applySelfOperatedAccountOutboundGuard(req, account)
	resp, err := s.httpUpstream.Do(req, proxy, account.ID, account.Concurrency)
	SetOpsLatencyMs(c, OpsUpstreamLatencyMsKey, time.Since(started).Milliseconds())
	if err != nil {
		return nil, fmt.Errorf("MiniMax-H3 upstream transport failed")
	}
	defer func() { _ = resp.Body.Close() }()
	result.Duration, result.ResponseHeaders = time.Since(started), resp.Header.Clone()
	if endpoint == MiniMaxH3EndpointContent && isMiniMaxH3ContentRedirect(resp.StatusCode) {
		location := resp.Header.Get("Location")
		if !validMiniMaxH3OutputURL(location) {
			return nil, fmt.Errorf("MiniMax-H3 content response has an invalid output URL")
		}
		result.VideoCount = 1
		return s.forwardVideoProviderContent(upstreamCtx, c, account, location, result)
	}
	if endpoint == MiniMaxH3EndpointContent && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable) {
		mediaType := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
		if resp.StatusCode != http.StatusRequestedRangeNotSatisfiable {
			if !strings.HasPrefix(mediaType, "video/") && mediaType != "application/octet-stream" {
				return nil, fmt.Errorf("video content response is not video data")
			}
			result.VideoCount = 1
		}
		if err := runGrokMediaBeforePublish(ctx, result); err != nil {
			return nil, err
		}
		c.Header("Cache-Control", "private, no-store")
		if err := writeGrokMediaContentResponse(c, resp); err != nil {
			return nil, err
		}
		return result, nil
	}
	responseBody, err := ReadUpstreamResponseBody(resp.Body, s.cfg, c, openAITooLargeError)
	if err != nil {
		return nil, err
	}
	// An ambiguous POST must never become an automatic account-switch retry.
	if resp.StatusCode >= 300 {
		if endpoint == MiniMaxH3EndpointCreate && resp.StatusCode >= 400 {
			if err := rejectVideoProviderCreate(ctx); err != nil {
				return nil, err
			}
		}
		return nil, writeVideoProviderError(c, resp)
	}
	if !gjson.ValidBytes(responseBody) || !gjson.ParseBytes(responseBody).IsObject() {
		return nil, fmt.Errorf("invalid MiniMax-H3 response")
	}
	switch endpoint {
	case MiniMaxH3EndpointCreate:
		id := gjson.GetBytes(responseBody, "id").String()
		if id == "" {
			id = gjson.GetBytes(responseBody, "task_id").String()
		}
		if _, err := buildMiniMaxH3URL(base, MiniMaxH3EndpointStatus, id); err != nil {
			return nil, err
		}
		result.ResponseID = MiniMaxH3TaskKey(id)
		if err := s.acceptVideoProviderTask(ctx, account, result); err != nil {
			return nil, err
		}
	case MiniMaxH3EndpointStatus:
		result.VideoStatus = strings.ToLower(strings.TrimSpace(gjson.GetBytes(responseBody, "status").String()))
		metaURL := gjson.GetBytes(responseBody, "metadata.url")
		if result.VideoStatus == "completed" {
			// Accept both relays returning a valid HTTPS metadata.url and standard
			// OpenAI Videos responses (object="video") where metadata.url is absent
			// and media is retrieved via /content (#720). A present empty/null/invalid
			// metadata.url must never fall back to billing.
			if (metaURL.Type == gjson.String && validMiniMaxH3OutputURL(metaURL.String())) ||
				(!metaURL.Exists() && gjson.GetBytes(responseBody, "object").String() == "video") {
				result.VideoCount = 1
			}
			if isMiniMaxH3ExtendedVideo(ctx) {
				if sec := parseGrokMediaDurationValue(gjson.GetBytes(responseBody, "seconds")); sec > 0 {
					result.VideoDurationSeconds = sec
				} else if dur := parseGrokMediaDurationValue(gjson.GetBytes(responseBody, "duration")); dur > 0 {
					result.VideoDurationSeconds = dur
				}
				if res := strings.TrimSpace(gjson.GetBytes(responseBody, "resolution").String()); res != "" {
					result.VideoResolution = res
				} else if inferred := InferVideoResolutionFromSize(gjson.GetBytes(responseBody, "size").String()); inferred != "" {
					result.VideoResolution = inferred
				}
			}
		}
		if metaURL.Type == gjson.String && metaURL.String() != "" {
			responseBody, err = sjson.SetBytes(responseBody, "metadata.url", videoProviderContentProxyURL(VideoProviderMiniMaxH3, taskID))
			if err != nil {
				return nil, err
			}
		}
	}
	if err := runGrokMediaBeforePublish(ctx, result); err != nil {
		return nil, err
	}
	c.Header("Cache-Control", "private, no-store")
	writeGrokMediaResponse(c, resp, responseBody, s.responseHeaderFilter)
	return result, nil
}
