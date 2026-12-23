package grounding

import (
	"context"
	"errors"
	"math"
	"strings"

	"github.com/web-casa/divemakeup/internal/domain"
)

const (
	ModeVLMOnly   = "vlm_only"
	ModeAXThenVLM = "ax_then_vlm"
	ModeHybrid    = ModeAXThenVLM // canonical alias matching config.GroundingModeAXThenVLM
	ModeAXOnly    = "ax_only"
)

var (
	// ErrInvalidGroundingMode fails closed on any unrecognized grounding mode string.
	ErrInvalidGroundingMode = errors.New("grounding: unsupported grounding mode (fail-closed)")
	// ErrAXTargetNotFound is returned in ax_only mode when no unique non-sensitive AX element matches.
	// In ax_only mode, resolution fails closed and NEVER uploads a screenshot to a cloud VLM.
	ErrAXTargetNotFound = errors.New("grounding: no matching accessibility target in ax_only mode")
	// ErrAXTargetAmbiguous is returned when multiple AX elements share the exact target name in ax_only mode.
	ErrAXTargetAmbiguous = errors.New("grounding: multiple matching accessibility targets in ax_only mode")
	// ErrHitTestSensitiveTarget is returned when a hit-test lands on a password or sensitive control.
	ErrHitTestSensitiveTarget = errors.New("grounding: target lies inside a sensitive/password element")
	// ErrNoGroundingSource is returned when neither AX nor VLM nor raw coordinate can resolve the target.
	ErrNoGroundingSource = errors.New("grounding: unable to resolve target from AX or VLM")
)

// Element is a pure-Go read-only UI control descriptor projected into desktop or frame coordinates.
// Keeping this decoupled from internal/platform/observe preserves Pure-Go Core Gate 2c.
type Element struct {
	ID          string      `json:"id"`
	Role        string      `json:"role"`
	Name        string      `json:"name"`
	ParentTitle string      `json:"parent_title,omitempty"`
	Bounds      domain.Rect `json:"bounds"`
	Enabled     bool        `json:"enabled"`
	Focused     bool        `json:"focused"`
	Sensitive   bool        `json:"sensitive"`
	Checked     *bool       `json:"checked,omitempty"`
}

// Center returns the midpoint of the element bounds.
func (e Element) Center() domain.Point {
	return domain.Point{
		X: e.Bounds.X + e.Bounds.Width/2,
		Y: e.Bounds.Y + e.Bounds.Height/2,
	}
}

// VLMResolver resolves a semantic target against a captured screenshot when AX cannot uniquely resolve it.
type VLMResolver interface {
	Resolve(ctx context.Context, target string, frameJPEG []byte) (domain.Point, float64, error)
}

// SpatialHint identifies a spoken directional disambiguation qualifier.
type SpatialHint string

const (
	SpatialNone   SpatialHint = ""
	SpatialLeft   SpatialHint = "left"
	SpatialRight  SpatialHint = "right"
	SpatialTop    SpatialHint = "top"
	SpatialBottom SpatialHint = "bottom"
)

const (
	spatialMinSeparationPx = 8.0
	rawPointCoveragePadPx  = 24.0
)

type spatialQualifier struct {
	token string
	hint  SpatialHint
	cjk   bool
}

// Ordered longest-first so "left one" / "leftmost" / "on the right" / "右边的" match before shorter stems.
var spatialQualifiers = []spatialQualifier{
	{token: "on the right", hint: SpatialRight},
	{token: "to the right", hint: SpatialRight},
	{token: "at the right", hint: SpatialRight},
	{token: "on the left", hint: SpatialLeft},
	{token: "to the left", hint: SpatialLeft},
	{token: "at the left", hint: SpatialLeft},
	{token: "at the bottom", hint: SpatialBottom},
	{token: "on the bottom", hint: SpatialBottom},
	{token: "at the top", hint: SpatialTop},
	{token: "on the top", hint: SpatialTop},
	{token: "on top", hint: SpatialTop},
	{token: "bottom wala", hint: SpatialBottom},
	{token: "bottom one", hint: SpatialBottom},
	{token: "rightmost", hint: SpatialRight},
	{token: "right wala", hint: SpatialRight},
	{token: "right one", hint: SpatialRight},
	{token: "leftmost", hint: SpatialLeft},
	{token: "left wala", hint: SpatialLeft},
	{token: "left one", hint: SpatialLeft},
	{token: "top wala", hint: SpatialTop},
	{token: "top one", hint: SpatialTop},
	{token: "izquierda", hint: SpatialLeft},
	{token: "derecha", hint: SpatialRight},
	{token: "rechts", hint: SpatialRight},
	{token: "gauche", hint: SpatialLeft},
	{token: "droite", hint: SpatialRight},
	{token: "bottom", hint: SpatialBottom},
	{token: "lower", hint: SpatialBottom},
	{token: "right", hint: SpatialRight},
	{token: "upper", hint: SpatialTop},
	{token: "links", hint: SpatialLeft},
	{token: "unten", hint: SpatialBottom},
	{token: "left", hint: SpatialLeft},
	{token: "oben", hint: SpatialTop},
	{token: "top", hint: SpatialTop},
	// CJK / Hangul qualifiers (matched without requiring whitespace separation).
	{token: "右边的", hint: SpatialRight, cjk: true},
	{token: "右侧的", hint: SpatialRight, cjk: true},
	{token: "左边的", hint: SpatialLeft, cjk: true},
	{token: "左侧的", hint: SpatialLeft, cjk: true},
	{token: "上面的", hint: SpatialTop, cjk: true},
	{token: "上方的", hint: SpatialTop, cjk: true},
	{token: "下面的", hint: SpatialBottom, cjk: true},
	{token: "下方的", hint: SpatialBottom, cjk: true},
	{token: "오른쪽의", hint: SpatialRight, cjk: true},
	{token: "아래쪽의", hint: SpatialBottom, cjk: true},
	{token: "왼쪽의", hint: SpatialLeft, cjk: true},
	{token: "위쪽의", hint: SpatialTop, cjk: true},
	{token: "右边", hint: SpatialRight, cjk: true},
	{token: "右侧", hint: SpatialRight, cjk: true},
	{token: "左边", hint: SpatialLeft, cjk: true},
	{token: "左侧", hint: SpatialLeft, cjk: true},
	{token: "上面", hint: SpatialTop, cjk: true},
	{token: "上方", hint: SpatialTop, cjk: true},
	{token: "下面", hint: SpatialBottom, cjk: true},
	{token: "下方", hint: SpatialBottom, cjk: true},
	{token: "오른쪽", hint: SpatialRight, cjk: true},
	{token: "아래쪽", hint: SpatialBottom, cjk: true},
	{token: "왼쪽", hint: SpatialLeft, cjk: true},
	{token: "위쪽", hint: SpatialTop, cjk: true},
	{token: "左の", hint: SpatialLeft, cjk: true},
	{token: "右の", hint: SpatialRight, cjk: true},
	{token: "上の", hint: SpatialTop, cjk: true},
	{token: "下の", hint: SpatialBottom, cjk: true},
}

// ResolveRequest carries all inputs for hybrid AX + L2 VLM coordinate grounding.
type ResolveRequest struct {
	Mode              string
	Target            string
	SpatialHint       SpatialHint
	RawPoint          *domain.Point
	Elements          []Element
	SnapshotTruncated bool
	FrameJPEG         []byte
	DisplayBounds     domain.Rect
	FrameWidth        int
	FrameHeight       int
}

// ResolveResult reports the grounded point, its provenance, and whether any screenshot was uploaded.
type ResolveResult struct {
	Point             domain.Point
	Source            string // "ax_exact", "ax_spatial", "vlm", "raw"
	MatchedElement    *Element
	Confidence        float64
	UploadedImage     bool
	SnapshotTruncated bool
}

// ExtractSpatialHint strips a prefix or suffix directional qualifier across EN/ZH/multi-locale
// phrases while preserving targets whose entire name is just the qualifier itself (e.g. "Right").
func ExtractSpatialHint(rawTarget string) (cleanTarget string, hint SpatialHint) {
	orig := ParseTargetName(rawTarget)
	if orig == "" {
		return "", SpatialNone
	}

	// Prefix matching (allowing optional leading "the " before a non-CJK spatial qualifier).
	prefixCand := orig
	if len(prefixCand) > 4 && strings.EqualFold(prefixCand[:4], "the ") {
		prefixCand = strings.TrimSpace(prefixCand[4:])
	}
	lowerPrefix := strings.ToLower(prefixCand)
	for _, q := range spatialQualifiers {
		if q.cjk {
			if strings.HasPrefix(prefixCand, q.token) {
				rem := strings.TrimSpace(prefixCand[len(q.token):])
				if rem != "" {
					return rem, q.hint
				}
				return orig, SpatialNone
			}
			continue
		}
		if len(lowerPrefix) < len(q.token) || !strings.HasPrefix(lowerPrefix, q.token) {
			continue
		}
		after := prefixCand[len(q.token):]
		if after == "" {
			// Entire target is just the spatial word (e.g. "Right", "the left one").
			return orig, SpatialNone
		}
		if !isSpaceByte(after[0]) {
			continue
		}
		rem := strings.TrimSpace(after)
		if rem != "" {
			return rem, q.hint
		}
		return orig, SpatialNone
	}

	// Suffix matching (stripping optional leading "the " when a suffix qualifier matches).
	lowerOrig := strings.ToLower(orig)
	for _, q := range spatialQualifiers {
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
				return orig, SpatialNone
			}
			continue
		}
		if len(lowerOrig) < len(q.token) || !strings.HasSuffix(lowerOrig, q.token) {
			continue
		}
		before := orig[:len(orig)-len(q.token)]
		if before == "" {
			return orig, SpatialNone
		}
		if !isSpaceByte(before[len(before)-1]) {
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
		return orig, SpatialNone
	}

	return orig, SpatialNone
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// SelectElementBySpatialHint picks the uniquely extreme candidate along the hinted axis when
// at least 2 valid candidates exist and the best candidate clears the runner-up by >= 8.0 px.
func SelectElementBySpatialHint(candidates []Element, hint SpatialHint) (Element, bool) {
	if len(candidates) < 2 || hint == SpatialNone {
		return Element{}, false
	}
	scoreFn := func(c Element) (float64, bool) {
		if !c.Bounds.Valid() {
			return 0, false
		}
		pt := c.Center()
		if !isFinitePoint(pt) {
			return 0, false
		}
		switch hint {
		case SpatialLeft:
			return -pt.X, true
		case SpatialRight:
			return pt.X, true
		case SpatialTop:
			return -pt.Y, true
		case SpatialBottom:
			return pt.Y, true
		default:
			return 0, false
		}
	}

	hasBest, hasSecond := false, false
	bestScore, secondScore := 0.0, 0.0
	var bestEl Element
	validCount := 0
	for _, cand := range candidates {
		sc, ok := scoreFn(cand)
		if !ok {
			continue
		}
		validCount++
		if !hasBest || sc > bestScore {
			if hasBest {
				secondScore = bestScore
				hasSecond = true
			}
			bestScore = sc
			bestEl = cand
			hasBest = true
		} else if !hasSecond || sc > secondScore {
			secondScore = sc
			hasSecond = true
		}
	}
	if validCount < 2 || !hasBest || !hasSecond {
		return Element{}, false
	}
	if bestScore-secondScore < spatialMinSeparationPx {
		return Element{}, false
	}
	return bestEl, true
}

// ParseTargetName strips optional @"..." or @... quoting conventions used in hybrid DSL actions.
func ParseTargetName(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "@") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "@"))
	}
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s)
}

// ProjectBoundsToFramePx converts an element rectangle in OS display coordinates into scaled
// screenshot pixel coordinates, clamping to [0, frameW] x [0, frameH].
func ProjectBoundsToFramePx(bounds, displayBounds domain.Rect, frameW, frameH int) domain.Rect {
	if !bounds.Valid() || !displayBounds.Valid() || frameW <= 0 || frameH <= 0 {
		return domain.Rect{}
	}
	sx := float64(frameW) / displayBounds.Width
	sy := float64(frameH) / displayBounds.Height
	x0 := clampFloat((bounds.X-displayBounds.X)*sx, 0, float64(frameW))
	y0 := clampFloat((bounds.Y-displayBounds.Y)*sy, 0, float64(frameH))
	x1 := clampFloat((bounds.X+bounds.Width-displayBounds.X)*sx, 0, float64(frameW))
	y1 := clampFloat((bounds.Y+bounds.Height-displayBounds.Y)*sy, 0, float64(frameH))
	if x1 <= x0 || y1 <= y0 {
		return domain.Rect{}
	}
	return domain.Rect{X: x0, Y: y0, Width: x1 - x0, Height: y1 - y0}
}

// ProjectElementsToFrame returns a copy of elements with Bounds projected into screenshot pixel space.
func ProjectElementsToFrame(elements []Element, displayBounds domain.Rect, frameW, frameH int) []Element {
	out := make([]Element, 0, len(elements))
	for _, el := range elements {
		proj := ProjectBoundsToFramePx(el.Bounds, displayBounds, frameW, frameH)
		if !proj.Valid() {
			continue
		}
		cp := el
		cp.Bounds = proj
		out = append(out, cp)
	}
	return out
}

// HitTest locates the smallest-area element whose Bounds contain pt.
// If any containing element is marked Sensitive, HitTest fails closed with ErrHitTestSensitiveTarget.
func HitTest(pt domain.Point, elements []Element) (*Element, error) {
	if !isFinitePoint(pt) {
		return nil, nil
	}
	var best *Element
	bestArea := math.MaxFloat64
	for i := range elements {
		el := elements[i]
		if !el.Bounds.Valid() || !el.Bounds.Contains(pt) {
			continue
		}
		if el.Sensitive {
			return nil, ErrHitTestSensitiveTarget
		}
		area := el.Bounds.Width * el.Bounds.Height
		if area < bestArea {
			cp := el
			best = &cp
			bestArea = area
		}
	}
	return best, nil
}

// ResolveTarget performs hybrid coordinate grounding:
//  1. When Mode != vlm_only and Target matches exactly 1 non-sensitive enabled AX element, snap to AX center.
//  2. When Mode == ax_only, fail closed without ever invoking the VLM or uploading FrameJPEG.
//  3. Otherwise invoke the L2 VLM resolver if provided, running pre-click HitTest before returning.
func ResolveTarget(ctx context.Context, vlm VLMResolver, req ResolveRequest) (ResolveResult, error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	switch mode {
	case "", ModeVLMOnly:
		mode = ModeVLMOnly
	case ModeAXThenVLM, "hybrid":
		mode = ModeAXThenVLM
	case ModeAXOnly:
		mode = ModeAXOnly
	default:
		return ResolveResult{}, ErrInvalidGroundingMode
	}
	elements := req.Elements
	if req.DisplayBounds.Valid() && req.FrameWidth > 0 && req.FrameHeight > 0 {
		elements = ProjectElementsToFrame(req.Elements, req.DisplayBounds, req.FrameWidth, req.FrameHeight)
	}

	target := ParseTargetName(req.Target)

	// Step 1: Exact full-name AX match first (preserves controls whose own Name contains ">",
	// e.g. "File > Export" or "Next >" — Pi Shard 2 P2-1), falling back to "ParentTitle > Name"
	// disambiguation and then spoken spatial qualifier extraction when no literal control matches.
	if mode != ModeVLMOnly && target != "" {
		var matches []Element
		usedParentQual := false
		hint := req.SpatialHint
		matchByNameOrParent := func(query string) ([]Element, bool) {
			var found []Element
			for _, el := range elements {
				if el.Sensitive || !el.Enabled || !el.Bounds.Valid() {
					continue
				}
				if strings.EqualFold(strings.TrimSpace(el.Name), query) {
					found = append(found, el)
				}
			}
			if len(found) > 0 {
				return found, false
			}
			if wantParent, wantName, ok := splitParentQualifiedTarget(query); ok {
				for _, el := range elements {
					if el.Sensitive || !el.Enabled || !el.Bounds.Valid() {
						continue
					}
					if strings.EqualFold(strings.TrimSpace(el.ParentTitle), wantParent) &&
						strings.EqualFold(strings.TrimSpace(el.Name), wantName) {
						found = append(found, el)
					}
				}
				return found, true
			}
			return nil, false
		}

		matches, usedParentQual = matchByNameOrParent(target)
		if len(matches) == 0 {
			cleanTarget, extractedHint := ExtractSpatialHint(target)
			if extractedHint != SpatialNone && cleanTarget != "" && !strings.EqualFold(cleanTarget, target) {
				matches, usedParentQual = matchByNameOrParent(cleanTarget)
				if hint == SpatialNone {
					hint = extractedHint
				}
			}
		}
		if len(matches) >= 2 && hint != SpatialNone {
			if mode == ModeAXOnly && req.SnapshotTruncated && !usedParentQual {
				return ResolveResult{}, ErrAXTargetAmbiguous
			}
			if chosen, ok := SelectElementBySpatialHint(matches, hint); ok {
				return resolveAXMatch(mode, chosen, "ax_spatial", elements, req)
			}
		}
		if len(matches) == 1 {
			// In ax_only mode with a truncated AX snapshot, an unqualified target could have
			// hidden duplicate siblings beyond the cap -> fail closed (Codex P1-8).
			if mode == ModeAXOnly && req.SnapshotTruncated && !usedParentQual {
				return ResolveResult{}, ErrAXTargetAmbiguous
			}
			return resolveAXMatch(mode, matches[0], "ax_exact", elements, req)
		}
		if mode == ModeAXOnly {
			if len(matches) > 1 {
				return ResolveResult{}, ErrAXTargetAmbiguous
			}
			return ResolveResult{}, ErrAXTargetNotFound
		}
	} else if mode == ModeAXOnly {
		return ResolveResult{}, ErrAXTargetNotFound
	}

	// Step 2: L2 VLM fallback (forbidden in ax_only).
	if vlm != nil && target != "" && len(req.FrameJPEG) > 0 {
		pt, conf, err := vlm.Resolve(ctx, target, req.FrameJPEG)
		if err == nil && isFinitePoint(pt) {
			hit, hitErr := HitTest(pt, elements)
			if hitErr != nil {
				return ResolveResult{}, hitErr
			}
			return ResolveResult{
				Point:          pt,
				Source:         "vlm",
				MatchedElement: hit,
				Confidence:     conf,
				UploadedImage:  true,
			}, nil
		}
		if err != nil && req.RawPoint == nil {
			return ResolveResult{}, err
		}
	}

	// Step 3: Raw coordinate with pre-click HitTest verification.
	if req.RawPoint != nil && isFinitePoint(*req.RawPoint) {
		hit, hitErr := HitTest(*req.RawPoint, elements)
		if hitErr != nil {
			return ResolveResult{}, hitErr
		}
		return ResolveResult{
			Point:          *req.RawPoint,
			Source:         "raw",
			MatchedElement: hit,
			Confidence:     0.5,
			UploadedImage:  false,
		}, nil
	}

	return ResolveResult{}, ErrNoGroundingSource
}

func resolveAXMatch(mode string, m Element, source string, elements []Element, req ResolveRequest) (ResolveResult, error) {
	pt := m.Center()
	if _, err := HitTest(pt, elements); err != nil {
		return ResolveResult{}, err
	}
	// Original-Point Coverage Guard (P1-6): in ax_then_vlm mode, never jump across the screen
	// from a valid control under RawPoint to a different AX element with the same target label.
	if mode == ModeAXThenVLM && req.RawPoint != nil && isFinitePoint(*req.RawPoint) && (req.RawPoint.X != 0 || req.RawPoint.Y != 0) {
		expanded := domain.Rect{
			X:      m.Bounds.X - rawPointCoveragePadPx,
			Y:      m.Bounds.Y - rawPointCoveragePadPx,
			Width:  m.Bounds.Width + 2*rawPointCoveragePadPx,
			Height: m.Bounds.Height + 2*rawPointCoveragePadPx,
		}
		if !expanded.Contains(*req.RawPoint) {
			hit, hitErr := HitTest(*req.RawPoint, elements)
			if hitErr != nil {
				return ResolveResult{}, hitErr
			}
			if hit != nil && (hit.ID != m.ID || hit.Bounds != m.Bounds) {
				return ResolveResult{
					Point:             *req.RawPoint,
					Source:            "raw",
					MatchedElement:    hit,
					Confidence:        0.5,
					UploadedImage:     false,
					SnapshotTruncated: req.SnapshotTruncated,
				}, nil
			}
		}
	}
	cp := m
	return ResolveResult{
		Point:             pt,
		Source:            source,
		MatchedElement:    &cp,
		Confidence:        1.0,
		UploadedImage:     false,
		SnapshotTruncated: req.SnapshotTruncated,
	}, nil
}

func splitParentQualifiedTarget(target string) (parent, name string, ok bool) {
	idx := strings.Index(target, ">")
	if idx <= 0 || idx >= len(target)-1 {
		return "", "", false
	}
	parent = strings.TrimSpace(target[:idx])
	name = strings.TrimSpace(target[idx+1:])
	if parent == "" || name == "" {
		return "", "", false
	}
	return parent, name, true
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func isFinitePoint(pt domain.Point) bool {
	return !math.IsNaN(pt.X) && !math.IsInf(pt.X, 0) && !math.IsNaN(pt.Y) && !math.IsInf(pt.Y, 0)
}
