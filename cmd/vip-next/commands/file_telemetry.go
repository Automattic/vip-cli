package commands

import (
	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/customdeploy"
	"github.com/Automattic/vip/internal/telemetry"
	"github.com/Automattic/vip/internal/upload"
)

// File commands on the platform use trackEventWithEnv in Node. Local archive
// validation can run without either identifier.
func fileTracker(appID, envID any) func(string, map[string]any) {
	return func(name string, props map[string]any) {
		if props == nil {
			props = map[string]any{}
		}
		for _, key := range []string{"error", "upload_error"} {
			if msg, ok := props[key].(string); ok {
				props[key] = telemetry.ScrubErrorText(msg)
			}
		}
		props["app_id"], props["env_id"] = appID, envID
		trackEvent(name, props)
	}
}

func importTracker(ae *appctx.AppEnv) func(string, map[string]any) {
	if ae == nil {
		return trackEvent
	}
	return fileTracker(ae.App.ID, ae.Env.ID)
}

func validateDeployFile(meta upload.FileMeta, track func(string, map[string]any)) error {
	err := customdeploy.ValidateFile(meta, 0)
	if failure, ok := err.(*customdeploy.ValidationError); ok {
		props := map[string]any{"error_type": failure.Kind}
		if failure.Kind == "appfile-toobig" {
			props["file_size"] = failure.Size
		}
		track("deploy_app_command_error", props)
	}
	return err
}

// Backup and export use makeCommandTracker in Node. Only send the stage
// classification on failure, since errors may contain signed download URLs.
func dataCommandTracker(cfg Config, ae *appctx.AppEnv, command string, props map[string]any) func(string, map[string]any) {
	if cfg.Tracker == nil {
		return func(string, map[string]any) {}
	}
	props["app"], props["env"] = ae.App.ID, ae.Env.UniqueLabel
	return cfg.Tracker.MakeCommandTracker(command, props)
}
