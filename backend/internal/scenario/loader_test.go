package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const ref = "../../../scenarios/001-checkout-crashloop"

func TestLoadReferenceScenario(t *testing.T) {
	s, err := Load(ref)
	if err != nil {
		t.Fatalf("reference scenario must load: %v", err)
	}
	if s.Metadata.ID != "001-checkout-crashloop" || s.Metadata.Level != "intern" {
		t.Errorf("metadata = %+v", s.Metadata)
	}
	if len(s.Evaluation.Probes) != 3 || len(s.Incidents) != 1 {
		t.Errorf("probes=%d incidents=%d, want 3/1", len(s.Evaluation.Probes), len(s.Incidents))
	}
	if s.Company.Ticket.Key != "OPS-4821" {
		t.Errorf("ticket key = %q", s.Company.Ticket.Key)
	}
	if s.TimeModel.Seed == nil || *s.TimeModel.Seed != 42 {
		t.Errorf("seed = %v, want 42", s.TimeModel.Seed)
	}
}

func TestLoadAllFindsReference(t *testing.T) {
	all, err := LoadAll(filepath.Dir(ref))
	if err != nil {
		t.Fatal(err)
	}
	if len(all) == 0 || all[0].Metadata.ID != "001-checkout-crashloop" {
		t.Fatalf("LoadAll = %d scenarios", len(all))
	}
}

// write a minimally-valid scenario into a temp dir, then let each case break one field.
func writeScenario(t *testing.T, mutate func(string) string) error {
	t.Helper()
	base := `apiVersion: opsim.dev/v1
kind: Scenario
metadata: { id: "IDPLACEHOLDER", title: "T", level: intern }
company:
  project: { key: "OPS", name: "Operations & Support" }
  ticket: { key: "OPS-1", issue_type: "Bug", title: "t" }
infra:
  cluster: { nodes: 1 }
incidents:
  - key: "inc"
    symptom_probes: ["p1"]
evaluation:
  probes:
    - { id: "p1", kind: "http", params: {} }
  weights: { availability: 1.0 }
`
	dir := t.TempDir()
	name := filepath.Base(dir)
	y := strings.ReplaceAll(base, "IDPLACEHOLDER", name)
	y = mutate(y)
	if err := os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(y), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Load(dir)
	return err
}

func TestValidateRejects(t *testing.T) {
	cases := map[string]struct {
		mutate  func(string) string
		wantErr string
	}{
		"weights not summing to 1": {
			func(y string) string { return strings.ReplaceAll(y, "availability: 1.0", "availability: 0.7") },
			"must sum to 1.0",
		},
		"undefined probe reference": {
			func(y string) string {
				return strings.ReplaceAll(y, `symptom_probes: ["p1"]`, `symptom_probes: ["ghost"]`)
			},
			"undefined probe",
		},
		"unknown probe kind": {
			func(y string) string { return strings.ReplaceAll(y, `kind: "http"`, `kind: "psychic"`) },
			"unknown kind",
		},
		"unknown level": {
			func(y string) string { return strings.ReplaceAll(y, "level: intern", "level: wizard") },
			"level",
		},
		"unknown top-level field": {
			func(y string) string { return y + "\nnot_a_field: true\n" },
			"not_a_field",
		},
		"unknown weight dimension": {
			func(y string) string {
				return strings.ReplaceAll(y, "weights: { availability: 1.0 }", "weights: { vibes: 1.0 }")
			},
			"unknown dimension",
		},
		"arrival at_sim_h must be positive": {
			func(y string) string {
				return strings.ReplaceAll(y, "cluster: { nodes: 1 }",
					"cluster: { nodes: 1 }\n  arrival: { at_sim_h: 0, healthy: [] }")
			},
			"at_sim_h must be > 0",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := writeScenario(t, tc.mutate)
			if err == nil {
				t.Fatal("want error, got nil")
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %q does not contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateAcceptsMinimal(t *testing.T) {
	if err := writeScenario(t, func(y string) string { return y }); err != nil {
		t.Fatalf("minimal scenario should validate: %v", err)
	}
}
