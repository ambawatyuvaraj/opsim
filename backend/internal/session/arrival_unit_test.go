package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConcatManifests(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte("kind: A\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "b.yaml"), []byte("kind: B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := concatManifests(dir, []string{"a.yaml", "b.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "kind: A") || !strings.Contains(out, "kind: B") ||
		!strings.Contains(out, "\n---\n") {
		t.Fatalf("expected both docs joined by a --- separator, got:\n%s", out)
	}
	if _, err := concatManifests(dir, []string{"missing.yaml"}); err == nil {
		t.Fatal("expected error for a missing manifest file")
	}
}
