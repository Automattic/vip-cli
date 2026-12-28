package appctx

import (
	"errors"
	"slices"
	"testing"

	"github.com/spf13/cobra"

	"github.com/Automattic/vip/internal/telemetry"
)

type fakeTracker struct {
	events []string
}

func (f *fakeTracker) MakeCommandTracker(cmd string, info map[string]any) func(string, map[string]any) {
	return func(eventType string, data map[string]any) {
		f.events = append(f.events, cmd+"_"+eventType)
	}
}

func TestWithTelemetryEmitsExecuteAndSuccess(t *testing.T) {
	tr := &fakeTracker{}
	cmd := &cobra.Command{Use: "demo"}
	wrapped := Build(cmd, WithTelemetry(tr, "demo", nil)).WithRun(func(cmd *cobra.Command, args []string) error { return nil })
	if err := wrapped.RunE(wrapped, nil); err != nil {
		t.Fatalf("RunE: %v", err)
	}
	if len(tr.events) != 2 || tr.events[0] != "demo_execute" || tr.events[1] != "demo_success" {
		t.Errorf("events = %v", tr.events)
	}
}

func TestWithTelemetryEmitsErrorOnFailure(t *testing.T) {
	tr := &fakeTracker{}
	cmd := &cobra.Command{Use: "demo"}
	wrapped := Build(cmd, WithTelemetry(tr, "demo", nil)).WithRun(func(cmd *cobra.Command, args []string) error {
		return errors.New("boom")
	})
	wrapped.RunE(wrapped, nil)
	if len(tr.events) != 2 || tr.events[1] != "demo_error" {
		t.Errorf("events = %v, want [execute, error]", tr.events)
	}
}

func (f *fakeTracker) TrackEvent(name string, _ map[string]any) error {
	f.events = append(f.events, name)
	return nil
}

func TestConfirmationEvents(t *testing.T) {
	t.Setenv("NODE_ENV", "")
	t.Setenv("GO_ENV", "")
	t.Setenv("DO_NOT_TRACK", "")
	for _, tc := range []struct {
		name         string
		answer, skip bool
		want         []string
	}{
		{"accept", true, false, []string{"command_confirm_success"}},
		{"decline", false, false, []string{"command_confirm_cancel"}},
		{"skip", false, true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &fakeTracker{}
			cmd, _ := requireConfirmCmd(t, nil)
			cmd.SetContext(WithEventTracker(cmd.Context(), &telemetry.Tracker{Client: tr}))
			stubConfirm(t, tc.answer, nil)
			mw := WithRequireConfirm(cmd, "Continue?")
			if tc.skip {
				if err := cmd.Flags().Set("skip-confirmation", "true"); err != nil {
					t.Fatal(err)
				}
			}
			ran := false
			if err := mw(func(*cobra.Command, []string) error { ran = true; return nil })(cmd, nil); err != nil {
				t.Fatal(err)
			}
			if ran != (tc.skip || tc.answer) || !slices.Equal(tr.events, tc.want) {
				t.Fatalf("ran=%v, events=%v, want %v", ran, tr.events, tc.want)
			}
		})
	}
}
