//go:build !darwin && !linux && !windows

package telemetry

func osRelease() string { return "unknown" }
