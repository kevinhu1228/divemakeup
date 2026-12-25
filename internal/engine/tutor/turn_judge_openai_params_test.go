package tutor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
	"github.com/web-casa/divemakeup/internal/domain"
	"github.com/web-casa/divemakeup/internal/engine/realtime"
)

func TestOpenAICompatTurnJudgeGPT61TerraParams(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"action\":\"commit_user_turn\",\"confidence\":0.95}"}}],"usage":{"prompt_tokens":20,"completion_tokens":8}}`))
	}))
	defer srv.Close()

	cfg := config.DefaultConfig()
	cfg.Share.DefaultShareMode = domain.ShareDisabled
	cfg.Audio.EnableFastTurnJudge = true
	cfg.Audio.TurnJudgeEndpoint = srv.URL + "/v1"
	cfg.Audio.TurnJudgeModel = "gpt-6.1-terra"

	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		SessionID: "sess-gpt61-tj",
		Epoch:     1,
		Config:    cfg,
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy: %v", err)
	}
	judge, err := NewOpenAICompatTurnJudge(OpenAICompatTurnJudgeOptions{
		Policy:                  pol,
		SupportsDisableThinking: false,
		HTTPClient:              srv.Client(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatTurnJudge: %v", err)
	}
	dec := judge.Evaluate(context.Background(), TurnContext{
		SessionID:         "sess-gpt61-tj",
		Epoch:             1,
		UtteranceSeq:      1,
		SnapshotVersion:   1,
		Moment:            MomentUserSpeaking,
		TranscriptCap:     realtime.UserTranscriptBatchFinal,
		TurnStyle:         config.TurnStyleTutorPatient,
		SilenceDurationMS: 550,
		UserText:          "well maybe we can",
	})
	if dec.Action != TurnCommitUserTurn || dec.Confidence != 0.95 {
		t.Fatalf("expected commit_user_turn 0.95, got %+v", dec)
	}
	if mt, ok := gotBody["max_completion_tokens"].(float64); !ok || mt != 512 {
		t.Fatalf("expected max_completion_tokens=512, got %#v", gotBody["max_completion_tokens"])
	}
	if _, has := gotBody["max_tokens"]; has {
		t.Fatalf("must not send max_tokens for gpt-6.1-terra: %+v", gotBody)
	}
	if _, has := gotBody["temperature"]; has {
		t.Fatalf("must not send temperature for gpt-6.1-terra: %+v", gotBody)
	}
}
