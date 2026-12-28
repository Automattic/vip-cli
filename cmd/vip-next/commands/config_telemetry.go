package commands

import (
	"encoding/json/v2"
	"maps"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/telemetry"
)

// Match the explicit properties in the Node bins. Never serialize command
// options wholesale, as they can contain values, local paths, and URLs.
func appCommandTrackingInfo(ae *appctx.AppEnv, command string) map[string]any {
	props := map[string]any{"command": command, "app_id": ae.App.ID, "env_id": ae.Env.ID}
	if ae.App.OrgID != 0 {
		props["org_id"] = ae.App.OrgID
	}
	if ae.App.OrgSFID != "" {
		props["org_sfid"] = ae.App.OrgSFID
	}
	return props
}

func envvarTrackingInfo(cmd *cobra.Command, ae *appctx.AppEnv, action, name string) map[string]any {
	command := "vip config envvar " + action
	props := appCommandTrackingInfo(ae, command)
	if action == "get-all" || action == "list" {
		props["format"], _ = cmd.Flags().GetString("format")
		return props
	}
	// A pasted NAME=value must never become part of the command or name.
	name, _, _ = strings.Cut(name, "=")
	props["command"] = command + " " + name
	props["variable_name"] = name
	if action == "set" || action == "delete" {
		props["skip_confirm"], _ = cmd.Flags().GetBool("skip-confirmation")
	}
	if action == "set" {
		file, _ := cmd.Flags().GetString("from-file")
		props["from_file"] = file != ""
	}
	return props
}

func softwareTrackingInfo(ae *appctx.AppEnv, args []string) map[string]any {
	// json/v2 encodes nil slices as [], matching JSON.stringify on the Node arguments.
	encoded, _ := json.Marshal(args)
	return map[string]any{"environment_id": ae.Env.ID, "args": string(encoded)}
}

func trackConfigError(event string, base map[string]any, message string) {
	props := maps.Clone(base)
	props["error"] = telemetry.ScrubErrorText(message)
	trackEvent(event, props)
}
