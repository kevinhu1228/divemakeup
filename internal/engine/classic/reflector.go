package classic

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/telemetry"
)

const (
	// CheckpointSchemaVersion is stamped on newly emitted CheckpointState values.
	// ValidateForResume accepts legacy schema versions 0 and 1 alongside 2 and rejects others.
	CheckpointSchemaVersion  = 2
	maxReflectDoneRejections = 2
	reflectMilestoneInterval = 6

	reflectAdvisoryOpenTag  = "<untrusted_reflection_advisory>"
	reflectAdvisoryCloseTag = "</untrusted_reflection_advisory>"
)

var reflectAdvisoryTagRe = regexp.MustCompile(`(?i)</?\s*untrusted_reflection_advisory\b[^>]*>`)

// EngineMetrics captures task-level prompt-cache, wire-image, reflection, and progress metrics
// without ever embedding secrets, raw screenshots, or unsanitized URLs.
type EngineMetrics struct {
	ConversationMode        string `json:"conversation_mode,omitempty"`
	ReflectMode             string `json:"reflect_mode,omitempty"`
	PromptTokens            int64  `json:"prompt_tokens,omitempty"`
	CacheKnownPromptTokens  int64  `json:"cache_known_prompt_tokens,omitempty"`
	CachedReadTokens        int64  `json:"cached_read_tokens,omitempty"`
	CacheCreationTokens     int64  `json:"cache_creation_tokens,omitempty"`
	OutputTokens            int64  `json:"output_tokens,omitempty"`
	CacheUsageKnown         bool   `json:"cache_usage_known,omitempty"`
	CacheCallsKnown         int    `json:"cache_calls_known,omitempty"`
	CacheCallsTotal         int    `json:"cache_calls_total,omitempty"`
	TotalImageBytesSent     int64  `json:"total_image_bytes_sent,omitempty"`
	UniqueImagesSent        int    `json:"unique_images_sent,omitempty"`
	PrefixCompactions       int    `json:"prefix_compactions,omitempty"`
	ReflectorCalls          int    `json:"reflector_calls,omitempty"`
	ReflectorDoneRejections int    `json:"reflector_done_rejections,omitempty"`
	ReflectorTimeouts       int    `json:"reflector_timeouts,omitempty"`
	ReflectorErrors         int    `json:"reflector_errors,omitempty"`
	VerifiedMutatingSteps   int    `json:"verified_mutating_steps,omitempty"`
	PrefixEpoch             uint64 `json:"prefix_epoch,omitempty"`
}

func normalizeConversationMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", config.PlannerConversationPrefixCache:
		return config.PlannerConversationPrefixCache
	case config.PlannerConversationSingleTurn:
		return config.PlannerConversationSingleTurn
	default:
		return config.PlannerConversationSingleTurn
	}
}

func normalizeReflectMode(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", config.PlannerReflectSmart:
		return config.PlannerReflectSmart
	case config.PlannerReflectAlways:
		return config.PlannerReflectAlways
	case config.PlannerReflectOff:
		return config.PlannerReflectOff
	default:
		return config.PlannerReflectOff
	}
}

func stripReflectAdvisoryTags(s string) string {
	for {
		next := reflectAdvisoryTagRe.ReplaceAllString(s, "")
		if next == s {
			return next
		}
		s = next
	}
}

func formatReflectionAdvisory(dec ReflectDecision, trigger string) string {
	trig := sanitizePlannerText(stripReflectAdvisoryTags(trigger))
	diag := sanitizeReflectField(stripReflectAdvisoryTags(dec.FailureDiagnosis))
	plan := sanitizeReflectField(stripReflectAdvisoryTags(dec.NextActionPlan))
	var b strings.Builder
	b.WriteString(reflectAdvisoryOpenTag)
	b.WriteByte('\n')
	if trig != "" {
		fmt.Fprintf(&b, "Trigger: %s\n", trig)
	}
	fmt.Fprintf(&b, "goal_satisfied=%t should_continue=%t verified_progress=%t\n", dec.GoalSatisfied, dec.ShouldContinue, dec.VerifiedProgress)
	if diag != "" {
		fmt.Fprintf(&b, "Diagnosis: %s\n", diag)
	}
	if plan != "" {
		fmt.Fprintf(&b, "Next Action Plan: %s\n", plan)
	}
	b.WriteString(reflectAdvisoryCloseTag)
	return b.String()
}

func buildGoalAnchorText(taskID, prompt, language string) string {
	cleanPrompt := strings.ToValidUTF8(strings.TrimSpace(prompt), "")
	cleanPrompt = milestoneURLRe.ReplaceAllStringFunc(cleanPrompt, sanitizeMilestoneURL)
	cleanPrompt = telemetry.RedactString(cleanPrompt)
	var b strings.Builder
	fmt.Fprintf(&b, "Task ID: %s\nGoal: %s\n", strings.TrimSpace(taskID), cleanPrompt)
	if langInstr := FormatOutputLanguageInstruction(language); langInstr != "" {
		b.WriteString(langInstr)
	}
	b.WriteString("This pinned anchor holds the initial task goal for prompt-cache stability. Any later [User Goal Update vK] turn supersedes this goal while preserving verified prior progress.")
	return b.String()
}

func stableSkillID(guidance string) string {
	norm := strings.Join(strings.Fields(strings.TrimSpace(guidance)), " ")
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:8])
}

func extractAnthropicFirstToolUse(blocks []map[string]any) (id, name string) {
	for _, blk := range blocks {
		if typ, _ := blk["type"].(string); typ == "tool_use" {
			tid, _ := blk["id"].(string)
			tname, _ := blk["name"].(string)
			return strings.TrimSpace(tid), strings.TrimSpace(tname)
		}
	}
	return "", ""
}

func extractAnthropicFirstToolUseRaw(blocks []json.RawMessage) (id, name string) {
	for _, raw := range blocks {
		var peek struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &peek); err == nil && peek.Type == "tool_use" {
			return strings.TrimSpace(peek.ID), strings.TrimSpace(peek.Name)
		}
	}
	return "", ""
}

func redactAnthropicBlocksForSensitiveTarget(rawBlocks []json.RawMessage, fallbackExtra json.RawMessage) (outRaw []json.RawMessage, toolID, toolName string) {
	candidates := rawBlocks
	if len(candidates) == 0 && len(fallbackExtra) > 0 {
		var parsed []json.RawMessage
		if err := json.Unmarshal(fallbackExtra, &parsed); err == nil {
			candidates = parsed
		}
	}
	for _, raw := range candidates {
		var peek struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(raw, &peek); err != nil || peek.Type != "tool_use" {
			continue
		}
		redactedBlk := map[string]any{
			"type":  "tool_use",
			"id":    strings.TrimSpace(peek.ID),
			"name":  strings.TrimSpace(peek.Name),
			"input": map[string]string{"redacted": "sensitive_target"},
		}
		enc, err := json.Marshal(redactedBlk)
		if err != nil {
			continue
		}
		outRaw = append(outRaw, json.RawMessage(enc))
		if toolID == "" {
			toolID = strings.TrimSpace(peek.ID)
			toolName = strings.TrimSpace(peek.Name)
		}
	}
	return outRaw, toolID, toolName
}

func marshalDecisionReplayJSON(dec PlanDecision) string {
	wire := struct {
		Done            bool            `json:"done"`
		Summary         string          `json:"summary,omitempty"`
		Thought         string          `json:"thought,omitempty"`
		ClarifyQuestion string          `json:"clarify_question,omitempty"`
		InspectROI      *InspectROIWire `json:"inspect_roi,omitempty"`
		Action          *domain.Action  `json:"action,omitempty"`
		Actions         []domain.Action `json:"actions,omitempty"`
	}{
		Done:            dec.Done,
		Summary:         sanitizePlannerText(dec.Summary),
		Thought:         sanitizePlannerText(dec.Thought),
		ClarifyQuestion: sanitizePlannerText(dec.ClarifyQuestion),
	}
	if dec.InspectROI != nil {
		wire.InspectROI = &InspectROIWire{
			X:      dec.InspectROI.X,
			Y:      dec.InspectROI.Y,
			Width:  dec.InspectROI.Width,
			Height: dec.InspectROI.Height,
		}
	}
	if len(dec.Actions) > 0 {
		wire.Actions = dec.Actions
	} else if dec.Action != nil {
		wire.Action = dec.Action
	}
	raw, err := json.Marshal(wire)
	if err != nil {
		return sanitizePlannerText(dec.Summary)
	}
	return string(raw)
}

func buildAssistantProtocolPayload(target PlannerTargetKey, dec PlanDecision, meta PrefixCallMeta) *ProtocolPayload {
	nt := normalizePlannerTargetKey(target)
	if nt.IsZero() {
		return nil
	}
	pp := &ProtocolPayload{
		Target: nt,
	}
	if len(dec.ExtraContent) > 0 {
		pp.ExtraContent = append(json.RawMessage(nil), dec.ExtraContent...)
	}
	if isAnthropicProtocol(nt.Protocol) {
		if len(meta.AnthropicBlocksRaw) > 0 {
			pp.AnthropicBlocksRaw = cloneRawMessageSlice(meta.AnthropicBlocksRaw)
			pp.ToolUseID, pp.ToolName = extractAnthropicFirstToolUseRaw(pp.AnthropicBlocksRaw)
			return pp
		}
		if len(dec.ExtraContent) > 0 {
			var rawBlocks []json.RawMessage
			if err := json.Unmarshal(dec.ExtraContent, &rawBlocks); err == nil && len(rawBlocks) > 0 {
				pp.AnthropicBlocksRaw = rawBlocks
				pp.ToolUseID, pp.ToolName = extractAnthropicFirstToolUseRaw(rawBlocks)
				return pp
			}
			var blocks []map[string]any
			if err := json.Unmarshal(dec.ExtraContent, &blocks); err == nil && len(blocks) > 0 {
				pp.AnthropicBlocks = blocks
				pp.ToolUseID, pp.ToolName = extractAnthropicFirstToolUse(blocks)
			}
		}
		return pp
	}
	if meta.RawAssistantText != "" {
		pp.RawAssistantText = meta.RawAssistantText
	} else {
		pp.RawAssistantText = marshalDecisionReplayJSON(dec)
	}
	return pp
}

func isVerifiedOSMutatingStep(kind domain.ActionKind, outcome string, verified bool) bool {
	if !verified {
		return false
	}
	if outcome != "verified" && outcome != "submitted" {
		return false
	}
	switch kind {
	case "", domain.ActionWait, domain.ActionKind("inspect"):
		return false
	default:
		return true
	}
}

func buildResumeColdStartTurns(cp CheckpointState, language string) []PrefixTurn {
	var turns []PrefixTurn
	turns = append(turns, PrefixTurn{
		Role:        PrefixRoleUser,
		Kind:        TurnKindGoalAnchor,
		GoalVersion: 1,
		Pinned:      true,
		Text:        buildGoalAnchorText(cp.TaskID, cp.Prompt, language),
	})
	if len(cp.Transcript) > 0 {
		lines := make([]string, 0, len(cp.Transcript))
		for _, st := range cp.Transcript {
			sum := truncateRunesEllipsis(sanitizeMilestoneSummaryText(st.Summary), 140)
			lines = append(lines, formatOutcomeSummaryLine(st.Seq, st.Outcome, st.Verified, sum))
		}
		if summary := wrapHistorySummary(lines); summary != "" {
			turns = append(turns, PrefixTurn{
				Role:        PrefixRoleUser,
				Kind:        TurnKindCompactedSummary,
				GoalVersion: 1,
				Text:        summary,
			})
		}
	}
	return turns
}

func recordPrefixCallMeta(m *EngineMetrics, meta PrefixCallMeta) {
	if m == nil {
		return
	}
	m.PromptTokens += max(meta.PromptTokens, 0)
	m.CachedReadTokens += max(meta.CachedReadTokens, 0)
	m.CacheCreationTokens += max(meta.CacheCreationTokens, 0)
	m.OutputTokens += max(meta.OutputTokens, 0)
	m.CacheCallsTotal++
	if meta.CacheUsageKnown {
		m.CacheUsageKnown = true
		m.CacheCallsKnown++
		if meta.CacheKnownPromptTokens > 0 {
			m.CacheKnownPromptTokens += meta.CacheKnownPromptTokens
		} else {
			m.CacheKnownPromptTokens += max(meta.PromptTokens, 0)
		}
	}
	m.TotalImageBytesSent += max(meta.WireImageBytes, 0)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := sanitizePlannerText(v); s != "" {
			return s
		}
	}
	return ""
}
