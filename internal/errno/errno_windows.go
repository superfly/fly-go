package errno

import "golang.org/x/sys/windows"

const (
	ErrTimedOut          = windows.WSAETIMEDOUT
	ErrConnectionRefused = windows.WSAECONNREFUSED
	ErrConnectionReset   = windows.WSAECONNRESET
)
