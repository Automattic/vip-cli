package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/telemetry"
)

type capturingClient struct {
	events []capturedEvent
}

type capturedEvent struct {
	name  string
	props map[string]any
}

func (c *capturingClient) TrackEvent(name string, props map[string]any) error {
	c.events = append(c.events, capturedEvent{name: name, props: props})
	return nil
}

func TestCommandTelemetryScrubsThePayload(t *testing.T) {
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("GO_ENV", "")
	t.Setenv("NODE_ENV", "")

	home, err := os.UserHomeDir()
	if err != nil {
		t.Skipf("no home directory available: %v", err)
	}
	secretPath := filepath.Join(home, "clients", "acme-corp", "db.sql")

	client := &capturingClient{}
	tracker := &telemetry.Tracker{Client: client}

	tracker.TrackEvent("app_command_fetch_error", map[string]any{"error": "open " + secretPath + ": permission denied"})

	if len(client.events) != 1 {
		t.Fatalf("got %d events, want 1", len(client.events))
	}
	ev := client.events[0]
	if ev.name != "app_command_fetch_error" {
		t.Errorf("event name = %q, want app_command_fetch_error", ev.name)
	}
	text, _ := ev.props["error"].(string)
	if strings.Contains(text, home) {
		t.Errorf("app_command_fetch_error payload carries the home directory off-box:\n\t%s", text)
	}
	if !strings.Contains(text, "permission denied") {
		t.Errorf("app_command_fetch_error payload lost the diagnostic part:\n\t%s", text)
	}
}

// TestCommandTelemetryScrubsPresignedCredentials pins the credential case
// specifically: a failed media-import report download returns a *url.Error
// carrying the signature query string.
func TestCommandTelemetryScrubsPresignedCredentials(t *testing.T) {
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("GO_ENV", "")
	t.Setenv("NODE_ENV", "")

	client := &capturingClient{}
	tracker := &telemetry.Tracker{Client: client}

	tracker.TrackEvent("app_command_fetch_error", map[string]any{"error": `Get "https://vip.s3.amazonaws.com/report.json?X-Amz-Signature=abc123def456": i/o timeout`})

	if len(client.events) != 1 {
		t.Fatalf("got %d events, want 1", len(client.events))
	}
	text, _ := client.events[0].props["error"].(string)
	for _, secret := range []string{"X-Amz-Signature", "abc123def456"} {
		if strings.Contains(text, secret) {
			t.Errorf("app_command_fetch_error payload carries %q off-box:\n\t%s", secret, text)
		}
	}
}
