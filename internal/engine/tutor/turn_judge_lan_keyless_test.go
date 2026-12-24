package tutor

import (
	"testing"

	"github.com/web-casa/divemakeup/internal/config"
)

func TestTurnJudgeResolveScopedCredentialKeylessLAN(t *testing.T) {
	const lanBase = "http://192.168.1.50:11434/v1"
	cfg := config.DefaultConfig()
	cfg.Provider.Active = config.ProviderCustom
	cfg.Provider.CustomBaseURL = lanBase
	cfg.Provider.CustomModel = "qwen3:8b"
	cfg.Privacy.AllowLANPlaintextHTTP = true
	cfg.Audio.EnableFastTurnJudge = true
	cfg.Audio.TurnJudgeEndpoint = lanBase
	cfg.Audio.TurnJudgeModel = "qwen3:4b"

	pol, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:          cfg,
		SessionID:       "sess-lan",
		Epoch:           1,
		PinnedDisplayID: "display-1",
	})
	if err != nil {
		t.Fatalf("BuildSessionPolicy LAN: %v", err)
	}
	j, err := NewOpenAICompatTurnJudge(OpenAICompatTurnJudgeOptions{
		Policy:  pol,
		Secrets: config.NewMemorySecretStore(),
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatTurnJudge LAN: %v", err)
	}
	key, err := j.resolveScopedCredential()
	if err != nil || len(key) != 0 {
		t.Fatalf("expected keyless LAN credential (nil, nil), got keyLen=%d err=%v", len(key), err)
	}

	// Ensure cloud secret keys are NEVER leaked to RFC1918 LAN HTTP endpoints.
	mem := config.NewMemorySecretStore()
	_ = mem.Set(config.SecretKeyOpenAIAPIKey, []byte("sk-cloud-secret-must-not-leak"))
	j2, err := NewOpenAICompatTurnJudge(OpenAICompatTurnJudgeOptions{
		Policy:  pol,
		Secrets: mem,
	})
	if err != nil {
		t.Fatalf("NewOpenAICompatTurnJudge LAN with cloud key: %v", err)
	}
	key2, err := j2.resolveScopedCredential()
	if err != nil || len(key2) != 0 {
		t.Fatalf("cloud secret leaked or errored for keyless LAN endpoint: keyLen=%d err=%v", len(key2), err)
	}

	// Disallowed when AllowLANPlaintextHTTP=false.
	cfgNoLAN := cfg
	cfgNoLAN.Privacy.AllowLANPlaintextHTTP = false
	if _, err := config.BuildSessionPolicy(config.SessionPolicyInput{
		Config:    cfgNoLAN,
		SessionID: "sess-nolan",
		Epoch:     1,
	}); err == nil {
		t.Fatal("expected BuildSessionPolicy to reject RFC1918 HTTP when AllowLANPlaintextHTTP=false")
	}
}
