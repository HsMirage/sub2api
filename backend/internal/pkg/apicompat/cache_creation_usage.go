package apicompat

import (
	"bytes"
	"math"

	"github.com/tidwall/gjson"
)

// CacheCreationTokensFromUsage returns the cache-creation aggregate and whether
// any field carrying it was present, so callers can tell an authoritative zero
// from a missing value. Nested OpenAI details win as soon as one exists; the
// flat compatibility aliases keep their original rule of "first positive
// value", because relays may send a zero alias next to the populated one.
func CacheCreationTokensFromUsage(value gjson.Result) (int, bool) {
	return CacheCreationTokensFromUsageWithPreference(value, false)
}

// CacheCreationTokensFromUsageWithPreference extracts the cache-creation token
// aggregate like CacheCreationTokensFromUsage, preferring prompt_tokens_details
// over leaked input_tokens_details when preferChatFields is true.
func CacheCreationTokensFromUsageWithPreference(value gjson.Result, preferChatFields bool) (int, bool) {
	var detailFields [4]string
	if preferChatFields {
		detailFields = [4]string{
			"prompt_tokens_details.cache_write_tokens",
			"prompt_tokens_details.cache_creation_tokens",
			"input_tokens_details.cache_write_tokens",
			"input_tokens_details.cache_creation_tokens",
		}
	} else {
		detailFields = [4]string{
			"input_tokens_details.cache_write_tokens",
			"prompt_tokens_details.cache_write_tokens",
			"input_tokens_details.cache_creation_tokens",
			"prompt_tokens_details.cache_creation_tokens",
		}
	}
	for _, field := range detailFields {
		if result := value.Get(field); result.Exists() {
			return max(int(result.Int()), 0), true
		}
	}
	present := false
	for _, field := range []string{
		"cache_write_tokens",
		"cache_creation_input_tokens",
		"cache_write_input_tokens",
		"cache_creation_tokens",
	} {
		result := value.Get(field)
		if !result.Exists() {
			continue
		}
		present = true
		if tokens := int(result.Int()); tokens > 0 {
			return tokens, true
		}
	}
	return 0, present
}

// CacheCreationBucketsFromUsage reads one 5m/1h split, preserving absent
// versus explicit-zero fields for streaming corrections. The aggregate is
// accounted for separately, even when the upstream reports multiple formats.
func CacheCreationBucketsFromUsage(usage gjson.Result, preferChatFields bool) (gjson.Result, gjson.Result) {
	if cc := usage.Get("cache_creation"); cc.IsObject() {
		return cc.Get("ephemeral_5m_input_tokens"), cc.Get("ephemeral_1h_input_tokens")
	}

	// Bailian uses different names for Chat Completions and Responses. Keep
	// both counts from the same protocol, including when a relay mixes fields.
	chat := usage.Get("prompt_tokens_details.cache_creation")
	resp := usage.Get("input_tokens_details.cache_write_tokens_details")
	var five, hour gjson.Result
	if chat.IsObject() && (preferChatFields || !resp.IsObject()) {
		five, hour = chat.Get("ephemeral_5m_input_tokens"), chat.Get("ephemeral_1h_input_tokens")
	} else if resp.IsObject() {
		five, hour = resp.Get("ttl_5m_tokens"), resp.Get("ttl_1h_tokens")
	}
	for _, field := range [...]gjson.Result{five, hour} {
		if field.Exists() && (field.Type != gjson.Number || field.Int() < 0 || float64(field.Int()) != field.Float()) {
			return gjson.Result{}, gjson.Result{}
		}
	}
	return five, hour
}

// The typed Responses bridge also feeds billing on converted streams.
func nestedResponsesCacheCreation(data []byte) *AnthropicCacheCreation {
	if !bytes.Contains(data, []byte(`"cache_write_tokens_details"`)) {
		return nil
	}
	five, hour := CacheCreationBucketsFromUsage(gjson.ParseBytes(data), false)
	if !five.Exists() && !hour.Exists() {
		return nil
	}
	cc := &AnthropicCacheCreation{}
	if five.Exists() {
		n := int(five.Int())
		cc.Ephemeral5mInputTokens = &n
	}
	if hour.Exists() {
		n := int(hour.Int())
		cc.Ephemeral1hInputTokens = &n
	}
	return cc
}

// CapCacheCreationBreakdown keeps TTL details from billing more tokens than a
// positive aggregate: details that exceed it are scaled down proportionally.
// Details that add up to less than the aggregate are returned unchanged, and
// callers without an aggregate keep their details. This is the long-standing
// rule of the Anthropic billing path and must not change with OpenAI work.
func CapCacheCreationBreakdown(aggregate, fiveMinute, oneHour int) (int, int) {
	fiveMinute, oneHour = max(fiveMinute, 0), max(oneHour, 0)
	if aggregate <= 0 || (fiveMinute <= aggregate && oneHour <= aggregate-fiveMinute) {
		return fiveMinute, oneHour
	}

	detailTotal := float64(fiveMinute) + float64(oneHour)
	normalized5m := math.Round(float64(aggregate) * float64(fiveMinute) / detailTotal)
	if normalized5m >= float64(aggregate) {
		fiveMinute = aggregate
	} else {
		fiveMinute = int(normalized5m)
	}
	return fiveMinute, aggregate - fiveMinute
}

// NormalizeCacheCreationBreakdown is the OpenAI gateway rule: cap the details
// like CapCacheCreationBreakdown, then count whatever the upstream left
// unclassified as 5m. Those paths billed the whole aggregate at the 5m price
// before the split was carried through, so a partial split must not make the
// remainder free. Absent details stay absent (0, 0). Callers discard the
// details themselves when their authoritative aggregate is <= 0.
func NormalizeCacheCreationBreakdown(aggregate, fiveMinute, oneHour int) (int, int) {
	fiveMinute, oneHour = CapCacheCreationBreakdown(aggregate, fiveMinute, oneHour)
	if aggregate > 0 && (fiveMinute > 0 || oneHour > 0) && fiveMinute+oneHour < aggregate {
		fiveMinute = aggregate - oneHour
	}
	return fiveMinute, oneHour
}
