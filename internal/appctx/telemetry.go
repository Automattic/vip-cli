package appctx

import (
	"context"

	"github.com/Automattic/vip/internal/telemetry"
	"github.com/spf13/cobra"
)

type CommandTracker interface {
	MakeCommandTracker(command string, info map[string]any) func(eventType string, data map[string]any)
}

func WithTelemetry(tr CommandTracker, command string, info map[string]any) Middleware {
	track := tr.MakeCommandTracker(command, info)
	return func(next RunFunc) RunFunc {
		return func(cmd *cobra.Command, args []string) error {
			track("execute", nil)
			if err := next(cmd, args); err != nil {
				track("error", map[string]any{"error": err.Error()})
				return err
			}
			track("success", nil)
			return nil
		}
	}
}

type eventTrackerKey struct{}

// WithEventTracker scopes shared middleware events to one CLI invocation.
func WithEventTracker(ctx context.Context, tr *telemetry.Tracker) context.Context {
	if tr == nil {
		return ctx
	}
	return context.WithValue(ctx, eventTrackerKey{}, tr)
}

// Track records only fixed diagnostics. Raw arguments may contain secrets.
func Track(cmd *cobra.Command, name, reason string) {
	if cmd.Context() == nil {
		return
	}
	tr, _ := cmd.Context().Value(eventTrackerKey{}).(*telemetry.Tracker)
	if tr == nil {
		return
	}
	var props map[string]any
	if reason != "" {
		props = map[string]any{"error": reason}
	}
	tr.TrackEvent(name, props)
}
