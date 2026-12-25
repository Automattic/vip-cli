//go:build darwin || linux

package filelock

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

func Acquire(path string) (func() error, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another update is running: %w", err)
	}
	return func() error { return f.Close() }, nil
}
