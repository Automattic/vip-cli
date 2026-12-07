package commands

import (
	"slices"
	"strings"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/wpshell"
)

// WP positional arguments can contain arbitrary PHP, credentials, or other
// private data. Match the restricted vocabulary in src/bin/vip-wp.js.
func wpCommandForAnalytics(args []string) string {
	if len(args) == 0 {
		return ""
	}
	groups := []string{"option", "post", "user", "plugin", "theme", "site", "term", "comment", "core", "cache", "db", "cron"}
	actions := []string{"list", "get", "set", "add", "delete", "update", "create", "activate", "deactivate", "install", "status", "version", "flush", "check", "search", "event"}
	if len(args) >= 2 && slices.Contains(groups, args[0]) && slices.Contains(actions, args[1]) {
		return strings.Join(wpshell.RequoteArgs(args[:2]), " ")
	}
	return "other"
}

func wpEventProps(ae *appctx.AppEnv, args []string) map[string]any {
	method := "shell"
	if len(args) == 0 {
		method = "subshell"
	}
	props := map[string]any{"method": method, "command": wpCommandForAnalytics(args), "app_id": ae.App.ID, "env_id": ae.Env.ID}
	if ae.App.OrgID != 0 {
		props["org_id"] = ae.App.OrgID
	}
	return props
}

// Do not attach untrusted SSH or API error text, which may echo arguments.
func trackWPSSH(ae *appctx.AppEnv, args []string, guid, reason string) {
	props := map[string]any{"app": ae.App.ID, "env": ae.Env.ID, "execution_type": "ssh"}
	if guid != "" {
		props["guid"] = guid
	}
	if reason != "" {
		props["error"] = reason
		props["command"] = wpCommandForAnalytics(args)
		trackEvent("wp_command_error", props)
		return
	}
	trackEvent("wp_command_success", props)
}
