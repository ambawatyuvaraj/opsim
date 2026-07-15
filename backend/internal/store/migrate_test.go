package store

import (
	"io/fs"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
)

// Fast, no-Docker checks (TESTING.md §1): the embedded migration set is well-formed.
// Actually applying them against real Postgres is covered at compose-up (api start)
// and by the integration tier.

func TestEmbeddedMigrationsWellFormed(t *testing.T) {
	names, err := migrationFiles(migrationsFS)
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no migrations embedded")
	}
	if !sort.StringsAreSorted(names) {
		t.Errorf("migrations not sorted: %v", names)
	}
	if names[0] != "0001_initial.sql" {
		t.Errorf("first migration = %q, want 0001_initial.sql", names[0])
	}
	for _, n := range names {
		sql, err := fs.ReadFile(migrationsFS, "migrations/"+n)
		if err != nil {
			t.Fatalf("read %s: %v", n, err)
		}
		if len(strings.TrimSpace(string(sql))) == 0 {
			t.Errorf("migration %s is empty", n)
		}
	}
}

func TestInitialSchemaContainsCoreTables(t *testing.T) {
	sql, err := fs.ReadFile(migrationsFS, "migrations/0001_initial.sql")
	if err != nil {
		t.Fatal(err)
	}
	// BACKEND_SPEC §4 core tables.
	for _, table := range []string{
		"users", "sessions", "sim_clock", "incidents", "incident_symptom_probes",
		"incident_rootcause_probes", "consequences", "sim_events", "probe_results",
		"scores", "tickets", "slos", "comms",
	} {
		if !strings.Contains(string(sql), "CREATE TABLE "+table+" (") {
			t.Errorf("0001_initial.sql missing CREATE TABLE %s", table)
		}
	}
}

func TestMigrationFilesRejectsBadNames(t *testing.T) {
	bad := fstest.MapFS{
		"migrations/0001_initial.sql": {Data: []byte("SELECT 1;")},
		"migrations/notes.txt":        {Data: []byte("x")},
	}
	if _, err := migrationFiles(bad); err == nil {
		t.Fatal("expected error for non-conforming migration filename")
	}
}
