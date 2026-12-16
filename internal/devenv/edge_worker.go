package devenv

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Automattic/vip/internal/devenv/compose"
	"github.com/Automattic/vip/internal/devenv/instancedata"
	"github.com/Automattic/vip/internal/devenv/paths"
	"github.com/Automattic/vip/internal/devenv/proxy"
)

const workerStateDir = "edge-worker"
const composeLockFile = ".compose.lock"

var snapshotName = regexp.MustCompile(`^revision-[0-9]+$`)

func legacyWorker(dir string) (string, error) {
	data, err := os.ReadFile(filepath.Join(dir, workerStateDir, "active"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(data))
	if !snapshotName.MatchString(name) {
		return "", fmt.Errorf("invalid local Edge Worker revision %q", name)
	}
	return workerStateDir + "/" + name, nil
}

type workerDocker interface {
	Compose(context.Context, string, ...string) error
	ComposeOut(context.Context, string, ...string) ([]byte, error)
	Docker(context.Context, ...string) error
	DockerOut(context.Context, ...string) ([]byte, error)
}

// switchWorkerRoute runs with the site's Compose lock. The registry pointer
// and selected bytes are committed only once Traefik serves the new route.
func switchWorkerRoute(ctx context.Context, r workerDocker, slug string, d *instancedata.InstanceData, old, next string, oldCount, nextCount int, commit func() error) error {
	dir := paths.EnvironmentPath(slug)
	front, err := r.ComposeOut(ctx, slug, "ps", "--status", "running", "-q", "nginx")
	if err != nil || strings.TrimSpace(string(front)) == "" {
		return fmt.Errorf("start the Go environment with `vip dev-env start --slug %s` before changing its Edge Worker route: %w", slug, errors.Join(ErrEnvironmentNotStarted, err))
	}
	view := compose.NewView(d, compose.Options{Domain: d.Domain, Migrate: len(d.ExternalVolumes) > 0, ExternalVolumeNames: d.ExternalVolumes})
	view.EdgeWorkerDir = next
	config, err := compose.RenderCompose(view)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "docker-compose.yml")
	previous, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	// Use normal Compose discovery throughout so user overrides and container
	// project metadata keep pointing to the canonical project files.
	switchRoute := func() error {
		if next == "" {
			if err := removeWorkerServices(ctx, r, slug); err != nil {
				return err
			}
		}
		if err := writeEnvFileAtomic(file, string(config)); err != nil {
			return err
		}
		if err := applyWorkerRoute(ctx, r, slug, nextCount); err != nil {
			return err
		}
		return commit()
	}
	if err := switchRoute(); err != nil {
		recovery, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		var undo error
		if old == "" {
			undo = removeWorkerServices(recovery, r, slug)
		}
		if e := writeEnvFileAtomic(file, string(previous)); e != nil {
			return &workerRollbackError{errors.Join(err, undo, fmt.Errorf("restoring the previous Compose file: %w", e))}
		}
		undo = errors.Join(undo, applyWorkerRoute(recovery, r, slug, oldCount))
		if undo != nil {
			return &workerRollbackError{errors.Join(err, fmt.Errorf("restoring the previous local route: %w", undo))}
		}
		if old == "" {
			undo = removeWorkerSockets(recovery, r, slug)
		}
		return errors.Join(err, undo)
	}
	return nil
}

type workerRollbackError struct{ error }

func removeWorkerServices(ctx context.Context, r workerDocker, slug string) error {
	return r.Compose(ctx, slug, "rm", "--stop", "--force", compose.EdgeGateway, compose.EdgeRuntime)
}

func removeWorkerSockets(ctx context.Context, r workerDocker, slug string) error {
	return r.Docker(ctx, "volume", "rm", "--force", slug+"_edge-worker-sockets")
}

func applyWorkerRoute(ctx context.Context, r workerDocker, slug string, active int) error {
	up := func(services ...string) error {
		args := append([]string{"up", "-d", "--no-deps", "--wait"}, services...)
		return r.Compose(ctx, slug, args...)
	}
	if active == 0 {
		if err := up("nginx"); err != nil {
			return err
		}
		return waitForWorkerRoute(ctx, r, slug, "nginx")
	}
	if err := up(compose.EdgeRuntime); err != nil {
		return err
	}
	id, err := r.ComposeOut(ctx, slug, "ps", "-q", compose.EdgeRuntime)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(id)) == "" {
		return errors.New("the Edge Workers runtime did not start")
	}
	// An invalid WASM still produces a healthy runtime and an HTTP 200
	// passthrough. Check the registry on its private loopback before cutover.
	const probe = `for i in 1 2 3 4 5; do
		metrics=$(wget -qO- -T 2 http://127.0.0.1:9090/metrics) && { echo "$metrics" | grep -qx "ew_registry_programs $1"; exit $?; }
		sleep 1
	done; exit 1`
	if err := r.Docker(ctx, "run", "--rm", "--network", "container:"+strings.TrimSpace(string(id)), "--entrypoint", "sh", compose.EdgeGatewayImage, "-c", probe, "probe", strconv.Itoa(active)); err != nil {
		return fmt.Errorf("could not verify the compiled worker in the local runtime registry: %w", err)
	}
	if err := up("nginx", compose.EdgeGateway); err != nil {
		return err
	}
	return waitForWorkerRoute(ctx, r, slug, compose.EdgeGateway)
}

// Compose can finish before Traefik has observed the container replacement.
// Verify its backend address without sending a synthetic request to the worker.
func waitForWorkerRoute(ctx context.Context, r workerDocker, slug, service string) error {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	id, err := r.ComposeOut(ctx, slug, "ps", "-q", service)
	if err != nil {
		return err
	}
	ip, err := r.DockerOut(ctx, "inspect", "--format", `{{(index .NetworkSettings.Networks "`+compose.ProxyNetwork+`").IPAddress}}`, strings.TrimSpace(string(id)))
	if err != nil {
		return err
	}
	want := "http://" + net.JoinHostPort(strings.TrimSpace(string(ip)), "80")
	api := "http://127.0.0.1:8080/api/http/services/nginx-" + slug + "-service@docker"
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		raw, err := r.DockerOut(ctx, "exec", proxy.ProxyContainerName, "wget", "-qO-", "-T", "2", api)
		var result struct {
			ServerStatus map[string]string `json:"serverStatus"`
		}
		if err == nil && json.Unmarshal(raw, &result) == nil && result.ServerStatus[want] == "UP" {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for Traefik to route %s to %s: %w", slug, service, ctx.Err())
		case <-tick.C:
		}
	}
}
