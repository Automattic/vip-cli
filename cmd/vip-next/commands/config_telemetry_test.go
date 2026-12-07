package commands

import (
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/telemetry"
	"github.com/spf13/cobra"
)

func captureConfigEvents(t *testing.T, cmd *cobra.Command) *devEnvEventClient {
	t.Helper()
	for _, key := range []string{"GO_ENV", "NODE_ENV", "DO_NOT_TRACK"} {
		t.Setenv(key, "")
	}
	t.Setenv("VIP_NON_INTERACTIVE", "1")
	previous := GetConfig()
	t.Cleanup(func() { SetConfig(previous) })
	cfg := previous
	client := &devEnvEventClient{}
	cfg.Tracker = &telemetry.Tracker{Client: client}
	SetConfig(cfg)
	ae := ctxWithAppEnvTyped(1, 2, 2)
	ae.Env.UniqueLabel = "develop"
	ae.App.OrgID = 5
	ae.App.OrgSFID = "sfid"
	cmd.SetContext(appctx.WithAppEnv(t.Context(), ae))
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return client
}

func checkConfigEvents(t *testing.T, client *devEnvEventClient, props map[string]any, names ...string) {
	t.Helper()
	if len(client.events) != len(names) {
		t.Fatalf("got %+v, want %v", client.events, names)
	}
	for i, e := range client.events {
		if e.name != names[i] {
			t.Errorf("event %d = %s, want %s", i, e.name, names[i])
		}
		for k, v := range props {
			if e.props[k] != v {
				t.Errorf("%s %s = %v, want %v", e.name, k, e.props[k], v)
			}
		}
	}
}

func TestConfigEnvvarTelemetry(t *testing.T) {
	for _, tc := range []struct {
		action, name, outcome string
		prod                  bool
	}{
		{"set", "new_relic_license_key", "envvar_set_newrelic_key", false},
		{"set", "invalid-name", "envvar_set_invalid_name", false},
		{"set", "key=private-value", "envvar_set_invalid_name", false},
		{"delete", "invalid-name", "envvar_delete_invalid_name", false},
		{"delete", "my_key", "envvar_delete_user_cancelled_input", false},
		{"set", "my_key", "wpcli_confirm_cancel", true},
		{"delete", "my_key", "wpcli_confirm_cancel", true},
	} {
		t.Run(tc.action+"/"+tc.outcome, func(t *testing.T) {
			cmd, run := ConfigEnvvarSetCmd(), runEnvvarSet
			if tc.action == "delete" {
				cmd, run = ConfigEnvvarDeleteCmd(), runEnvvarDelete
			}
			c := captureConfigEvents(t, cmd)
			if tc.prod {
				appctx.FromContext(cmd.Context()).Env.Type = "production"
			}
			_ = run(cmd, []string{tc.name})
			events := []string{tc.outcome}
			if !tc.prod {
				events = append([]string{"envvar_" + tc.action + "_command_execute"}, events...)
			}
			name, _, _ := strings.Cut(strings.ToUpper(tc.name), "=")
			checkConfigEvents(t, c, map[string]any{"app_id": int64(1), "env_id": int64(2), "org_id": int64(5), "org_sfid": "sfid", "command": "vip config envvar " + tc.action + " " + name, "skip_confirm": false, "variable_name": name}, events...)
		})
	}
}

func TestConfigEnvvarTelemetryOmitsValueAndPath(t *testing.T) {
	stub := &envvarMutationStub{respBody: `{"data":{"addEnvironmentVariable":{"environmentVariables":{"total":1,"nodes":[{"name":"MY_VAR"}]}}}}`}
	srv := stub.start(t)
	defer srv.Close()
	setupEnvvarConfig(srv)
	t.Cleanup(func() { SetConfig(Config{}) })
	path := filepath.Join(t.TempDir(), "private-file")
	if err := os.WriteFile(path, []byte("private-value"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := ConfigEnvvarSetCmd()
	_ = cmd.Flags().Set("from-file", path)
	_ = cmd.Flags().Set("skip-confirmation", "true")
	c := captureConfigEvents(t, cmd)
	if err := runEnvvarSet(cmd, []string{"my_var"}); err != nil {
		t.Fatal(err)
	}
	checkConfigEvents(t, c, map[string]any{"from_file": true, "skip_confirm": true, "variable_name": "MY_VAR"}, "envvar_set_command_execute", "envvar_set_command_success")
	if strings.Contains(fmt.Sprint(c.events), "private-") {
		t.Fatal("event included file path or value")
	}
}

func TestDefensiveModeTelemetry(t *testing.T) {
	for _, tc := range []struct {
		action, outcome string
		run             appctx.RunFunc
		newCmd          func() *cobra.Command
	}{
		{"enable", "cancelled", runDefensiveModeEnable, newDefensiveModeEnableCmd},
		{"disable", "cancelled", runDefensiveModeDisable, newDefensiveModeDisableCmd},
		{"configure", "error", runDefensiveModeConfigure, newDefensiveModeConfigureCmd},
	} {
		t.Run(tc.action, func(t *testing.T) {
			cmd := tc.newCmd()
			c := captureConfigEvents(t, cmd)
			appctx.FromContext(cmd.Context()).Env.Type = "production"
			if err := tc.run(cmd, nil); err == nil {
				t.Fatal("expected production guard or missing flags")
			}
			prefix := "defensive_mode_" + tc.action + "_command_"
			checkConfigEvents(t, c, map[string]any{"app_id": int64(1), "env_id": int64(2), "skip_confirm": false, "command": "vip defensive-mode " + tc.action}, prefix+"execute", prefix+tc.outcome)
			if tc.action == "configure" && c.events[1].props["error"] != "missing-required-flags" {
				t.Fatal(c.events)
			}
		})
	}
}

func TestCachePurgeTelemetry(t *testing.T) {
	cmd := CachePurgeURLCmd()
	c := captureConfigEvents(t, cmd)
	if err := runCachePurgeURL(cmd, nil); err == nil {
		t.Fatal("expected missing URL")
	}
	checkConfigEvents(t, c, map[string]any{"app_id": int64(1), "env_id": int64(2), "command": "vip cache purge-url", "from_file": false}, "cache_purge_url_command_execute", "cache_purge_url_command_error")
}

func TestConfigSoftwareTelemetry(t *testing.T) {
	for _, tc := range []struct{ job, outcome string }{{jobSuccess, "success"}, {jobFailed, "error"}} {
		t.Run(tc.outcome, func(t *testing.T) {
			seq := &softwareUpdateSequence{responses: []string{softwareUpdateSettingsBody, softwareUpdateMutationOKBody, tc.job}}
			setupSoftwareUpdateConfig(seq.start(t))
			t.Cleanup(func() { SetConfig(Config{}) })
			cmd := ConfigSoftwareUpdateCmd()
			_ = cmd.Flags().Set("yes", "true")
			c := captureConfigEvents(t, cmd)
			err := runConfigSoftwareUpdate(cmd, []string{"wordpress", "6.4"})
			if (err != nil) != (tc.outcome == "error") {
				t.Fatalf("unexpected result %v", err)
			}
			checkConfigEvents(t, c, map[string]any{"environment_id": int64(2), "args": `["wordpress","6.4"]`}, "config_software_update_execute", "config_software_update_"+tc.outcome)
			if c.events[1].props["version"] != "6.4" || c.events[0].props["version"] != nil {
				t.Fatal(c.events)
			}
		})
	}
}

func TestDBPhpmyadminTelemetry(t *testing.T) {
	stub := successStub()
	stub.generateBody = []byte(`{"data":{"generatePHPMyAdminAccess":{}}}`)
	srv := httptest.NewServer(stub.handler(t))
	defer srv.Close()
	t.Cleanup(setupPhpmyadminConfig(srv, nil))
	cmd := DBPhpmyadminCmd()
	c := captureConfigEvents(t, cmd)
	if err := runDBPhpmyadmin(cmd, nil); err == nil {
		t.Fatal("expected generation failure")
	}
	checkConfigEvents(t, c, map[string]any{"app": int64(1), "env": "develop"}, "phpmyadmin_command_execute", "phpmyadmin_command_error")
	if c.events[1].props["error_type"] != "generate_pma_url" {
		t.Fatal(c.events)
	}
}

func TestConfigSoftwareTelemetryUserError(t *testing.T) {
	seq := &softwareUpdateSequence{responses: []string{softwareUpdateSettingsBody}}
	setupSoftwareUpdateConfig(seq.start(t))
	t.Cleanup(func() { SetConfig(Config{}) })
	cmd := ConfigSoftwareUpdateCmd()
	c := captureConfigEvents(t, cmd)
	err := runConfigSoftwareUpdate(cmd, []string{"wordpress", "6.4"})
	if err == nil || seq.callCount() != 1 {
		t.Fatalf("expected declined confirmation with no mutation, got %v and %d requests", err, seq.callCount())
	}
	checkConfigEvents(t, c, map[string]any{"environment_id": int64(2)}, "config_software_update_execute", "config_software_update_success")
	if c.events[1].props["user_error"] != "Update canceled" || c.events[0].props["user_error"] != nil {
		t.Fatal(c.events)
	}
}

func TestConfigEnvvarReadTelemetry(t *testing.T) {
	srv := envvarStubServer(t, `{"data":{"app":{"id":1,"environments":[{"id":2,"environmentVariables":{"total":1,"nodes":[{"name":"FOO","value":"private-value"}]}}]}}}`)
	defer srv.Close()
	setupEnvvarConfig(srv)
	defer SetConfig(Config{})
	for _, action := range []string{"get", "get-all", "list"} {
		t.Run(action, func(t *testing.T) {
			cmd := map[string]func() *cobra.Command{"get": ConfigEnvvarGetCmd, "get-all": ConfigEnvvarGetAllCmd, "list": ConfigEnvvarListCmd}[action]()
			c := captureConfigEvents(t, cmd)
			props := map[string]any{"command": "vip config envvar " + action, "org_id": int64(5), "org_sfid": "sfid"}
			var err error
			if action == "get" {
				props["command"] = "vip config envvar get FOO"
				props["variable_name"] = "FOO"
				err = runEnvvarGet(cmd, []string{"foo"})
			} else {
				_ = cmd.Flags().Set("format", "json")
				props["format"] = "json"
				if action == "list" {
					_, err = runEnvvarList(cmd, nil)
				} else {
					_, err = runEnvvarGetAll(cmd, nil)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			prefix := "envvar_" + strings.ReplaceAll(action, "-", "_") + "_command_"
			checkConfigEvents(t, c, props, prefix+"execute", prefix+"success")
			if strings.Contains(fmt.Sprint(c.events), "private-value") {
				t.Fatal("event included variable value")
			}
		})
	}
}
