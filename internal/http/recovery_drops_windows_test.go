//go:build windows

package http_test

import (
	"os"
	"syscall"
)

// connectionDrops are the errors a write leaves behind on Windows when the
// client went away: Winsock reports its own WSAE* codes, not the Unix errnos.
var connectionDrops = []connectionDrop{
	{name: "connection reset", err: os.NewSyscallError("wsasend", syscall.WSAECONNRESET)},
	{name: "connection aborted", err: os.NewSyscallError("wsasend", syscall.WSAECONNABORTED)},
}
