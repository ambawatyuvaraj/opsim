//go:build integration

// Generic catalog acceptance (TESTING §4, Phase 5): every static-fault
// scenario is provisioned, proven broken, fixed via its solution/ convention
// (yaml applied → repo-fix committed → *.sh executed), and must reach a
// passing outcome vector. One harness, N scenarios — authoring a scenario
// requires no new test code (IMPLEMENTATION_PLAN Phase 5 ✅).
package session

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"opsim.dev/opsim/backend/internal/eval"
	_ "opsim.dev/opsim/backend/internal/eval/probes"
	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"
)

// staticCatalog: scenarios the generic harness covers. 001/010/020 have their
// own dedicated tests; everything else static lands here automatically.
func staticCatalog(t *testing.T) []*scenario.Scenario {
	t.Helper()
	root, _ := filepath.Abs("../../../scenarios")
	all, err := scenario.LoadAll(root)
	if err != nil {
		t.Fatal(err)
	}
	dedicated := map[string]bool{
		"001-checkout-crashloop": true, "010-cert-expiry": true, "020-memory-leak": true,
		// 050 predates the solution/tf convention and has its own dedicated test.
		"050-terraform-backend": true,
	}
	// Include every scenario with a solution/ directory — including sim-driven
	// (TimedFault etc.) ones: their fault lands on the clock, then the fix is
	// applied the same way. The "assert broken" step waits for the symptom, so
	// a timed arrival is handled transparently.
	var out []*scenario.Scenario
	for _, sc := range all {
		if dedicated[sc.Metadata.ID] {
			continue
		}
		if _, err := os.Stat(filepath.Join(sc.Dir, "solution")); err != nil {
			continue // no fixable solution (e.g. a pure demonstration) — skip
		}
		out = append(out, sc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.ID < out[j].Metadata.ID })
	return out
}

func TestCatalogAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)
	scenario.SetKnownInjectors(sim.RegisteredInjectorNames()...)

	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	ctx, cancel := context.WithTimeout(context.Background(), 170*time.Minute)
	defer cancel()

	db, err := store.Connect(ctx, envOr("TEST_POSTGRES_URL",
		"postgres://opsim:opsim@127.0.0.1:5433/opsim?sslmode=disable"))
	if err != nil {
		t.Fatalf("postgres: %v", err)
	}
	defer db.Close()
	if err := db.Migrate(ctx, log); err != nil {
		t.Fatal(err)
	}
	provider, err := infra.NewProvider(log, infra.ProviderConfig{
		DockerHost:    envOr("DOCKER_HOST", "unix:///var/run/docker.sock"),
		KindNodeImage: envOr("KIND_NODE_IMAGE", "kindest/node:v1.30.0"),
		GiteaURL:      envOr("GITEA_URL", "http://127.0.0.1:3000"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.BootstrapGitea(ctx); err != nil {
		t.Fatal(err)
	}

	only := os.Getenv("CATALOG_ONLY") // comma-separated ids to focus a run
	for _, sc := range staticCatalog(t) {
		if only != "" && !strings.Contains(","+only+",", ","+sc.Metadata.ID+",") {
			continue
		}
		sc := sc
		t.Run(sc.Metadata.ID, func(t *testing.T) {
			runStaticScenarioAcceptance(ctx, t, log, db, provider, sc)
		})
	}
}

func runStaticScenarioAcceptance(ctx context.Context, t *testing.T, log *slog.Logger,
	db *store.Store, provider *infra.Provider, sc *scenario.Scenario) {

	hub := NewHub()
	mgr := NewManager(log, db, provider, hub, []*scenario.Scenario{sc})
	userID, err := db.EnsureUser(ctx, "catalog-test")
	if err != nil {
		t.Fatal(err)
	}
	sessID, err := mgr.Start(ctx, userID, sc.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	// The harness IS the user: keep a workspace subscription open so the
	// adaptive clock runs at online/incident pace, exactly as with a human
	// in the console (SIMULATION_ENGINE §2.3).
	_, unsub := hub.Subscribe(sessID)
	t.Cleanup(unsub)
	t.Cleanup(func() {
		tctx, tcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer tcancel()
		_ = mgr.Stop(tctx, sessID)
	})

	a, _ := mgr.Get(sessID)
	waitFor(t, ctx, 12*time.Minute, "active", func() bool {
		row, err := db.GetSession(ctx, sessID)
		if err != nil {
			return false
		}
		if row.State == "failed" {
			t.Fatalf("provisioning failed at %q", a.Step)
		}
		return row.State == "active"
	})
	probes, err := mgr.BuildProbes(a)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Genuinely broken: at least one symptom probe fails.
	symptoms := map[string]bool{}
	for _, inc := range sc.Incidents {
		for _, id := range inc.SymptomProbes {
			symptoms[id] = true
		}
	}
	waitFor(t, ctx, 4*time.Minute, "broken start state", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		for id, ok := range r {
			if symptoms[id] && !ok {
				return true
			}
		}
		return false
	})

	// 3a. IaC stories: solution/tf/* is written into a clone of the seeded
	// repo INSIDE the jump box, then real terraform init/apply + git push —
	// the same path a user takes (mirrors the dedicated 050 test).
	tfDir := filepath.Join(sc.Dir, "solution", "tf")
	if st, err := os.Stat(tfDir); err == nil && st.IsDir() {
		applyTerraformSolution(ctx, t, provider, a, sc, tfDir)
	}

	// 3b. Apply solution/ via user paths.
	solDir := filepath.Join(sc.Dir, "solution")
	entries, err := os.ReadDir(solDir)
	if err != nil {
		t.Fatalf("scenario has no solution/: %v", err)
	}
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		full := filepath.Join(solDir, name)
		switch {
		case strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".yml"):
			y, err := os.ReadFile(full)
			if err != nil {
				t.Fatal(err)
			}
			// PVC-style immutables: delete-then-apply keeps the harness generic.
			cmdDel := exec.CommandContext(ctx, "kubectl", "--kubeconfig", a.Cluster.Kubeconfig,
				"delete", "--ignore-not-found", "-f", full)
			_ = cmdDel.Run()
			if err := provider.ApplyManifest(ctx, a.Cluster, y); err != nil {
				t.Fatalf("apply %s: %v", name, err)
			}
		case strings.HasSuffix(name, ".sh"):
			script, rerr := os.ReadFile(full)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if sc.Infra.Host {
				res, err := provider.RunHostScript(ctx, a.Host, string(script))
				if err != nil {
					t.Fatalf("%s (host): %v", name, err)
				}
				if res.ExitCode != 0 {
					t.Fatalf("%s (host) exit %d:\n%s\n%s", name, res.ExitCode, res.Stdout, res.Stderr)
				}
			} else {
				cmd := exec.CommandContext(ctx, "sh", full)
				cmd.Env = append(os.Environ(), "KUBECONFIG="+a.Cluster.Kubeconfig)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", name, err, out)
				}
			}
		case name == "repo-fix":
			commitRepoFixTree(ctx, t, provider, full)
		}
	}

	// 4-5. All probes green; incident Resolved; roll-up passes. On timeout, name
	// the probes that stayed red so failures self-diagnose.
	var lastRed []string
	waitFor(t, ctx, 6*time.Minute, "all probes green", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		lastRed = lastRed[:0]
		for id, ok := range r {
			if !ok {
				lastRed = append(lastRed, id)
			}
		}
		if len(lastRed) > 0 {
			sort.Strings(lastRed)
			t.Logf("still red: %v", lastRed)
			return false
		}
		return true
	})
	for i := 0; i < 4; i++ {
		mgr.EvaluateOnce(ctx, a, probes)
	}
	rows, err := db.Incidents(ctx, sessID)
	if err != nil || len(rows) == 0 {
		t.Fatalf("incidents: %v", err)
	}
	for _, r := range rows {
		if r.State != "resolved" {
			t.Errorf("incident %s = %s, want resolved", r.Key, r.State)
		}
	}
	vec, rollup, err := db.Score(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s vector=%v roll-up=%.2f", sc.Metadata.ID, vec, rollup)
	if rollup < eval.PassThreshold {
		t.Errorf("roll-up %.2f < %.2f", rollup, eval.PassThreshold)
	}
}

// applyTerraformSolution runs the IaC user journey inside the jump box.
func applyTerraformSolution(ctx context.Context, t *testing.T, provider *infra.Provider,
	a *Active, sc *scenario.Scenario, tfDir string) {
	t.Helper()
	if len(sc.Infra.Repos) == 0 {
		t.Fatal("terraform scenario without a seeded repo")
	}
	repo := sc.Infra.Repos[0].Name
	cloneURL, err := provider.CloneURLWithAuth(repo)
	if err != nil {
		t.Fatal(err)
	}
	// Host-run wiring (compose api does this automatically for its jumps).
	if out, err := exec.CommandContext(ctx, "docker", "network", "connect",
		"opsim_default", a.Jump).CombinedOutput(); err != nil &&
		!strings.Contains(string(out), "already exists") {
		t.Fatalf("attach jump to compose network: %v -- %s", err, out)
	}
	cloneURL = strings.Replace(cloneURL, "127.0.0.1:3000", "gitea:3000", 1)

	jumpSh := func(script string) {
		t.Helper()
		res, err := provider.Exec(ctx, infra.Target{Container: a.Jump},
			[]string{"bash", "-lc", script})
		if err != nil {
			t.Fatalf("jump exec: %v", err)
		}
		if res.ExitCode != 0 {
			t.Fatalf("jump script failed (%d):\n%s\n%s", res.ExitCode, res.Stdout, res.Stderr)
		}
	}
	jumpSh("rm -rf /work/story && git clone " + cloneURL + " /work/story")
	files, err := os.ReadDir(tfDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(tfDir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		jumpSh("cat > /work/story/" + f.Name() + " <<'TFEOF'" + "\n" + string(data) + "\nTFEOF")
	}
	jumpSh("cd /work/story && terraform init -input=false -no-color 2>&1 | tail -1")
	jumpSh("cd /work/story && terraform apply -input=false -auto-approve -no-color 2>&1 | tail -2")
	jumpSh("cd /work/story && git add -A && git commit -m 'story: provision per acceptance criteria' && git push origin main")
}

// commitRepoFixTree pushes solution/repo-fix/<repo>/** onto the seeded repo —
// the codified part of the fix, via a real clone+commit+push.
func commitRepoFixTree(ctx context.Context, t *testing.T, provider *infra.Provider, fixRoot string) {
	t.Helper()
	repos, err := os.ReadDir(fixRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, repoDir := range repos {
		if !repoDir.IsDir() {
			continue
		}
		repo := repoDir.Name()
		url, err := provider.CloneURLWithAuth(repo)
		if err != nil {
			t.Fatal(err)
		}
		tmp := t.TempDir()
		git := func(args ...string) {
			t.Helper()
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Dir = tmp
			cmd.Env = append(os.Environ(),
				"GIT_AUTHOR_NAME=oncall", "GIT_AUTHOR_EMAIL=oncall@acme.local",
				"GIT_COMMITTER_NAME=oncall", "GIT_COMMITTER_EMAIL=oncall@acme.local")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		git("clone", url, ".")
		src := filepath.Join(fixRoot, repo)
		err = filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, _ := filepath.Rel(src, path)
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(tmp, rel)), 0o755); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(tmp, rel), data, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
		git("add", "-A")
		git("commit", "-m", "fix: codify the incident fix")
		git("push", "origin", "main")
	}
}
