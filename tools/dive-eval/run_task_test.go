package main

import (
	"strings"
	"testing"

	"github.com/web-casa/divemakeup/internal/engine/classic"
)

func TestSanitizeRuntimeEnvelopeRedactsSecrets(t *testing.T) {
	secret := "sk-live-secret1234567890abcdef"
	bearer := "Bearer topsecret-token-value-12345"
	env := runtimeStdoutEnvelope{
		RunResult: classic.RunResult{
			Summary:         "used " + secret,
			Detail:          "Authorization: " + bearer,
			ClarifyQuestion: "password=MySecretPassword123!",
			Transcript: []classic.StepTranscript{
				{Seq: 1, Summary: "typed api_key=" + secret},
			},
			Checkpoint: classic.CheckpointState{
				TaskID:                 "task-1",
				Prompt:                 "token=" + secret,
				AntiRepeatAdvisory:     "retry with " + bearer,
				LastUnchangedActionKey: "click:" + secret,
				LastOpenedBrowser:      "chrome",
				Transcript: []classic.StepTranscript{
					{Seq: 1, Summary: "cp step " + secret},
				},
			},
		},
	}

	sanitizeRuntimeEnvelope(&env)

	checks := []struct {
		name string
		val  string
	}{
		{"Summary", env.Summary},
		{"Detail", env.Detail},
		{"ClarifyQuestion", env.ClarifyQuestion},
		{"Transcript[0].Summary", env.Transcript[0].Summary},
		{"Checkpoint.Prompt", env.Checkpoint.Prompt},
		{"Checkpoint.AntiRepeatAdvisory", env.Checkpoint.AntiRepeatAdvisory},
		{"Checkpoint.LastUnchangedActionKey", env.Checkpoint.LastUnchangedActionKey},
		{"Checkpoint.Transcript[0].Summary", env.Checkpoint.Transcript[0].Summary},
	}
	for _, c := range checks {
		if strings.Contains(c.val, secret) || strings.Contains(c.val, "topsecret-token-value-12345") || strings.Contains(c.val, "MySecretPassword123!") {
			t.Fatalf("%s retained secret material (len=%d)", c.name, len(c.val))
		}
	}
	if env.Checkpoint.LastOpenedBrowser != "chrome" {
		t.Fatalf("expected non-secret browser name preserved, got %q", env.Checkpoint.LastOpenedBrowser)
	}
}
