package commands

import (
	"encoding/json/v2"
	"io"
	"testing"

	"github.com/Automattic/vip/internal/appctx"
	"github.com/Automattic/vip/internal/telemetry"
)

func captureFileEvents(t *testing.T) *devEnvEventClient {
	t.Helper()
	for _, key := range []string{"NODE_ENV", "GO_ENV", "DO_NOT_TRACK"} {
		t.Setenv(key, "")
	}
	before := GetConfig()
	t.Cleanup(func() { SetConfig(before) })
	cfg := before
	client := &devEnvEventClient{}
	cfg.Tracker = &telemetry.Tracker{Client: client}
	SetConfig(cfg)
	return client
}

func TestFileTelemetryBackup(t *testing.T) {
	setupBackupTest(t, &backupStub{statusBodies: []string{backupJobBody(true, "running"), backupJobBody(false, "success")}})
	client := captureFileEvents(t)
	cmd := BackupDBCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	ctx := importCtx(42, 7, 2)
	appctx.FromContext(ctx).Env.UniqueLabel = "dev"
	cmd.SetContext(ctx)
	if err := runBackupDB(cmd, nil); err != nil {
		t.Fatal(err)
	}
	if len(client.events) != 2 || client.events[0].name != "backup_db_command_execute" || client.events[1].name != "backup_db_command_success" {
		t.Fatalf("events: %#v", client.events)
	}
	for _, ev := range client.events {
		if ev.props["app"] != int64(42) || ev.props["env"] != "dev" {
			t.Errorf("missing target: %#v", ev)
		}
	}
}

func TestFileTelemetryExportFailure(t *testing.T) {
	setupExportTest(t, &exportStub{statusBodies: []string{`{"data":{"app":{"id":42,"environments":[{"id":7,"latestBackup":null,"jobs":[]}]}}}`}})
	client := captureFileEvents(t)
	cmd := ExportSQLCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetContext(importCtx(42, 7, 2))
	if err := runExportSQL(cmd, nil); err == nil {
		t.Fatal("expected missing backup")
	}
	if len(client.events) != 2 || client.events[0].name != "export_sql_command_execute" || client.events[1].name != "export_sql_command_error" || client.events[1].props["error_type"] != "no_backup_found" {
		t.Fatalf("events: %#v", client.events)
	}
}

func TestFileTelemetrySearchReplace(t *testing.T) {
	t.Setenv("VIP_SEARCH_REPLACE_BIN", fakeSearchReplaceBinary(t))
	client := captureFileEvents(t)
	cmd := SearchReplaceCmd()
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	cmd.SetArgs([]string{writeTempSQL(t, "abcd"), "--search-replace=ab,cd"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if len(client.events) != 2 || client.events[0].name != "searchreplace_started" || client.events[1].name != "searchreplace_completed" || client.events[0].props["is_import"] != false || client.events[1].props["file_size"] != int64(4) {
		t.Fatalf("events: %#v", client.events)
	}
}

func TestFileTelemetryValidation(t *testing.T) {
	client := captureFileEvents(t)
	if _, err := runValidateSQL(t, writeTempBytes(t, "x.sql.gz", gzipBytes(t, "test"))); err == nil || len(client.events) != 0 {
		t.Fatalf("compressed file must fail before post-validation: %v, %#v", err, client.events)
	}
	cmd := ImportSQLCmd()
	cmd.SetOut(io.Discard)
	cmd.SetContext(importCtx(42, 7, 2))
	if _, err := validateAndGetTableNames(cmd, nil, 42, 7, writeTempSQL(t, "DROP DATABASE foo;"), false, nil, false); err == nil {
		t.Fatal("expected validation error")
	}
	if len(client.events) != 2 || client.events[0].name != "import_validate_sql_command_execute" || client.events[1].name != "import_validate_sql_command_failure" || client.events[1].props["is_import"] != true {
		t.Fatalf("events: %#v", client.events)
	}
	summary, _ := client.events[1].props["error"].(string)
	var counts map[string]int
	if err := json.Unmarshal([]byte(summary), &counts); err != nil || counts["problems_found"] == 0 {
		t.Fatalf("summary: %q (%v)", summary, err)
	}
}

func TestFileTelemetryImportTarget(t *testing.T) {
	client := captureFileEvents(t)
	cmd := ImportSQLStatusCmd()
	cmd.SetContext(importCtx(42, 7, 3))
	if err := runImportSQLStatus(cmd, nil); err == nil {
		t.Fatal("expected unsupported app")
	}
	if len(client.events) != 1 || client.events[0].props["app_id"] != int64(42) || client.events[0].props["env_id"] != int64(7) {
		t.Fatalf("events: %#v", client.events)
	}
}

func TestFileTelemetryDeployValidation(t *testing.T) {
	client := captureFileEvents(t)
	if err := runAppDeployValidate(AppDeployValidateCmd(), []string{writeTempSQL(t, "plain text")}); err == nil {
		t.Fatal("expected validation error")
	}
	if len(client.events) != 1 || client.events[0].name != "deploy_app_command_error" || client.events[0].props["error_type"] != "uncompressed-file" {
		t.Fatalf("events: %#v", client.events)
	}
}
