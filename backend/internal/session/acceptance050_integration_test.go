//go:build integration

// Scenario 050 acceptance — the IaC story: REAL terraform runs in the jump box
// against the session's REAL LocalStack sandbox; the aws CLI then genuinely
// observes the bucket + lock table; the code lands in the repo. Nothing mocked
// end to end (ADR-001 applied to cloud infrastructure).
package session

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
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

func TestScenario050TerraformBackendAcceptance(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)
	scenario.SetKnownInjectors(sim.RegisteredInjectorNames()...)
	scenario.SetKnownProbeKinds(eval.RegisteredKinds()...)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))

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

	scDir, _ := filepath.Abs("../../../scenarios/050-terraform-backend")
	sc, err := scenario.Load(scDir)
	if err != nil {
		t.Fatal(err)
	}

	hub := NewHub()
	mgr := NewManager(log, db, provider, hub, []*scenario.Scenario{sc})
	userID, _ := db.EnsureUser(ctx, "acceptance-test")
	sessID, err := mgr.Start(ctx, userID, sc.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, unsub := hub.Subscribe(sessID)
	t.Cleanup(unsub)
	t.Cleanup(func() {
		tctx, tcancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer tcancel()
		_ = mgr.Stop(tctx, sessID)
	})

	a, _ := mgr.Get(sessID)
	waitFor(t, ctx, 15*time.Minute, "session active (incl. localstack pull)", func() bool {
		row, err := db.GetSession(ctx, sessID)
		if err != nil {
			return false
		}
		if row.State == "failed" {
			t.Fatalf("provisioning failed at %q", a.Step)
		}
		return row.State == "active"
	})
	if a.AWSContainer == "" {
		t.Fatal("IaC session has no AWS sandbox container")
	}
	probes, err := mgr.BuildProbes(a)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Genuinely undone: the story's acceptance probes fail on the fresh sandbox.
	r := runProbes(ctx, t, mgr, a, probes)
	if r["tf-state-bucket-versioned"] || r["tf-lock-table"] {
		t.Fatalf("sandbox must start empty, got %v", r)
	}

	// 2. Do the work the way a user would — ALL inside the jump box:
	//    clone the seeded repo, add main.tf, terraform init/apply, push.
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
	mainTF, err := os.ReadFile(filepath.Join(scDir, "solution", "main.tf"))
	if err != nil {
		t.Fatal(err)
	}
	cloneURL, err := provider.CloneURLWithAuth("terraform-backend")
	if err != nil {
		t.Fatal(err)
	}
	// Host-run harness artifact: in the compose deployment the api container's
	// networks (incl. Gitea's) are attached to the jump automatically; a
	// host-spawned test must do that wiring itself, and the in-jump clone URL
	// must use the compose-internal name.
	if out, err := exec.CommandContext(ctx, "docker", "network", "connect", "opsim_default", a.Jump).CombinedOutput(); err != nil &&
		!strings.Contains(string(out), "already exists") {
		t.Fatalf("attach jump to compose network: %v -- %s", err, out)
	}
	cloneURL = strings.Replace(cloneURL, "127.0.0.1:3000", "gitea:3000", 1)
	// Write main.tf via heredoc to keep everything in-jump (no host mounts).
	jumpSh("rm -rf /work/tf && git clone " + cloneURL + " /work/tf")
	jumpSh("cat > /work/tf/main.tf <<'TFEOF'\n" + string(mainTF) + "\nTFEOF")
	jumpSh("cd /work/tf && terraform init -input=false -no-color 2>&1 | tail -2")
	jumpSh("cd /work/tf && terraform apply -input=false -auto-approve -no-color 2>&1 | tail -3")
	jumpSh("cd /work/tf && git add main.tf && git commit -m 'INFRA-402: provision S3+DynamoDB state backend' && git push origin main")

	// 3. The real cloud state + codified work must now verify.
	waitFor(t, ctx, 3*time.Minute, "all acceptance probes green", func() bool {
		r := runProbes(ctx, t, mgr, a, probes)
		return r["tf-state-bucket-versioned"] && r["tf-lock-table"] && r["tf-code-in-repo"]
	})
	for i := 0; i < 5; i++ {
		mgr.EvaluateOnce(ctx, a, probes)
	}
	rows, _ := db.Incidents(ctx, sessID)
	if len(rows) != 1 || rows[0].State != "resolved" {
		t.Fatalf("story should be resolved, got %+v", rows)
	}
	vec, rollup, err := db.Score(ctx, sessID)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("INFRA-402 vector=%v roll-up=%.2f", vec, rollup)
	if rollup < eval.PassThreshold {
		t.Errorf("roll-up %.2f < %.2f", rollup, eval.PassThreshold)
	}

	// 4. Teardown removes the sandbox too.
	aws := a.AWSContainer
	if err := mgr.Stop(ctx, sessID); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.CommandContext(ctx, "docker", "ps", "-a", "--format", "{{.Names}}").Output()
	if containsLine(string(out), aws) {
		t.Errorf("localstack container %s survived teardown", aws)
	}
}

func containsLine(haystack, needle string) bool {
	for _, l := range splitLines(haystack) {
		if l == needle {
			return true
		}
	}
	return false
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}
