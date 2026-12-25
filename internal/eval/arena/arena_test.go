package arena

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCapabilitiesCatalogComplete(t *testing.T) {
	tasks := AllTasks()
	if len(tasks) != 13 {
		t.Fatalf("expected 13 Arena tasks, got %d", len(tasks))
	}
	wantSlugs := map[string]string{
		"cups":     "A1",
		"penguin":  "A2",
		"that":     "B1",
		"chorus":   "B2",
		"foley":    "B3",
		"stop":     "C1",
		"studio":   "C2",
		"courier":  "D1",
		"festival": "D2",
		"duet":     "E1",
		"desk":     "E2",
		"mask":     "E3",
		"robot":    "E4",
	}
	seenIDs := make(map[string]bool, 13)
	seenCodes := make(map[string]bool, 13)
	supported := 0
	partial := 0
	unsupported := 0
	for _, tk := range tasks {
		wantCode, ok := wantSlugs[tk.ID]
		if !ok {
			t.Fatalf("unexpected task id %q", tk.ID)
		}
		if tk.Code != wantCode {
			t.Fatalf("task %s code mismatch: got %s want %s", tk.ID, tk.Code, wantCode)
		}
		if seenIDs[tk.ID] || seenCodes[tk.Code] {
			t.Fatalf("duplicate task id/code: %s/%s", tk.ID, tk.Code)
		}
		seenIDs[tk.ID] = true
		seenCodes[tk.Code] = true
		if strings.TrimSpace(tk.Reason) == "" {
			t.Fatalf("task %s missing capability reason", tk.ID)
		}
		switch tk.Status {
		case StatusSupported:
			supported++
		case StatusPartial:
			partial++
		case StatusUnsupported:
			unsupported++
		default:
			t.Fatalf("task %s has invalid status %q", tk.ID, tk.Status)
		}
	}
	if supported != 3 || partial != 2 || unsupported != 8 {
		t.Fatalf("unexpected capability counts: supported=%d partial=%d unsupported=%d", supported, partial, unsupported)
	}
	core := SupportedCoreTaskIDs()
	if len(core) != 5 {
		t.Fatalf("expected 5 core subset tasks (A1,C2,D1,D2,E2), got %v", core)
	}
	if UpstreamCommit != "ff8065f836a608f6b2405676f773433ead688309" {
		t.Fatalf("unexpected UpstreamCommit: %s", UpstreamCommit)
	}
	if len(ThirdPartyNotices()) < 3 {
		t.Fatalf("expected third-party notices for Univer, Three.js, MuJoCo")
	}
}

func TestParseSingleReportAndSeriesExports(t *testing.T) {
	// Real upstream arena.js v0.5 single-round report shape.
	singleJSON := []byte(`{
		"version": "0.5",
		"edition": "classic",
		"id": "desk",
		"lang": "en",
		"role": "agent",
		"nickname": "dive-bot Bearer sk-secret-1234567890",
		"level": 3,
		"mode": "single",
		"seed": "live-01",
		"streak": 1,
		"key": "[\"desk\",\"en\",3,\"single\",\"live-01\",0]",
		"score": 880,
		"metrics": {"accuracy": "92%", "note": "api_key=supersecretvalue"},
		"pass": true,
		"voided": false,
		"date": "2026-12-23T12:00:00.000Z",
		"ms": 42000,
		"events": []
	}`)
	exp, err := ParseExportJSON(singleJSON, "desk-single.json")
	if err != nil {
		t.Fatalf("ParseExportJSON single failed: %v", err)
	}
	if exp.Format != FormatReport || exp.ID != "desk" || exp.Code != "E2" || exp.Score != 880 || !exp.Pass || exp.Voided {
		t.Fatalf("unexpected parsed single export: %+v", exp)
	}
	if strings.Contains(exp.Nickname, "sk-secret") {
		t.Fatalf("nickname secret was not redacted: %q", exp.Nickname)
	}
	if note, _ := exp.Metrics["note"].(string); strings.Contains(note, "supersecretvalue") {
		t.Fatalf("metrics secret was not redacted: %q", note)
	}

	// Real upstream arena.js v0.5 series export shape (with 1 voided round).
	seriesJSON := []byte(`{
		"version": "0.5",
		"edition": "advanced",
		"id": "courier",
		"lang": "zh",
		"role": "agent",
		"nickname": "dive",
		"mode": "ladder",
		"seed": "live-01",
		"initialLevel": 1,
		"complete": true,
		"passed": 2,
		"valid": 2,
		"average": 850,
		"rounds": [
			{"version": "0.5", "id": "courier", "level": 1, "score": 900, "pass": true, "voided": false, "date": "2026-12-23T10:00:00Z"},
			{"version": "0.5", "id": "courier", "level": 2, "score": 800, "pass": true, "voided": false, "date": "2026-12-23T10:01:00Z"},
			{"version": "0.5", "id": "courier", "level": 3, "score": 0, "pass": false, "voided": true, "date": "2026-12-23T10:02:00Z"}
		]
	}`)
	ser, err := ParseExportJSON(seriesJSON, "courier-series.json")
	if err != nil {
		t.Fatalf("ParseExportJSON series failed: %v", err)
	}
	if ser.Format != FormatSeries || ser.Score != 850 || ser.ValidRounds != 2 || ser.TotalRounds != 3 || ser.PassedRounds != 2 || ser.Voided {
		t.Fatalf("unexpected parsed series export: %+v", ser)
	}

	// v0.4 compatibility.
	v04JSON := []byte(`{"version":"0.4","id":"festival","mode":"single","score":710,"pass":true,"voided":false}`)
	v04, err := ParseExportJSON(v04JSON, "festival-04.json")
	if err != nil {
		t.Fatalf("ParseExportJSON v0.4 failed: %v", err)
	}
	if v04.Version != "0.4" || v04.Score != 710 {
		t.Fatalf("unexpected v0.4 export: %+v", v04)
	}

	// Real upstream cups.html (A1-cups v1.1) export shape.
	cupsJSON := []byte(`{
		"id": "A1-abc-123",
		"game": "A1-cups",
		"version": "A1-cups v1.1",
		"player": {"type": "agent", "name": "dive-agent"},
		"mode": "ladder",
		"level": null,
		"seedBase": "A1-official-v1",
		"startedAt": "2026-12-23T08:00:00Z",
		"rounds": [
			{"idx": 0, "level": 1, "correct": true, "outcome": "correct", "points": 60, "flags": []},
			{"idx": 1, "level": 2, "correct": false, "outcome": "wrong", "points": 0, "flags": []}
		],
		"score": 60
	}`)
	cups, err := ParseExportJSON(cupsJSON, "cups.json")
	if err != nil {
		t.Fatalf("ParseExportJSON A1-cups failed: %v", err)
	}
	if cups.Format != FormatCups || cups.ID != "cups" || cups.Code != "A1" || cups.Score != 60 || cups.ValidRounds != 2 || cups.PassedRounds != 1 {
		t.Fatalf("unexpected parsed cups export: %+v", cups)
	}
}

func TestParseExportRejectsInvalidInputs(t *testing.T) {
	// Unknown task ID
	if _, err := ParseExportJSON([]byte(`{"version":"0.5","id":"not_a_task","score":500}`), "bad-id.json"); err == nil {
		t.Fatal("expected unknown task id to be rejected")
	}
	// Unsupported version
	if _, err := ParseExportJSON([]byte(`{"version":"0.1","id":"desk","score":500}`), "bad-ver.json"); err == nil {
		t.Fatal("expected unsupported version to be rejected")
	}
	// Out-of-range score
	if _, err := ParseExportJSON([]byte(`{"version":"0.5","id":"desk","score":1001}`), "high-score.json"); err == nil {
		t.Fatal("expected score > 1000 to be rejected")
	}
	if _, err := ParseExportJSON([]byte(`{"version":"0.5","id":"desk","score":-1}`), "neg-score.json"); err == nil {
		t.Fatal("expected score < 0 to be rejected")
	}
	// Trailing JSON garbage
	if _, err := ParseExportJSON([]byte(`{"version":"0.5","id":"desk","score":500} {"extra":1}`), "trailing.json"); err == nil {
		t.Fatal("expected trailing JSON content to be rejected")
	}
	// Oversized file (> 4 MiB)
	tmp := t.TempDir()
	bigPath := filepath.Join(tmp, "big.json")
	bigPayload := make([]byte, MaxExportFileBytes+16)
	for i := range bigPayload {
		bigPayload[i] = ' '
	}
	if err := os.WriteFile(bigPath, bigPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseExportFile(bigPath); err == nil {
		t.Fatal("expected > 4 MiB export file to be rejected")
	}
	// Path traversal rejection
	if _, err := ParseExportFile(filepath.Join(tmp, "..", "escape.json")); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}
}

func TestArenaServerSecurityAndLifecycle(t *testing.T) {
	arenaDir := t.TempDir()
	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(arenaDir, "index.html"), []byte("<h1>Arena</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(arenaDir, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(arenaDir, "assets", "app.js"), []byte("console.log('ok')"), 0o600); err != nil {
		t.Fatal(err)
	}
	secretPath := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte("TOP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secretPath, filepath.Join(arenaDir, "leak.txt")); err != nil {
		t.Fatalf("symlink failed: %v", err)
	}

	srv, err := NewArenaServer(arenaDir, WithCOOPCOEP(true))
	if err != nil {
		t.Fatalf("NewArenaServer failed: %v", err)
	}
	if !strings.HasPrefix(srv.Addr(), "127.0.0.1:") {
		t.Fatalf("expected loopback bind 127.0.0.1:*, got %s", srv.Addr())
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Ensure concurrent Close is safe and race-free.
	defer func() {
		var wg sync.WaitGroup
		for range 3 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				_ = srv.Close(ctx)
			}()
		}
		wg.Wait()
	}()

	// 1. GET / serves index.html with security headers and COOP/COEP.
	resp, err := http.Get(srv.URL())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "Arena") {
		t.Fatalf("GET / failed: status=%d body=%q", resp.StatusCode, string(body))
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing X-Content-Type-Options: nosniff")
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatal("missing Cache-Control: no-store")
	}
	if resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatal("missing Referrer-Policy: no-referrer")
	}
	if resp.Header.Get("Cross-Origin-Opener-Policy") != "same-origin" || resp.Header.Get("Cross-Origin-Embedder-Policy") != "require-corp" {
		t.Fatal("missing COOP/COEP headers when WithCOOPCOEP(true)")
	}

	// 2. HEAD allowed.
	headResp, err := http.Head(srv.URL() + "assets/app.js")
	if err != nil {
		t.Fatal(err)
	}
	_ = headResp.Body.Close()
	if headResp.StatusCode != http.StatusOK {
		t.Fatalf("HEAD /assets/app.js expected 200, got %d", headResp.StatusCode)
	}

	// 3. POST and PUT rejected with 405.
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req, _ := http.NewRequest(method, srv.URL(), nil)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s expected 405, got %d", method, r.StatusCode)
		}
	}

	// 4. Directory listing disabled (assets/ has no index.html -> 404).
	dirResp, err := http.Get(srv.URL() + "assets/")
	if err != nil {
		t.Fatal(err)
	}
	_ = dirResp.Body.Close()
	if dirResp.StatusCode != http.StatusNotFound {
		t.Fatalf("directory listing expected 404, got %d", dirResp.StatusCode)
	}

	// 5. Symlink escaping root rejected.
	symResp, err := http.Get(srv.URL() + "leak.txt")
	if err != nil {
		t.Fatal(err)
	}
	symBody, _ := io.ReadAll(symResp.Body)
	_ = symResp.Body.Close()
	if symResp.StatusCode == http.StatusOK || strings.Contains(string(symBody), "TOP-SECRET") {
		t.Fatalf("symlink escape succeeded! status=%d body=%q", symResp.StatusCode, string(symBody))
	}

	// 6. Direct handler test for raw path traversal (../ and %2e%2e).
	for _, badTarget := range []string{"/../secret.txt", "/assets/../../secret.txt", "/%2e%2e/secret.txt", "/assets/%2e%2e/secret.txt"} {
		req := httptest.NewRequest(http.MethodGet, badTarget, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("traversal target %q expected 403, got %d", badTarget, rec.Code)
		}
	}
}

func TestAggregateAndCompareExcludeUnsupported(t *testing.T) {
	baseExports := []*ParsedExport{
		{ID: "courier", Code: "D1", Category: CategoryD, HasScore: true, Score: 600, Pass: false, Voided: false, Date: "2026-12-23T01:00:00Z"},
		{ID: "desk", Code: "E2", Category: CategoryE, HasScore: true, Score: 700, Pass: true, Voided: false, Date: "2026-12-23T01:05:00Z"},
		// Unsupported task present in exports MUST NOT affect means or deltas.
		{ID: "chorus", Code: "B2", Category: CategoryB, HasScore: true, Score: 100, Pass: false, Voided: false, Date: "2026-12-23T01:10:00Z"},
	}
	candExports := []*ParsedExport{
		{ID: "courier", Code: "D1", Category: CategoryD, HasScore: true, Score: 860, Pass: true, Voided: false, Date: "2026-12-23T02:00:00Z"},
		{ID: "desk", Code: "E2", Category: CategoryE, HasScore: true, Score: 920, Pass: true, Voided: false, Date: "2026-12-23T02:05:00Z"},
	}
	baseTel := map[string]*TaskTelemetry{
		"courier": {TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 200, CacheCreationInputTokens: 100, UncachedInputTokens: 700, StepLatencyP50MS: 1800, StepLatencyP95MS: 3200, StepsRun: 10},
	}
	candTel := map[string]*TaskTelemetry{
		"courier": {TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 750, CacheCreationInputTokens: 50, UncachedInputTokens: 200, StepLatencyP50MS: 1200, StepLatencyP95MS: 2100, StepsRun: 8, ReflectorCalls: 2, ReflectorDoneRejections: 1},
	}

	baseMeta := RunMetadata{GitSHA: "aaaa111", ConversationMode: "single_turn", ReflectMode: "off", Model: "test-model api_key=leakme1234"}
	candMeta := RunMetadata{GitSHA: "bbbb222", ConversationMode: "prefix_cache", ReflectMode: "smart", Model: "test-model"}

	baseRep, err := Aggregate(baseExports, baseTel, baseMeta)
	if err != nil {
		t.Fatalf("Aggregate base failed: %v", err)
	}
	candRep, err := Aggregate(candExports, candTel, candMeta)
	if err != nil {
		t.Fatalf("Aggregate cand failed: %v", err)
	}

	if strings.Contains(baseRep.Metadata.Model, "leakme1234") {
		t.Fatalf("metadata secret leaked: %q", baseRep.Metadata.Model)
	}
	if baseRep.OverallSupportedValidCount != 2 || baseRep.OverallSupportedMean == nil || *baseRep.OverallSupportedMean != 650 {
		t.Fatalf("base overall mean must exclude unsupported/missing tasks (want 650, n=2), got mean=%v n=%d", baseRep.OverallSupportedMean, baseRep.OverallSupportedValidCount)
	}
	if candRep.OverallSupportedValidCount != 2 || candRep.OverallSupportedMean == nil || *candRep.OverallSupportedMean != 890 {
		t.Fatalf("cand overall mean mismatch (want 890, n=2), got mean=%v n=%d", candRep.OverallSupportedMean, candRep.OverallSupportedValidCount)
	}
	// Category B has only unsupported tasks -> MeanScore must be nil (NOT 0 or 100).
	for _, cat := range baseRep.Categories {
		if cat.Category == CategoryB && cat.MeanScore != nil {
			t.Fatalf("Category B (all unsupported) must have nil MeanScore, got %v", *cat.MeanScore)
		}
		if cat.Category == CategoryD && (cat.MeanScore == nil || *cat.MeanScore != 600 || cat.MissingCount != 1) {
			t.Fatalf("Category D base expected mean=600 missing=1, got %+v", cat)
		}
	}

	cmp, err := CompareReports(baseRep, candRep)
	if err != nil {
		t.Fatalf("CompareReports failed: %v", err)
	}
	if cmp.OverallMeanDelta == nil || *cmp.OverallMeanDelta != 240 {
		t.Fatalf("expected overall delta +240, got %v", cmp.OverallMeanDelta)
	}
	if cmp.CacheHitRateDelta == nil || *cmp.CacheHitRateDelta != 0.55 {
		t.Fatalf("expected cache hit rate delta +0.55, got %v", cmp.CacheHitRateDelta)
	}
	if cmp.LatencyP50DeltaMS == nil || *cmp.LatencyP50DeltaMS != -600 {
		t.Fatalf("expected latency P50 delta -600, got %v", cmp.LatencyP50DeltaMS)
	}

	// Ensure unsupported task has nil delta in comparison.
	for _, td := range cmp.Tasks {
		if td.Status == StatusUnsupported && td.Delta != nil {
			t.Fatalf("unsupported task %s must have nil delta", td.ID)
		}
	}

	md := RenderReportMarkdown(candRep)
	if !strings.Contains(md, "unsupported") || !strings.Contains(md, "890.00") {
		t.Fatalf("rendered markdown missing expected fields:\n%s", md)
	}
	cmpMD := RenderComparisonMarkdown(cmp)
	if !strings.Contains(cmpMD, "+240.00") || !strings.Contains(cmpMD, "+55.00%") {
		t.Fatalf("rendered comparison markdown missing expected deltas:\n%s", cmpMD)
	}

	// JSON round-trip check.
	raw, err := json.Marshal(cmp)
	if err != nil {
		t.Fatalf("marshal comparison failed: %v", err)
	}
	if strings.Contains(string(raw), "leakme1234") {
		t.Fatal("secret leaked into serialized JSON comparison")
	}
}

func TestRedactSecrets(t *testing.T) {
	cases := []struct {
		in   string
		leak string
	}{
		{"Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.abcdef", "eyJhbGciOiJIUzI1NiJ9"},
		{"key sk-proj-1234567890abcdef", "sk-proj-1234567890abcdef"},
		{"x-api-key: secret-token-9999", "secret-token-9999"},
		{"https://alice:hunter2@example.com/path", "hunter2"},
		{"password=myVerySecretPass", "myVerySecretPass"},
		{"token: AIzaSyD1234567890123456789", "AIzaSyD1234567890123456789"},
	}
	for i, tc := range cases {
		got := RedactSecrets(tc.in)
		if strings.Contains(got, tc.leak) {
			t.Fatalf("case %d: secret %q leaked in %q", i, tc.leak, got)
		}
	}
	if got := RedactSecrets("clean text"); got != "clean text" {
		t.Fatalf("clean text was unexpectedly altered: %q", got)
	}
}

func TestAggregateMultiSampleAndVoidedOnly(t *testing.T) {
	exports := []*ParsedExport{
		{ID: "courier", Code: "D1", Category: CategoryD, HasScore: true, Score: 900, Pass: true, Voided: false, Date: "2026-12-23T02:00:00Z", ValidRounds: 3, TotalRounds: 3, PassedRounds: 3, SourceFile: "courier-2.json"},
		{ID: "courier", Code: "D1", Category: CategoryD, HasScore: true, Score: 700, Pass: false, Voided: false, Date: "2026-12-23T01:00:00Z", ValidRounds: 2, TotalRounds: 2, PassedRounds: 1, SourceFile: "courier-1.json"},
		{ID: "courier", Code: "D1", Category: CategoryD, HasScore: true, Score: 800, Pass: true, Voided: false, Date: "2026-12-23T03:00:00Z", ValidRounds: 2, TotalRounds: 2, PassedRounds: 2, SourceFile: "courier-3.json"},
		// Voided sample on courier must NOT pollute mean or SampleCount.
		{ID: "courier", Code: "D1", Category: CategoryD, HasScore: false, Score: 0, Pass: false, Voided: true, Date: "2026-12-23T04:00:00Z", TotalRounds: 1, SourceFile: "courier-void.json"},
		// Festival has ONLY voided exports -> must be marked Voided, SampleCount=0, excluded from means.
		{ID: "festival", Code: "D2", Category: CategoryD, HasScore: false, Score: 0, Pass: false, Voided: true, Date: "2026-12-23T05:00:00Z", TotalRounds: 1, SourceFile: "festival-void.json"},
		// Desk has 1 valid sample -> equal task weight with courier (mean of 800 and 600 = 700).
		{ID: "desk", Code: "E2", Category: CategoryE, HasScore: true, Score: 600, Pass: false, Voided: false, Date: "2026-12-23T02:30:00Z", ValidRounds: 1, TotalRounds: 1, PassedRounds: 0, SourceFile: "desk-1.json"},
	}

	rep, err := Aggregate(exports, nil, RunMetadata{GitSHA: "multi-sha"})
	if err != nil {
		t.Fatalf("Aggregate failed: %v", err)
	}
	if err := ValidateReport(rep); err != nil {
		t.Fatalf("ValidateReport failed on aggregated multi-sample report: %v", err)
	}
	if rep.OverallSupportedValidCount != 2 || rep.OverallSupportedMean == nil || *rep.OverallSupportedMean != 700 {
		t.Fatalf("expected equal-weight overall mean=700 (n=2), got mean=%v n=%d", rep.OverallSupportedMean, rep.OverallSupportedValidCount)
	}
	if rep.CoreSubsetValidCount != 2 || rep.CoreSubsetMean == nil || *rep.CoreSubsetMean != 700 {
		t.Fatalf("expected core mean=700 (n=2), got mean=%v n=%d", rep.CoreSubsetMean, rep.CoreSubsetValidCount)
	}

	byID := make(map[string]TaskResult, len(rep.Tasks))
	for _, tk := range rep.Tasks {
		byID[tk.ID] = tk
	}
	courier := byID["courier"]
	if !courier.HasResult || courier.Voided || courier.SampleCount != 3 || courier.PassedCount != 2 || courier.Pass {
		t.Fatalf("unexpected courier multi-sample summary: %+v", courier)
	}
	if courier.Score == nil || *courier.Score != 800 {
		t.Fatalf("expected courier mean 800, got %v", courier.Score)
	}
	if courier.MinScore == nil || *courier.MinScore != 700 || courier.MaxScore == nil || *courier.MaxScore != 900 {
		t.Fatalf("expected courier min=700 max=900, got min=%v max=%v", courier.MinScore, courier.MaxScore)
	}
	if len(courier.Scores) != 3 || courier.Scores[0] != 700 || courier.Scores[1] != 900 || courier.Scores[2] != 800 {
		t.Fatalf("expected date-ordered courier scores [700 900 800], got %v", courier.Scores)
	}
	if courier.LatestDate != "2026-12-23T03:00:00Z" {
		t.Fatalf("expected courier LatestDate=2026-12-23T03:00:00Z, got %q", courier.LatestDate)
	}
	if courier.ValidRounds != 7 || courier.TotalRounds != 8 || courier.PassedRounds != 6 {
		t.Fatalf("unexpected courier round totals: valid=%d total=%d passed=%d", courier.ValidRounds, courier.TotalRounds, courier.PassedRounds)
	}

	festival := byID["festival"]
	if !festival.HasResult || !festival.Voided || festival.SampleCount != 0 || festival.Score != nil {
		t.Fatalf("voided-only festival must be Voided=true SampleCount=0 Score=nil, got %+v", festival)
	}

	for _, cat := range rep.Categories {
		if cat.Category == CategoryD {
			if cat.ValidRunCount != 1 || cat.VoidedCount != 1 || cat.MeanScore == nil || *cat.MeanScore != 800 {
				t.Fatalf("Category D expected valid=1 voided=1 mean=800, got %+v", cat)
			}
		}
	}

	md := RenderReportMarkdown(rep)
	if !strings.Contains(md, "800.00 (n=3)") || !strings.Contains(md, "voided (n=0)") {
		t.Fatalf("expected Markdown to render n=<SampleCount>, got:\n%s", md)
	}
}

func TestAggregateDirMergesMultipleTelemetryFiles(t *testing.T) {
	resultsDir := t.TempDir()
	telDir := t.TempDir()

	if err := os.WriteFile(filepath.Join(resultsDir, "courier-1.json"), []byte(`{"version":"0.5","id":"courier","mode":"single","score":700,"pass":true,"voided":false,"date":"2026-12-23T01:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resultsDir, "courier-2.json"), []byte(`{"version":"0.5","id":"courier","mode":"single","score":900,"pass":true,"voided":false,"date":"2026-12-23T02:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(telDir, "courier-1.json"), []byte(`{
		"task_id":"courier","cache_usage_known":true,
		"cache_read_input_tokens":300,"cache_creation_input_tokens":100,"uncached_input_tokens":100,
		"steps_run":10,"step_latency_p50_ms":1000,"step_latency_p95_ms":2000,
		"reflector_calls":1,"reflector_done_rejections":0,"prefix_compactions":1,"notes":"run1"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(telDir, "courier-2.json"), []byte(`{
		"task_id":"courier","cache_usage_known":true,
		"cache_read_input_tokens":500,"cache_creation_input_tokens":0,"uncached_input_tokens":0,
		"steps_run":30,"step_latency_p50_ms":1400,"step_latency_p95_ms":2800,
		"reflector_calls":3,"reflector_done_rejections":2,"prefix_compactions":2,"notes":"run2"
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	rep, err := AggregateDir(resultsDir, telDir, RunMetadata{GitSHA: "dir-sha"})
	if err != nil {
		t.Fatalf("AggregateDir failed: %v", err)
	}
	var courier TaskResult
	for _, tk := range rep.Tasks {
		if tk.ID == "courier" {
			courier = tk
		}
	}
	if courier.SampleCount != 2 || courier.Score == nil || *courier.Score != 800 {
		t.Fatalf("expected courier score=800 n=2, got %+v", courier)
	}
	if courier.Telemetry == nil {
		t.Fatal("expected merged telemetry for courier")
	}
	tel := courier.Telemetry
	if tel.CacheReadInputTokens != 800 || tel.CacheCreationInputTokens != 100 || tel.UncachedInputTokens != 100 {
		t.Fatalf("unexpected summed tokens: %+v", tel)
	}
	if tel.StepsRun != 40 || tel.ReflectorCalls != 4 || tel.ReflectorDoneRejections != 2 || tel.PrefixCompactions != 3 {
		t.Fatalf("unexpected summed counters: %+v", tel)
	}
	// Step-weighted latency: (1000*10 + 1400*30)/40 = 1300; (2000*10 + 2800*30)/40 = 2600
	if tel.StepLatencyP50MS != 1300 || tel.StepLatencyP95MS != 2600 {
		t.Fatalf("expected step-weighted latency P50=1300 P95=2600, got P50=%.2f P95=%.2f", tel.StepLatencyP50MS, tel.StepLatencyP95MS)
	}

	// Mixed known/unknown telemetry must fail closed to CacheUsageKnown=false.
	mixed, err := MergeTaskTelemetry([]*TaskTelemetry{
		{TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 500, StepsRun: 5},
		{TaskID: "courier", CacheUsageKnown: false, StepsRun: 5},
	})
	if err != nil {
		t.Fatalf("MergeTaskTelemetry mixed failed: %v", err)
	}
	if mixed.CacheUsageKnown || mixed.CacheReadInputTokens != 0 {
		t.Fatalf("expected mixed telemetry to fail closed to unknown, got %+v", mixed)
	}
}

func TestLoadReportFileStrictValidation(t *testing.T) {
	validRep, err := Aggregate([]*ParsedExport{
		{ID: "courier", HasScore: true, Score: 800, Pass: true},
	}, map[string]*TaskTelemetry{
		"courier": {TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 400, UncachedInputTokens: 100, StepsRun: 4, StepLatencyP50MS: 900, StepLatencyP95MS: 1200},
	}, RunMetadata{GitSHA: "ok"})
	if err != nil {
		t.Fatal(err)
	}

	tmp := t.TempDir()
	validPath := filepath.Join(tmp, "valid.json")
	rawValid, err := json.Marshal(validRep)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(validPath, rawValid, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadReportFile(validPath); err != nil {
		t.Fatalf("expected valid report to pass LoadReportFile, got: %v", err)
	}

	badCases := []struct {
		name string
		mut  func(*AggregatedReport)
	}{
		{"empty_schema", func(r *AggregatedReport) { r.SchemaVersion = "" }},
		{"unsupported_schema", func(r *AggregatedReport) { r.SchemaVersion = "2.0" }},
		{"unknown_task_id", func(r *AggregatedReport) { r.Tasks[0].ID = "unknown_slug" }},
		{"duplicate_task_id", func(r *AggregatedReport) { r.Tasks = append(r.Tasks, r.Tasks[0]) }},
		{"score_out_of_range", func(r *AggregatedReport) { v := 1200.0; r.Tasks[0].Score = &v }},
		{"min_gt_max", func(r *AggregatedReport) {
			lo, hi := 900.0, 500.0
			r.Tasks[0].MinScore = &lo
			r.Tasks[0].MaxScore = &hi
		}},
		{"negative_sample_count", func(r *AggregatedReport) { r.Tasks[0].SampleCount = -1 }},
		{"passed_gt_sample", func(r *AggregatedReport) { r.Tasks[0].SampleCount = 1; r.Tasks[0].PassedCount = 2 }},
		{"overall_mean_oor", func(r *AggregatedReport) { v := -1.0; r.OverallSupportedMean = &v }},
		{"core_mean_oor", func(r *AggregatedReport) { v := 1001.0; r.CoreSubsetMean = &v }},
		{"negative_telemetry_tokens", func(r *AggregatedReport) {
			for i := range r.Tasks {
				if r.Tasks[i].Telemetry != nil {
					r.Tasks[i].Telemetry.CacheReadInputTokens = -5
				}
			}
		}},
		{"telemetry_task_id_mismatch", func(r *AggregatedReport) {
			for i := range r.Tasks {
				if r.Tasks[i].Telemetry != nil {
					r.Tasks[i].Telemetry.TaskID = "desk"
				}
			}
		}},
		{"hit_rate_gt_1", func(r *AggregatedReport) { v := 1.5; r.CacheSummary.CacheReadHitRate = &v }},
	}

	for _, tc := range badCases {
		repCopy, err := Aggregate([]*ParsedExport{
			{ID: "courier", HasScore: true, Score: 800, Pass: true},
		}, map[string]*TaskTelemetry{
			"courier": {TaskID: "courier", CacheUsageKnown: true, CacheReadInputTokens: 400, UncachedInputTokens: 100, StepsRun: 4, StepLatencyP50MS: 900, StepLatencyP95MS: 1200},
		}, RunMetadata{GitSHA: "bad"})
		if err != nil {
			t.Fatal(err)
		}
		tc.mut(repCopy)
		p := filepath.Join(tmp, tc.name+".json")
		raw, err := json.Marshal(repCopy)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadReportFile(p); err == nil {
			t.Fatalf("case %s: expected LoadReportFile to reject invalid report", tc.name)
		}
	}
}

func TestCompareReportsTaskSetMismatchAndCommonIntersection(t *testing.T) {
	baseRep, err := Aggregate([]*ParsedExport{
		{ID: "courier", HasScore: true, Score: 500, Pass: false, SourceFile: "b-c1.json"},
		{ID: "courier", HasScore: true, Score: 700, Pass: true, SourceFile: "b-c2.json"},
		{ID: "desk", HasScore: true, Score: 700, Pass: true, SourceFile: "b-d1.json"},
	}, nil, RunMetadata{GitSHA: "base"})
	if err != nil {
		t.Fatal(err)
	}
	candRep, err := Aggregate([]*ParsedExport{
		{ID: "courier", HasScore: true, Score: 800, Pass: true, SourceFile: "c-c1.json"},
		{ID: "courier", HasScore: true, Score: 800, Pass: true, SourceFile: "c-c2.json"},
		{ID: "courier", HasScore: true, Score: 800, Pass: true, SourceFile: "c-c3.json"},
		{ID: "desk", HasScore: true, Score: 900, Pass: true, SourceFile: "c-d1.json"},
		{ID: "desk", HasScore: true, Score: 900, Pass: true, SourceFile: "c-d2.json"},
		// Extra task evaluated only in candidate:
		{ID: "festival", HasScore: true, Score: 500, Pass: false, SourceFile: "c-f1.json"},
	}, nil, RunMetadata{GitSHA: "cand"})
	if err != nil {
		t.Fatal(err)
	}

	cmp, err := CompareReports(baseRep, candRep)
	if err != nil {
		t.Fatalf("CompareReports failed: %v", err)
	}
	if !cmp.TaskSetMismatch {
		t.Fatal("expected TaskSetMismatch=true when candidate has extra scored task")
	}
	if cmp.BaselineOverallN != 2 || cmp.CandidateOverallN != 3 || cmp.BaselineCoreN != 2 || cmp.CandidateCoreN != 3 {
		t.Fatalf("unexpected sample counts: baseOverall=%d candOverall=%d baseCore=%d candCore=%d",
			cmp.BaselineOverallN, cmp.CandidateOverallN, cmp.BaselineCoreN, cmp.CandidateCoreN)
	}
	if cmp.CommonTaskCount != 2 {
		t.Fatalf("expected CommonTaskCount=2, got %d", cmp.CommonTaskCount)
	}
	if cmp.CommonBaselineAverage == nil || *cmp.CommonBaselineAverage != 650 {
		t.Fatalf("expected CommonBaselineAverage=650, got %v", cmp.CommonBaselineAverage)
	}
	if cmp.CommonCandidateAverage == nil || *cmp.CommonCandidateAverage != 850 {
		t.Fatalf("expected CommonCandidateAverage=850, got %v", cmp.CommonCandidateAverage)
	}
	if cmp.CommonAverageDelta == nil || *cmp.CommonAverageDelta != 200 {
		t.Fatalf("expected CommonAverageDelta=200, got %v", cmp.CommonAverageDelta)
	}

	md := RenderComparisonMarkdown(cmp)
	for _, want := range []string{"WARNING", "base_n=2", "cand_n=3", "common_n=2", "+200.00", "600.00 (n=2)", "800.00 (n=3)"} {
		if !strings.Contains(md, want) {
			t.Fatalf("expected comparison markdown to contain %q:\n%s", want, md)
		}
	}
}
