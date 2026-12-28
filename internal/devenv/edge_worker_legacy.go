package devenv

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Automattic/vip/internal/edgeworkers"
)

// The preview used a single anonymous "local.wasm" and recorded the manifest
// filter only in its generated nginx map. Keep its name, bytes and dispatch
// semantics when named deployments are added to an already running site.
var legacyDispatch = regexp.MustCompile(`map \$uri \$program \{ (?:default |default ''; ~\*([^ ]+) )local:(continue|error); \}`)

func readLegacyDeployment(ctx context.Context, dir string) (workerRegistry, error) {
	route, err := legacyWorker(dir)
	if err != nil || route == "" {
		return workerRegistry{}, err
	}
	base := filepath.Join(dir, route)
	wasm, err := os.ReadFile(filepath.Join(base, "workers", "1", "local.wasm"))
	if err != nil {
		return workerRegistry{}, err
	}
	conf, err := os.ReadFile(filepath.Join(base, "gateway.conf"))
	if err != nil {
		return workerRegistry{}, err
	}
	fields := legacyDispatch.FindStringSubmatch(string(conf))
	if fields == nil {
		return workerRegistry{}, fmt.Errorf("unrecognized Edge Worker preview configuration in %s", route)
	}
	var loc *edgeworkers.Location
	if pattern := fields[1]; pattern != "" {
		left, right := strings.HasPrefix(pattern, "^"), strings.HasSuffix(pattern, `\z`)
		pattern = strings.TrimSuffix(strings.TrimPrefix(pattern, "^"), `\z`)
		value, err := hex.DecodeString(strings.ReplaceAll(pattern, `\x`, ""))
		if err != nil {
			return workerRegistry{}, err
		}
		op := "contains"
		switch {
		case left && right:
			op = "equals"
		case left:
			op = "starts_with"
		case right:
			op = "ends_with"
		}
		loc = &edgeworkers.Location{Operator: op, Value: string(value)}
	}
	check, err := validateLocalModule(ctx, wasm)
	if err != nil {
		return workerRegistry{}, err
	}
	info, err := os.Stat(base)
	if err != nil {
		return workerRegistry{}, err
	}
	stamp := info.ModTime().UTC().Format(time.RFC3339Nano)
	w := edgeworkers.Worker{ID: 1, Name: "local", Active: true, Location: loc, OnFailure: fields[2], CreatedAt: stamp, UpdatedAt: stamp, Phases: check.Phases}
	return workerRegistry{Workers: []deployedWorker{{Worker: w, WASM: wasm}}, LastID: 1, Route: route}, nil
}
