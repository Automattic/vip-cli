package devenv

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Automattic/vip/internal/devenv/compose"
	"github.com/Automattic/vip/internal/devenv/instancedata"
	"github.com/Automattic/vip/internal/devenv/paths"
	"github.com/Automattic/vip/internal/edgeworkers"
	"github.com/Automattic/vip/internal/filelock"
)

type deployedWorker struct {
	edgeworkers.Worker
	WASM []byte
}

type workerRegistry struct {
	Workers []deployedWorker
	LastID  int64
	Route   string
}

// LocalWorkers implements the same deployment service contract as the hosted
// GraphQL client. The slug selects its registry. Platform IDs are unused.
type LocalWorkers struct {
	slug, dir string
	data      *instancedata.InstanceData
	registry  workerRegistry
	runner    workerDocker
	close     func() error
}

var _ edgeworkers.API = (*LocalWorkers)(nil)

func OpenLocalWorkers(ctx context.Context, slug string) (*LocalWorkers, error) {
	r, err := newRunner(ctx)
	if err != nil {
		return nil, err
	}
	return openLocalWorkers(ctx, slug, r)
}

func openLocalWorkers(ctx context.Context, slug string, r workerDocker) (*LocalWorkers, error) {
	if !filepath.IsLocal(slug) || filepath.Base(slug) != slug || slug == "." {
		return nil, fmt.Errorf("invalid environment slug %q", slug)
	}
	d, err := instancedata.Read(slug)
	if err != nil {
		return nil, err
	}
	if d.SiteSlug != slug {
		return nil, fmt.Errorf("environment %q belongs to slug %q", slug, d.SiteSlug)
	}
	dir := paths.EnvironmentPath(slug)
	unlock, err := filelock.Acquire(filepath.Join(dir, composeLockFile))
	if err != nil {
		return nil, err
	}
	store := &LocalWorkers{slug: slug, dir: dir, data: d, runner: r, close: unlock}
	err = readWorkerRegistry(dir, &store.registry)
	if errors.Is(err, os.ErrNotExist) {
		store.registry, err = readLegacyDeployment(ctx, dir)
	}
	if err != nil {
		unlock()
		return nil, err
	}
	return store, nil
}

func (s *LocalWorkers) Close() error { return s.close() }

func readWorkerRegistry(dir string, out any) error {
	data, err := os.ReadFile(filepath.Join(dir, workerStateDir, "deployments.json"))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func currentWorker(dir string) (string, error) {
	var header struct{ Route string }
	err := readWorkerRegistry(dir, &header)
	if errors.Is(err, os.ErrNotExist) {
		return legacyWorker(dir)
	}
	if err != nil {
		return "", err
	}
	if header.Route != "" && !validWorkerRoute(header.Route) {
		return "", fmt.Errorf("invalid local Edge Worker route %q", header.Route)
	}
	return header.Route, nil
}
func validWorkerRoute(route string) bool {
	name, ok := strings.CutPrefix(route, workerStateDir+"/")
	return ok && snapshotName.MatchString(name)
}

func (s *LocalWorkers) List(context.Context, int64, int64) ([]edgeworkers.Worker, error) {
	out := make([]edgeworkers.Worker, len(s.registry.Workers))
	for i, w := range s.registry.Workers {
		out[i] = w.Worker
		out[i].Source = nil
	}
	return out, nil
}

func (s *LocalWorkers) Get(_ context.Context, _, _ int64, name string, source bool) (*edgeworkers.Worker, error) {
	for _, w := range s.registry.Workers {
		if w.Name == name {
			result := w.Worker
			if !source {
				result.Source = nil
			}
			return &result, nil
		}
	}
	return nil, nil
}

func (s *LocalWorkers) Validate(ctx context.Context, _ int64, encoded string) (edgeworkers.ValidationResult, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return edgeworkers.ValidationResult{}, err
	}
	return validateLocalModule(ctx, data)
}

func (s *LocalWorkers) Create(ctx context.Context, _ int64, in edgeworkers.WriteInput) (edgeworkers.Worker, error) {
	return s.deploy(ctx, 0, in)
}
func (s *LocalWorkers) Update(ctx context.Context, _, id int64, in edgeworkers.WriteInput) (edgeworkers.Worker, error) {
	return s.deploy(ctx, id, in)
}

func (s *LocalWorkers) deploy(ctx context.Context, id int64, in edgeworkers.WriteInput) (edgeworkers.Worker, error) {
	data, err := base64.StdEncoding.DecodeString(in.WASMBinary)
	if err != nil {
		return edgeworkers.Worker{}, err
	}
	validation, err := validateLocalModule(ctx, data)
	if err != nil {
		return edgeworkers.Worker{}, err
	}
	if !validation.Valid {
		return edgeworkers.Worker{}, errors.New(strings.Join(validation.Errors, "; "))
	}
	next := s.registry.clone()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var worker *deployedWorker
	if id == 0 {
		if len(next.Workers) >= maxLocalWorkersPerSite {
			return edgeworkers.Worker{}, fmt.Errorf("Maximum of %d edge workers per site exceeded", maxLocalWorkersPerSite)
		}
		for _, w := range next.Workers {
			if w.Name == in.Name {
				return edgeworkers.Worker{}, fmt.Errorf("worker %q is already deployed", in.Name)
			}
		}
		next.LastID++
		next.Workers = append(next.Workers, deployedWorker{Worker: edgeworkers.Worker{ID: next.LastID, Name: in.Name, OnFailure: "continue", CreatedAt: now}})
		worker = &next.Workers[len(next.Workers)-1]
	} else {
		i, err := next.index(id)
		if err != nil {
			return edgeworkers.Worker{}, err
		}
		worker = &next.Workers[i]
	}
	if in.Location.Present {
		worker.Location = in.Location.Value
	}
	if in.OnFailure != nil {
		worker.OnFailure = *in.OnFailure
	}
	if in.Source != nil {
		worker.Source = in.Source
	}
	worker.WASM = data
	worker.Phases = validation.Phases
	worker.UpdatedAt = now
	return worker.Worker, s.save(ctx, next, worker.Active)
}

func (s *LocalWorkers) SetActive(ctx context.Context, _, id int64, active bool) (edgeworkers.Worker, error) {
	next := s.registry.clone()
	i, err := next.index(id)
	if err != nil {
		return edgeworkers.Worker{}, err
	}
	w := &next.Workers[i]
	if w.Active == active {
		return w.Worker, nil
	}
	w.Active = active
	w.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	return w.Worker, s.save(ctx, next, true)
}
func (s *LocalWorkers) Delete(ctx context.Context, _, id int64) error {
	next := s.registry.clone()
	i, err := next.index(id)
	if err != nil {
		return err
	}
	active := next.Workers[i].Active
	next.Workers = slices.Delete(next.Workers, i, i+1)
	return s.save(ctx, next, active)
}

func (reg workerRegistry) clone() workerRegistry { reg.Workers = slices.Clone(reg.Workers); return reg }
func (reg workerRegistry) index(id int64) (int, error) {
	for i, w := range reg.Workers {
		if w.ID == id {
			return i, nil
		}
	}
	return -1, fmt.Errorf("no deployed edge worker with ID %d", id)
}

func (reg workerRegistry) programs() []compose.WorkerProgram {
	var out []compose.WorkerProgram
	for _, w := range reg.Workers {
		if w.Active {
			out = append(out, compose.WorkerProgram{ID: w.ID, Location: w.Location, Policy: w.OnFailure, Phases: w.Phases})
		}
	}
	return out
}

// Persist the route pointer, worker metadata and exact tested bytes together.
// Inactive deployments never touch the live route. Active changes retain the
// old snapshot for recovery until the new route and registry both succeed.
func (s *LocalWorkers) save(ctx context.Context, next workerRegistry, routeChanged bool) error {
	state := filepath.Join(s.dir, workerStateDir)
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	old := s.registry.Route
	if old != "" && !validWorkerRoute(old) {
		return fmt.Errorf("invalid previous route %q", old)
	}
	programs := next.programs()
	if routeChanged {
		var err error
		next.Route, err = stageWorkers(state, next.Workers, programs)
		if err != nil {
			return err
		}
	}
	commit := func() error {
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		return writeEnvFileAtomic(filepath.Join(state, "deployments.json"), string(data))
	}
	if routeChanged {
		if err := switchWorkerRoute(ctx, s.runner, s.slug, s.data, old, next.Route, len(s.registry.programs()), len(programs), commit); err != nil {
			// The old registry stays authoritative. Preserve any candidate that
			// a failed Compose rollback may still reference.
			if _, uncertain := errors.AsType[*workerRollbackError](err); !uncertain && next.Route != "" {
				err = errors.Join(err, os.RemoveAll(filepath.Join(s.dir, next.Route)))
			}
			return err
		}
	} else if err := commit(); err != nil {
		return err
	}
	s.registry = next
	if routeChanged && old != "" {
		if err := os.RemoveAll(filepath.Join(s.dir, old)); err != nil {
			return err
		}
		if next.Route == "" {
			return removeWorkerSockets(ctx, s.runner, s.slug)
		}
	}
	return nil
}

func stageWorkers(state string, workers []deployedWorker, programs []compose.WorkerProgram) (string, error) {
	if len(programs) == 0 {
		return "", nil
	}
	dir, err := os.MkdirTemp(state, "revision-")
	if err != nil {
		return "", err
	}
	site := filepath.Join(dir, "workers", "1")
	err = os.MkdirAll(site, 0755)
	for _, w := range workers {
		if err != nil {
			break
		}
		if w.Active {
			err = os.WriteFile(filepath.Join(site, strconv.FormatInt(w.ID, 10)+".wasm"), w.WASM, 0644)
		}
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, "gateway.conf"), []byte(compose.WorkerGateway(programs)), 0644)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(state, "origin.conf"), []byte("listen unix:/sockets/wordpress.sock;\n"), 0644)
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return workerStateDir + "/" + filepath.Base(dir), nil
}
