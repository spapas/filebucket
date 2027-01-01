//go:build windows

package main

import (
	"errors"
	"syscall"
)

// errCrossDevice is the error a move returns when src and dst are on different
// volumes (Windows ERROR_NOT_SAME_DEVICE, 17).
var errCrossDevice error = syscall.Errno(17)

func isCrossDevice(err error) bool { return errors.Is(err, errCrossDevice) }
