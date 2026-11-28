//go:build windows

package http

import "syscall"

// brokenConnectionErrnos are the write errors of a client that went away.
// Winsock reports a reset peer as WSAECONNRESET and a connection the stack
// gave up on as WSAECONNABORTED; syscall.ECONNRESET is an invented code on
// Windows that a socket never returns, so it alone would miss them.
var brokenConnectionErrnos = []syscall.Errno{
	syscall.EPIPE,
	syscall.ECONNRESET,
	syscall.WSAECONNRESET,
	syscall.WSAECONNABORTED,
}
