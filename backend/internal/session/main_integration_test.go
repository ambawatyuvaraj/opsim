//go:build integration

package session

import (
	"os"
	"testing"

	"opsim.dev/opsim/backend/internal/eval"
	_ "opsim.dev/opsim/backend/internal/eval/probes"
	"opsim.dev/opsim/backend/internal/scenario"
	"opsim.dev/opsim/backend/internal/sim"
)

// TestMain mirrors cmd/api boot wiring (PLUGIN_SDK §6): the scenario
// validator's capability sets come from the live registries, so every
// integration test loads scenarios exactly as the api would.
func TestMain(m *testing.M) {
	scenario.SetKnownControllers(sim.RegisteredControllerNames()...)
	scenario.SetKnownInjectors(sim.RegisteredInjectorNames()...)
	scenario.SetKnownProbeKinds(eval.RegisteredKinds()...)
	os.Exit(m.Run())
}
