package scenario

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// Registries the validator checks names against. The engine populates these at
// startup (PLUGIN_SDK §6); the validator only needs existence checks, so they are
// plain sets injected via SetKnown* to avoid an import cycle with sim/eval.
var (
	knownControllers = map[string]bool{}
	knownInjectors   = map[string]bool{"static-manifest": true}
	// Populated from the eval registry at boot (SetKnownProbeKinds) so the
	// validator can never accept a kind that isn't actually implemented.
	knownProbeKinds = map[string]bool{}
	knownLevels     = map[string]bool{"intern": true, "junior": true, "mid": true, "senior": true, "staff": true}
	knownIssueTypes = map[string]bool{"Story": true, "Task": true, "Bug": true, "Incident": true}

	// Outcome-vector dimensions (SIMULATION_ENGINE §7.2).
	knownDimensions = map[string]bool{
		"availability": true, "mttr": true, "error_budget_burn": true,
		"deployment_success": true, "infra_correctness": true, "security_posture": true,
		"cost_estimate": true, "automation_quality": true, "maintainability": true,
		"reliability_over_time": true,
	}
)

// SetKnownControllers / SetKnownInjectors let the engine register capability names
// so load-time validation matches what is actually compiled in (PLUGIN_SDK §6).
func SetKnownControllers(names ...string) {
	for _, n := range names {
		knownControllers[n] = true
	}
}

func SetKnownInjectors(names ...string) {
	for _, n := range names {
		knownInjectors[n] = true
	}
}

func SetKnownProbeKinds(kinds ...string) {
	for _, k := range kinds {
		knownProbeKinds[k] = true
	}
}

// Validate enforces SCENARIO_SPEC §2. Errors name the exact field so authors can fix fast.
func Validate(s *Scenario) error {
	var errs []error
	add := func(format string, a ...any) { errs = append(errs, fmt.Errorf(format, a...)) }

	if s.APIVersion != "opsim.dev/v1" {
		add("apiVersion %q: want opsim.dev/v1", s.APIVersion)
	}
	if s.Kind != "Scenario" {
		add("kind %q: want Scenario", s.Kind)
	}
	if s.Metadata.ID == "" {
		add("metadata.id is required")
	}
	if s.Dir != "" && s.Metadata.ID != filepath.Base(s.Dir) {
		add("metadata.id %q must match directory name %q", s.Metadata.ID, filepath.Base(s.Dir))
	}
	if s.Metadata.Title == "" {
		add("metadata.title is required")
	}
	if !knownLevels[s.Metadata.Level] {
		add("metadata.level %q: want one of intern|junior|mid|senior|staff", s.Metadata.Level)
	}
	if s.Company.Project.Key == "" || s.Company.Project.Name == "" {
		add("company.project.key and .name are required (homepage category)")
	}
	if !knownIssueTypes[s.Company.Ticket.IssueType] {
		add("company.ticket.issue_type %q: want Story|Task|Bug|Incident", s.Company.Ticket.IssueType)
	}

	if s.Infra.Host {
		if s.Infra.HostSetup == "" {
			add("host scenario requires infra.host_setup")
		} else if err := fileExists(s.Dir, s.Infra.HostSetup); err != nil {
			add("infra.host_setup %q: %v", s.Infra.HostSetup, err)
		}
	} else {
		if s.Infra.Cluster.Nodes < 1 {
			add("infra.cluster.nodes must be >= 1")
		}
		for _, f := range append([]string{}, s.Infra.Apply...) {
			if err := fileExists(s.Dir, f); err != nil {
				add("infra.apply %q: %v", f, err)
			}
		}
	}
	if a := s.Infra.Arrival; a != nil {
		if s.Infra.Host {
			add("infra.arrival is not supported for host scenarios")
		}
		if a.AtSimH <= 0 {
			add("infra.arrival.at_sim_h must be > 0")
		}
		if len(s.Infra.Apply) == 0 {
			add("infra.arrival requires infra.apply manifests to re-break")
		}
		for _, f := range a.Healthy {
			if err := fileExists(s.Dir, f); err != nil {
				add("infra.arrival.healthy %q: %v", f, err)
			}
		}
	}
	for _, r := range s.Infra.Repos {
		if r.Name == "" || r.Path == "" {
			add("infra.repos entries need name and path")
			continue
		}
		if err := dirExists(s.Dir, r.Path); err != nil {
			add("infra.repos %q: %v", r.Name, err)
		}
	}

	for _, c := range s.Sim.Controllers {
		if !knownControllers[c.Name] {
			add("sim.controllers %q: unknown controller", c.Name)
		}
	}
	for _, f := range s.Sim.Faults {
		if f.Key == "" {
			add("sim.faults entries need a key")
		}
		if !knownInjectors[f.Injector] {
			add("sim.faults %q: unknown injector %q", f.Key, f.Injector)
		}
	}

	// Probe defs: unique IDs, known kinds.
	probeIDs := map[string]bool{}
	for _, p := range s.Evaluation.Probes {
		if p.ID == "" {
			add("evaluation.probes entry missing id")
			continue
		}
		if probeIDs[p.ID] {
			add("evaluation.probes duplicate id %q", p.ID)
		}
		probeIDs[p.ID] = true
		if !knownProbeKinds[p.Kind] {
			add("evaluation.probes %q: unknown kind %q", p.ID, p.Kind)
		}
	}

	// Incidents: every referenced probe must be defined (cross-ref rule).
	if len(s.Incidents) == 0 {
		add("at least one incident is required")
	}
	for _, inc := range s.Incidents {
		if inc.Key == "" {
			add("incidents entry missing key")
		}
		if len(inc.SymptomProbes) == 0 {
			add("incident %q: symptom_probes must not be empty", inc.Key)
		}
		for _, id := range append(append([]string{}, inc.SymptomProbes...), inc.RootCauseProbes...) {
			if !probeIDs[id] {
				add("incident %q references undefined probe %q", inc.Key, id)
			}
		}
	}

	// Weights: known dimensions, sum to 1.0 (loader-enforced — SCENARIO_SPEC §2).
	if len(s.Evaluation.Weights) == 0 {
		add("evaluation.weights is required")
	}
	sum := 0.0
	for dim, w := range s.Evaluation.Weights {
		if !knownDimensions[dim] {
			add("evaluation.weights: unknown dimension %q", dim)
		}
		if w < 0 {
			add("evaluation.weights[%s] is negative", dim)
		}
		sum += w
	}
	if len(s.Evaluation.Weights) > 0 && math.Abs(sum-1.0) > 1e-9 {
		add("evaluation.weights must sum to 1.0 (got %g)", sum)
	}

	if len(errs) == 0 {
		return nil
	}
	msgs := make([]string, len(errs))
	for i, e := range errs {
		msgs[i] = e.Error()
	}
	return errors.New(strings.Join(msgs, "; "))
}

func fileExists(dir, rel string) error {
	fi, err := os.Stat(filepath.Join(dir, rel))
	if err != nil {
		return errors.New("file not found")
	}
	if fi.IsDir() {
		return errors.New("is a directory, want a file")
	}
	return nil
}

func dirExists(dir, rel string) error {
	fi, err := os.Stat(filepath.Join(dir, rel))
	if err != nil {
		return errors.New("directory not found")
	}
	if !fi.IsDir() {
		return errors.New("not a directory")
	}
	return nil
}

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }
