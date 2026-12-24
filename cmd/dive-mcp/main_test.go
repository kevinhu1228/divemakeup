//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDiveMCPResilientWithClosedStderr(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "dive-mcp")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build dive-mcp failed: %v\n%s", err, out)
	}

	// 1. Self-check mode with fd 2 (stderr) genuinely closed must exit 0 and emit valid JSON-RPC ready banner.
	cmd := exec.Command("sh", "-c", `exec "$1" 2>&-`, "_", bin)
	cmd.Env = append(os.Environ(), "DIVEMAKEUP_MCP_SELFCHECK=1")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		t.Fatalf("dive-mcp selfcheck with closed stderr failed: %v (stdout=%q)", err, stdout.String())
	}
	var msg struct {
		JSONRPC string `json:"jsonrpc"`
		Method  string `json:"method"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &msg); err != nil {
		t.Fatalf("invalid JSON-RPC stdout %q: %v", stdout.String(), err)
	}
	if msg.JSONRPC != "2.0" || msg.Method != "divemakeup/ready" {
		t.Fatalf("unexpected selfcheck payload: %+v", msg)
	}

	// 2. Logging error path (missing ticket file) with fd 2 closed must exit cleanly with code 1 (never killed by SIGPIPE).
	cmdErr := exec.Command("sh", "-c", `exec "$1" -ticket-file "$2" 2>&-`, "_", bin, filepath.Join(t.TempDir(), "missing.ticket"))
	err := cmdErr.Run()
	if err == nil {
		t.Fatal("expected exit code 1 for missing ticket file, got nil")
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("expected *exec.ExitError, got %T: %v", err, err)
	}
	if exitErr.ExitCode() != 1 {
		t.Fatalf("expected clean exit code 1 with closed stderr (not signal death), got %d (status=%v)", exitErr.ExitCode(), exitErr.ProcessState)
	}
}
