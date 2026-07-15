package scenario

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"gopkg.in/yaml.v3"
)

// Load reads and validates one scenario directory (SCENARIO_SPEC §1–§2).
// It fails fast with a clear error; an invalid scenario is rejected at load.
func Load(dir string) (*Scenario, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(filepath.Join(abs, "scenario.yaml"))
	if err != nil {
		return nil, fmt.Errorf("scenario %s: %w", dir, err)
	}

	var s Scenario
	dec := yaml.NewDecoder(bytesReader(raw))
	dec.KnownFields(true) // unknown keys are author mistakes; reject them
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("scenario %s: parse scenario.yaml: %w", dir, err)
	}
	s.Dir = abs

	if err := Validate(&s); err != nil {
		return nil, fmt.Errorf("scenario %s: %w", s.Metadata.ID, err)
	}
	return &s, nil
}

// LoadAll loads every scenario directory under root (the catalog), sorted by ID.
// A directory without scenario.yaml is skipped; an invalid scenario.yaml is an error.
func LoadAll(root string) ([]*Scenario, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("scenarios dir %s: %w", root, err)
	}
	var out []*Scenario
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(root, e.Name())
		if _, err := os.Stat(filepath.Join(dir, "scenario.yaml")); os.IsNotExist(err) {
			continue
		}
		s, err := Load(dir)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Metadata.ID < out[j].Metadata.ID })
	return out, nil
}
