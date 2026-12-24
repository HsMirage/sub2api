package service

import "strings"

// NormalizeGroupDisplayCategory validates and normalizes a group's display_category.
// Valid values are "" (default/auto), "image", and "video".
func NormalizeGroupDisplayCategory(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case GroupDisplayCategoryDefault:
		return GroupDisplayCategoryDefault, true
	case GroupDisplayCategoryImage:
		return GroupDisplayCategoryImage, true
	case GroupDisplayCategoryVideo:
		return GroupDisplayCategoryVideo, true
	default:
		return "", false
	}
}

// ResolvePlazaGroupDisplayCategory returns the effective user-facing category
// for a plaza group: explicit manual override wins; otherwise pure-video or
// pure-image groups are inferred from their resolved models.
func ResolvePlazaGroupDisplayCategory(g *PlazaGroup) string {
	if g == nil {
		return GroupDisplayCategoryDefault
	}
	if cat, ok := NormalizeGroupDisplayCategory(g.DisplayCategory); ok && cat != GroupDisplayCategoryDefault {
		return cat
	}
	return InferGroupDisplayCategoryFromModels(g.Models)
}

// InferGroupDisplayCategoryFromModels returns "video" when every model is a
// video model, "image" when every model is an image model, and "" for empty
// or mixed groups.
func InferGroupDisplayCategoryFromModels(models []PlazaModel) string {
	if len(models) == 0 {
		return GroupDisplayCategoryDefault
	}
	videoCount := 0
	imageCount := 0
	for i := range models {
		switch classifyPlazaModelMediaCategory(&models[i]) {
		case GroupDisplayCategoryVideo:
			videoCount++
		case GroupDisplayCategoryImage:
			imageCount++
		default:
			return GroupDisplayCategoryDefault
		}
	}
	if videoCount == len(models) {
		return GroupDisplayCategoryVideo
	}
	if imageCount == len(models) {
		return GroupDisplayCategoryImage
	}
	return GroupDisplayCategoryDefault
}

// classifyPlazaModelMediaCategory resolves a model's media category with strict
// precedence: explicit billing mode, unambiguous output modality metadata, then
// name-heuristic fallback.
func classifyPlazaModelMediaCategory(m *PlazaModel) string {
	if m == nil {
		return GroupDisplayCategoryDefault
	}
	if m.Pricing != nil {
		switch m.Pricing.BillingMode {
		case BillingModeVideo:
			return GroupDisplayCategoryVideo
		case BillingModeImage:
			return GroupDisplayCategoryImage
		}
	}
	hasVideoOut := metadataHasOutputModality(m.Metadata, "video")
	hasImageOut := metadataHasOutputModality(m.Metadata, "image")
	if hasVideoOut && !hasImageOut {
		return GroupDisplayCategoryVideo
	}
	if hasImageOut && !hasVideoOut {
		return GroupDisplayCategoryImage
	}
	if isLikelyVideoModel(m.Name) || strings.Contains(strings.ToLower(strings.TrimSpace(m.Name)), "happywan") {
		return GroupDisplayCategoryVideo
	}
	if isLikelyImageModel(m.Name) {
		return GroupDisplayCategoryImage
	}
	return GroupDisplayCategoryDefault
}

func isLikelyImageModel(model string) bool {
	if isLikelyVideoModel(model) {
		return false
	}
	if isChatCompletionsImageModel(model) {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	if lower == "" {
		return false
	}
	for _, token := range []string{
		"dall-e",
		"flux",
		"seedream",
		"cogview",
		"kolors",
		"ideogram",
		"recraft",
		"qwen-image",
		"nano-banana",
		"midjourney",
		"imagen",
		"gpt-image",
		"grok-imagine-image",
		"grok-imagine",
	} {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return strings.HasPrefix(lower, "gemini-") && strings.Contains(lower, "-image")
}

func metadataHasOutputModality(meta *ModelMetadata, modality string) bool {
	if meta == nil || len(meta.OutputModalities) == 0 {
		return false
	}
	target := strings.ToLower(strings.TrimSpace(modality))
	for _, item := range meta.OutputModalities {
		if strings.ToLower(strings.TrimSpace(item)) == target {
			return true
		}
	}
	return false
}
