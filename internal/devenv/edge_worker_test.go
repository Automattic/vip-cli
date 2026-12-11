package devenv

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/devenv/paths"
	"github.com/Automattic/vip/internal/edgeworkers"
)

type workerRunner struct {
	failProbe bool
	calls     []string
}

func (r *workerRunner) Compose(_ context.Context, _ string, args ...string) error {
	r.calls = append(r.calls, strings.Join(args, " "))
	return nil
}
func (r *workerRunner) ComposeOut(context.Context, string, ...string) ([]byte, error) {
	return []byte("container\n"), nil
}
func (r *workerRunner) DockerOut(_ context.Context, args ...string) ([]byte, error) {
	if args[0] == "inspect" {
		return []byte("127.0.0.2"), nil
	}
	return []byte(`{"serverStatus":{"http://127.0.0.2:80":"UP"}}`), nil
}
func (r *workerRunner) Docker(_ context.Context, args ...string) error {
	r.calls = append(r.calls, args[0])
	if args[0] == "run" && r.failProbe {
		r.failProbe = false
		return errors.New("bad module")
	}
	return nil
}

// A minimal WASM module exporting memory, alloc and on_client_response.
func workerFixture() []byte {
	return []byte("\x00asm\x01\x00\x00\x00" +
		"\x01\x0e\x02\x60\x01\x7f\x01\x7f\x60\x04\x7f\x7f\x7f\x7f\x01\x7e" +
		"\x03\x03\x02\x00\x01\x05\x03\x01\x00\x01" +
		"\x07\x27\x03\x06memory\x02\x00\x05alloc\x00\x00\x12on_client_response\x00\x01" +
		"\x0a\x0b\x02\x04\x00\x41\x00\x0b\x04\x00\x42\x00\x0b")
}

func TestLocalDeploymentLifecycle(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	const slug = "local"
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(writeNewEnv(CreateConfig{Slug: slug}))
	dir := paths.EnvironmentPath(slug)
	r := &workerRunner{}
	s, err := openLocalWorkers(ctx, slug, r)
	must(err)
	defer s.Close()
	read := func(p string) string { t.Helper(); b, e := os.ReadFile(p); must(e); return string(b) }
	file := filepath.Join(dir, "docker-compose.yml")
	baseline := read(file)
	loc := &edgeworkers.Location{Operator: "equals", Value: "/example"}
	source := "first"
	input := edgeworkers.WriteInput{Name: "demo", WASMBinary: base64.StdEncoding.EncodeToString(workerFixture()), Location: edgeworkers.LocationValue{Present: true, Value: loc}, Source: &source}
	w, err := s.Create(ctx, 0, input)
	must(err)
	if w.Active || len(r.calls) != 0 || baseline != read(file) {
		t.Fatal("inactive deployment changed the frontend")
	}
	_, err = s.SetActive(ctx, 0, w.ID, true)
	must(err)
	old, err := currentWorker(dir)
	must(err)
	if read(filepath.Join(dir, old, "workers", "1", "1.wasm")) != string(workerFixture()) {
		t.Fatal("enabled bytes differ from the deployment")
	}
	input.Source = nil
	input.Location = edgeworkers.LocationValue{}
	r.failProbe = true
	if _, err := s.Update(ctx, 0, w.ID, input); err == nil || !strings.Contains(err.Error(), "bad module") {
		t.Fatalf("expected runtime failure: %v", err)
	}
	if after, _ := currentWorker(dir); after != old || !strings.Contains(read(file), old) {
		t.Fatal("rollback failed")
	}
	entries, _ := filepath.Glob(filepath.Join(dir, workerStateDir, "revision-*"))
	if len(entries) != 1 {
		t.Fatalf("orphaned snapshots: %v", entries)
	}
	w, err = s.Update(ctx, 0, w.ID, input)
	must(err)
	if !w.Active || w.Location.Value != "/example" || *w.Source != "first" {
		t.Fatal("update lost prior state")
	}
	w, err = s.SetActive(ctx, 0, w.ID, false)
	must(err)
	if w.Active || read(file) != baseline {
		t.Fatal("disable did not restore WordPress")
	}
	get, err := s.Get(ctx, 0, 0, w.Name, true)
	must(err)
	if get == nil || get.Source == nil {
		t.Fatal("disable forgot deployment")
	}
	_, err = s.SetActive(ctx, 0, w.ID, true)
	must(err)
	must(s.Delete(ctx, 0, w.ID))
	rows, err := s.List(ctx, 0, 0)
	must(err)
	if len(rows) != 0 || baseline != read(file) {
		t.Fatal("delete left a deployment")
	}
}

func TestLocalEdgeWorkerRejectsTraversal(t *testing.T) {
	if _, err := openLocalWorkers(t.Context(), "../other", &workerRunner{}); err == nil {
		t.Fatal("accepted slug traversal")
	}
	dir := t.TempDir()
	state := filepath.Join(dir, workerStateDir)
	if err := os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "active"), []byte("../other"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := currentWorker(dir); err == nil {
		t.Fatal("accepted invalid snapshot")
	}
}

func TestEdgeWorkerPreviewMigration(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	const slug = "demo"
	if err := writeNewEnv(CreateConfig{Slug: slug}); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(paths.EnvironmentPath(slug), workerStateDir)
	const revision = "revision-123"
	dir := filepath.Join(state, revision)
	if err := os.MkdirAll(filepath.Join(dir, "workers", "1"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{
		filepath.Join(state, "active"):                   []byte(revision),
		filepath.Join(dir, "workers", "1", "local.wasm"): workerFixture(),
		filepath.Join(dir, "gateway.conf"):               []byte(`map $uri $program { default ''; ~*^\x2f\x74\x65\x73\x74 local:error; }`),
	} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := t.Context()
	r := &workerRunner{}
	store, err := openLocalWorkers(ctx, slug, r)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Create(ctx, 0, edgeworkers.WriteInput{Name: "new", WASMBinary: base64.StdEncoding.EncodeToString(workerFixture())})
	store.Close()
	if err != nil {
		t.Fatal(err)
	}
	store, err = openLocalWorkers(ctx, slug, r)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	legacy, err := store.Get(ctx, 0, 0, "local", false)
	if err != nil || legacy == nil || !legacy.Active || legacy.OnFailure != "error" || legacy.Location == nil || *legacy.Location != (edgeworkers.Location{Operator: "starts_with", Value: "/test"}) {
		t.Fatalf("preview metadata: %+v, %v", legacy, err)
	}
	if len(r.calls) != 0 || store.registry.Route != workerStateDir+"/"+revision {
		t.Fatal("adopting an active preview changed its route")
	}
	if err := store.Delete(ctx, 0, legacy.ID); err != nil {
		t.Fatal(err)
	}
	workers, err := store.List(ctx, 0, 0)
	if err != nil || len(workers) != 1 || workers[0].Name != "new" || workers[0].Active {
		t.Fatalf("deployments after deletion: %+v, %v", workers, err)
	}
}

func TestLocalEdgeWorkerValidation(t *testing.T) {
	for _, tc := range []struct{ data, message string }{
		{"invalid wasm", "magic number"},
		{strings.Repeat("x", maxLocalWorkerBytes+1), "exceeds maximum size"},
		{strings.Replace(string(workerFixture()), "on_client_response", "no_client_response", 1), "no supported phase handlers"},
		{strings.Replace(string(workerFixture()), "alloc", "other", 1), "must export memory and alloc"},
	} {
		result, err := validateLocalModule(t.Context(), []byte(tc.data))
		if err != nil || result.Valid || !strings.Contains(strings.Join(result.Errors, " "), tc.message) {
			t.Errorf("expected %q, got %+v, %v", tc.message, result, err)
		}
	}
}
