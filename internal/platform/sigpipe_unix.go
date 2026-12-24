//go:build unix

package platform

import (
	"os/signal"
	"syscall"
)

// IgnoreSIGPIPE prevents process termination when writing to a closed stdout/stderr pipe
// (e.g., headless daemons or --mcp-stdio launched with stderr detached or closed).
func IgnoreSIGPIPE() {
	signal.Ignore(syscall.SIGPIPE)
}
