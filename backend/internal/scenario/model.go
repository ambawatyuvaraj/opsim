// Package scenario loads and validates scenario directories (ADR-008,
// SCENARIO_SPEC §1–§2) and resolves them into infra/fault/probe/repo specs.
// It depends on infra and sim via interfaces only (MASTER_SPEC §5).
package scenario

// Scenario mirrors scenario.yaml (SCENARIO_SPEC §2).
type Scenario struct {
	APIVersion string     `yaml:"apiVersion"`
	Kind       string     `yaml:"kind"`
	Metadata   Metadata   `yaml:"metadata"`
	Company    Company    `yaml:"company"`
	Infra      Infra      `yaml:"infra"`
	TimeModel  Time       `yaml:"time_model"`
	Sim        Sim        `yaml:"sim"`
	Incidents  []Incident `yaml:"incidents"`
	Evaluation Evaluation `yaml:"evaluation"`
	Hints      []string   `yaml:"hints"`

	// Dir is the absolute path the scenario was loaded from (not part of the YAML).
	Dir string `yaml:"-"`
}

type Metadata struct {
	ID               string   `yaml:"id"`
	Title            string   `yaml:"title"`
	Level            string   `yaml:"level"` // intern|junior|mid|senior|staff
	Roles            []string `yaml:"roles"`
	EstimatedMinutes int      `yaml:"estimated_minutes"`
	Summary          string   `yaml:"summary"`
	Tags             []string `yaml:"tags"`
}

type Company struct {
	Name    string  `yaml:"name"`
	Project Project `yaml:"project"` // Jira-style category (homepage grouping)
	Ticket  Ticket  `yaml:"ticket"`
	Comms   []Comm  `yaml:"comms"`
}

// Project is the issue-tracker project a scenario belongs to, e.g.
// {key: "INFRA", name: "Infrastructure & Platforms"}.
type Project struct {
	Key  string `yaml:"key"`
	Name string `yaml:"name"`
}

type Ticket struct {
	Key        string   `yaml:"key"`
	Priority   string   `yaml:"priority"`
	IssueType  string   `yaml:"issue_type"` // Story|Task|Bug|Incident
	Title      string   `yaml:"title"`
	Body       string   `yaml:"body"`
	Labels     []string `yaml:"labels"`
	ReportedBy string   `yaml:"reported_by"`
}

type Comm struct {
	AtSim   int64  `yaml:"at_sim"`
	Sender  string `yaml:"sender"`
	Channel string `yaml:"channel"`
	Body    string `yaml:"body"`
}

type Infra struct {
	Cluster       Cluster    `yaml:"cluster"`
	Observability []string   `yaml:"observability"`
	Images        []Image    `yaml:"images"`
	Repos         []RepoSeed `yaml:"repos"`
	Apply         []string   `yaml:"apply"`
	// AWS: stand up a per-session LocalStack container (real AWS-compatible
	// API surface) and point the jump box's terraform/aws CLI at it.
	AWS bool `yaml:"aws"`
	// Host: this is a Linux HOST scenario — provision a systemd Debian "VM"
	// instead of a Kind cluster; the terminal attaches there.
	Host bool `yaml:"host"`
	// HostSetup: a shell script (relative path) run inside the host VM at
	// provision to establish the broken state (host scenarios have no manifests).
	HostSetup string `yaml:"host_setup"`
	// Arrival: sim-driven "the fault lands during your shift". At t0 the scenario
	// is HEALTHY (apply manifests, then Healthy on top); at AtSimH a synthesized
	// TimedFault re-applies the broken manifests. The repo stays broken so the
	// codify-the-fix root-cause pedagogy is preserved. nil = broken at t0.
	Arrival *Arrival `yaml:"arrival"`
}

type Arrival struct {
	AtSimH  float64  `yaml:"at_sim_h"` // sim-hours after t0 when the fault lands
	Healthy []string `yaml:"healthy"`  // manifests applied at t0 on top of apply[] to make it healthy
	// Restart: deployments (`name` or `ns/name`) to rollout-restart after the
	// fault re-applies, so ConfigMap/Secret faults reach running pods.
	Restart []string `yaml:"restart"`
}

type Cluster struct {
	Nodes      int    `yaml:"nodes"`
	K8sVersion string `yaml:"k8s_version"`
}

type Image struct {
	Name    string `yaml:"name"`
	Context string `yaml:"context"`
}

type RepoSeed struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`
}

type Time struct {
	T0                 string `yaml:"t0"` // narrative display only (SCENARIO_SPEC §2)
	SlowDuringIncident bool   `yaml:"slow_during_incident"`
	Seed               *int64 `yaml:"seed"` // nil = randomize per session (ADR-010)
}

type Sim struct {
	Controllers  []Controller  `yaml:"controllers"`
	Faults       []Fault       `yaml:"faults"`
	Consequences []Consequence `yaml:"consequences"`
}

type Controller struct {
	Name   string         `yaml:"name"`
	Params map[string]any `yaml:"params"`
}

type Fault struct {
	Key      string         `yaml:"key"`
	Injector string         `yaml:"injector"`
	Params   map[string]any `yaml:"params"`
}

type Consequence struct {
	CauseKind  string         `yaml:"cause_kind"`
	CauseRef   string         `yaml:"cause_ref"`
	EffectKind string         `yaml:"effect_kind"`
	EffectRef  string         `yaml:"effect_ref"`
	FiresAtSim *int64         `yaml:"fires_at_sim"`
	Condition  map[string]any `yaml:"condition"`
}

type Incident struct {
	Key             string     `yaml:"key"`
	Severity        string     `yaml:"severity"`
	SymptomProbes   []string   `yaml:"symptom_probes"`
	RootCauseProbes []string   `yaml:"root_cause_probes"`
	Recurrence      Recurrence `yaml:"recurrence"`
	// AuditOnMitigate: for security incidents, a lazy fix (mitigated live but the
	// secure config never codified) trips a security audit finding, dropping the
	// security_posture outcome dimension. A proper resolve fires nothing.
	AuditOnMitigate bool `yaml:"audit_on_mitigate"`
}

type Recurrence struct {
	DelaySim *int64 `yaml:"delay_sim"` // nil = does not recur
}

type Evaluation struct {
	Probes       []ProbeDef         `yaml:"probes"`
	Weights      map[string]float64 `yaml:"weights"`
	SLOObjective float64            `yaml:"slo_objective"` // e.g. 0.99; 0 → default
	CostBudget   float64            `yaml:"cost_budget"`   // illustrative cost units (cost_estimate dim)
}

type ProbeDef struct {
	ID     string         `yaml:"id"`
	Kind   string         `yaml:"kind"`
	Params map[string]any `yaml:"params"`
}
