//go:build windows

package launcher

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func openWindowsSettingsURI(ctx context.Context, uri string) error {
	if !isAllowlistedWindowsSettingsURI(uri) {
		return errors.New("launcher: rejected non-allowlisted Windows settings URI")
	}
	sysRoot := strings.TrimSpace(os.Getenv("SystemRoot"))
	if sysRoot == "" {
		sysRoot = `C:\Windows`
	}
	rundll := filepath.Join(sysRoot, "System32", "rundll32.exe")
	cmd := exec.CommandContext(ctx, rundll, "url.dll,FileProtocolHandler", uri)
	configureBackgroundCmd(cmd)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("launcher: open Windows settings failed: %w", err)
	}
	return nil
}
