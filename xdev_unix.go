//go:build unix

package main

import (
	"errors"
	"syscall"
)

// errCrossDevice is the error rename returns when src and dst are on different
// filesystems.
var errCrossDevice error = syscall.EXDEV

func isCrossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }
