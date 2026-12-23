package ui

import (
	"embed"
	"log/slog"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/web-casa/divemakeup/internal/engine/tutor"
)

// Original Clean-Room Fluent-style illustrations and color icons (generated for Dive Makeup,
// Apache-2.0). Bitmaps are palette-compressed PNGs decoded lazily on first use and shared
// read-only across every window.
//
//go:embed assets/*.png
var assetFS embed.FS

// Asset names (file stem inside internal/ui/assets).
const (
	artOnbWelcome     = "onb-welcome"
	artOnbPermissions = "onb-permissions"
	artOnbProvider    = "onb-provider"
	artOnbPractice    = "onb-practice"
	artOnbComplete    = "onb-complete"
	artEmptyReplay    = "empty-replay"
	artEmptyKey       = "empty-key"
	artEmptyScreen    = "empty-screen"
	artEmptyTasks     = "empty-tasks"
	artSandboxFlyer   = "sb-flyer"
	artSandboxConsole = "sb-console"
	artSandboxForm    = "sb-form"

	icoNavGeneral  = "nav-general"
	icoNavModels   = "nav-models"
	icoNavScreen   = "nav-screen"
	icoNavVoice    = "nav-voice"
	icoNavPrivacy  = "nav-privacy"
	icoNavPractice = "nav-practice"
	icoNavAbout    = "nav-about"
	icoValReadOnly = "val-readonly"
	icoValSandbox  = "val-sandbox"
	icoValStop     = "val-stop"
)

var (
	assetMu    sync.Mutex
	assetCache = map[string]*ui.Bitmap{}
)

// assetBitmap returns the decoded embedded bitmap for name, or nil when it is missing or corrupt
// (callers simply skip drawing; art is never load-bearing for any control or safety path).
func assetBitmap(name string) *ui.Bitmap {
	assetMu.Lock()
	defer assetMu.Unlock()
	if bm, ok := assetCache[name]; ok {
		return bm
	}
	data, err := assetFS.ReadFile("assets/" + name + ".png")
	if err != nil {
		slog.Warn("ui asset missing", "name", name)
		assetCache[name] = nil
		return nil
	}
	bm, err := ui.DecodeBitmap(data)
	if err != nil {
		slog.Warn("ui asset decode failed", "name", name, "err", err)
		assetCache[name] = nil
		return nil
	}
	assetCache[name] = bm
	return bm
}

// renderArt places an embedded illustration at the given display size (DIPs), contained.
func renderArt(name string, w, h float32) {
	bm := assetBitmap(name)
	if bm == nil {
		return
	}
	ui.Image(bm).Fit(ui.Contain).Style(s.Width(w), s.Height(h), s.NoShrink(true))
}

// Clean-room Terminal Wayfinding monochrome vector icons replacing legacy glossy 3D nav bitmaps.
var (
	svgWayfindingGeneral  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="4" y1="7" x2="20" y2="7"/><circle cx="9" cy="7" r="2.2" fill="currentColor" stroke="none"/><line x1="4" y1="17" x2="20" y2="17"/><circle cx="15" cy="17" r="2.2" fill="currentColor" stroke="none"/></svg>`))
	svgWayfindingModels   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l2.2 6.2L20.5 11.5l-6.3 2.3L12 20l-2.2-6.2L3.5 11.5l6.3-2.3L12 3z"/></svg>`))
	svgWayfindingScreen   = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="4" width="18" height="12" rx="2"/><line x1="8" y1="20" x2="16" y2="20"/><line x1="12" y1="16" x2="12" y2="20"/></svg>`))
	svgWayfindingVoice    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="3" width="6" height="11" rx="3"/><path d="M5 11a7 7 0 0 0 14 0"/><line x1="12" y1="18" x2="12" y2="21"/></svg>`))
	svgWayfindingPrivacy  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 3l7 3v5c0 4.6-2.9 8.6-7 10-4.1-1.4-7-5.4-7-10V6l7-3z"/></svg>`))
	svgWayfindingPractice = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="6 4 20 12 6 20 6 4"/></svg>`))
	svgWayfindingAbout    = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/><line x1="12" y1="11" x2="12" y2="16"/><circle cx="12" cy="7.8" r="1" fill="currentColor" stroke="none"/></svg>`))
	svgWayfindingStop     = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="6" y="6" width="12" height="12" rx="2"/></svg>`))
)

func wayfindingNavSVG(name string) *ui.SVG {
	switch name {
	case icoNavGeneral:
		return svgWayfindingGeneral
	case icoNavModels:
		return svgWayfindingModels
	case icoNavScreen:
		return svgWayfindingScreen
	case icoNavVoice:
		return svgWayfindingVoice
	case icoNavPrivacy, icoValReadOnly:
		return svgWayfindingPrivacy
	case icoNavPractice, icoValSandbox:
		return svgWayfindingPractice
	case icoNavAbout:
		return svgWayfindingAbout
	case icoValStop:
		return svgWayfindingStop
	default:
		return nil
	}
}

// renderNavIcon places a monochrome Wayfinding vector icon (or embedded bitmap fallback) at size×size DIPs.
func renderNavIcon(name string, size float32) {
	renderNavIconTinted(name, size, tokInkPrimary)
}

// renderNavIconTinted draws the named Wayfinding vector icon using fg, falling back to embedded PNG.
func renderNavIconTinted(name string, size float32, fg s.Color) {
	if svg := wayfindingNavSVG(name); svg != nil {
		ui.Icon(svg).Style(s.Width(size), s.Height(size), s.TextColor(fg), s.NoShrink(true))
		return
	}
	bm := assetBitmap(name)
	if bm == nil {
		ui.Box().Style(s.Width(size), s.Height(size), s.NoShrink(true))
		return
	}
	ui.Image(bm).Fit(ui.Contain).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}

// sandboxArtFor maps a practice sandbox ID to its illustration.
func sandboxArtFor(id string) string {
	switch id {
	case tutor.SandboxGuideFinderID:
		return artSandboxConsole
	case tutor.SandboxMockFormID:
		return artSandboxForm
	default:
		return artSandboxFlyer
	}
}

// renderSandboxThumb draws a sandbox illustration inside a neutral Wayfinding tile.
func renderSandboxThumb(id string) {
	ui.Box().Style(
		s.Width(68), s.Height(48), s.NoShrink(true), s.Radius(10),
		s.Align(s.Center), s.Justify(s.Center),
		s.Background(tokSurfaceSubtle),
		s.BorderWidth(1),
		s.BorderColor(tokBorder),
	).Children(func() {
		renderArt(sandboxArtFor(id), 60, 40)
	})
}

var (
	appIconOnce sync.Once
	appIconRaw  []byte
)

// appIconPNGBytes returns the embedded 256x256 Dive Makeup icon PNG bytes.
func appIconPNGBytes() []byte {
	appIconOnce.Do(func() {
		data, err := assetFS.ReadFile("assets/app-icon.png")
		if err != nil {
			slog.Warn("embedded app-icon.png missing", "err", err)
			return
		}
		appIconRaw = data
	})
	return appIconRaw
}

// applyWindowAppIcon sets the Dive Makeup brand logo on the native window titlebar and taskbar
// (Win32 WM_SETICON ICON_SMALL + ICON_BIG and Linux window icon) alongside PE .rsrc embedding.
func applyWindowAppIcon(w *mygo.Window) {
	if w == nil {
		return
	}
	if raw := appIconPNGBytes(); len(raw) > 0 {
		_ = w.SetIcon(raw)
	}
}
