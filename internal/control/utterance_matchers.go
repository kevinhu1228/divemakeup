package control

import (
	"strings"
	"unicode/utf8"
)

// UtteranceSpatialHint identifies a spoken directional qualifier ("left", "right", "top", "bottom").
type UtteranceSpatialHint string

const (
	UtteranceSpatialNone   UtteranceSpatialHint = ""
	UtteranceSpatialLeft   UtteranceSpatialHint = "left"
	UtteranceSpatialRight  UtteranceSpatialHint = "right"
	UtteranceSpatialTop    UtteranceSpatialHint = "top"
	UtteranceSpatialBottom UtteranceSpatialHint = "bottom"
)

var canonicalUndoPhrases = map[string]struct{}{
	// EN
	"undo":             {},
	"undo that":        {},
	"undo it":          {},
	"undo last":        {},
	"undo last action": {},
	"undo last step":   {},
	// ZH-CN
	"撤销":      {},
	"撤回":      {},
	"撤消":      {},
	"撤销上一步":   {},
	"撤回上一步":   {},
	"撤消上一步":   {},
	"撤销刚才那步":  {},
	"撤消刚才那步":  {},
	"撤销刚才的操作": {},
	// ZH-TW
	"復原":    {},
	"復原上一步": {},
	"撤銷上一步": {},
	// JA
	"元に戻す":       {},
	"直前の操作を元に戻す": {},
	// DE
	"rückgängig":        {},
	"rückgängig machen": {},
	// KO
	"실행 취소":    {},
	"방금 작업 취소": {},
	// ES
	"deshacer":     {},
	"deshacer eso": {},
	// FR
	"annuler":                    {},
	"annuler la dernière action": {},
}

var unpunctuatedInterrogativePhrases = map[string]struct{}{
	"继续吗":   {},
	"要继续吗":  {},
	"能继续吗":  {},
	"可以继续吗": {},
	"可以吗":   {},
	"行吗":    {},
	"好吗":    {},
	"好了吗":   {},
	"对吗":    {},
	"是吗":    {},
	"确认吗":   {},
	"确定吗":   {},
	"删除吗":   {},
	"继续吧吗":  {},
	"恢復嗎":   {},
	"繼續嗎":   {},
	"要繼續嗎":  {},
	"可以繼續嗎": {},
	"可以嗎":   {},
	"是嗎":    {},
	"確認嗎":   {},
	"続けますか": {},
	"いいですか": {},
	"계속할까요": {},
	"괜찮을까요": {},
}

var punctuatedInterrogativeStems = map[string]struct{}{
	"continue":           {},
	"resume":             {},
	"ok":                 {},
	"okay":               {},
	"go on":              {},
	"proceed":            {},
	"ready":              {},
	"next":               {},
	"shall we":           {},
	"should i continue":  {},
	"can you continue":   {},
	"can we continue":    {},
	"should we continue": {},
	"is that ok":         {},
	"is it ok":           {},
	"do we continue":     {},
	"are you sure":       {},
	"继续":                 {},
	"继续吗":                {},
	"要继续吗":               {},
	"能继续吗":               {},
	"可以继续吗":              {},
	"可以吗":                {},
	"行吗":                 {},
	"好吗":                 {},
	"好了吗":                {},
	"对吗":                 {},
	"是吗":                 {},
	"确认吗":                {},
	"确定吗":                {},
	"删除吗":                {},
	"继续吧吗":               {},
	"恢復":                 {},
	"恢復嗎":                {},
	"繼續":                 {},
	"繼續嗎":                {},
	"要繼續嗎":               {},
	"可以繼續嗎":              {},
	"可以嗎":                {},
	"是嗎":                 {},
	"確認嗎":                {},
	"続ける":                {},
	"続けますか":              {},
	"いいですか":              {},
	"weiter":             {},
	"fortfahren":         {},
	"계속":                 {},
	"계속할까요":              {},
	"continuar":          {},
	"continuer":          {},
}

var hoverMultiStepTokens = []string{
	" and click", " then click", " to click",
	" and double", " then double",
	" and right", " then right",
	" and type", " then type", " to type",
	" and search", " then search", " to search",
	" and press", " then press",
	" and open", " then open",
	"并点击", "并点", "然后点击", "然后点", "再点击", "再点", "上点击",
	"并双击", "然后双击", "再双击",
	"并右键", "然后右键", "再右键",
	"并输入", "然后输入", "再输入", "输入后",
	"并搜索", "然后搜索", "再搜索",
	"并打开", "然后打开", "再打开",
}

var deferredClickSinglePhrases = map[string]struct{}{
	"click it":      {},
	"click this":    {},
	"click here":    {},
	"click that":    {},
	"yes click it":  {},
	"yes, click it": {},
	"点它":            {},
	"点击它":           {},
	"就点这个":          {},
	"点这个":           {},
	"点击这里":          {},
	"就点它":           {},
}

var deferredClickDoublePhrases = map[string]struct{}{
	"double click it": {},
	"double-click it": {},
	"双击它":             {},
	"双击这个":            {},
}

var deferredClickRightPhrases = map[string]struct{}{
	"right click it": {},
	"right-click it": {},
	"右键点它":           {},
	"右键它":            {},
	"右键点击它":          {},
}

func hasUtteranceBoundaryQuote(s string) bool {
	if s == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	isQ := func(r rune) bool {
		switch r {
		case '"', '\'', '`', '“', '”', '‘', '’':
			return true
		default:
			return false
		}
	}
	return isQ(first) || isQ(last)
}

func stripUtterancePolitePrefix(s string) string {
	cur := strings.TrimSpace(s)
	cur = strings.TrimLeft(cur, "/")
	for _, p := range []string{"请帮我", "麻烦帮我", "帮我", "麻烦", "请"} {
		if strings.HasPrefix(cur, p) {
			rest := strings.TrimSpace(cur[len(p):])
			if rest != "" {
				cur = rest
			}
			break
		}
	}
	lower := strings.ToLower(cur)
	for _, p := range []string{"can you please ", "could you please ", "can you ", "could you ", "please "} {
		if strings.HasPrefix(lower, p) {
			rest := strings.TrimSpace(cur[len(p):])
			if rest != "" {
				cur = rest
			}
			break
		}
	}
	return cur
}

// IsUndoUtterance matches standalone undo commands across all 8 supported locales (0 LLM calls),
// rejecting questions ("undo?") and quoted/multi-clause prompts.
func IsUndoUtterance(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || hasUtteranceBoundaryQuote(trimmed) || strings.ContainsAny(trimmed, "?？") {
		return false
	}
	core := stripUtterancePolitePrefix(trimmed)
	core = strings.TrimRight(core, "。．.!！，,、…")
	norm := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(core))), " ")
	_, ok := canonicalUndoPhrases[norm]
	return ok
}

// IsInterrogativeConfirmation returns true when raw is a bare confirmation question (either ending
// with '?' / '？' or matching an unpunctuated spoken confirmation question such as "要继续吗" / "是吗")
// so paused clarifications never mistake a user's question for confirmation to execute.
func IsInterrogativeConfirmation(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return false
	}
	hasQ := strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "？")
	core := strings.TrimRight(trimmed, "?？。．.!！，,、…")
	norm := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(core))), " ")
	if norm == "" {
		return hasQ
	}
	if _, ok := unpunctuatedInterrogativePhrases[norm]; ok {
		return true
	}
	if hasQ {
		if _, ok := punctuatedInterrogativeStems[norm]; ok {
			return true
		}
		// Any short utterance ending with '?'/'？' during a paused clarification or bare question check
		// is interrogative rather than an affirmative command.
		return utf8.RuneCountInString(norm) <= 32
	}
	return false
}

// MatchDeferredClickItUtterance matches standalone 15s-hover deferred click phrases ("single", "double", "right").
func MatchDeferredClickItUtterance(raw string) (mode string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || hasUtteranceBoundaryQuote(trimmed) || strings.ContainsAny(trimmed, "?？") {
		return "", false
	}
	core := stripUtterancePolitePrefix(trimmed)
	core = strings.TrimRight(core, "。．.!！，,、…")
	norm := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(core))), " ")
	if _, hit := deferredClickSinglePhrases[norm]; hit {
		return "single", true
	}
	if _, hit := deferredClickDoublePhrases[norm]; hit {
		return "double", true
	}
	if _, hit := deferredClickRightPhrases[norm]; hit {
		return "right", true
	}
	return "", false
}

// ExtractUtteranceSpatialHint strips a directional qualifier (left/right/top/bottom across EN/ZH/multi-locale)
// while preserving controls whose entire name is the qualifier itself ("Right", "左边") and enforcing word boundaries.
func ExtractUtteranceSpatialHint(rawTarget string) (cleanTarget string, hint UtteranceSpatialHint) {
	orig := strings.TrimSpace(strings.Trim(strings.TrimSpace(rawTarget), `"'“”‘’`))
	if orig == "" {
		return "", UtteranceSpatialNone
	}
	type rule struct {
		token string
		hint  UtteranceSpatialHint
		cjk   bool
	}
	qualifiers := []rule{
		{"on the bottom", UtteranceSpatialBottom, false},
		{"at the bottom", UtteranceSpatialBottom, false},
		{"on the right", UtteranceSpatialRight, false},
		{"on the left", UtteranceSpatialLeft, false},
		{"on the top", UtteranceSpatialTop, false},
		{"at the top", UtteranceSpatialTop, false},
		{"bottom side", UtteranceSpatialBottom, false},
		{"right side", UtteranceSpatialRight, false},
		{"upper side", UtteranceSpatialTop, false},
		{"lower side", UtteranceSpatialBottom, false},
		{"left side", UtteranceSpatialLeft, false},
		{"top side", UtteranceSpatialTop, false},
		{"on bottom", UtteranceSpatialBottom, false},
		{"on right", UtteranceSpatialRight, false},
		{"on left", UtteranceSpatialLeft, false},
		{"on top", UtteranceSpatialTop, false},
		{"bottommost", UtteranceSpatialBottom, false},
		{"rightmost", UtteranceSpatialRight, false},
		{"leftmost", UtteranceSpatialLeft, false},
		{"topmost", UtteranceSpatialTop, false},
		{"abajo", UtteranceSpatialBottom, false},
		{"arriba", UtteranceSpatialTop, false},
		{"derecha", UtteranceSpatialRight, false},
		{"izquierda", UtteranceSpatialLeft, false},
		{"droite", UtteranceSpatialRight, false},
		{"gauche", UtteranceSpatialLeft, false},
		{"rechts", UtteranceSpatialRight, false},
		{"unten", UtteranceSpatialBottom, false},
		{"links", UtteranceSpatialLeft, false},
		{"oben", UtteranceSpatialTop, false},
		{"bottom", UtteranceSpatialBottom, false},
		{"lower", UtteranceSpatialBottom, false},
		{"upper", UtteranceSpatialTop, false},
		{"right", UtteranceSpatialRight, false},
		{"left", UtteranceSpatialLeft, false},
		{"haut", UtteranceSpatialTop, false},
		{"top", UtteranceSpatialTop, false},
		{"bas", UtteranceSpatialBottom, false},
		{"左边的", UtteranceSpatialLeft, true},
		{"左侧的", UtteranceSpatialLeft, true},
		{"右边的", UtteranceSpatialRight, true},
		{"右侧的", UtteranceSpatialRight, true},
		{"上面的", UtteranceSpatialTop, true},
		{"上方的", UtteranceSpatialTop, true},
		{"顶部的", UtteranceSpatialTop, true},
		{"下面的", UtteranceSpatialBottom, true},
		{"下方的", UtteranceSpatialBottom, true},
		{"底部的", UtteranceSpatialBottom, true},
		{"左邊的", UtteranceSpatialLeft, true},
		{"右邊的", UtteranceSpatialRight, true},
		{"左の", UtteranceSpatialLeft, true},
		{"右の", UtteranceSpatialRight, true},
		{"上の", UtteranceSpatialTop, true},
		{"下の", UtteranceSpatialBottom, true},
		{"왼쪽", UtteranceSpatialLeft, true},
		{"오른쪽", UtteranceSpatialRight, true},
		{"위쪽", UtteranceSpatialTop, true},
		{"아래쪽", UtteranceSpatialBottom, true},
		{"左边", UtteranceSpatialLeft, true},
		{"左侧", UtteranceSpatialLeft, true},
		{"右边", UtteranceSpatialRight, true},
		{"右侧", UtteranceSpatialRight, true},
		{"上面", UtteranceSpatialTop, true},
		{"上方", UtteranceSpatialTop, true},
		{"顶部", UtteranceSpatialTop, true},
		{"下面", UtteranceSpatialBottom, true},
		{"下方", UtteranceSpatialBottom, true},
		{"底部", UtteranceSpatialBottom, true},
		{"左邊", UtteranceSpatialLeft, true},
		{"右邊", UtteranceSpatialRight, true},
	}

	isWS := func(b byte) bool { return b == ' ' || b == '\t' || b == '\n' || b == '\r' }

	prefixCand := orig
	if len(prefixCand) > 4 && strings.EqualFold(prefixCand[:4], "the ") {
		prefixCand = strings.TrimSpace(prefixCand[4:])
	}
	lowerPrefix := strings.ToLower(prefixCand)
	for _, q := range qualifiers {
		if q.cjk {
			if strings.HasPrefix(prefixCand, q.token) {
				if rem := strings.TrimSpace(prefixCand[len(q.token):]); rem != "" {
					return rem, q.hint
				}
				return orig, UtteranceSpatialNone
			}
			continue
		}
		if len(lowerPrefix) < len(q.token) || !strings.HasPrefix(lowerPrefix, q.token) {
			continue
		}
		after := prefixCand[len(q.token):]
		if after == "" {
			return orig, UtteranceSpatialNone
		}
		if !isWS(after[0]) {
			continue
		}
		if rem := strings.TrimSpace(after); rem != "" {
			return rem, q.hint
		}
		return orig, UtteranceSpatialNone
	}

	lowerOrig := strings.ToLower(orig)
	for _, q := range qualifiers {
		if q.cjk {
			if strings.HasSuffix(orig, q.token) {
				rem := strings.TrimSpace(orig[:len(orig)-len(q.token)])
				if trimmed := strings.TrimSuffix(rem, "的"); trimmed != rem && strings.TrimSpace(trimmed) != "" {
					rem = strings.TrimSpace(trimmed)
				} else if trimmed := strings.TrimSuffix(rem, "の"); trimmed != rem && strings.TrimSpace(trimmed) != "" {
					rem = strings.TrimSpace(trimmed)
				}
				if rem != "" {
					return rem, q.hint
				}
				return orig, UtteranceSpatialNone
			}
			continue
		}
		if len(lowerOrig) < len(q.token) || !strings.HasSuffix(lowerOrig, q.token) {
			continue
		}
		before := orig[:len(orig)-len(q.token)]
		if before == "" || !isWS(before[len(before)-1]) {
			continue
		}
		rem := strings.TrimSpace(before)
		if len(rem) > 4 && strings.EqualFold(rem[:4], "the ") {
			if withoutThe := strings.TrimSpace(rem[4:]); withoutThe != "" {
				rem = withoutThe
			}
		}
		if rem != "" {
			return rem, q.hint
		}
		return orig, UtteranceSpatialNone
	}
	return orig, UtteranceSpatialNone
}

// MatchHoverUtterance matches pure pointer-hover commands (zero click) consistently across UI and Engine,
// rejecting multi-step compound prompts ("hover over Save and click"), quotes, questions, and commas.
func MatchHoverUtterance(raw string) (targetName string, hint UtteranceSpatialHint, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || hasUtteranceBoundaryQuote(trimmed) || strings.ContainsAny(trimmed, "?？\"'“”‘’`;；,，:\n\r") {
		return "", UtteranceSpatialNone, false
	}
	core := stripUtterancePolitePrefix(trimmed)
	core = strings.TrimSpace(strings.TrimRight(core, "。．.!！，,、…"))
	if core == "" {
		return "", UtteranceSpatialNone, false
	}
	lowerCore := strings.ToLower(core)
	for _, tok := range hoverMultiStepTokens {
		if strings.Contains(lowerCore, tok) {
			return "", UtteranceSpatialNone, false
		}
	}

	rawTarget := ""
	matched := false
	for _, p := range []string{
		"move cursor to ", "move mouse to ", "move pointer to ",
		"hover over ", "hover on ", "hover ", "point at ", "point to ", "move to ",
	} {
		if len(core) > len(p) && strings.EqualFold(core[:len(p)], p) {
			cand := strings.TrimSpace(core[len(p):])
			if p == "hover " && (strings.EqualFold(cand, "over") || strings.EqualFold(cand, "on")) {
				return "", UtteranceSpatialNone, false
			}
			rawTarget = cand
			matched = true
			break
		}
	}
	if !matched {
		for _, p := range []string{"把鼠标移到", "鼠标移动到", "鼠标移到", "光标移到", "移动到", "移到", "悬停在", "悬停"} {
			if strings.HasPrefix(core, p) {
				rest := strings.TrimSpace(core[len(p):])
				if p == "悬停" && rest == "在" {
					return "", UtteranceSpatialNone, false
				}
				if utf8.RuneCountInString(rest) > 2 && strings.HasSuffix(rest, "上面") {
					rest = strings.TrimSpace(strings.TrimSuffix(rest, "上面"))
				} else if utf8.RuneCountInString(rest) > 1 && strings.HasSuffix(rest, "上") {
					rest = strings.TrimSpace(strings.TrimSuffix(rest, "上"))
				}
				rest = strings.TrimSpace(strings.TrimSuffix(rest, "这里"))
				rawTarget = rest
				matched = true
				break
			}
		}
	}
	if !matched && strings.HasPrefix(core, "指一下") {
		rawTarget = strings.TrimSpace(strings.TrimPrefix(core, "指一下"))
		matched = true
	}
	if !matched || rawTarget == "" {
		return "", UtteranceSpatialNone, false
	}

	clean, spatial := ExtractUtteranceSpatialHint(rawTarget)
	clean = strings.TrimSpace(clean)
	if utf8.RuneCountInString(clean) > 2 && strings.HasSuffix(clean, "按钮") {
		clean = strings.TrimSpace(strings.TrimSuffix(clean, "按钮"))
	}
	if clean == "" || utf8.RuneCountInString(clean) > 64 {
		return "", UtteranceSpatialNone, false
	}
	return clean, spatial, true
}
