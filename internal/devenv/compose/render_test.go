package compose

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Automattic/vip/internal/devenv/instancedata"
	"gopkg.in/yaml.v3"
)

func TestRenderEnvFile(t *testing.T) {
	v := baseView()
	out := RenderEnvFile(v)
	if !strings.Contains(out, "LANDO_HOST_USER_ID=1000") || !strings.Contains(out, "LANDO_HOST_GROUP_ID=1000") {
		t.Fatalf(".env missing host ids:\n%s", out)
	}
}

func TestSetupStepsIncludeChownAndSetup(t *testing.T) {
	v := baseView()
	steps := SetupSteps(v)
	var sawChown, sawSetup bool
	for _, s := range steps {
		if s.AsRoot && strings.Contains(s.Command, "chown www-data:www-data") && strings.Contains(s.Command, "/wp/config") {
			sawChown = true
			if !strings.Contains(s.Command, "/wp/wp-config.php") {
				t.Fatal("setup must make the root config writable for WP-CLI")
			}
		}
		if !s.AsRoot && strings.Contains(s.Command, "/dev-tools/setup.sh") {
			sawSetup = true
			if !strings.Contains(s.Command, `--domain "http://example.vipdev.lndo.site/"`) {
				t.Fatalf("setup.sh domain wrong: %q", s.Command)
			}
		}
	}
	if !sawChown || !sawSetup {
		t.Fatalf("expected chown + setup steps, got %+v", steps)
	}
}

func TestSetupStepsMultisiteFlags(t *testing.T) {
	v := baseView()
	v.MultisiteEnabled = true
	v.MultisiteSubdomain = true
	steps := SetupSteps(v)
	var setup string
	for _, s := range steps {
		if strings.Contains(s.Command, "setup.sh") {
			setup = s.Command
		}
	}
	if !strings.Contains(setup, "--ms-domain") || !strings.Contains(setup, "--subdomain") {
		t.Fatalf("multisite subdomain flags missing: %q", setup)
	}
}

func TestRenderServicePortsUseLoopback(t *testing.T) {
	for _, tc := range []struct {
		name          string
		elasticsearch bool
		mailpit       bool
	}{
		{name: "optional services disabled"},
		{name: "elasticsearch enabled", elasticsearch: true},
		{name: "mailpit enabled", mailpit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := baseView()
			v.Elasticsearch = tc.elasticsearch
			v.Mailpit = tc.mailpit
			out, err := RenderCompose(v)
			if err != nil {
				t.Fatal(err)
			}

			var project struct {
				Services map[string]struct{ Ports []string }
			}
			if err := yaml.Unmarshal(out, &project); err != nil {
				t.Fatal(err)
			}

			want := map[string][]string{"database": {"127.0.0.1::3306"}}
			if tc.elasticsearch {
				want["elasticsearch"] = []string{"127.0.0.1::9200"}
			}
			if tc.mailpit {
				want["mailpit"] = []string{"127.0.0.1::1025", "127.0.0.1::8025"}
			}
			for _, name := range []string{"database", "elasticsearch", "mailpit"} {
				service, exists := project.Services[name]
				ports, expected := want[name]
				if exists != expected || !slices.Equal(service.Ports, ports) {
					t.Errorf("%s: present=%t ports=%q; want present=%t ports=%q", name, exists, service.Ports, expected, ports)
				}
			}
		})
	}
}

func TestRenderComposeMatchesGolden(t *testing.T) {
	data := &instancedata.InstanceData{
		SiteSlug:   "example",
		WPTitle:    "Example Dev",
		Multisite:  json.RawMessage("false"),
		WordPress:  instancedata.WordPressConfig{Mode: "image", Tag: "trunk"},
		MuPlugins:  instancedata.ComponentConfig{Mode: "image"},
		AppCode:    instancedata.ComponentConfig{Mode: "image"},
		PHP:        "ghcr.io/automattic/vip-container-images/php-fpm:8.2",
		PHPMyAdmin: true,
	}
	v := NewView(data, Options{})
	out, err := RenderCompose(v)
	if err != nil {
		t.Fatalf("RenderCompose: %v", err)
	}

	goldenPath := filepath.Join("testdata", "full.golden.yml")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(goldenPath, out, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden (run with UPDATE_GOLDEN=1 once to create): %v", err)
	}
	if string(out) != string(want) {
		t.Fatalf("compose output differs from golden.\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}
}
