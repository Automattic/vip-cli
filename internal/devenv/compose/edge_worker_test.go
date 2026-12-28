package compose

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/edgeworkers"
)

func TestEdgeWorkerSiteRoutersAndIsolation(t *testing.T) {
	v := baseView()
	v.MultisiteEnabled = true
	v.Mailpit = true
	v.PHPMyAdmin = true
	before := BuildProject(v)
	v.EdgeWorkerDir = "edge-worker/revision-123"
	after := BuildProject(v)
	gateway := after.Services[EdgeGateway]
	if !reflect.DeepEqual(gateway.Labels, before.Services["nginx"].Labels) || len(after.Services["nginx"].Labels) != 0 {
		t.Fatal("site or wildcard routers assigned incorrectly")
	}
	if !slices.Equal(gateway.Networks, []string{ProxyNetwork}) || !slices.Equal(after.Services["nginx"].Networks, []string{ProjectNetwork}) || after.Services[EdgeRuntime].NetworkMode != "none" {
		t.Fatal("unexpected network exposure")
	}
	for _, svc := range []string{"phpmyadmin", "mailpit"} {
		if !reflect.DeepEqual(before.Services[svc], after.Services[svc]) {
			t.Fatalf("changed %s", svc)
		}
	}
}

func TestEdgeWorkerLocationIsLiteral(t *testing.T) {
	for _, tc := range []struct{ op, pattern string }{
		{"equals", `^\x2f\x24\x3b\x22\z`}, {"starts_with", `^\x2f\x24\x3b\x22`},
		{"ends_with", `\x2f\x24\x3b\x22\z`}, {"contains", `\x2f\x24\x3b\x22`},
	} {
		policy := "error"
		conf := WorkerGateway([]WorkerProgram{{ID: 7, Policy: policy, Phases: []string{"client_request"}, Location: &edgeworkers.Location{Operator: tc.op, Value: `/$;"`}}})
		if !strings.Contains(conf, "~*"+tc.pattern+" 7:error,;") {
			t.Errorf("invalid %s location", tc.op)
		}
	}
}
