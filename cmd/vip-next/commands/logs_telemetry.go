package commands

import (
	"maps"
	"time"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/telemetry"
)

// logEvents is scoped to one logs or slowlogs invocation. Only request
// metadata and counts go to Tracks, never log messages or query text.
type logEvents struct {
	prefix string
	props  map[string]any
}

func newLogEvents(name string, ae *appctx.AppEnv, limit int, follow bool, format, logType string) logEvents {
	props := appCommandTrackingInfo(ae, "vip "+name)
	props["limit"] = limit
	props["follow"] = follow
	props["format"] = format
	if logType != "" {
		props["type"] = logType
	}
	return logEvents{name + "_command_", props}
}

func (e logEvents) beforeFetch(request int, delay time.Duration) {
	e.props["request_number"] = request
	e.props["request_delay"] = int(delay.Seconds())
}

func (e logEvents) emit(suffix string, details map[string]any) {
	props := maps.Clone(e.props)
	maps.Copy(props, details)
	trackEvent(e.prefix+suffix, props)
}

func (e logEvents) failure(suffix string, err error, limit int) {
	e.emit(suffix, map[string]any{"error": telemetry.ScrubErrorText(err.Error()), "limit": limit})
}
