//go:build parity && !windows

package parity

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json/v2"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Generate compressible entries so the boundary is tested against the nested
// file's uncompressed size, without committing a large archive to the repo.
func nestedArchive(t *testing.T, ext string, size int) string {
	t.Helper()
	var buf bytes.Buffer
	data := make([]byte, size)
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if ext == ".zip" {
		z := zip.NewWriter(&buf)
		w, err := z.Create("app/private-name.TAR.GZ")
		check(err)
		_, err = w.Write(data)
		check(err)
		check(z.Close())
	} else {
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		check(tw.WriteHeader(&tar.Header{Name: "app/private-name.ZiP", Mode: 0644, Size: int64(size)}))
		_, err := tw.Write(data)
		check(err)
		check(tw.Close())
		check(gz.Close())
	}
	path := filepath.Join(t.TempDir(), "deploy"+ext)
	check(os.WriteFile(path, buf.Bytes(), 0600))
	return path
}

type replacementPair struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type fileTracksFixture struct {
	mu                        sync.Mutex
	forms                     []url.Values
	presigns, uploads, starts int
	uploaded                  []byte
	pairs                     []replacementPair
}

func (f *fileTracksFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/tracks":
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		f.forms = append(f.forms, r.PostForm)
		return
	case "/upload/site-import-presigned-url":
		f.presigns++
		fmt.Fprintf(w, `{"url":"http://%s/put","options":{"method":"PUT","headers":{}}}`, r.Host)
		return
	case "/put":
		f.uploads++
		f.uploaded, _ = io.ReadAll(r.Body)
		return
	}
	var op struct {
		Name      string `json:"operationName"`
		Variables struct {
			EnvID int `json:"envId"`
			Input struct {
				Pairs []replacementPair `json:"searchReplace"`
			} `json:"input"`
		} `json:"variables"`
	}
	if err := json.UnmarshalRead(r.Body, &op); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	recording := ""
	switch op.Name {
	case "isVIP", "IsVIP":
		io.WriteString(w, `{"data":{"me":{"isVIP":true}}}`)
	case "ValidateCustomDeployAccess":
		io.WriteString(w, `{"data":{"validateCustomDeployAccess":{"success":true,"appId":42,"envId":7,"envType":"develop","envUniqueLabel":"develop","primaryDomainName":"example.com","launched":false}}}`)
	case "StartCustomDeploy":
		f.starts++
		io.WriteString(w, `{"data":{"startCustomDeploy":{"success":true,"message":"queued"}}}`)
	case "App", "ResolveAppByName":
		recording = "import-sql-shared/resolve-app"
		if op.Variables.EnvID != 0 {
			recording = "import-sql-status-completed/progress"
		}
	case "ImportSQLEnvInfo":
		recording = "import-sql-shared/env-info"
	case "AppMultiSiteCheck":
		recording = "import-sql-shared/multisite"
	case "ImportSQLProgress":
		recording = "import-sql-status-completed/progress"
	case "StartImport":
		f.starts++
		f.pairs = op.Variables.Input.Pairs
		io.WriteString(w, `{"data":{"startImport":{"success":true,"message":"queued","app":{"id":42,"name":"parityapp"}}}}`)
	default:
		http.Error(w, "unexpected operation "+op.Name, 400)
	}
	if recording != "" {
		b, err := os.ReadFile("../../testdata/parity/recordings/" + recording + ".json")
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Write(b)
	}
}

type fileTracksCase struct {
	name           string
	args, events   []string
	reason, answer string
}

func (tc fileTracksCase) checkEvents(t *testing.T, runtime string, forms []url.Values, inputSize int) []map[string]string {
	t.Helper()
	var names []string
	var props []map[string]string
	for _, form := range forms {
		field := func(k string) string { return form.Get("events[0][" + k + "]") }
		name := strings.TrimPrefix(strings.TrimPrefix(field("_en"), "vip_cli_dev_"), "vip_cli_")
		names = append(names, name)
		fields := commandProperties(form)
		if (strings.HasPrefix(name, "import_validate_sql_") || name == "searchreplace_started") && field("is_import") != "true" {
			t.Errorf("%s missing import marker on %s", runtime, name)
		}
		if name == "search_replace_in_place_cancelled" && (field("app_id") != "42" || field("env_id") != "7" || field("is_import") != "true" || field("in_place") != "true") {
			t.Errorf("%s missing cancellation context", runtime)
		}
		if name == "searchreplace_completed" {
			ms, err := strconv.ParseFloat(fields["time_to_run"], 64)
			if err != nil || ms < 0 || math.IsNaN(ms) || math.IsInf(ms, 0) || fields["file_size"] != strconv.Itoa(inputSize) {
				t.Errorf("%s invalid replacement metrics %v", runtime, fields)
			}
			delete(fields, "time_to_run")
		}
		props = append(props, fields)
		if field("cli_runtime") != runtime || field("cli_runtime_version") == "" || field("cli_version") == "" {
			t.Errorf("%s %s missing runtime metadata", runtime, name)
		}
		if strings.Contains(form.Encode(), "private-") || field("verify_error") != "" {
			t.Errorf("%s leaked file details", name)
		}
		if strings.HasPrefix(name, "deploy_app_") || strings.HasPrefix(name, "import_sql_") {
			if field("app_id") != "42" || field("env_id") != "7" {
				t.Errorf("%s missing target", name)
			}
		}
		if strings.HasSuffix(name, "_command_error") && field("error_type") != tc.reason {
			t.Errorf("%s reason %q", name, field("error_type"))
		}
		if tc.reason == "large-archive-files" && field("large_archive_file_count") != "1" {
			t.Error("missing oversized entry count")
		}
	}
	if !slices.Equal(names, tc.events) {
		t.Errorf("%s got %v want %v", runtime, names, tc.events)
	}
	return props
}

func (tc fileTracksCase) run(t *testing.T, spec RunSpec) (string, int) {
	t.Helper()
	var code int
	var output string
	if tc.answer != "" {
		steps := []promptStep{{"EXAMPLE.COM", tc.answer}}
		if slices.Contains(tc.args, "--in-place") {
			answer := "y"
			if tc.name == "in-place-decline" {
				answer = "n"
			}
			steps = append(steps, promptStep{"on your input file?", answer})
		}
		output, code = runPrompts(t, spec.Binary, "", spec.Argv, spec.Env, false, steps...)
	} else {
		res, err := Run(spec)
		if err != nil {
			t.Fatal(err)
		}
		code, output = res.ExitCode, res.Stdout+res.Stderr
	}
	return output, code
}

func TestFileTracksParity(t *testing.T) {
	node, bin, preload := tracksBinaries(t)
	const limit = 20 << 20
	large := nestedArchive(t, ".zip", limit+1)
	broken := filepath.Join(t.TempDir(), "broken.zip")
	if err := os.WriteFile(broken, []byte("PK\x03\x04truncated"), 0600); err != nil {
		t.Fatal(err)
	}
	gzipFile := func(contents string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "broken.tgz")
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		if _, err := gz.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const sql = "SELECT 'private-source';\n"
	source := filepath.Join(t.TempDir(), "input.sql")
	if err := os.WriteFile(source, []byte(sql), 0600); err != nil {
		t.Fatal(err)
	}
	badSQL := filepath.Join(t.TempDir(), "invalid name.sql")
	badZip := filepath.Join(t.TempDir(), "invalid name.zip")
	badExt := filepath.Join(t.TempDir(), "deploy.rar")
	for _, path := range []string{badSQL, badZip, badExt} {
		if err := os.WriteFile(path, []byte("PK\x03\x04truncated"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	deploy := func(path string) []string {
		return []string{"@parityapp.develop", "app", "deploy", path, "--skip-confirmation"}
	}
	imp := func(path string) []string {
		return []string{"@parityapp.develop", "import", "sql", path, "--skip-validate", "--search-replace=private-source,replaced"}
	}
	rejected := []string{"deploy_app_command_error"}
	accepted := []string{"deploy_app_command_execute", "deploy_app_upload_complete"}
	begin := []string{"command_appcontext_param_select", "import_sql_command_execute"}
	for _, tc := range []fileTracksCase{
		{"deploy-invalid-name", deploy(badZip), rejected, "invalid-filename", ""},
		{"deploy-invalid-extension", deploy(badExt), rejected, "invalid-extension", ""},
		{"import-invalid-name", imp(badSQL), append(slices.Clone(begin), "import_sql_command_error"), "invalid-filename", ""},
		{"import-missing", imp(filepath.Join(t.TempDir(), "no.sql")), append(slices.Clone(begin), "import_sql_command_error"), "sqlfile-unreadable", ""},
		{"large-zip", deploy(large), rejected, "large-archive-files", ""},
		{"large-tgz", deploy(nestedArchive(t, ".tgz", limit+1)), rejected, "large-archive-files", ""},
		{"broken-tgz", deploy(gzipFile("invalid tar data")), rejected, "large-archive-file-verify-failed", ""},
		{"empty-tgz", deploy(gzipFile("")), rejected, "large-archive-file-verify-failed", ""},
		{"skip-still-checks-extension", append(deploy(badExt), "--skip-large-file-validation"), rejected, "invalid-extension", ""},
		{"broken-zip", deploy(broken), rejected, "large-archive-file-verify-failed", ""},
		{"at-limit", deploy(nestedArchive(t, ".tar.gz", limit)), accepted, "", ""},
		{"explicit-skip", append(deploy(large), "--skip-large-file-validation"), accepted, "", ""},
		{"import-validation", []string{"@parityapp.develop", "import", "sql", "../../testdata/parity/recordings/import-sql-validation-failure/dirty.sql"}, append(slices.Clone(begin), "import_validate_sql_command_execute", "import_validate_sql_command_failure"), "validation", ""},
		{"in-place-decline", append(imp(source), "--in-place"), append(slices.Clone(begin), "search_replace_in_place_cancelled"), "", "EXAMPLE.COM"},
		{"in-place", append(imp(source), "--in-place"), append(slices.Clone(begin), "searchreplace_started", "searchreplace_completed", "import_sql_upload_complete"), "", "EXAMPLE.COM"},
		{"import-output", imp(source), append(slices.Clone(begin), "searchreplace_started", "searchreplace_completed", "import_sql_upload_complete"), "", "EXAMPLE.COM"},
		{"import-local", imp(source), append(slices.Clone(begin), "import_sql_upload_complete"), "", "EXAMPLE.COM"},
		{"import-url", imp("https://example.invalid/input.sql"), begin, "", "EXAMPLE.COM"},
		{"import-decline", imp(source), append(slices.Clone(begin), "import_sql_unexpected_tables"), "", "NO"},
		{"import-invalid", imp("../../testdata/parity/recordings/import-sql-bad-extension/file.txt"), append(slices.Clone(begin), "import_sql_command_error"), "invalid-extension", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reference []map[string]string
			var companion string
			inPlace := slices.Contains(tc.args, "--in-place")
			declineRewrite := tc.name == "in-place-decline"
			if tc.name == "import-output" || tc.name == "in-place" {
				arch := runtime.GOARCH
				if arch == "amd64" {
					arch = "x64"
				}
				companion = filepath.Join("../../__fixtures__/search-replace-binaries", "go-search-replace-test-"+runtime.GOOS+"-"+arch)
				if _, err := os.Stat(companion); os.IsNotExist(err) {
					t.Skip("no search-replace fixture for this platform")
				}
			}
			for _, runtime := range []string{"node", "go"} {
				f := &fileTracksFixture{}
				srv := httptest.NewServer(f)
				env := map[string]string{"API_HOST": srv.URL, "NO_COLOR": "1"}
				if tc.args[1] == "app" {
					env["WPVIP_DEPLOY_TOKEN"] = "deploy-fixture"
				}
				t.Cleanup(srv.Close)
				args := slices.Clone(tc.args)
				var copyPath string
				if companion != "" {
					env["VIP_SEARCH_REPLACE_BIN"] = companion
				}
				if inPlace {
					copyPath = filepath.Join(t.TempDir(), "original.sql")
					if err := os.WriteFile(copyPath, []byte(sql), 0600); err != nil {
						t.Fatal(err)
					}
					args[3] = copyPath
				} else if tc.name == "import-output" {
					copyPath = filepath.Join(t.TempDir(), "copy.sql")
					args = append(args, "--output="+copyPath)
				}
				spec := tracksSpec(runtime, node, bin, preload, args, env)
				output, code := tc.run(t, spec)
				srv.Close()
				if copyPath != "" {
					data, err := os.ReadFile(copyPath)
					wantCopy := "SELECT 'replaced';\n"
					if declineRewrite {
						wantCopy = sql
					}
					if err != nil || string(data) != wantCopy {
						t.Errorf("%s incorrect local output %q %v", runtime, data, err)
					}
				}
				failed := tc.reason != "" || tc.answer == "NO"
				if strings.HasPrefix(tc.reason, "large-archive-") && !strings.Contains(output, "--skip-large-file-validation") {
					t.Errorf("%s missing recovery instructions", runtime)
				}
				if tc.reason == "large-archive-files" && !strings.Contains(output, "private-name") {
					t.Errorf("%s did not identify the offending archive to the caller", runtime)
				}
				if (code != 0) != failed {
					t.Errorf("%s exit %d: %s", runtime, code, output)
				}
				wantStart, wantUpload := 1, 1
				if failed || declineRewrite {
					wantStart, wantUpload = 0, 0
				} else if tc.name == "import-url" {
					wantUpload = 0
				}
				if f.presigns != wantUpload || f.uploads != wantUpload || f.starts != wantStart {
					t.Errorf("%s presigns=%d uploads=%d mutations=%d", runtime, f.presigns, f.uploads, f.starts)
				}
				if tc.answer == "EXAMPLE.COM" && !declineRewrite {
					wantSQL := sql
					if inPlace {
						wantSQL = "SELECT 'replaced';\n"
					}
					// CUTOVER-BREAKING-CHANGES 1.23: Go omits already applied pairs.
					if inPlace && runtime == "go" {
						if len(f.pairs) != 0 {
							t.Error("Go resubmitted an in-place replacement")
						}
					} else if len(f.pairs) != 1 || f.pairs[0].From != "private-source" || f.pairs[0].To != "replaced" {
						t.Errorf("%s missing server-side replacements", runtime)
					}
					if wantUpload == 1 && string(f.uploaded) != wantSQL {
						t.Errorf("%s uploaded unexpected SQL", runtime)
					}
				}
				props := tc.checkEvents(t, runtime, f.forms, len(sql))
				if runtime == "node" {
					reference = props
				} else if !reflect.DeepEqual(props, reference) {
					t.Errorf("event properties differ: node %v go %v", reference, props)
				}
			}
		})
	}
}
