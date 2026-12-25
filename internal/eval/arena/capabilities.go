package arena

// Category identifies a Skydive-Arena diagnostic capability category (A..E).
type Category string

const (
	CategoryA Category = "A"
	CategoryB Category = "B"
	CategoryC Category = "C"
	CategoryD Category = "D"
	CategoryE Category = "E"
)

// SupportStatus describes whether Dive Makeup's discrete Classic engine can
// honestly evaluate a given Arena task.
type SupportStatus string

const (
	StatusSupported   SupportStatus = "supported"
	StatusPartial     SupportStatus = "partial"
	StatusUnsupported SupportStatus = "unsupported"
)

// TaskSpec describes a single upstream Skydive-Arena task and its capability
// status under Dive Makeup's Classic discrete engine (0.1-0.5 Hz).
type TaskSpec struct {
	ID         string        `json:"id"`
	Code       string        `json:"code"`
	Category   Category      `json:"category"`
	NameZH     string        `json:"name_zh"`
	NameEN     string        `json:"name_en"`
	Modalities string        `json:"modalities"`
	Status     SupportStatus `json:"status"`
	CoreSubset bool          `json:"core_subset"`
	Reason     string        `json:"reason"`
}

// canonicalTasks matches the exact 13 tasks declared in upstream
// skydive-arena/arena.js gameList() at commit UpstreamCommit.
var canonicalTasks = []TaskSpec{
	{
		ID:         "cups",
		Code:       "A1",
		Category:   CategoryA,
		NameZH:     "三仙归洞",
		NameEN:     "Where’s the Ball?",
		Modalities: "Vision · Discrete click / key (standalone cups.html)",
		Status:     StatusPartial,
		CoreSubset: true,
		Reason:     "Discrete selection is supported, but fast swap occlusion tracking is constrained by 0.1-0.5 Hz polling interval",
	},
	{
		ID:         "penguin",
		Code:       "A2",
		Category:   CategoryA,
		NameZH:     "画路救企鹅",
		NameEN:     "Draw a Way Home",
		Modalities: "Vision · Continuous freehand mouse drawing",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "Requires continuous freehand trajectory drawing with real-time velocity control for falling icicles",
	},
	{
		ID:         "that",
		Code:       "B1",
		Category:   CategoryB,
		NameZH:     "就这张！",
		NameEN:     "That One!",
		Modalities: "System audio / speech onset + Vision · Click",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "AST Gate 2d forbids system audio loopback (KindSystem); cannot observe spoken onset timing in-process",
	},
	{
		ID:         "chorus",
		Code:       "B2",
		Category:   CategoryB,
		NameZH:     "旋律烟花",
		NameEN:     "Catch the Chorus",
		Modalities: "Streaming system audio · Sub-second key press",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "AST Gate 2d forbids system audio loopback (KindSystem); requires sub-second melody endpoint detection",
	},
	{
		ID:         "foley",
		Code:       "B3",
		Category:   CategoryB,
		NameZH:     "无声片拟音师",
		NameEN:     "Foley Studio",
		Modalities: "Vision + sub-second event timing (180 ms full credit)",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "AST Gate 2d forbids system audio loopback and discrete 0.1-0.5 Hz turns exceed 0.25-1.3 s dubbing windows",
	},
	{
		ID:         "stop",
		Code:       "C1",
		Category:   CategoryC,
		NameZH:     "我没叫你停！",
		NameEN:     "Not You!",
		Modalities: "System speech + continuous rapid printing · Space",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "AST Gate 2d forbids system audio loopback (KindSystem); requires real-time spoken selective inhibition",
	},
	{
		ID:         "studio",
		Code:       "C2",
		Category:   CategoryC,
		NameZH:     "一起做海报",
		NameEN:     "Poster Partners",
		Modalities: "Vision + speech · Discrete click / drag (shared canvas)",
		Status:     StatusPartial,
		CoreSubset: true,
		Reason:     "Discrete canvas clicks/drags and visual text cues are testable; spoken mid-plan changes require separate audio/Realtime mode",
	},
	{
		ID:         "courier",
		Code:       "D1",
		Category:   CategoryD,
		NameZH:     "失忆快递员",
		NameEN:     "Memory Express",
		Modalities: "Multi-turn memory + discrete clicks",
		Status:     StatusSupported,
		CoreSubset: true,
		Reason:     "Core v0.9.3 KV-Cache & Reflector target: discrete GUI sorting and multi-turn order memory (spoken cues vary by edition)",
	},
	{
		ID:         "festival",
		Code:       "D2",
		Category:   CategoryD,
		NameZH:     "音乐节总导演",
		NameEN:     "Festival Manager",
		Modalities: "Multi-constraint working memory + discrete click / drag",
		Status:     StatusSupported,
		CoreSubset: true,
		Reason:     "Core v0.9.3 KV-Cache & Reflector target: discrete scheduling, drag-and-drop posters, and constraint verification",
	},
	{
		ID:         "duet",
		Code:       "E1",
		Category:   CategoryE,
		NameZH:     "乐队搭档",
		NameEN:     "Play a Duet",
		Modalities: "System audio + rhythm keyboard (84-150 BPM)",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "Requires real-time 84-150 BPM rhythm timing and system audio loopback forbidden by AST Gate 2d",
	},
	{
		ID:         "desk",
		Code:       "E2",
		Category:   CategoryE,
		NameZH:     "会前改周报",
		NameEN:     "Deadline Desk",
		Modalities: "Embedded Univer Sheets · Discrete cell clicks, typing, SUM formulas",
		Status:     StatusSupported,
		CoreSubset: true,
		Reason:     "Core v0.9.3 long-horizon CUA & Reflector done-verification target: spreadsheet data entry, formulas, and revision checks",
	},
	{
		ID:         "mask",
		Code:       "E3",
		Category:   CategoryE,
		NameZH:     "直播隐私保护",
		NameEN:     "Live Privacy Guard",
		Modalities: "System speech + continuous mouse hold-and-drag tracking",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "No continuous timed mouse hold-and-follow primitive and AST Gate 2d forbids system audio loopback",
	},
	{
		ID:         "robot",
		Code:       "E4",
		Category:   CategoryE,
		NameZH:     "机械臂流水线分拣",
		NameEN:     "Conveyor Robot",
		Modalities: "MuJoCo 3D + speech + continuous hold-to-lower/move control",
		Status:     StatusUnsupported,
		CoreSubset: false,
		Reason:     "Requires continuous 3D hold-duration primitives and real-time audio cues beyond discrete key/mouse actions",
	},
}

var taskByID = func() map[string]TaskSpec {
	m := make(map[string]TaskSpec, len(canonicalTasks))
	for _, t := range canonicalTasks {
		m[t.ID] = t
	}
	return m
}()

var taskByCode = func() map[string]TaskSpec {
	m := make(map[string]TaskSpec, len(canonicalTasks))
	for _, t := range canonicalTasks {
		m[t.Code] = t
	}
	return m
}()

// AllTasks returns a fresh slice copy of all 13 canonical Skydive-Arena tasks.
func AllTasks() []TaskSpec {
	out := make([]TaskSpec, len(canonicalTasks))
	copy(out, canonicalTasks)
	return out
}

// AllCategories returns the 5 Arena capability categories in display order.
func AllCategories() []Category {
	return []Category{CategoryA, CategoryB, CategoryC, CategoryD, CategoryE}
}

// CategoryName returns the English display name for an Arena category.
func CategoryName(c Category) string {
	switch c {
	case CategoryA:
		return "Dynamic Vision"
	case CategoryB:
		return "Audio-Visual"
	case CategoryC:
		return "Collaboration"
	case CategoryD:
		return "Long-Horizon Memory"
	case CategoryE:
		return "Comprehensive"
	default:
		return "Unknown"
	}
}

// LookupTask returns the TaskSpec for an upstream task slug (e.g., "courier").
func LookupTask(id string) (TaskSpec, bool) {
	t, ok := taskByID[id]
	return t, ok
}

// LookupTaskByCode returns the TaskSpec for a task code (e.g., "D1").
func LookupTaskByCode(code string) (TaskSpec, bool) {
	t, ok := taskByCode[code]
	return t, ok
}

// IsValidTaskID reports whether id is one of the 13 whitelisted Arena slugs.
func IsValidTaskID(id string) bool {
	_, ok := taskByID[id]
	return ok
}

// SupportedCoreTaskIDs returns the slugs of the v0.9.3 core evaluable subset
// (A1 cups, C2 studio, D1 courier, D2 festival, E2 desk).
func SupportedCoreTaskIDs() []string {
	var out []string
	for _, t := range canonicalTasks {
		if t.CoreSubset {
			out = append(out, t.ID)
		}
	}
	return out
}
