package classic

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/web-casa/divemakeup/internal/control"
	"github.com/web-casa/divemakeup/internal/decision/grounding"
	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	fastClickPrefix = "[DIVE_FAST_CLICK "
	fastMovePrefix  = "[DIVE_FAST_MOVE "
)

var (
	bareDomainRe = regexp.MustCompile(`^[a-z0-9-]+(?:\.[a-z0-9-]+)*\.[a-z]{2,}(?:/[\x21-\x7e]*)?$`)
	asciiAppRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+\- ]{0,47}$`)

	microURLStripRe      = regexp.MustCompile(`(?i)\bhttps?://[^\s"'<>“”‘’` + "`" + `]+`)
	browserOpenZHUsingRe = regexp.MustCompile(`^(?:用|使用|通过)\s*(.+?)\s*(?:打开|访问|前往)(?:网址|网页|网站)?\s*(.+)$`)
	browserOpenZHInRe    = regexp.MustCompile(`^在\s*(.+?)\s*(?:里|中|内|里面)?\s*(?:打开|访问|前往)(?:网址|网页|网站)?\s*(.+)$`)
	browserOpenZHThenRe  = regexp.MustCompile(`^(?:打开|启动)\s*(.+?)[，,\s]*(?:然后|再|并|并且)?\s*(?:请帮我|麻烦帮我|帮我|麻烦|请)?(?:打开|访问|前往)(?:网址|网页|网站)?\s*(.+)$`)
	browserOpenENInRe    = regexp.MustCompile(`(?i)^(?:open|visit|go\s+to)\s+(.+?)\s+(?:in|with|using)\s+(.+)$`)
	browserOpenENThenRe  = regexp.MustCompile(`(?i)^(?:open|launch)\s+(.+?)(?:\s*,\s*(?:and\s+)?(?:then\s+)?|\s+(?:and\s+then|and|then)\s+)(?:open|visit|go\s+to)\s+(.+)$`)
)

// microPureWebStems maps unambiguous web-only properties directly to their canonical HTTPS URLs
// even when the user says "open Gmail" / "open YouTube" without appending "website" or ".com".
var microPureWebStems = map[string]string{
	"gmail":           "https://mail.google.com",
	"g mail":          "https://mail.google.com",
	"谷歌邮箱":            "https://mail.google.com",
	"google":          "https://www.google.com",
	"谷歌":              "https://www.google.com",
	"google drive":    "https://drive.google.com",
	"gdrive":          "https://drive.google.com",
	"google docs":     "https://docs.google.com",
	"gdocs":           "https://docs.google.com",
	"google sheets":   "https://sheets.google.com",
	"gsheets":         "https://sheets.google.com",
	"google calendar": "https://calendar.google.com",
	"gcal":            "https://calendar.google.com",
	"google maps":     "https://maps.google.com",
	"youtube":         "https://www.youtube.com",
	"you tube":        "https://www.youtube.com",
	"油管":              "https://www.youtube.com",
	"github":          "https://github.com",
	"git hub":         "https://github.com",
	"gitlab":          "https://gitlab.com",
	"git lab":         "https://gitlab.com",
	"bing":            "https://www.bing.com",
	"必应":              "https://www.bing.com",
	"baidu":           "https://www.baidu.com",
	"百度":              "https://www.baidu.com",
	"bilibili":        "https://www.bilibili.com",
	"b站":              "https://www.bilibili.com",
	"reddit":          "https://www.reddit.com",
	"wikipedia":       "https://www.wikipedia.org",
	"维基百科":            "https://www.wikipedia.org",
	"hacker news":     "https://news.ycombinator.com",
	"hackernews":      "https://news.ycombinator.com",
	"linkedin":        "https://www.linkedin.com",
	"linked in":       "https://www.linkedin.com",
	"领英":              "https://www.linkedin.com",
	"twitter":         "https://x.com",
	"推特":              "https://x.com",
	"stackoverflow":   "https://stackoverflow.com",
	"stack overflow":  "https://stackoverflow.com",
	"huggingface":     "https://huggingface.co",
	"hugging face":    "https://huggingface.co",
}

// microHybridWebAppURLs maps hybrid desktop/web services that may be installed locally as a native
// desktop app (tried first via open_app) and otherwise fall back cleanly to their official web app URL.
var microHybridWebAppURLs = map[string]string{
	"notion":  "https://www.notion.so",
	"figma":   "https://www.figma.com",
	"chatgpt": "https://chatgpt.com",
	"claude":  "https://claude.ai",
	"slack":   "https://app.slack.com",
	"discord": "https://discord.com/app",
	"spotify": "https://open.spotify.com",
	"linear":  "https://linear.app",
	"trello":  "https://trello.com",
	"canva":   "https://www.canva.com",
}

var microTopSiteStems = map[string]string{
	"gmail":      "https://mail.google.com",
	"google":     "https://www.google.com",
	"谷歌":         "https://www.google.com",
	"github":     "https://github.com",
	"gitlab":     "https://gitlab.com",
	"bing":       "https://www.bing.com",
	"必应":         "https://www.bing.com",
	"baidu":      "https://www.baidu.com",
	"百度":         "https://www.baidu.com",
	"youtube":    "https://www.youtube.com",
	"油管":         "https://www.youtube.com",
	"bilibili":   "https://www.bilibili.com",
	"b站":         "https://www.bilibili.com",
	"apple":      "https://www.apple.com",
	"苹果":         "https://www.apple.com",
	"reddit":     "https://www.reddit.com",
	"wikipedia":  "https://www.wikipedia.org",
	"linkedin":   "https://www.linkedin.com",
	"twitter":    "https://x.com",
	"notion":     "https://www.notion.so",
	"figma":      "https://www.figma.com",
	"chatgpt":    "https://chatgpt.com",
	"claude":     "https://claude.ai",
	"openai":     "https://openai.com",
	"anthropic":  "https://www.anthropic.com",
	"slack":      "https://app.slack.com",
	"discord":    "https://discord.com/app",
	"spotify":    "https://open.spotify.com",
	"linear":     "https://linear.app",
	"trello":     "https://trello.com",
	"canva":      "https://www.canva.com",
	"vercel":     "https://vercel.com",
	"cloudflare": "https://www.cloudflare.com",
}

var microWebsiteSuffixes = []string{
	"的网站", "的官网", "的网页", "网站", "官网", "网页", " website", " site",
}

var microNegationTokens = []string{
	"不要", "别", "不用", "不是", "not ", "don't ", "without ",
}

var microTrailingActionClauses = []string{
	"并搜索", "然后搜索", "搜索", "查找", "点击", "输入", "登录", "查看", "下载",
	"and search", "then search", "and click", "and type", "to search",
}

// nonDomainSuffixes prevents executable/file names (e.g. cmd.exe, Safari.app) from being
// normalized into https:// URLs instead of OpenApp or full LLM planning.
var nonDomainSuffixes = map[string]struct{}{
	".app": {}, ".exe": {}, ".desktop": {}, ".dmg": {}, ".pkg": {}, ".msi": {},
	".bat": {}, ".sh": {}, ".cmd": {}, ".py": {}, ".go": {},
	".js": {}, ".ts": {}, ".json": {}, ".md": {}, ".txt": {}, ".pdf": {},
	".png": {}, ".jpg": {}, ".jpeg": {}, ".gif": {}, ".zip": {}, ".csv": {},
}

var uiInternalOpenTargets = map[string]struct{}{
	"设置": {}, "偏好设置": {}, "技能": {}, "沙盒": {}, "历史": {}, "账号": {}, "主页": {}, "首页": {}, "帮助": {},
	"settings": {}, "preferences": {}, "skills": {}, "sandbox": {}, "history": {}, "account": {}, "home": {}, "help": {},
	"网页": {}, "网站": {}, "网址": {}, "浏览器标签": {}, "新标签页": {}, "标签页": {}, "文件夹": {}, "文档": {}, "桌面": {}, "图片": {}, "下载": {}, "下载目录": {},
}

var multiStepConnectors = []string{
	"并", "然后", "再", "搜索", "查找", "点击", "输入", "查看", "打开", "里", "中", "的",
	" and ", " then ", " search ", " click ", " type ", " find ", " check ", " open ",
	",", "，", ";", "；", ":", "：",
}

var disallowedAppWords = map[string]struct{}{
	"search": {}, "find": {}, "check": {}, "read": {}, "write": {}, "send": {},
	"to": {}, "in": {}, "on": {}, "with": {}, "without": {}, "for": {}, "my": {}, "the": {},
	"not": {}, "never": {}, "avoid": {}, "except": {}, "instead": {}, "unless": {},
	"settings": {}, "preferences": {}, "skills": {}, "sandbox": {}, "history": {}, "account": {}, "home": {}, "help": {},
	"page": {}, "site": {}, "website": {}, "url": {}, "link": {}, "tab": {}, "file": {}, "folder": {},
	"app": {}, "application": {}, "window": {}, "dialog": {}, "menu": {}, "button": {},
	"panel": {}, "sidebar": {}, "drawer": {}, "modal": {}, "dropdown": {}, "popup": {},
}

// LookupHybridWebFallbackURL returns the canonical HTTPS web app URL for a hybrid desktop/web
// brand (such as Notion, Figma, ChatGPT, Claude, Linear, Slack) when the local desktop app is not installed.
func LookupHybridWebFallbackURL(appName string) (string, bool) {
	key := strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(appName))), " ")
	if key == "" {
		return "", false
	}
	if u, ok := microHybridWebAppURLs[key]; ok {
		cleanURL, err := domain.ValidateOpenURLTarget(u)
		if err == nil {
			return cleanURL, true
		}
	}
	if u, ok := microPureWebStems[key]; ok {
		cleanURL, err := domain.ValidateOpenURLTarget(u)
		if err == nil {
			return cleanURL, true
		}
	}
	return "", false
}

// MatchDesktopMicroCommand matches unambiguous, single-intent desktop micro-commands (including
// structured fast-click tokens emitted by number-badge UI resolution, scrolls, single-step open URL,
// single-step open app, and safe browser navigation hotkeys) so classic Engine can execute them in
// 1 step with zero LLM calls while preserving SafetyBroker risk checks (e.g. Terminal -> RiskL3HighRisk).
func MatchDesktopMicroCommand(goal string, goos string) (domain.Action, string, bool) {
	trimmed := strings.TrimSpace(goal)
	if trimmed == "" || hasBoundaryQuote(trimmed) {
		return domain.Action{}, "", false
	}

	// 1. Structured fast-click token emitted by UI badge resolver.
	if act, summary, ok := parseFastClickToken(trimmed); ok {
		return act, summary, true
	}

	core := stripPolitePrefix(trimmed)
	if core == "" {
		return domain.Action{}, "", false
	}

	// Normalize light sentence punctuation without corrupting URL query strings.
	normCmd := normalizeMicroCommandText(core)
	lowerCmd := strings.ToLower(normCmd)

	// 2. Instant Scroll (coordinate-less, broker centers inside active window).
	if act, summary, ok := matchInstantScroll(lowerCmd); ok {
		return act, summary, true
	}

	// 3. Safe Browser / Window Navigation Hotkeys (exact match only).
	if act, summary, ok := matchNavigationHotkey(lowerCmd, goos); ok {
		return act, summary, true
	}

	// 3.5. Strictly full-string-anchored browser-targeted open_url (e.g. "帮我打开safari，然后打开google的网站").
	if act, summary, ok := matchBrowserTargetedOpenURL(core, goos); ok {
		return act, summary, true
	}

	// 4. Single-step Open URL / Open App.
	if target, ok := stripSingleOpenVerb(core); ok {
		// Reject empty or trailing multi-step clauses cleanly.
		targetNoEndPunct := strings.TrimRight(strings.TrimSpace(target), "。！，；")
		if act, summary, ok := resolveMicroURLTarget(targetNoEndPunct); ok {
			return act, summary, true
		}
		if act, summary, ok := matchSingleOpenApp(targetNoEndPunct, goos); ok {
			return act, summary, true
		}
	}

	return domain.Action{}, "", false
}

func hasASCIIPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	head := s[:len(prefix)]
	for i := 0; i < len(prefix); i++ {
		c := head[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

func hasASCIISuffixFold(s, suffix string) bool {
	if len(s) < len(suffix) {
		return false
	}
	tail := s[len(s)-len(suffix):]
	for i := 0; i < len(suffix); i++ {
		c := tail[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != suffix[i] {
			return false
		}
	}
	return true
}

func isPureASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func stripPolitePrefix(s string) string {
	cur := strings.TrimSpace(s)
	for _, p := range []string{"请帮我", "麻烦帮我", "帮我", "麻烦", "请"} {
		if strings.HasPrefix(cur, p) {
			return strings.TrimSpace(cur[len(p):])
		}
	}
	for _, p := range []string{"could you ", "can you ", "please "} {
		if hasASCIIPrefixFold(cur, p) {
			return strings.TrimSpace(cur[len(p):])
		}
	}
	return cur
}

func hasMicroNegationOrTrailingClause(s string) bool {
	noURL := strings.ToLower(microURLStripRe.ReplaceAllString(s, " "))
	for _, tok := range microNegationTokens {
		if strings.Contains(noURL, tok) {
			return true
		}
	}
	for _, tok := range microTrailingActionClauses {
		if strings.Contains(noURL, tok) {
			return true
		}
	}
	return false
}

func matchBrowserTargetedOpenURL(goal, goos string) (domain.Action, string, bool) {
	cleaned := strings.TrimRight(strings.TrimSpace(goal), " 。！，；？!")
	if cleaned == "" {
		return domain.Action{}, "", false
	}
	if hasMicroNegationOrTrailingClause(cleaned) {
		return domain.Action{}, "", false
	}

	tryMatch := func(browserRaw, targetRaw string) (domain.Action, string, bool) {
		bRaw := strings.TrimRight(strings.TrimSpace(browserRaw), ".!?")
		tRaw := strings.TrimSpace(targetRaw)
		if bRaw == "" || tRaw == "" {
			return domain.Action{}, "", false
		}
		canonBrowser, err := domain.ValidateOpenURLBrowserTarget(bRaw, goos)
		if err != nil {
			return domain.Action{}, "", false
		}
		urlAct, _, ok := resolveMicroURLTarget(tRaw)
		if !ok {
			return domain.Action{}, "", false
		}
		summary := "Open URL " + urlAct.Text + " in " + canonBrowser
		return domain.Action{
			Kind:     domain.ActionOpenURL,
			Text:     urlAct.Text,
			App:      canonBrowser,
			Summary:  summary,
			BaseRisk: domain.RiskL1LowImpact,
		}, summary, true
	}

	for _, re := range []*regexp.Regexp{browserOpenZHUsingRe, browserOpenZHInRe, browserOpenZHThenRe} {
		if m := re.FindStringSubmatch(cleaned); len(m) == 3 {
			if act, sum, ok := tryMatch(m[1], m[2]); ok {
				return act, sum, true
			}
		}
	}
	if m := browserOpenENInRe.FindStringSubmatch(cleaned); len(m) == 3 {
		if act, sum, ok := tryMatch(m[2], m[1]); ok {
			return act, sum, true
		}
	}
	if m := browserOpenENThenRe.FindStringSubmatch(cleaned); len(m) == 3 {
		if act, sum, ok := tryMatch(m[1], m[2]); ok {
			return act, sum, true
		}
	}
	return domain.Action{}, "", false
}

func resolveMicroURLTarget(targetRaw string) (domain.Action, string, bool) {
	t := strings.TrimSpace(targetRaw)
	if t == "" {
		return domain.Action{}, "", false
	}
	if act, sum, ok := matchSingleOpenURL(t); ok {
		return act, sum, true
	}
	normStem := strings.Join(strings.Fields(strings.ToLower(normalizeMicroCommandText(t))), " ")
	if mapped, ok := microPureWebStems[normStem]; ok {
		if cleanURL, err := domain.ValidateOpenURLTarget(mapped); err == nil {
			summary := "Open URL " + cleanURL
			return domain.Action{
				Kind:     domain.ActionOpenURL,
				Text:     cleanURL,
				Summary:  summary,
				BaseRisk: domain.RiskL1LowImpact,
			}, summary, true
		}
	}
	for _, suf := range microWebsiteSuffixes {
		matched := false
		if isPureASCII(suf) {
			matched = hasASCIISuffixFold(t, suf)
		} else {
			matched = strings.HasSuffix(t, suf)
		}
		if matched {
			stem := strings.TrimSpace(t[:len(t)-len(suf)])
			if stem == "" {
				return domain.Action{}, "", false
			}
			if act, sum, ok := matchSingleOpenURL(stem); ok {
				return act, sum, true
			}
			stemKey := strings.Join(strings.Fields(strings.ToLower(normalizeMicroCommandText(stem))), " ")
			mapped, ok := microTopSiteStems[stemKey]
			if !ok {
				mapped, ok = microPureWebStems[stemKey]
			}
			if ok {
				cleanURL, err := domain.ValidateOpenURLTarget(mapped)
				if err != nil {
					return domain.Action{}, "", false
				}
				summary := "Open URL " + cleanURL
				return domain.Action{
					Kind:     domain.ActionOpenURL,
					Text:     cleanURL,
					Summary:  summary,
					BaseRisk: domain.RiskL1LowImpact,
				}, summary, true
			}
			return domain.Action{}, "", false
		}
	}
	return domain.Action{}, "", false
}

func hasBoundaryQuote(s string) bool {
	if s == "" {
		return false
	}
	first, _ := utf8.DecodeRuneInString(s)
	last, _ := utf8.DecodeLastRuneInString(s)
	return isBoundaryQuoteRune(first) || isBoundaryQuoteRune(last)
}

func isBoundaryQuoteRune(r rune) bool {
	switch r {
	case '"', '\'', '“', '”', '‘', '’', '`':
		return true
	default:
		return false
	}
}

func normalizeMicroCommandText(s string) string {
	s = strings.TrimSpace(s)
	return strings.Trim(s, "。！!？?，,、\"'“”‘’")
}

func parseFastClickToken(s string) (domain.Action, string, bool) {
	isFastMove := false
	prefix := fastClickPrefix
	if strings.HasPrefix(s, fastMovePrefix) {
		isFastMove = true
		prefix = fastMovePrefix
	} else if !strings.HasPrefix(s, fastClickPrefix) {
		return domain.Action{}, "", false
	}
	if !strings.HasSuffix(s, "]") {
		return domain.Action{}, "", false
	}
	body := strings.TrimSpace(s[len(prefix) : len(s)-1])
	fields := parseKeyValueFields(body)
	if len(fields) == 0 {
		return domain.Action{}, "", false
	}
	xs, hasX := fields["x"]
	ys, hasY := fields["y"]
	if !hasX || !hasY {
		return domain.Action{}, "", false
	}
	x, errX := strconv.ParseFloat(xs, 64)
	y, errY := strconv.ParseFloat(ys, 64)
	if errX != nil || errY != nil || math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
		return domain.Action{}, "", false
	}
	if x < -16384 || x > 32768 || y < -16384 || y > 32768 {
		return domain.Action{}, "", false
	}

	var kind domain.ActionKind
	if isFastMove {
		kind = domain.ActionMove
	} else {
		switch strings.ToLower(strings.TrimSpace(fields["mode"])) {
		case "", "single":
			kind = domain.ActionClick
		case "double":
			kind = domain.ActionDoubleClick
		case "right":
			kind = domain.ActionRightClick
		case "hover", "move":
			kind = domain.ActionMove
		default:
			return domain.Action{}, "", false
		}
	}

	label := sanitizePlannerText(fields["label"])
	if label == "" {
		label = "target"
	}
	summary := "Click " + label
	if kind == domain.ActionMove {
		summary = "Hover " + label
	}
	targetWin := strings.TrimSpace(fields["win"])
	return domain.Action{
		Kind:           kind,
		TargetWindowID: targetWin,
		TargetPoint:    domain.Point{X: x, Y: y},
		Summary:        summary,
		BaseRisk:       domain.RiskL1LowImpact,
	}, summary, true
}

func parseKeyValueFields(body string) map[string]string {
	out := make(map[string]string, 4)
	i := 0
	n := len(body)
	for i < n {
		for i < n && unicode.IsSpace(rune(body[i])) {
			i++
		}
		if i >= n {
			break
		}
		keyStart := i
		for i < n && body[i] != '=' && !unicode.IsSpace(rune(body[i])) {
			i++
		}
		if i >= n || body[i] != '=' {
			return nil
		}
		key := strings.ToLower(body[keyStart:i])
		i++ // skip '='
		if key == "" {
			return nil
		}
		var val string
		if i < n && body[i] == '"' {
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				ch := body[i]
				if ch == '\\' && i+1 < n {
					next := body[i+1]
					if next == '"' || next == '\\' {
						sb.WriteByte(next)
						i += 2
						continue
					}
				}
				if ch == '"' {
					closed = true
					i++
					break
				}
				sb.WriteByte(ch)
				i++
			}
			if !closed {
				return nil
			}
			val = sb.String()
		} else {
			valStart := i
			for i < n && !unicode.IsSpace(rune(body[i])) {
				i++
			}
			val = body[valStart:i]
		}
		out[key] = val
	}
	return out
}

func matchInstantScroll(lower string) (domain.Action, string, bool) {
	switch lower {
	case "向下滚动", "往下滚动", "往下滑", "向下滑", "往下滚", "scroll down", "page down":
		return domain.Action{
			Kind:           domain.ActionScroll,
			CoordinateLess: true,
			DeltaY:         -360,
			Summary:        "Scroll down",
			BaseRisk:       domain.RiskL1LowImpact,
		}, "Scroll down", true
	case "大幅向下滚动", "大幅往下滚动", "大幅向下滑", "大幅往下滑", "scroll down more":
		return domain.Action{
			Kind:           domain.ActionScroll,
			CoordinateLess: true,
			DeltaY:         -720,
			Summary:        "Scroll down more",
			BaseRisk:       domain.RiskL1LowImpact,
		}, "Scroll down more", true
	case "向上滚动", "往上滚动", "往上滑", "向上滑", "往上滚", "scroll up", "page up":
		return domain.Action{
			Kind:           domain.ActionScroll,
			CoordinateLess: true,
			DeltaY:         360,
			Summary:        "Scroll up",
			BaseRisk:       domain.RiskL1LowImpact,
		}, "Scroll up", true
	case "大幅向上滚动", "大幅往上滚动", "大幅向上滑", "大幅往上滑", "scroll up more":
		return domain.Action{
			Kind:           domain.ActionScroll,
			CoordinateLess: true,
			DeltaY:         720,
			Summary:        "Scroll up more",
			BaseRisk:       domain.RiskL1LowImpact,
		}, "Scroll up more", true
	default:
		return domain.Action{}, "", false
	}
}

func matchNavigationHotkey(lower, goos string) (domain.Action, string, bool) {
	mod := "ctrl"
	if goos == "darwin" {
		mod = "cmd"
	}
	switch lower {
	case "新建标签页", "新标签页", "new tab":
		return hotkeyMicroAction([]string{mod, "t"}, "New tab")
	case "下一个标签页", "切换下一个标签页", "next tab":
		return hotkeyMicroAction([]string{"ctrl", "tab"}, "Next tab")
	case "上一个标签页", "切换上一个标签页", "previous tab", "prev tab":
		return hotkeyMicroAction([]string{"ctrl", "shift", "tab"}, "Previous tab")
	case "返回上一页", "网页后退", "go back page", "browser back":
		if goos == "darwin" {
			return hotkeyMicroAction([]string{"cmd", "["}, "Browser back")
		}
		return hotkeyMicroAction([]string{"alt", "left"}, "Browser back")
	case "前进下一页", "网页前进", "go forward page", "browser forward":
		if goos == "darwin" {
			return hotkeyMicroAction([]string{"cmd", "]"}, "Browser forward")
		}
		return hotkeyMicroAction([]string{"alt", "right"}, "Browser forward")
	case "刷新页面", "刷新网页", "refresh page", "reload page":
		return hotkeyMicroAction([]string{mod, "r"}, "Refresh page")
	case "定位地址栏", "聚焦地址栏", "focus address bar":
		return hotkeyMicroAction([]string{mod, "l"}, "Focus address bar")
	default:
		return domain.Action{}, "", false
	}
}

func hotkeyMicroAction(keys []string, summary string) (domain.Action, string, bool) {
	return domain.Action{
		Kind:     domain.ActionHotkey,
		Keys:     keys,
		Summary:  summary,
		BaseRisk: domain.RiskL1LowImpact,
	}, summary, true
}

func stripSingleOpenVerb(s string) (string, bool) {
	// Longer Chinese prefixes before shorter "打开".
	for _, p := range []string{"打开网址", "打开网页", "打开网站", "打开", "访问", "前往", "启动"} {
		if strings.HasPrefix(s, p) {
			rest := strings.TrimSpace(s[len(p):])
			if rest != "" {
				return rest, true
			}
			return "", false
		}
	}
	for _, p := range []string{"go to ", "open ", "visit ", "launch "} {
		if hasASCIIPrefixFold(s, p) {
			rest := strings.TrimSpace(s[len(p):])
			if rest != "" {
				return rest, true
			}
			return "", false
		}
	}
	return "", false
}

func matchSingleOpenURL(raw string) (domain.Action, string, bool) {
	if raw == "" {
		return domain.Action{}, "", false
	}
	for _, r := range raw {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r > 127 {
			return domain.Action{}, "", false
		}
	}
	// Strip a trailing ASCII period/exclamation only on bare domains (never inside query/path).
	lower := strings.ToLower(raw)
	candidate := raw
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		candidate = strings.TrimRight(candidate, "!")
	} else {
		candidate = strings.TrimRight(candidate, ".!")
		lower = strings.ToLower(candidate)
		if !bareDomainRe.MatchString(lower) || strings.Contains(lower, "..") {
			return domain.Action{}, "", false
		}
		hostPart := lower
		if slash := strings.IndexByte(hostPart, '/'); slash >= 0 {
			hostPart = hostPart[:slash]
		} else {
			if dot := strings.LastIndexByte(hostPart, '.'); dot >= 0 {
				if _, isNonDomain := nonDomainSuffixes[hostPart[dot:]]; isNonDomain {
					return domain.Action{}, "", false
				}
			}
		}
		candidate = "https://" + candidate
	}
	cleanURL, err := domain.ValidateOpenURLTarget(candidate)
	if err != nil {
		return domain.Action{}, "", false
	}
	summary := "Open URL " + cleanURL
	return domain.Action{
		Kind:     domain.ActionOpenURL,
		Text:     cleanURL,
		Summary:  summary,
		BaseRisk: domain.RiskL1LowImpact,
	}, summary, true
}

func matchSingleOpenApp(raw, goos string) (domain.Action, string, bool) {
	norm := strings.TrimSpace(normalizeMicroCommandText(raw))
	if norm == "" || utf8.RuneCountInString(norm) > 64 {
		return domain.Action{}, "", false
	}
	lower := strings.ToLower(norm)
	if _, internal := uiInternalOpenTargets[lower]; internal {
		return domain.Action{}, "", false
	}
	for _, conn := range multiStepConnectors {
		if strings.Contains(lower, conn) {
			return domain.Action{}, "", false
		}
	}
	for _, neg := range microNegationTokens {
		if strings.Contains(lower, neg) {
			return domain.Action{}, "", false
		}
	}

	appName, matchedAlias := resolveLocalizedAppAlias(lower, goos)
	if !matchedAlias {
		// Accept clean single-app ASCII names (1..4 words) without natural-language sentence verbs.
		if !asciiAppRe.MatchString(norm) {
			return domain.Action{}, "", false
		}
		words := strings.Fields(norm)
		if len(words) == 0 || len(words) > 4 {
			return domain.Action{}, "", false
		}
		for _, w := range words {
			if _, bad := disallowedAppWords[strings.ToLower(w)]; bad {
				return domain.Action{}, "", false
			}
		}
		appName = norm
	}

	cleanApp, highRisk, err := domain.ValidateOpenAppTarget(appName)
	if err != nil {
		return domain.Action{}, "", false
	}
	risk := domain.RiskL1LowImpact
	if highRisk {
		risk = domain.RiskL3HighRisk
	}
	summary := "Open app " + cleanApp
	return domain.Action{
		Kind:     domain.ActionOpenApp,
		Text:     cleanApp,
		Summary:  summary,
		BaseRisk: risk,
	}, summary, true
}

func resolveLocalizedAppAlias(lower, goos string) (string, bool) {
	switch lower {
	case "访达":
		switch goos {
		case "windows":
			return "explorer.exe", true
		case "linux":
			return "nautilus", true
		default:
			return "Finder", true
		}
	case "计算器":
		switch goos {
		case "windows":
			return "calc.exe", true
		case "linux":
			return "gnome-calculator", true
		default:
			return "Calculator", true
		}
	case "终端":
		switch goos {
		case "windows":
			return "wt.exe", true
		case "linux":
			return "gnome-terminal", true
		default:
			return "Terminal", true
		}
	case "备忘录":
		if goos == "darwin" {
			return "Notes", true
		}
		return "", false
	case "记事本":
		if goos == "windows" {
			return "notepad.exe", true
		}
		if goos == "darwin" {
			return "Notes", true
		}
		return "", false
	case "浏览器", "safari浏览器":
		if goos == "darwin" {
			return "Safari", true
		}
		return "", false
	case "邮件":
		if goos == "darwin" {
			return "Mail", true
		}
		return "", false
	case "日历":
		if goos == "darwin" {
			return "Calendar", true
		}
		return "", false
	case "照片":
		if goos == "darwin" {
			return "Photos", true
		}
		return "", false
	case "音乐":
		if goos == "darwin" {
			return "Music", true
		}
		return "", false
	case "地图":
		if goos == "darwin" {
			return "Maps", true
		}
		return "", false
	case "系统设置":
		if goos == "darwin" {
			return "System Settings", true
		}
		return "", false
	case "活动监视器":
		if goos == "darwin" {
			return "Activity Monitor", true
		}
		return "", false
	case "任务管理器":
		if goos == "windows" {
			return "taskmgr.exe", true
		}
		return "", false
	default:
		return "", false
	}
}

var undoMicroPhrases = map[string]struct{}{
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
	"撤销上一步":   {},
	"撤回上一步":   {},
	"撤销刚才那步":  {},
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

var interrogativeConfirmPhrases = map[string]struct{}{
	"continue?": {},
	"resume?":   {},
	"proceed?":  {},
	"继续吗":       {},
	"要继续吗":      {},
	"可以继续吗":     {},
	"是吗":        {},
}

var hoverContinuationTokens = []string{
	"and click", "then click", "to click",
	"and double", "then double",
	"and right", "then right",
	"and type", "then type", "to type",
	"and search", "then search", "to search",
	"and press", "then press",
	"and open", "then open",
	"并点击", "并点", "然后点", "再点", "上点击", "双击", "右键",
	"并输入", "然后输入", "输入",
	"并搜索", "然后搜索",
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
	"右键点击它":          {},
}

// IsUndoMicroCommand matches standalone undo requests across 8 languages while rejecting
// questions ("undo?", "how to undo?") and compound/multi-step prompts.
func IsUndoMicroCommand(text string) bool {
	return control.IsUndoUtterance(text)
}

// IsInterrogativeUtterance returns true when the utterance ends with '?'/'？' or matches a short
// confirmation question without action targets so paused/clarification flows never treat a
// user's question as confirmation to execute.
func IsInterrogativeUtterance(text string) bool {
	return control.IsInterrogativeConfirmation(text)
}

// MatchHoverTargetCommand matches pure pointer-hover / point-at commands (zero click) and
// extracts any spoken spatial qualifier via canonical control.MatchHoverUtterance.
func MatchHoverTargetCommand(goal string) (targetName string, hint grounding.SpatialHint, ok bool) {
	name, sp, matched := control.MatchHoverUtterance(goal)
	if !matched {
		return "", grounding.SpatialNone, false
	}
	return name, grounding.SpatialHint(sp), true
}

// MatchDeferredClickItCommand matches standalone deferred click commands targeting the
// currently hovered element ("single", "double", or "right").
func MatchDeferredClickItCommand(goal string) (mode string, ok bool) {
	return control.MatchDeferredClickItUtterance(goal)
}

// desiredToggleStateFromPrompt parses explicit single-purpose checkbox/switch toggle intents
// while never matching generic "open <X>" / "打开<App/URL>" prompts.
func desiredToggleStateFromPrompt(prompt string) (wantChecked bool, ok bool) {
	want, _, matched := desiredToggleIntentFromPrompt(prompt)
	return want, matched
}

func desiredToggleIntentFromPrompt(prompt string) (wantChecked bool, targetName string, ok bool) {
	trimmed := strings.TrimSpace(prompt)
	if trimmed == "" || hasBoundaryQuote(trimmed) || strings.ContainsAny(trimmed, "?？,;；，\n\r") {
		return false, "", false
	}
	core := stripPolitePrefix(trimmed)
	core = strings.TrimSpace(strings.TrimRight(core, "。！!，,、."))
	if core == "" {
		return false, "", false
	}
	lowerCore := strings.ToLower(core)
	for _, conn := range []string{" and ", " then ", "并", "然后", "再"} {
		if strings.Contains(lowerCore, conn) {
			return false, "", false
		}
	}
	cleanToggleTarget := func(raw string) string {
		s := strings.TrimSpace(strings.Trim(raw, `"'“”‘’`))
		low := strings.ToLower(s)
		if strings.HasPrefix(low, "the ") && len(s) > 4 {
			s = strings.TrimSpace(s[4:])
			low = strings.ToLower(s)
		}
		for _, sfx := range []string{" checkbox", " toggle", " switch", " option", "复选框", "开关", "选项"} {
			if strings.HasSuffix(low, sfx) && len(s) > len(sfx) {
				s = strings.TrimSpace(s[:len(s)-len(sfx)])
				break
			}
		}
		return s
	}
	for _, p := range []string{"turn on ", "enable ", "check "} {
		if hasASCIIPrefixFold(core, p) {
			if tgt := cleanToggleTarget(core[len(p):]); tgt != "" {
				return true, tgt, true
			}
		}
	}
	for _, p := range []string{"开启", "勾选"} {
		if strings.HasPrefix(core, p) {
			if tgt := cleanToggleTarget(core[len(p):]); tgt != "" {
				return true, tgt, true
			}
		}
	}
	for _, p := range []string{"turn off ", "disable ", "uncheck "} {
		if hasASCIIPrefixFold(core, p) {
			if tgt := cleanToggleTarget(core[len(p):]); tgt != "" {
				return false, tgt, true
			}
		}
	}
	for _, p := range []string{"关闭开关", "取消勾选"} {
		if strings.HasPrefix(core, p) {
			if tgt := cleanToggleTarget(core[len(p):]); tgt != "" {
				return false, tgt, true
			}
		}
	}
	return false, "", false
}

func toggleElementMatchesRequestedTarget(el *grounding.Element, requestedTarget string) bool {
	if el == nil {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(requestedTarget))
	if want == "" {
		return false
	}
	name := strings.ToLower(strings.TrimSpace(el.Name))
	parent := strings.ToLower(strings.TrimSpace(el.ParentTitle))
	if name != "" && (strings.Contains(name, want) || strings.Contains(want, name)) {
		return true
	}
	if parent != "" && (strings.Contains(parent, want) || strings.Contains(want, parent)) {
		return true
	}
	return false
}
