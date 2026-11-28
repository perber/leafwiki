//go:build !windows

package http_test

import (
	"os"
	"syscall"
)

// connectionDrops are the errors a write leaves behind on Unix when the
// client went away.
var connectionDrops = []connectionDrop{
	{name: "connection reset", err: os.NewSyscallError("write", syscall.ECONNRESET)},
}
