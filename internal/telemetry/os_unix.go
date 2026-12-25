//go:build darwin || linux

package telemetry

import "golang.org/x/sys/unix"

func osRelease() string {
	var info unix.Utsname
	if unix.Uname(&info) != nil {
		return "unknown"
	}
	return unix.ByteSliceToString(info.Release[:])
}
