// Package arena provides an offline, Zero-MyGo evaluation harness for the
// MiG-NJU/MiniSkydive Skydive-Arena benchmark.
//
// No third-party benchmark assets (Univer, Three.js, MuJoCo, Noto, or Kokoro
// audio bundles) are vendored into this repository; evaluators point this
// harness at a local checkout pinned to UpstreamCommit.
package arena

// Upstream identification and supported export schema versions.
const (
	UpstreamRepo       = "MiG-NJU/MiniSkydive"
	UpstreamSubdir     = "skydive-arena"
	UpstreamCommit     = "ff8065f836a608f6b2405676f773433ead688309"
	UpstreamCommitDate = "2026-12-23"

	// MaxExportFileBytes enforces a fail-closed upper bound on any single
	// Arena export, telemetry, or aggregated report JSON file (4 MiB).
	MaxExportFileBytes int64 = 4 << 20

	// ReportSchemaVersion versions Dive Makeup's aggregated Arena report JSON.
	ReportSchemaVersion = "1.0"
)

// SupportedExportVersions enumerates the upstream arena.js export versions
// accepted by the versioned parser.
var SupportedExportVersions = []string{"0.4", "0.5"}

// SupportedCupsVersions enumerates the standalone cups.html (A1) export
// versions accepted by the versioned parser.
var SupportedCupsVersions = []string{"A1-cups v1.1"}

// ThirdPartyNotice documents external components referenced by an upstream
// Skydive-Arena checkout. None of these assets are copied into Dive Makeup.
type ThirdPartyNotice struct {
	Component   string `json:"component"`
	TaskScope   string `json:"task_scope"`
	LicenseHint string `json:"license_hint"`
	Vendored    bool   `json:"vendored"`
}

// ThirdPartyNotices returns license boundary metadata for upstream Arena
// runtime dependencies.
func ThirdPartyNotices() []ThirdPartyNotice {
	return []ThirdPartyNotice{
		{
			Component:   "Univer Sheets",
			TaskScope:   "E2 desk (skydive-arena/desk/)",
			LicenseHint: "See upstream skydive-arena/desk/notices.txt (Apache-2.0 / bundled deps)",
			Vendored:    false,
		},
		{
			Component:   "Three.js",
			TaskScope:   "E4 robot (skydive-arena/robot/)",
			LicenseHint: "See upstream skydive-arena/robot/THREE-LICENSE.txt (MIT)",
			Vendored:    false,
		},
		{
			Component:   "MuJoCo WebAssembly",
			TaskScope:   "E4 robot (skydive-arena/robot/)",
			LicenseHint: "See upstream skydive-arena/robot/MUJOCO-LICENSE.txt (Apache-2.0)",
			Vendored:    false,
		},
		{
			Component:   "Noto Fonts & Kokoro TTS Audio",
			TaskScope:   "UI fonts & bilingual speech tracks",
			LicenseHint: "See upstream skydive-arena/NOTO-LICENSE.txt & voice/manifest.json",
			Vendored:    false,
		},
	}
}
