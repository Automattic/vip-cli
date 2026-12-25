package commands

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Automattic/vip/internal/telemetry"
)

func recordLogWPEvents(t *testing.T) *devEnvEventClient {
	t.Helper()
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("NODE_ENV", "")
	t.Setenv("GO_ENV", "")
	old := GetConfig()
	t.Cleanup(func() { SetConfig(old) })
	c := &devEnvEventClient{}
	cfg := old
	cfg.Tracker = &telemetry.Tracker{Client: c}
	SetConfig(cfg)
	return c
}

func TestLogRequestTelemetry(t *testing.T) {
	for _, name := range []string{"logs", "slowlogs"} {
		for _, follow := range []bool{false, true} {
			for _, fail := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/follow=%v/error=%v", name, follow, fail), func(t *testing.T) {
					body := fmt.Sprintf(`{"data":{"app":{"environments":[{"%s":{"nodes":[{"timestamp":"2024-01-01","message":"secret","query":"secret"}]}}]}}}`, name)
					if fail {
						body = `{"errors":[{"message":"request failed"}]}`
					}
					srv := logsStubServer(t, body)
					defer srv.Close()
					setupLogsConfig(srv)
					t.Cleanup(func() { SetConfig(Config{}) })
					client := recordLogWPEvents(t)
					cmd, run := LogsCmd(), runLogs
					if name == "slowlogs" {
						cmd, run = SlowlogsCmd(), runSlowlogs
					}
					ctx, cancel := context.WithTimeout(logsCtx(42, 7), 2*time.Second)
					defer cancel()
					cmd.SetContext(ctx)
					cmd.SetOut(cancelOnWrite{cancel})
					if err := cmd.Flags().Set("follow", fmt.Sprint(follow)); err != nil {
						t.Fatal(err)
					}
					_, _ = run(cmd, nil)
					prefix := name + "_command_"
					outcome := prefix
					if follow {
						outcome += "follow_"
					}
					if fail {
						outcome += "error"
					} else {
						outcome += "success"
					}
					es := client.events
					if len(es) != 2 || es[0].name != prefix+"execute" || es[1].name != outcome {
						t.Fatalf("events = %#v", es)
					}
					for _, e := range es {
						if e.props["app_id"] != int64(42) || e.props["env_id"] != int64(7) || e.props["command"] != "vip "+name || e.props["follow"] != follow || e.props["limit"] != 500 || strings.Contains(fmt.Sprint(e.props), "secret") {
							t.Errorf("unexpected event %#v", e)
						}
					}
					props := es[1].props
					if follow && (props["request_number"] != 1 || props["request_delay"] != 30) {
						t.Errorf("request metadata = %#v", props)
					}
					if fail && props["error"] == nil || !fail && props["total"] != 1 {
						t.Errorf("outcome = %#v", props)
					}
				})
			}
		}
	}
}

type cancelOnWrite struct{ cancel context.CancelFunc }

func (w cancelOnWrite) Write(b []byte) (int, error) { w.cancel(); return len(b), nil }

func TestWPTelemetry(t *testing.T) {
	for _, tc := range []struct{ name, trigger, outcome, reason string }{
		{"declined", "", "wpcli_confirm_cancel", ""},
		{"auth missing", `{"data":{"triggerWPCLICommandOnAppEnvironment":null}}`, "wp_command_error", "no_ssh_auth_data"},
		{"api failure", `{"errors":[{"message":"secret"}]}`, "wp_command_error", "api_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &wpStub{body: wpEnvInfoBody(2), triggerBody: tc.trigger}
			setupWPTest(t, stub)
			SetWPYes(tc.trigger != "")
			defer SetWPYes(false)
			defer stubImportPrompts("", false)()
			c := recordLogWPEvents(t)
			cmd := WPCmd()
			cmd.SetContext(wpCtx(42, 7, 2, "production"))
			cmd.SetOut(io.Discard)
			_ = runWP(cmd, []string{"eval", "secret", "--foo=secret"})
			es := c.events
			if len(es) != 2 || es[0].name != "wpcli_command_execute" || es[1].name != tc.outcome {
				t.Fatalf("events = %#v", es)
			}
			if es[0].props["app_id"] != int64(42) || es[0].props["env_id"] != int64(7) || es[0].props["method"] != "shell" {
				t.Errorf("execution = %#v", es[0])
			}
			if tc.reason != "" && (es[1].props["execution_type"] != "ssh" || es[1].props["error"] != tc.reason || es[1].props["app"] != int64(42) || es[1].props["env"] != int64(7)) {
				t.Errorf("outcome = %#v", es[1])
			}
			if strings.Contains(fmt.Sprint(es), "secret") {
				t.Error("sent command inputs or API details to telemetry")
			}
		})
	}
}

func TestWPCommandForAnalytics(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"option", "get", "secret"}, `"option" "get"`},
		{[]string{"user", "list", "--token=secret"}, `"user" "list"`},
		{[]string{"plugin", "--token=secret"}, "other"},
		{[]string{"custom", "secret"}, "other"},
		{[]string{"eval", "secret"}, "other"},
	} {
		if got := wpCommandForAnalytics(tc.args); got != tc.want {
			t.Errorf("wpCommandForAnalytics(%q) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestWPShellInterruptTelemetry(t *testing.T) {
	setupWPTest(t, &wpStub{body: wpEnvInfoBodyWithStrategy(2, "websocket", "production")})
	client := recordLogWPEvents(t)
	cmd := WPCmd()
	cmd.SetContext(wpCtx(42, 7, 2, "production"))
	cmd.SetIn(strings.NewReader("\x03"))
	cmd.SetOut(io.Discard)
	if err := runWP(cmd, nil); err != nil {
		t.Fatal(err)
	}
	if len(client.events) != 2 || client.events[1].name != "wpcli_cancel_command" || client.events[1].props["method"] != "subshell" {
		t.Fatalf("events = %#v", client.events)
	}
}
