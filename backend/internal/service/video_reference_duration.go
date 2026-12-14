package service

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	VideoModeTextToVideo           = "text-to-video"
	VideoModeImageToVideo          = "image-to-video"
	VideoModeFirstLastFrameToVideo = "first-last-frame-to-video"
	VideoModeReferenceToVideo      = "reference-to-video"

	refVideoProbeHeadBytes     = 256 << 10 // 256 KiB
	refVideoProbeTailBytes     = 512 << 10 // 512 KiB
	refVideoProbeFallbackBytes = 4 << 20   // 4 MiB cap when origin ignores Range
	refVideoProbeTimeout       = 10 * time.Second
)

var (
	arkFlagResolutionRE = regexp.MustCompile(`(?i)(?:^|\s)--(?:rs|resolution)\s+([a-z0-9_-]+)`)
	arkFlagDurationRE   = regexp.MustCompile(`(?i)(?:^|\s)--(?:dur|duration)\s+(\d+)`)
)

// NormalizeVideoMode canonicalizes supported video generation mode strings.
func NormalizeVideoMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "text-to-video", "t2v", "text2video":
		return VideoModeTextToVideo
	case "image-to-video", "i2v", "image2video":
		return VideoModeImageToVideo
	case "first-last-frame-to-video", "first_last_frame", "flf2v":
		return VideoModeFirstLastFrameToVideo
	case "reference-to-video", "r2v", "ref2video":
		return VideoModeReferenceToVideo
	default:
		return ""
	}
}

// InferVideoMode determines the billing/generation mode from explicit mode and actual media inputs.
// Anti-arbitrage: an explicit "text-to-video" mode never overrides actual media inputs.
func InferVideoMode(explicitMode string, imageCount int, hasFirstLastFrame bool, hasReferenceImageRole bool, videoCount int, audioCount int) string {
	hasMedia := imageCount > 0 || videoCount > 0 || audioCount > 0
	inferred := VideoModeTextToVideo
	switch {
	case videoCount > 0 || audioCount > 0 || hasReferenceImageRole || imageCount > 2:
		inferred = VideoModeReferenceToVideo
	case hasFirstLastFrame || imageCount == 2:
		inferred = VideoModeFirstLastFrameToVideo
	case imageCount == 1:
		inferred = VideoModeImageToVideo
	}
	norm := NormalizeVideoMode(explicitMode)
	if norm == "" {
		return inferred
	}
	if hasMedia && norm == VideoModeTextToVideo {
		return inferred
	}
	return norm
}

// InferVideoResolutionFromSize maps pixel size strings (e.g. "1920x1080", "720x1280", "854x480")
// or resolution tokens onto canonical billing tiers ("480p", "720p", "1080p").
func InferVideoResolutionFromSize(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	if tier, ok := LookupVideoBillingResolution(s); ok {
		return tier
	}
	sep := "x"
	if strings.Contains(s, "*") {
		sep = "*"
	} else if strings.Contains(s, "×") {
		sep = "×"
	}
	parts := strings.Split(s, sep)
	if len(parts) != 2 {
		return ""
	}
	w, errW := strconv.Atoi(strings.TrimSpace(parts[0]))
	h, errH := strconv.Atoi(strings.TrimSpace(parts[1]))
	if errW != nil || errH != nil || w <= 0 || h <= 0 {
		return ""
	}
	minDim, maxDim := w, h
	if minDim > maxDim {
		minDim, maxDim = maxDim, minDim
	}
	switch {
	case minDim >= 960 || maxDim >= 1600:
		return VideoBillingResolution1080P
	case minDim >= 640 || maxDim >= 1000:
		return VideoBillingResolution720P
	default:
		return VideoBillingResolution480P
	}
}

// extractArkPromptFlags extracts trailing Ark CLI flags (--rs / --dur) from prompt text.
func extractArkPromptFlags(text string) (resolution string, duration int) {
	if strings.TrimSpace(text) == "" {
		return "", 0
	}
	if m := arkFlagResolutionRE.FindStringSubmatch(text); len(m) == 2 {
		if tier, ok := LookupVideoBillingResolution(m[1]); ok {
			resolution = tier
		}
	}
	if m := arkFlagDurationRE.FindStringSubmatch(text); len(m) == 2 {
		if d, err := strconv.Atoi(m[1]); err == nil && d > 0 && d <= SeedanceVideoBillingMaxDurationSeconds {
			duration = d
		}
	}
	return resolution, duration
}

// ceilReferenceVideoSeconds rounds a positive duration up to the nearest integer second
// matching upstream billing semantics (with tiny epsilon to avoid float representation drift).
func ceilReferenceVideoSeconds(seconds float64) int {
	if seconds <= 0 || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return 0
	}
	adjusted := seconds - 1e-6
	if adjusted <= 0 {
		return 1
	}
	return int(math.Ceil(adjusted))
}

// ParseVideoContainerDurationSeconds parses the media duration in seconds from MP4/MOV (ISO BMFF)
// or WebM/Matroska (EBML) bytes. Works for complete files, head prefixes, and tail slices.
func ParseVideoContainerDurationSeconds(data []byte) (float64, bool) {
	if len(data) < 16 {
		return 0, false
	}
	if dur, ok := parseMP4DurationSeconds(data); ok {
		return dur, true
	}
	if dur, ok := parseEBMLDurationSeconds(data); ok {
		return dur, true
	}
	return 0, false
}

func parseMP4DurationSeconds(data []byte) (float64, bool) {
	// 1. Structured top-level box walk when data begins at a valid box boundary.
	if dur, ok := walkMP4BoxesForMoov(data, 0, len(data)); ok {
		return dur, true
	}
	// 2. Fallback scan for mvhd atom inside a tail chunk (e.g. non-faststart MP4 Range tail).
	search := data
	offset := 0
	for len(search) >= 28 {
		idx := bytes.Index(search, []byte("mvhd"))
		if idx < 4 {
			if idx < 0 {
				break
			}
			search = search[idx+4:]
			offset += idx + 4
			continue
		}
		boxStart := offset + idx - 4
		boxSize := int(binary.BigEndian.Uint32(data[boxStart : boxStart+4]))
		if boxSize >= 100 && boxSize <= 256 && boxStart+boxSize <= len(data) {
			if dur, ok := parseMVHDPayload(data[boxStart+8 : boxStart+boxSize]); ok {
				return dur, true
			}
		}
		advance := idx + 4
		search = search[advance:]
		offset += advance
	}
	return 0, false
}

func walkMP4BoxesForMoov(data []byte, start, end int) (float64, bool) {
	pos := start
	for pos+8 <= end {
		size32 := binary.BigEndian.Uint32(data[pos : pos+4])
		boxType := string(data[pos+4 : pos+8])
		headerLen := 8
		var boxSize int64
		switch size32 {
		case 0:
			boxSize = int64(end - pos)
		case 1:
			if pos+16 > end {
				return 0, false
			}
			boxSize = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
			headerLen = 16
		default:
			boxSize = int64(size32)
		}
		if boxSize < int64(headerLen) {
			return 0, false
		}
		if boxType == "moov" {
			moovEnd := end
			if int64(pos)+boxSize < int64(end) {
				moovEnd = pos + int(boxSize)
			}
			if dur, ok := walkMoovForMVHD(data, pos+headerLen, moovEnd); ok {
				return dur, true
			}
		}
		next := int64(pos) + boxSize
		if next > int64(end) || next <= int64(pos) {
			return 0, false
		}
		pos = int(next)
	}
	return 0, false
}

func walkMoovForMVHD(data []byte, start, end int) (float64, bool) {
	pos := start
	for pos+8 <= end {
		size32 := binary.BigEndian.Uint32(data[pos : pos+4])
		boxType := string(data[pos+4 : pos+8])
		headerLen := 8
		var boxSize int64
		switch size32 {
		case 0:
			boxSize = int64(end - pos)
		case 1:
			if pos+16 > end {
				return 0, false
			}
			boxSize = int64(binary.BigEndian.Uint64(data[pos+8 : pos+16]))
			headerLen = 16
		default:
			boxSize = int64(size32)
		}
		if boxSize < int64(headerLen) || int64(pos)+boxSize > int64(end) {
			return 0, false
		}
		if boxType == "mvhd" {
			return parseMVHDPayload(data[pos+headerLen : pos+int(boxSize)])
		}
		pos += int(boxSize)
	}
	return 0, false
}

func parseMVHDPayload(payload []byte) (float64, bool) {
	if len(payload) < 20 {
		return 0, false
	}
	version := payload[0]
	// FullBox flags are 3 bytes (normally 0).
	if payload[1] != 0 || payload[2] != 0 || payload[3] != 0 {
		return 0, false
	}
	switch version {
	case 0:
		if len(payload) < 20 {
			return 0, false
		}
		timescale := binary.BigEndian.Uint32(payload[12:16])
		duration := binary.BigEndian.Uint32(payload[16:20])
		if timescale == 0 || duration == 0 {
			return 0, false
		}
		sec := float64(duration) / float64(timescale)
		if sec <= 0 || sec > 86400 {
			return 0, false
		}
		return sec, true
	case 1:
		if len(payload) < 32 {
			return 0, false
		}
		timescale := binary.BigEndian.Uint32(payload[20:24])
		duration := binary.BigEndian.Uint64(payload[24:32])
		if timescale == 0 || duration == 0 {
			return 0, false
		}
		sec := float64(duration) / float64(timescale)
		if sec <= 0 || sec > 86400 {
			return 0, false
		}
		return sec, true
	default:
		return 0, false
	}
}

// parseEBMLDurationSeconds extracts Segment -> Info -> TimestampScale & Duration from WebM/MKV.
func parseEBMLDurationSeconds(data []byte) (float64, bool) {
	if len(data) < 4 || data[0] != 0x1A || data[1] != 0x45 || data[2] != 0xDF || data[3] != 0xA3 {
		return 0, false
	}
	// Locate Info element ID (0x15 0x49 0xA9 0x66) in the header region.
	infoIdx := bytes.Index(data, []byte{0x15, 0x49, 0xA9, 0x66})
	if infoIdx < 0 || infoIdx+5 >= len(data) {
		return 0, false
	}
	infoSize, sizeLen, ok := readEBMLVint(data[infoIdx+4:])
	if !ok {
		return 0, false
	}
	bodyStart := infoIdx + 4 + sizeLen
	bodyEnd := len(data)
	if infoSize > 0 && bodyStart+int(infoSize) < bodyEnd {
		bodyEnd = bodyStart + int(infoSize)
	}
	timestampScale := uint64(1000000) // EBML default: 1ms in nanoseconds
	var durationVal float64
	hasDuration := false

	pos := bodyStart
	for pos < bodyEnd {
		elemID, idLen, okID := readEBMLElementID(data[pos:bodyEnd])
		if !okID {
			break
		}
		pos += idLen
		elemSize, szLen, okSz := readEBMLVint(data[pos:bodyEnd])
		if !okSz || pos+szLen+int(elemSize) > bodyEnd {
			break
		}
		pos += szLen
		elemData := data[pos : pos+int(elemSize)]
		pos += int(elemSize)
		switch elemID {
		case 0x2AD7B1: // TimestampScale
			var v uint64
			for _, b := range elemData {
				v = (v << 8) | uint64(b)
			}
			if v > 0 {
				timestampScale = v
			}
		case 0x4489: // Duration
			switch len(elemData) {
			case 4:
				durationVal = float64(math.Float32frombits(binary.BigEndian.Uint32(elemData)))
				hasDuration = true
			case 8:
				durationVal = math.Float64frombits(binary.BigEndian.Uint64(elemData))
				hasDuration = true
			}
		}
	}
	if !hasDuration || durationVal <= 0 || math.IsNaN(durationVal) || math.IsInf(durationVal, 0) {
		return 0, false
	}
	sec := (durationVal * float64(timestampScale)) / 1e9
	if sec <= 0 || sec > 86400 {
		return 0, false
	}
	return sec, true
}

func readEBMLElementID(b []byte) (uint64, int, bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	first := b[0]
	length := 1
	mask := byte(0x80)
	for mask > 0 && (first&mask) == 0 {
		mask >>= 1
		length++
	}
	if length > 4 || length > len(b) {
		return 0, 0, false
	}
	var id uint64
	for i := 0; i < length; i++ {
		id = (id << 8) | uint64(b[i])
	}
	return id, length, true
}

func readEBMLVint(b []byte) (uint64, int, bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	first := b[0]
	length := 1
	mask := byte(0x80)
	for mask > 0 && (first&mask) == 0 {
		mask >>= 1
		length++
	}
	if length > 8 || length > len(b) {
		return 0, 0, false
	}
	val := uint64(first & (mask - 1))
	for i := 1; i < length; i++ {
		val = (val << 8) | uint64(b[i])
	}
	return val, length, true
}

func parseContentRangeTotal(header string) int64 {
	// Format: "bytes 0-262143/1234567"
	slash := strings.LastIndex(header, "/")
	if slash < 0 || slash+1 >= len(header) {
		return 0
	}
	totalStr := strings.TrimSpace(header[slash+1:])
	if totalStr == "*" {
		return 0
	}
	n, err := strconv.ParseInt(totalStr, 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// ProbeReferenceVideoDurationSeconds computes the summed ceil(duration_seconds) across all
// multipart video blobs and public HTTP(S) reference video URLs using SSRF-guarded Range reads.
func (s *OpenAIGatewayService) ProbeReferenceVideoDurationSeconds(
	ctx context.Context,
	account *Account,
	urls []string,
	blobs [][]byte,
) (int, error) {
	totalSeconds := 0
	for i, blob := range blobs {
		dur, ok := ParseVideoContainerDurationSeconds(blob)
		if !ok {
			return 0, fmt.Errorf("unable to determine duration of uploaded reference video #%d for billing", i+1)
		}
		totalSeconds += ceilReferenceVideoSeconds(dur)
	}
	for i, rawURL := range urls {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			continue
		}
		if !strings.HasPrefix(strings.ToLower(trimmed), "http://") && !strings.HasPrefix(strings.ToLower(trimmed), "https://") {
			return 0, fmt.Errorf("reference video #%d must be an accessible http(s) URL or uploaded file for duration billing", i+1)
		}
		dur, err := s.probeReferenceVideoURLDuration(ctx, account, trimmed)
		if err != nil {
			return 0, fmt.Errorf("unable to determine duration of reference video #%d for billing: %w", i+1, err)
		}
		totalSeconds += ceilReferenceVideoSeconds(dur)
	}
	return totalSeconds, nil
}

func (s *OpenAIGatewayService) probeReferenceVideoURLDuration(ctx context.Context, account *Account, rawURL string) (float64, error) {
	if s == nil || s.httpUpstream == nil {
		return 0, fmt.Errorf("upstream HTTP client unavailable")
	}
	probeCtx, cancel := context.WithTimeout(ctx, refVideoProbeTimeout)
	defer cancel()
	probeCtx = WithHTTPUpstreamRedirectsAllowed(WithHTTPUpstreamPublicHostsOnly(probeCtx))
	if account != nil {
		probeCtx = WithSelfOperatedAccountOutboundGuard(probeCtx, account)
	}
	proxy := ""
	accountID := int64(0)
	concurrency := 0
	if account != nil {
		accountID = account.ID
		concurrency = account.Concurrency
		if account.ProxyID != nil && account.Proxy != nil {
			proxy = account.Proxy.URL()
		}
	}

	fetchRange := func(rangeHeader string, maxBytes int64) ([]byte, int, http.Header, error) {
		req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, 0, nil, err
		}
		if rangeHeader != "" {
			req.Header.Set("Range", rangeHeader)
		}
		resp, err := s.httpUpstream.Do(req, proxy, accountID, concurrency)
		if err != nil {
			return nil, 0, nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode >= 300 {
			return nil, resp.StatusCode, resp.Header, fmt.Errorf("status %d", resp.StatusCode)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
		if readErr != nil {
			return nil, resp.StatusCode, resp.Header, readErr
		}
		return data, resp.StatusCode, resp.Header, nil
	}

	// 1. Fetch head chunk (covers faststart MP4/MOV and all WebM/MKV).
	headData, status, headers, err := fetchRange(fmt.Sprintf("bytes=0-%d", refVideoProbeHeadBytes-1), refVideoProbeFallbackBytes)
	if err != nil {
		return 0, err
	}
	if dur, ok := ParseVideoContainerDurationSeconds(headData); ok {
		return dur, nil
	}

	// 2. If partial content was returned, fetch tail chunk for non-faststart MP4/MOV (moov at EOF).
	if status == http.StatusPartialContent {
		totalLen := parseContentRangeTotal(headers.Get("Content-Range"))
		var tailRange string
		if totalLen > int64(len(headData)) {
			start := totalLen - refVideoProbeTailBytes
			if start < 0 {
				start = 0
			}
			tailRange = fmt.Sprintf("bytes=%d-%d", start, totalLen-1)
		} else {
			tailRange = fmt.Sprintf("bytes=-%d", refVideoProbeTailBytes)
		}
		tailData, _, _, tailErr := fetchRange(tailRange, refVideoProbeTailBytes)
		if tailErr == nil {
			if dur, ok := ParseVideoContainerDurationSeconds(tailData); ok {
				return dur, nil
			}
		}
	}

	return 0, fmt.Errorf("video duration metadata (moov/EBML) not found")
}
