package telemetry

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func osRelease() string {
	info := windows.RtlGetVersion()
	return fmt.Sprintf("%d.%d.%d", info.MajorVersion, info.MinorVersion, info.BuildNumber)
}
