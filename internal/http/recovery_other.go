//go:build !windows

package http

import "syscall"

// brokenConnectionErrnos are the write errors of a client that went away: the
// peer closed (EPIPE) or reset (ECONNRESET) the connection. Windows has its
// own list in recovery_windows.go.
var brokenConnectionErrnos = []syscall.Errno{
	syscall.EPIPE,
	syscall.ECONNRESET,
}
