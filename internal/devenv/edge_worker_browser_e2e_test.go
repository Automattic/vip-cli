//go:build devenv_e2e

package devenv

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Automattic/vip/internal/devenv/compose"
	"github.com/Automattic/vip/internal/devenv/instancedata"
	"github.com/Automattic/vip/internal/devenv/lifecycle"
	"github.com/Automattic/vip/internal/devenv/proxy"
	"github.com/Automattic/vip/internal/edgeworkers"
	"github.com/Automattic/vip/internal/httpproxy"
)

// Run with a built bin/vip-next, a running Go dev-env proxy, and
// VIP_EW_TEST_MODULES pointing to an Edge Workers project's installed node_modules.
// TMPDIR must be bind-mountable by the selected Docker engine.
func TestLocalEdgeWorkerBrowserE2E(t *testing.T) {
	modules := os.Getenv("VIP_EW_TEST_MODULES")
	if modules == "" {
		t.Skip("set VIP_EW_TEST_MODULES to run the browser worker fixture")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("DO_NOT_TRACK", "1")
	t.Setenv("API_HOST", "http://127.0.0.1:1")
	// The shared build command uses the standard auth bootstrap. Keep this
	// test independent of the developer's login and fail any hosted request.
	enc := base64.RawURLEncoding
	t.Setenv("VIP_CLI_TOKEN", enc.EncodeToString([]byte(`{"alg":"none"}`))+"."+enc.EncodeToString([]byte(`{"id":42,"iat":1}`))+".")
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	r, err := newRunner(ctx)
	must(err)
	addr, err := r.DockerOut(ctx, "port", proxy.ProxyContainerName, "80/tcp")
	must(err)
	slug := "ew-test-" + uuid.NewString()
	project := t.TempDir()
	must(edgeworkers.ScaffoldProject(project, "assemblyscript"))
	must(edgeworkers.ScaffoldWorker(project, "hooks", &edgeworkers.Location{Operator: "starts_with", Value: "/probe"}))
	must(os.Symlink(modules, filepath.Join(project, "node_modules")))
	source, err := os.ReadFile("testdata/worker-browser/index.ts")
	must(err)
	must(os.WriteFile(filepath.Join(project, "workers", "hooks", "assembly", "index.ts"), source, 0600))

	// Own only this random Compose project. Reuse the existing proxy without
	// invoking host operations or changing certificate or hosts-file state.
	must(writeNewEnv(CreateConfig{Slug: slug, PHP: "8.4", WordPress: "7.1", Title: "Worker test"}))
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), time.Minute)
		defer stop()
		if err := r.Compose(cleanup, slug, "down", "--volumes", "--remove-orphans"); err != nil {
			t.Error(err)
		}
	})
	must(r.Compose(ctx, slug, "up", "-d"))
	d, err := instancedata.Read(slug)
	must(err)
	v := viewForData(d)
	adapter := dockerAdapter{r: r}
	must(lifecycle.WaitForInit(ctx, adapter, slug, initServices(v), time.Second))
	must(lifecycle.RunSetupSteps(ctx, adapter, slug, compose.SetupSteps(v)))
	cli, err := filepath.Abs("../../bin/vip-next")
	must(err)
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, cli, append([]string{"dev-env", "edge-workers"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	client := httpproxy.DirectClientWithTimeout(5 * time.Second)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	check := func(path string, wantClient, wantOrigin bool, wantSecond string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+strings.TrimSpace(string(addr))+path, nil)
		must(err)
		req.Host = slug + "." + d.Domain
		req.Header.Set("X-Client-Site-Id", "999")
		req.Header.Set("X-WPVIP-EW-Client-Programs", "bogus:error")
		resp, err := client.Do(req)
		must(err)
		defer resp.Body.Close()
		var post struct {
			Slug     string
			RestBase string `json:"rest_base"`
		}
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %s", path, resp.Status)
		}
		must(json.NewDecoder(resp.Body).Decode(&post))
		if resp.Header.Get("X-Second") != wantSecond || post.Slug != "post" || post.RestBase != "posts" || (resp.Header.Get("X-Local-Client") == "ran") != wantClient || (resp.Header.Get("X-Local-Origin") == "ran") != wantOrigin {
			t.Fatalf("%s: post=%+v, client=%q, origin=%q, second=%q (want %q)", path, post, resp.Header.Get("X-Local-Client"), resp.Header.Get("X-Local-Origin"), resp.Header.Get("X-Second"), wantSecond)
		}
		for name := range resp.Header {
			if strings.HasPrefix(strings.ToLower(name), "x-wpvip-ew-") {
				t.Fatalf("internal response header %q", name)
			}
		}
	}
	const rest = "/?rest_route=/wp/v2/types/post"
	build := exec.CommandContext(ctx, cli, "edge-workers", "build", "hooks", "--path", project)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("shared build: %v\n%s", err, out)
	}
	run("validate", "--all", "--slug", slug, "--path", project, "--skip-build")
	run("deploy", "hooks", "-s", slug, "--path", project, "--skip-build")
	check(rest, false, false, "")
	// Even a broken edit cannot affect enable: it uses the saved bytes.
	entry := filepath.Join(project, "workers", "hooks", "assembly", "index.ts")
	must(os.WriteFile(entry, []byte("unfinished source"), 0600))
	run("enable", "hooks", "--slug", slug)
	check("/PROBE/all-hooks", true, true, "")
	check("/probe/leave", true, false, "")
	check(rest, false, false, "")
	must(edgeworkers.ScaffoldWorker(project, "second", nil))
	second := filepath.Join(project, "workers", "second", "assembly", "index.ts")
	handler := `import { Response, onClientResponse } from '@automattic/vip-edge-workers-sdk';
export { alloc, on_client_response } from '@automattic/vip-edge-workers-sdk/assembly/index';
onClientResponse((r: Response): void => {r.headers.set('x-second', r.headers.get('x-local-client') == 'ran' ? 'after-first' : 'alone');});`
	must(os.WriteFile(second, []byte(handler), 0600))
	run("deploy", "second", "--slug", slug, "--path", project, "--enable")
	check("/probe/both", true, true, "after-first")
	// Regenerate Compose as dev-env start does, then recreate the route
	// from disk, including the active selection and both exact artifacts.
	must(r.Compose(ctx, slug, "stop", compose.EdgeGateway, compose.EdgeRuntime, "nginx"))
	_, err = Materialize(slug, v)
	must(err)
	must(r.Compose(ctx, slug, "up", "-d", "--wait", "--no-deps", "nginx", compose.EdgeRuntime, compose.EdgeGateway))
	must(waitForWorkerRoute(ctx, r, slug, compose.EdgeGateway))
	check("/probe/restarted", true, true, "after-first")
	must(os.WriteFile(second, []byte(strings.Replace(handler, "after-first", "updated", 1)), 0600))
	run("deploy", "second", "--slug", slug, "--path", project)
	check("/probe/both", true, true, "updated")
	run("disable", "hooks", "-s", slug)
	check(rest, false, false, "alone")
	run("delete", "second", "--force", "--slug", slug)
	check(rest, false, false, "")
	detail := run("get", "hooks", "--source", "--slug", slug)
	if !strings.Contains(detail, "x-local-request") {
		t.Fatal("disable lost stored source")
	}
	run("enable", "hooks", "--slug", slug)
	check("/probe/reenabled", true, true, "")
	run("delete", "hooks", "--force", "--slug", slug)
	check(rest, false, false, "")
	if list := strings.TrimSpace(run("list", "--slug", slug, "--format", "json")); list != "[]" {
		t.Fatalf("final list: %s", list)
	}
}
