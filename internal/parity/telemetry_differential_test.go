//go:build parity

package parity

import (
	"archive/zip"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

func tracksBinaries(t *testing.T) (string, string, string) {
	t.Helper()
	node := ResolveNodeVipBin(os.Getenv("NODE_VIP_BIN"), DefaultNodeVipBinProbe())
	if !node.Ready {
		t.Skip(LoudSkip(t.Name(), node.Reason))
	}
	bin := filepath.Join(t.TempDir(), "tracks.test")
	build := exec.Command("go", "test", "-c", "-tags=parity", "-ldflags=-X github.com/Automattic/vip/internal/version.Version=5.0.0-fixture", "-o", bin, "../../cmd/vip-next")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	preload, err := filepath.Abs("../../testdata/parity/telemetry/capture.cjs")
	if err != nil {
		t.Fatal(err)
	}
	return node.Path, bin, preload
}

func tracksSpec(runtime, node, bin, preload string, args []string, env map[string]string) RunSpec {
	spec := RunSpec{Binary: bin, Argv: append([]string{"-test.run=^TestTracksCLI$", "--"}, args...)}
	if runtime == "node" {
		spec.Binary = node
		spec.Argv = args
		env["NODE_OPTIONS"] = `--require="` + preload + `"`
	} else {
		env["VIP_TRACKS_PARITY"] = "1"
	}
	spec.Env = FixtureEnv(env)
	return spec
}

func validationZip(t *testing.T, name string, attr uint32) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	z := zip.NewWriter(file)
	for _, dir := range []string{"app/", "app/themes/"} {
		if _, err := z.Create(dir); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := z.CreateHeader(&zip.FileHeader{Name: "app/themes/private-link", ExternalAttrs: attr}); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTracksParity(t *testing.T) {
	node, bin, preload := tracksBinaries(t)
	for _, tc := range []struct {
		name         string
		args, events []string
		fails        bool
	}{
		{"whoami", []string{"whoami"}, []string{"whoami_command_execute", "whoami_command_success"}, false},
		{"opt-out", []string{"whoami"}, nil, false},
		{"envvars", []string{"@parityapp.develop", "config", "envvar", "list", "--format=json"}, []string{"command_appcontext_param_select", "envvar_list_command_execute", "envvar_list_command_success"}, false},
		{"app-get", []string{"app", "parityapp", "--format=json"}, []string{"app_command_execute", "app_command_success", "command_output"}, false},
		{"app-missing", []string{"app", "missing"}, []string{"app_command_execute", "app_command_fetch_error"}, false},
		{"apps", []string{"app", "list", "--format=json"}, []string{"app_list_command_execute", "app_list_command_success", "command_output"}, false},
		{"fetch-error", []string{"app", "list"}, []string{"app_list_command_execute", "app_list_command_fetch_error"}, false},
		{"empty", []string{"app", "list"}, []string{"app_list_command_execute", "app_list_command_fetch_error"}, false},
		{"deploy-uppercase", []string{"app", "deploy", "validate", validationZip(t, "valid.ZIP", 0)}, []string{"deploy_validate_app_command_execute"}, false},
		{"deploy-dos-link", []string{"app", "deploy", "validate", validationZip(t, "dos.zip", 0x0400)}, []string{"deploy_validate_app_command_execute"}, true},
		{"deploy-archive", []string{"app", "deploy", "validate", "../../testdata/parity/recordings/app-deploy-validate/clean.tar.gz"}, []string{"deploy_validate_app_command_execute"}, false},
		{"deploy-invalid", []string{"app", "deploy", "validate", "../../testdata/parity/recordings/import-validate-sql-clean/clean.sql"}, []string{"deploy_app_command_error"}, true},
		{"sql-clean", []string{"import", "validate-sql", "../../testdata/parity/recordings/import-validate-sql-clean/clean.sql"}, []string{"import_validate_sql_command_execute", "import_validate_sql_command_success"}, false},
		{"sql-dangerous", []string{"import", "validate-sql", "../../testdata/parity/recordings/import-validate-sql-dangerous-stmt/dangerous.sql"}, []string{"import_validate_sql_command_execute", "import_validate_sql_command_failure"}, true},
		{"unknown-command", []string{"no-such-command"}, []string{"command_validation_error"}, true},
		{"invalid-option", []string{"whoami", "--not-an-option"}, []string{"command_validation_error"}, true},
		{"invalid-env", []string{"@parityapp.absent", "defensive-mode", "enable"}, []string{"command_appcontext_param_select", "command_childcontext_param_error"}, true},
		{"explicit-help", []string{"backup", "--help"}, nil, false},
		{"dev-env-missing", []string{"dev-env", "envvar", "list", "--slug=missing"}, []string{"dev_env_envvar_list_command_execute", "dev_env_envvar_list_command_error"}, true},
		{"missing-positional", []string{"app", "deploy", "validate"}, []string{"command_validation_error"}, true},
		{"token-rejected", []string{"@parityapp.develop", "app", "deploy-token", "generate"}, []string{"command_appcontext_param_select", "deploy_token_generate_command_execute", "deploy_token_generate_command_error"}, true},
		{"token-error", []string{"@parityapp.develop", "app", "deploy-token", "generate"}, []string{"command_appcontext_param_select", "deploy_token_generate_command_execute", "deploy_token_generate_command_error"}, true},
		{"step-up", []string{"@parityapp.develop", "defensive-mode", "enable", "--non-interactive"}, []string{"command_appcontext_param_select", "defensive_mode_enable_command_execute", "rechallenge_required", "rechallenge_interaction_required"}, true},
		{"group", []string{"backup"}, []string{"command_help_view"}, false},
		{"generate", []string{"@parityapp.develop", "app", "deploy-token", "generate", "--format=json"}, []string{"command_appcontext_param_select", "deploy_token_generate_command_execute", "deploy_token_generate_command_success", "command_output"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var forms []url.Values
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/tracks" {
					if err := r.ParseForm(); err != nil {
						t.Error(err)
					}
					mu.Lock()
					forms = append(forms, r.PostForm)
					mu.Unlock()
					return
				}
				w.Header().Set("Content-Type", "application/json")
				var operation struct {
					Name      string `json:"operationName"`
					Variables struct {
						Input struct {
							IDs []int64 `json:"environmentIds"`
						} `json:"input"`
					} `json:"variables"`
				}
				if err := json.UnmarshalRead(r.Body, &operation); err != nil {
					t.Error(err)
					return
				}
				if tc.name == "fetch-error" && (operation.Name == "Apps" || operation.Name == "AppList") {
					io.WriteString(w, "invalid")
					return
				}
				switch operation.Name {
				case "UpdateDefensiveModeStatus":
					data, err := os.ReadFile("../../testdata/parity/recordings/defensive-mode-enable-rechallenge/mutation-elevated.json")
					if err != nil {
						t.Error(err)
					}
					w.Write(data)
					return
				case "GenerateCustomDeployAccess":
					if !slices.Equal(operation.Variables.Input.IDs, []int64{7}) {
						t.Error("wrong target")
					}
					if tc.name == "token-rejected" {
						io.WriteString(w, `{"errors":[{"message":"fixture rejection"}]}`)
						return
					}
					if tc.name == "token-error" {
						io.WriteString(w, `{"data":{"generateCustomDeployAccess":null}}`)
						return
					}
				}
				edges := `[{"id":42,"name":"parityapp","repo":"fixture","organization":{"id":12,"salesforceId":"acct"},"environments":[{"id":7,"appId":42,"name":"develop","type":"develop","uniqueLabel":"develop","currentCommit":"abc1234","primaryDomain":{"name":"fixture.invalid"}}]}]`
				if tc.name == "empty" || tc.name == "app-missing" {
					edges = "[]"
				}
				fmt.Fprintf(w, `{"data":{"app":{"id":42,"environments":[{"id":7,"environmentVariables":{"total":1,"nodes":[{"name":"FOO"}]}}]},"apps":{"total":1,"nextCursor":null,"edges":%s},"me":{"id":42,"displayName":"Fixture","isVIP":true},"generateCustomDeployAccess":{"token":"fixture-secret","expiresAt":"2030-01-01"}}}`, edges)
			}))
			defer srv.Close()
			var nodeProps []map[string]string
			for _, runtime := range []string{"node", "go"} {
				env := map[string]string{"API_HOST": srv.URL}
				if tc.name == "dev-env-missing" {
					env["XDG_DATA_HOME"] = t.TempDir()
				}
				if tc.name == "opt-out" {
					env["VIP_TRACKS_TEST_OPTOUT"] = "1"
				}
				spec := tracksSpec(runtime, node, bin, preload, tc.args, env)
				res, err := Run(spec)
				if err != nil {
					t.Fatal(err)
				}
				if tc.name == "generate" && !strings.Contains(res.Stdout, "fixture-secret") {
					t.Errorf("%s missing generated token", runtime)
				}
				if tc.name == "token-rejected" && (!strings.Contains(res.Stdout+res.Stderr, "Failed to generate deploy token:") || !strings.Contains(res.Stdout+res.Stderr, "fixture rejection")) {
					t.Errorf("%s lost the command-specific rejection: %s%s", runtime, res.Stdout, res.Stderr)
				}
				// Cutover difference 1.1: Node prints help and exits successfully.
				wantFailure := tc.fails && !(tc.name == "missing-positional" && runtime == "node")
				if (res.ExitCode != 0) != wantFailure {
					t.Errorf("%s failed: %v %+v", runtime, err, res)
				}
				mu.Lock()
				got := forms
				forms = nil
				mu.Unlock()
				var events []string
				var properties []map[string]string
				for i, form := range got {
					field := func(k string) string { return form.Get("events[0][" + k + "]") }
					name := commandEventName(runtime, field("_en"), tc.events, i)
					events = append(events, name)
					properties = append(properties, commandProperties(form))
					if name == "dev_env_envvar_list_command_error" && field("failure") != "Environment not found." {
						t.Errorf("%s wrong missing environment category %q", runtime, field("failure"))
					}
					if tc.name == "missing-positional" && field("error") != "Missing required arg" {
						t.Errorf("%s wrong validation category %q", runtime, field("error"))
					}
					if tc.name == "token-rejected" && name == "deploy_token_generate_command_error" && field("error") != "Token generation failed" {
						t.Errorf("%s wrong rejection category %q", runtime, field("error"))
					}
					if field("cli_runtime") != runtime || field("cli_runtime_version") == "" || field("cli_version") == "" || field("is_vip") != "true" || form.Get("commonProps[_ut]") != "vip:user_id" {
						t.Errorf("%s %s missing or invalid common properties: %v", runtime, name, form)
					}
					if runtime == "go" && field("cli_version") != "5.0.0-fixture" {
						t.Errorf("wrong build version: %s", field("cli_version"))
					}
					if strings.HasPrefix(name, "defensive_mode_") && (field("org_id") != "12" || field("org_sfid") != "acct") {
						t.Error("missing organization metadata")
					}
					if strings.Contains(form.Encode(), "fixture-secret") {
						t.Error("token leaked to analytics")
					}
					if strings.HasPrefix(name, "import_validate_sql_") && field("is_import") != "false" {
						t.Error("missing standalone validation marker")
					}
					if name == "command_output" && field("format") != "json" {
						t.Error("missing output format")
					}
					if tc.name == "empty" && name == "app_list_command_fetch_error" && field("error") != "No apps found" {
						t.Error("missing empty-list reason")
					}
					if strings.HasPrefix(name, "whoami_") && field("command") != "vip whoami" {
						t.Error("missing command")
					}
					if strings.HasPrefix(name, "deploy_token_") && (field("app") != "42" || field("env") != "develop") {
						t.Error("missing target")
					}
				}
				if runtime == "node" {
					nodeProps = properties
				} else if !reflect.DeepEqual(nodeProps, properties) {
					t.Errorf("command properties differ: node %v go %v", nodeProps, properties)
				}
				if !slices.Equal(events, tc.events) {
					t.Errorf("%s events %v want %v", runtime, events, tc.events)
				}
			}
		})
	}
}

// Development Node builds use a different Tracks prefix. Match the complete
// event so that the "dev_" in a dev_env command name survives either prefix.
func commandEventName(runtime, wireName string, expected []string, index int) string {
	if runtime == "node" && index < len(expected) && wireName == "vip_cli_dev_"+expected[index] {
		return expected[index]
	}
	return strings.TrimPrefix(wireName, "vip_cli_")
}

// Compare all event properties except the separately checked identity fields
// and the legacy runtime-specific markers retained for existing dashboards.
func commandProperties(form url.Values) map[string]string {
	props := make(map[string]string)
	for k := range form {
		field, ok := strings.CutPrefix(k, "events[0][")
		if !ok {
			continue
		}
		field = strings.TrimSuffix(field, "]")
		switch field {
		case "_en", "cli_version", "cli_runtime", "cli_runtime_version", "node_version", "cli_binary_kind":
			continue
		}
		props[field] = form.Get(k)
	}
	return props
}
