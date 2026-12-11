package compose

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/Automattic/vip/internal/edgeworkers"
)

//go:embed templates/edge-worker-nginx.conf
var gatewayTemplate string

// WorkerProgram is one active worker in deployment order. Its numeric ID is
// also the runtime filename, so user-supplied names never enter nginx syntax.
type WorkerProgram struct {
	ID       int64
	Location *edgeworkers.Location
	Policy   string
	Phases   []string
}

func workerPathPattern(loc *edgeworkers.Location) string {
	var pattern strings.Builder
	if loc.Operator == "equals" || loc.Operator == "starts_with" {
		pattern.WriteByte('^')
	}
	for _, b := range []byte(loc.Value) {
		fmt.Fprintf(&pattern, `\x%02x`, b)
	}
	if loc.Operator == "equals" || loc.Operator == "ends_with" {
		pattern.WriteString(`\z`)
	}
	return pattern.String()
}

// Each socket evaluates its own maps on the current URI. Concatenating
// matched entries in deployment order preserves the order of overlapping rules.
func WorkerGateway(programs []WorkerProgram) string {
	var maps strings.Builder
	for _, phase := range []string{"client", "origin"} {
		var entries strings.Builder
		for _, p := range programs {
			matches := false
			for _, hook := range p.Phases {
				if strings.HasPrefix(hook, phase+"_") {
					matches = true
					break
				}
			}
			if !matches {
				continue
			}
			key := fmt.Sprintf("%s_%d", phase, p.ID)
			value := fmt.Sprintf("%d:%s,", p.ID, p.Policy)
			if p.Location == nil {
				fmt.Fprintf(&maps, "map $uri $%s { default %s; }\n", key, value)
			} else {
				fmt.Fprintf(&maps, "map $uri $%s { default ''; ~*%s %s; }\n", key, workerPathPattern(p.Location), value)
			}
			fmt.Fprintf(&entries, "${%s}", key)
		}
		// Strip the final comma. Empty lists must suppress the dispatch header.
		fmt.Fprintf(&maps, "map \"%s\" $%s_program { default ''; ~^(.*),$ $1; }\n", entries.String(), phase)
	}
	return strings.Replace(gatewayTemplate, "WORKER_DISPATCH", maps.String(), 1)
}
