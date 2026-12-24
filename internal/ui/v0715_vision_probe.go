package ui

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/web-casa/divemakeup/internal/config"
)

const (
	visionProbeTimeout          = 12 * time.Second
	visionProbeMaxResponseBytes = 256 * 1024
	visionProbePrompt           = "Identify the 4 quadrant colors in exact order: top-left, top-right, bottom-left, bottom-right (e.g. top-left=red, top-right=green, bottom-left=blue, bottom-right=yellow)."
)

// VisionProbeOutcome classifies the opt-in 4-color synthetic vision test result.
type VisionProbeOutcome string

const (
	VisionProbeOK                  VisionProbeOutcome = "ok"
	VisionProbeTextOnlyUnsupported VisionProbeOutcome = "text_only_or_unsupported"
	VisionProbeUnconfigured        VisionProbeOutcome = "unconfigured"
	VisionProbeFailed              VisionProbeOutcome = "failed"
)

// VisionProbeResult contains strictly non-PII diagnostic metrics from a synthetic vision probe.
type VisionProbeResult struct {
	Outcome       VisionProbeOutcome
	LatencyMS     int64
	MatchedColors int
	HTTPStatus    int
}

// BuildSynthetic4ColorJPEG generates a pure in-memory 128x128 4-quadrant synthetic test image:
//   - top-left:     Red    #EF4444
//   - top-right:    Green  #22C55E
//   - bottom-left:  Blue   #3B82F6
//   - bottom-right: Yellow #EAB308
//
// ZERO user screen capture is ever performed.
func BuildSynthetic4ColorJPEG() ([]byte, error) {
	const size = 128
	const half = size / 2
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	red := color.RGBA{R: 0xEF, G: 0x44, B: 0x44, A: 0xFF}
	green := color.RGBA{R: 0x22, G: 0xC5, B: 0x5E, A: 0xFF}
	blue := color.RGBA{R: 0x3B, G: 0x82, B: 0xF6, A: 0xFF}
	yellow := color.RGBA{R: 0xEA, G: 0xB3, B: 0x08, A: 0xFF}
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			switch {
			case x < half && y < half:
				img.SetRGBA(x, y, red)
			case x >= half && y < half:
				img.SetRGBA(x, y, green)
			case x < half && y >= half:
				img.SetRGBA(x, y, blue)
			default:
				img.SetRGBA(x, y, yellow)
			}
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Verify4ColorVisionReply verifies that the model identified at least 3 of the 4 synthetic
// quadrant colors in their actual quadrant positions (TL=red, TR=green, BL=blue, BR=yellow)
// while rejecting text-only refusal replies ("cannot see", "cannot tell", "no image").
func Verify4ColorVisionReply(reply string) (matched int, ok bool) {
	low := strings.ToLower(reply)
	for _, neg := range []string{
		"cannot see", "can't see", "cannot tell", "can't tell",
		"unable to view", "unable to see", "no image", "text-only", "text only",
	} {
		if strings.Contains(low, neg) {
			return 0, false
		}
	}

	colors := []string{"red", "green", "blue", "yellow"}
	firstPos := [4]int{-1, -1, -1, -1}
	for i, tok := range colors {
		firstPos[i] = firstWordTokenIndex(low, tok)
	}

	// Explicit quadrant label binding check when quadrant names appear in the response.
	quadLabels := [4][]string{
		{"top-left", "top left", "upper-left", "upper left", "tl"},
		{"top-right", "top right", "upper-right", "upper right", "tr"},
		{"bottom-left", "bottom left", "lower-left", "lower left", "bl"},
		{"bottom-right", "bottom right", "lower-right", "lower right", "br"},
	}
	hasAnyQuadLabel := false
	quadMatched := 0
	for q := 0; q < 4; q++ {
		qIdx := -1
		for _, lbl := range quadLabels[q] {
			if p := firstPhraseIndex(low, lbl); p >= 0 && (qIdx < 0 || p < qIdx) {
				qIdx = p
			}
		}
		if qIdx < 0 {
			continue
		}
		hasAnyQuadLabel = true
		windowEnd := min(len(low), qIdx+48)
		seg := low[qIdx:windowEnd]
		if containsWordToken(seg, colors[q]) {
			quadMatched++
		}
	}
	if hasAnyQuadLabel {
		return quadMatched, quadMatched >= 3
	}

	// Otherwise verify positional sequence (TL -> TR -> BL -> BR) requested by visionProbePrompt:
	// longest increasing subsequence across present quadrant colors in (red, green, blue, yellow) order.
	present := 0
	bestLIS := 0
	var dp [4]int
	for i := 0; i < 4; i++ {
		if firstPos[i] < 0 {
			continue
		}
		present++
		dp[i] = 1
		for j := 0; j < i; j++ {
			if firstPos[j] >= 0 && firstPos[j] < firstPos[i] && dp[j]+1 > dp[i] {
				dp[i] = dp[j] + 1
			}
		}
		if dp[i] > bestLIS {
			bestLIS = dp[i]
		}
	}
	_ = present
	return bestLIS, bestLIS >= 3
}

func firstPhraseIndex(low, phrase string) int {
	if strings.ContainsRune(phrase, ' ') || strings.ContainsRune(phrase, '-') {
		return strings.Index(low, phrase)
	}
	return firstWordTokenIndex(low, phrase)
}

func firstWordTokenIndex(low, word string) int {
	idx := 0
	for {
		pos := strings.Index(low[idx:], word)
		if pos < 0 {
			return -1
		}
		start := idx + pos
		end := start + len(word)
		leftOK := start == 0 || !isASCIIAlnumByte(low[start-1])
		rightOK := end == len(low) || !isASCIIAlnumByte(low[end])
		if leftOK && rightOK {
			return start
		}
		idx = start + 1
	}
}

func containsWordToken(low, word string) bool {
	return firstWordTokenIndex(low, word) >= 0
}

func isASCIIAlnumByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func newVisionProbeHTTPClient() *http.Client {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   6 * time.Second,
			KeepAlive: 15 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout: 6 * time.Second,
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   visionProbeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("vision probe: redirects disallowed")
		},
	}
}

type visionProbeTarget struct {
	protocol config.CustomProtocol
	baseURL  string
	model    string
	isGemini bool
	apiKey   []byte
}

func resolveVisionProbeTarget(cfg config.Config, secrets config.SecretReader) (visionProbeTarget, bool) {
	allowLAN := cfg.Privacy.AllowLANPlaintextHTTP
	resolveKey := func(baseURL string, slot config.SecretKey, fallbacks ...config.SecretKey) ([]byte, bool) {
		if config.IsLoopbackEndpoint(baseURL) {
			tok, err := resolveLoopbackToken(cfg.LocalLLM, baseURL, secrets)
			if err != nil {
				return nil, false
			}
			return tok, true
		}
		if secrets == nil {
			if config.IsKeylessLocalEndpoint(baseURL, allowLAN) {
				return nil, true
			}
			return nil, false
		}
		k, _, err := config.ResolveSecretWithFallback(secrets, slot, fallbacks...)
		if err != nil {
			if (config.IsSecretMissing(err) || errors.Is(err, config.ErrSecretStoreUnsupported)) && config.IsKeylessLocalEndpoint(baseURL, allowLAN) {
				return nil, true
			}
			return nil, false
		}
		return k, len(bytes.TrimSpace(k)) > 0
	}

	// 1. Prefer configured Planner endpoint when enabled (matches actual execution vision path).
	if cfg.Planner.Enabled && strings.TrimSpace(cfg.Planner.BaseURL) != "" && strings.TrimSpace(cfg.Planner.Model) != "" {
		base := strings.TrimSpace(cfg.Planner.BaseURL)
		var fbs []config.SecretKey
		if fb := config.FallbackSecretKeyForPlanner(cfg.Planner); fb != "" {
			fbs = append(fbs, fb)
		}
		k, ok := resolveKey(base, config.SecretKeyPlannerAPIKey, fbs...)
		if !ok {
			return visionProbeTarget{}, false
		}
		return visionProbeTarget{
			protocol: cfg.Planner.EffectiveProtocol(),
			baseURL:  base,
			model:    strings.TrimSpace(cfg.Planner.Model),
			apiKey:   k,
		}, true
	}

	// 2. Active Custom OpenAI/Anthropic compatible endpoint.
	if cfg.Provider.Active == config.ProviderCustom && strings.TrimSpace(cfg.Provider.CustomBaseURL) != "" && strings.TrimSpace(cfg.Provider.CustomModel) != "" {
		base := strings.TrimSpace(cfg.Provider.CustomBaseURL)
		var fbs []config.SecretKey
		if fb := config.FallbackSecretKeyForCustomPrimary(cfg.Provider); fb != "" {
			fbs = append(fbs, fb)
		}
		k, ok := resolveKey(base, config.SecretKeyCustomAPIKey, fbs...)
		if !ok {
			return visionProbeTarget{}, false
		}
		return visionProbeTarget{
			protocol: cfg.Provider.EffectiveCustomProtocol(),
			baseURL:  base,
			model:    strings.TrimSpace(cfg.Provider.CustomModel),
			apiKey:   k,
		}, true
	}

	// 3. Built-in Gemini API key -> Gemini generateContent REST vision endpoint.
	if cfg.Provider.Active == config.ProviderGemini {
		const geminiBase = "https://generativelanguage.googleapis.com/v1beta"
		k, ok := resolveKey(geminiBase, config.SecretKeyGeminiAPIKey)
		if !ok {
			return visionProbeTarget{}, false
		}
		return visionProbeTarget{
			baseURL:  geminiBase,
			model:    "gemini-2.5-flash",
			isGemini: true,
			apiKey:   k,
		}, true
	}

	// 4. Built-in OpenAI API key -> OpenAI Chat Completions vision check.
	if cfg.Provider.Active == config.ProviderOpenAI {
		const openaiBase = "https://api.openai.com/v1"
		k, ok := resolveKey(openaiBase, config.SecretKeyOpenAIAPIKey)
		if !ok {
			return visionProbeTarget{}, false
		}
		return visionProbeTarget{
			protocol: config.CustomProtocolOpenAI,
			baseURL:  openaiBase,
			model:    "gpt-4o-mini",
			apiKey:   k,
		}, true
	}

	// 5. Fallback: if Planner has a configured base URL + model even if disabled, avoid silently guessing.
	return visionProbeTarget{}, false
}

// RunSyntheticVisionProbe executes an opt-in, bounded 12s read-only HTTP vision request using
// the pure in-memory 128x128 4-color synthetic JPEG (ZERO user screen capture).
func RunSyntheticVisionProbe(ctx context.Context, cfg config.Config, secrets config.SecretReader, httpClient *http.Client) VisionProbeResult {
	if ctx == nil {
		ctx = context.Background()
	}
	probeCtx, cancel := context.WithTimeout(ctx, visionProbeTimeout)
	defer cancel()

	target, ok := resolveVisionProbeTarget(cfg, secrets)
	if !ok {
		return VisionProbeResult{Outcome: VisionProbeUnconfigured}
	}
	defer config.ZeroBytes(target.apiKey)

	cleanBase, err := config.VerifyCustomHTTPEndpointWithPolicy(target.baseURL, cfg.Privacy.AllowLANPlaintextHTTP)
	if err != nil {
		return VisionProbeResult{Outcome: VisionProbeUnconfigured}
	}
	cleanBase = strings.TrimRight(cleanBase, "/")

	jpg, err := BuildSynthetic4ColorJPEG()
	if err != nil {
		return VisionProbeResult{Outcome: VisionProbeFailed}
	}
	b64 := base64.StdEncoding.EncodeToString(jpg)

	var (
		endpoint string
		bodyObj  any
	)
	switch {
	case target.isGemini:
		endpoint = fmt.Sprintf("%s/models/%s:generateContent", cleanBase, target.model)
		bodyObj = map[string]any{
			"contents": []map[string]any{
				{
					"parts": []map[string]any{
						{"text": visionProbePrompt},
						{"inline_data": map[string]string{"mime_type": "image/jpeg", "data": b64}},
					},
				},
			},
			"generationConfig": map[string]any{"maxOutputTokens": 64, "temperature": 0},
		}
	case target.protocol == config.CustomProtocolAnthropic:
		if strings.HasSuffix(cleanBase, "/messages") {
			endpoint = cleanBase
		} else {
			endpoint = cleanBase + "/messages"
		}
		bodyObj = map[string]any{
			"model":      target.model,
			"max_tokens": 64,
			"messages": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{"type": "text", "text": visionProbePrompt},
						{"type": "image", "source": map[string]string{"type": "base64", "media_type": "image/jpeg", "data": b64}},
					},
				},
			},
		}
	case target.protocol == config.CustomProtocolOpenAIResponses:
		if strings.HasSuffix(cleanBase, "/responses") {
			endpoint = cleanBase
		} else {
			endpoint = cleanBase + "/responses"
		}
		bodyObj = map[string]any{
			"model":             target.model,
			"max_output_tokens": 64,
			"input": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{"type": "input_text", "text": visionProbePrompt},
						{"type": "input_image", "image_url": "data:image/jpeg;base64," + b64},
					},
				},
			},
		}
	default:
		if strings.HasSuffix(cleanBase, "/chat/completions") {
			endpoint = cleanBase
		} else {
			endpoint = cleanBase + "/chat/completions"
		}
		bodyObj = map[string]any{
			"model":      target.model,
			"max_tokens": 64,
			"messages": []map[string]any{
				{
					"role": "user",
					"content": []map[string]any{
						{"type": "text", "text": visionProbePrompt},
						{"type": "image_url", "image_url": map[string]string{"url": "data:image/jpeg;base64," + b64}},
					},
				},
			},
		}
	}

	payload, err := json.Marshal(bodyObj)
	if err != nil {
		return VisionProbeResult{Outcome: VisionProbeFailed}
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return VisionProbeResult{Outcome: VisionProbeFailed}
	}
	req.Header.Set("Content-Type", "application/json")
	if trimmedKey := bytes.TrimSpace(target.apiKey); len(trimmedKey) > 0 {
		switch {
		case target.isGemini:
			req.Header.Set("x-goog-api-key", string(trimmedKey))
		case target.protocol == config.CustomProtocolAnthropic:
			req.Header.Set("x-api-key", string(trimmedKey))
			req.Header.Set("anthropic-version", "2023-06-01")
		default:
			req.Header.Set("Authorization", "Bearer "+string(trimmedKey))
		}
	}

	cli := httpClient
	if cli == nil {
		cli = newVisionProbeHTTPClient()
	}
	t0 := time.Now()
	resp, err := cli.Do(req)
	latMS := time.Since(t0).Milliseconds()
	if err != nil {
		return VisionProbeResult{Outcome: VisionProbeFailed, LatencyMS: latMS}
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, visionProbeMaxResponseBytes+1))
	if err != nil || len(raw) > visionProbeMaxResponseBytes {
		return VisionProbeResult{Outcome: VisionProbeFailed, LatencyMS: latMS, HTTPStatus: resp.StatusCode}
	}
	if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnsupportedMediaType || resp.StatusCode == http.StatusUnprocessableEntity {
		return VisionProbeResult{Outcome: VisionProbeTextOnlyUnsupported, LatencyMS: latMS, HTTPStatus: resp.StatusCode}
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return VisionProbeResult{Outcome: VisionProbeUnconfigured, LatencyMS: latMS, HTTPStatus: resp.StatusCode}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return VisionProbeResult{Outcome: VisionProbeFailed, LatencyMS: latMS, HTTPStatus: resp.StatusCode}
	}

	replyText := extractVisionProbeReplyText(raw)
	matched, passed := Verify4ColorVisionReply(replyText)
	if !passed {
		return VisionProbeResult{
			Outcome:       VisionProbeTextOnlyUnsupported,
			LatencyMS:     latMS,
			MatchedColors: matched,
			HTTPStatus:    resp.StatusCode,
		}
	}
	return VisionProbeResult{
		Outcome:       VisionProbeOK,
		LatencyMS:     latMS,
		MatchedColors: matched,
		HTTPStatus:    resp.StatusCode,
	}
}

func extractVisionProbeReplyText(raw []byte) string {
	var parsed struct {
		OutputText string `json:"output_text"`
		Output     []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"output"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return ""
	}
	var b strings.Builder
	if parsed.OutputText != "" {
		b.WriteString(parsed.OutputText)
		b.WriteByte(' ')
	}
	for _, outItem := range parsed.Output {
		for _, c := range outItem.Content {
			b.WriteString(c.Text)
			b.WriteByte(' ')
		}
	}
	for _, ch := range parsed.Choices {
		b.WriteString(ch.Message.Content)
		b.WriteByte(' ')
	}
	for _, c := range parsed.Content {
		b.WriteString(c.Text)
		b.WriteByte(' ')
	}
	for _, cand := range parsed.Candidates {
		for _, p := range cand.Content.Parts {
			b.WriteString(p.Text)
			b.WriteByte(' ')
		}
	}
	return strings.TrimSpace(b.String())
}

// FormatSanitizedSelfCheckSummary builds a compact, strictly allowlisted, zero-PII one-line
// diagnostic summary (zero API keys, zero URLs, zero window titles, zero free-text errors).
func FormatSanitizedSelfCheckSummary(rep SanitizedSupportReport, selfCheck *SelfCheckReport) string {
	scPart := "not_run"
	if selfCheck != nil && len(selfCheck.Rows) > 0 {
		items := make([]string, 0, len(selfCheck.Rows))
		for _, r := range selfCheck.Rows {
			id := sanitizeSupportEnum(r.ID, []string{"capture", "displays", "window", "input", "mic"}, "row")
			st := sanitizeSupportEnum(string(r.Status), []string{"ok", "warn", "neutral"}, "unknown")
			items = append(items, id+"="+st)
		}
		scPart = strings.Join(items, ",")
	}
	pause := strings.TrimSpace(rep.LastSafetyPauseReason)
	if pause == "" {
		pause = "none"
	} else {
		pauseAllow := append(slices.Clone(allowedSafetyPauseReasons), "sensitive_window_paused", "lockdown_mode")
		pause = sanitizeSupportEnum(pause, pauseAllow, "other")
	}
	ver := sanitizeSurfaceField(rep.AppVersion, 24)
	if ver == "" {
		ver = sanitizeSurfaceField(AppVersion, 24)
	}
	return fmt.Sprintf(
		"Dive Makeup v%s | %s/%s | Provider:%s | ScreenPerm:%s | MicPerm:%s | Displays:%d | SelfCheck:%s | LastSafetyPause:%s",
		ver,
		sanitizeSupportEnum(rep.GOOS, []string{"darwin", "windows", "linux"}, "unknown"),
		sanitizeSupportEnum(rep.GOARCH, []string{"arm64", "amd64"}, "unknown"),
		sanitizeSupportEnum(rep.ActiveProvider, []string{"mock", "qwen", "gemini", "openai", "doubao", "custom"}, "mock"),
		sanitizeSupportEnum(rep.ScreenPermission, []string{"granted", "denied", "not_determined", "not_required", "unknown"}, "unknown"),
		sanitizeSupportEnum(rep.MicPermission, []string{"granted", "denied", "not_determined", "not_required", "unknown"}, "unknown"),
		max(0, rep.DisplayCount),
		scPart,
		pause,
	)
}
