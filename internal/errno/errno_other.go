//go:build !windows

package errno

import "syscall"

const (
	ErrTimedOut          = syscall.ETIMEDOUT
	ErrConnectionRefused = syscall.ECONNREFUSED
	ErrConnectionReset   = syscall.ECONNRESET
)
