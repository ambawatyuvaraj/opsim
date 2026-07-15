// The api binary: wiring + config + graceful shutdown (BACKEND_SPEC §1).
// Boot order: config → logger → Postgres (+migrations) → Redis → infra provider
// (+Gitea bootstrap) → scenario catalog → session manager → HTTP/WS server.
// `--migrate-only` applies migrations and exits (used by `make migrate`).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"opsim.dev/opsim/backend/internal/api"
	"opsim.dev/opsim/backend/internal/config"
	"opsim.dev/opsim/backend/internal/events"
	"opsim.dev/opsim/backend/internal/infra"
	"opsim.dev/opsim/backend/internal/mentor"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/session"
	"opsim.dev/opsim/backend/internal/sim"
	"opsim.dev/opsim/backend/internal/store"

	"opsim.dev/opsim/backend/internal/eval"
	// Probe registrations (PLUGIN_SDK §6: init() side effects).
	_ "opsim.dev/opsim/backend/internal/eval/probes"
)

func main() {
	migrateOnly := flag.Bool("migrate-only", false, "apply DB migrations and exit")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(log, *migrateOnly); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, migrateOnly bool) error {
	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Connect(ctx, cfg.PostgresURL)
	if err != nil {
		return err
	}
	defer db.Close()
	log.Info("postgres connected")

	if err := db.Migrate(ctx, log); err != nil {
		return err
	}
	log.Info("migrations up to date")
	if migrateOnly {
		return nil
	}

	bus, err := events.Connect(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer func() { _ = bus.Close() }()
	log.Info("redis connected")

	provider, err := infra.NewProvider(log, infra.ProviderConfig{
		DockerHost:    cfg.DockerHost,
		KindNodeImage: cfg.KindNodeImage,
		GiteaURL:      cfg.GiteaURL,
		GiteaToken:    cfg.GiteaToken,
		RegistryURL:   cfg.RegistryURL,
	})
	if err != nil {
		return err
	}
	// Gitea needs a moment on very first boot; bootstrap retries briefly and the
	// api still starts if Gitea is slow — sessions fail loudly later if unseeded.
	go func() {
		for i := 0; i < 10; i++ {
			bctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := provider.BootstrapGitea(bctx)
			cancel()
			if err == nil {
				// Real CI (#6): register + start the Actions runner once Gitea is
				// up. Best-effort — non-CI scenarios don't need it.
				rctx, rcancel := context.WithTimeout(ctx, 60*time.Second)
				if rerr := provider.EnsureActionsRunner(rctx); rerr != nil {
					log.Warn("act_runner setup failed (CI scenarios unavailable)", "err", rerr)
				}
				rcancel()
				return
			}
			log.Warn("gitea bootstrap retry", "attempt", i+1, "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
		log.Error("gitea bootstrap failed; repo seeding will not work")
	}()

	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)
	scenario.SetKnownInjectors(sim.RegisteredInjectorNames()...)
	scenario.SetKnownProbeKinds(eval.RegisteredKinds()...)
	scenarios, err := scenario.LoadAll(cfg.ScenariosDir)
	if err != nil {
		return err
	}
	log.Info("scenario catalog loaded", "count", len(scenarios))

	hub := session.NewHub()
	manager := session.NewManager(log, db, provider, hub, scenarios).WithBus(bus)
	go func() {
		rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		manager.ResumeSessions(rctx) // resume live worlds; reap dead ones (SYSTEM_ARCH §7)
	}()
	go manager.ReapLoop(ctx, cfg.ReapInterval) // periodically reap orphaned clusters

	deps := api.Deps{PG: db, Redis: bus, Store: db, Manager: manager, Hub: hub}
	// No explicit model configured? Try a local Ollama so the LLM mentor is on
	// out-of-the-box for anyone running one — otherwise fall back to the
	// state-aware Adaptive mentor. Either way the mode is logged (was: silent).
	if cfg.MentorURL == "" {
		if url, model := detectOllama(ctx, cfg.OllamaURL); url != "" {
			cfg.MentorURL, cfg.MentorModel = url, model
		}
	}
	if cfg.MentorURL != "" {
		log.Info("mentor: LLM backend", "url", cfg.MentorURL, "model", cfg.MentorModel)
		deps.NewMentor = func(hints map[string][]string) mentor.Mentor {
			return mentor.NewModel(cfg.MentorURL, cfg.MentorKey, cfg.MentorModel,
				&mentor.Adaptive{Hints: hints})
		}
	} else {
		log.Info("mentor: state-aware Adaptive (no LLM found; set OPSIM_MENTOR_URL or run Ollama)")
	}
	srv := &http.Server{
		Addr:              cfg.APIAddr,
		Handler:           api.NewServer(log, deps).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Info("api listening", "addr", cfg.APIAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// detectOllama probes a local Ollama and returns its OpenAI-compatible chat URL
// + a model name if one is available, so the LLM mentor works out-of-the-box
// for anyone running Ollama. Returns empty strings (→ Adaptive mentor) on any
// miss — this must never block or fail startup.
func detectOllama(ctx context.Context, base string) (url, model string) {
	base = strings.TrimRight(base, "/")
	if base == "" {
		return "", ""
	}
	cctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, base+"/api/tags", nil)
	if err != nil {
		return "", ""
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", ""
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", ""
	}
	var out struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil || len(out.Models) == 0 {
		return "", ""
	}
	return base + "/v1/chat/completions", out.Models[0].Name
}
