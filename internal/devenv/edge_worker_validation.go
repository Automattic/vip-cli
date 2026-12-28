package devenv

import (
	"context"
	"fmt"
	"slices"

	"github.com/Automattic/vip/internal/edgeworkers"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Defaults used by the hosted Edge Workers API. A local site has no remote
// site metadata from which to inherit a per-customer quota override.
const maxLocalWorkerBytes = 256 * 1024
const maxLocalWorkersPerSite = 20

// Validate the module and the exported host ABI without executing guest code.
// Enabling it also requires the real runtime to compile/link the whole registry.
func validateLocalModule(ctx context.Context, data []byte) (edgeworkers.ValidationResult, error) {
	if len(data) > maxLocalWorkerBytes {
		return edgeworkers.ValidationResult{Errors: []string{fmt.Sprintf("WASM binary exceeds maximum size of %d bytes", maxLocalWorkerBytes)}}, nil
	}
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(512))
	defer r.Close(ctx)
	m, err := r.CompileModule(ctx, data)
	if err != nil {
		if ctx.Err() != nil {
			return edgeworkers.ValidationResult{}, ctx.Err()
		}
		return edgeworkers.ValidationResult{Errors: []string{err.Error()}}, nil
	}
	exports := m.ExportedFunctions()
	i32 := api.ValueTypeI32
	hasSignature := func(name string, args []api.ValueType, result api.ValueType) bool {
		f := exports[name]
		return f != nil && slices.Equal(f.ParamTypes(), args) && slices.Equal(f.ResultTypes(), []api.ValueType{result})
	}
	var out edgeworkers.ValidationResult
	if m.ExportedMemories()["memory"] == nil || !hasSignature("alloc", []api.ValueType{i32}, i32) {
		out.Errors = append(out.Errors, "worker must export memory and alloc(i32) -> i32")
	}
	for _, phase := range []string{"client_request", "origin_request", "client_response", "origin_response"} {
		name := "on_" + phase
		if exports[name] == nil {
			continue
		}
		if !hasSignature(name, []api.ValueType{i32, i32, i32, i32}, api.ValueTypeI64) {
			out.Errors = append(out.Errors, fmt.Sprintf("%s must take four i32 arguments and return i64", name))
			continue
		}
		out.Phases = append(out.Phases, phase)
	}
	if len(out.Phases) == 0 {
		out.Errors = append(out.Errors, "no supported phase handlers found")
	}
	out.Valid = len(out.Errors) == 0
	return out, nil
}
