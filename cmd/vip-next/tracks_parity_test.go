//go:build parity

package main

import (
	"flag"
	"os"
	"regexp"
	"testing"

	"github.com/Automattic/vip/internal/telemetry"
)

// TestTracksCLI is a subprocess entrypoint for internal/parity. The production
// binary has no analytics endpoint override or test-mode opt-out bypass.
func TestTracksCLI(t *testing.T) {
	host := os.Getenv("API_HOST")
	if os.Getenv("VIP_TRACKS_PARITY") != "1" || !regexp.MustCompile(`^http://127[.]0[.]0[.]1:[0-9]+$`).MatchString(host) || os.Getenv("VIP_CLI_TOKEN") == "" {
		t.Skip("fixture subprocess only")
	}
	for _, k := range []string{"NODE_ENV", "GO_ENV"} {
		t.Setenv(k, "")
	}
	if os.Getenv("VIP_TRACKS_TEST_OPTOUT") != "1" {
		t.Setenv("DO_NOT_TRACK", "")
	}
	tracker := telemetry.NewDefault()
	if !tracker.Disabled {
		tracker.Client.(*telemetry.TracksClient).Endpoint = host + "/tracks"
	}
	deps := productionRunDeps(tracker)
	deps.StartUpdateNotice = nil
	if err := runWithDeps(flag.Args(), deps); err != nil {
		t.Fatal(err)
	}
}
