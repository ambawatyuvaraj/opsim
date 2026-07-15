package mentor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestModelMentorFallsBackToStatic(t *testing.T) {
	static := &Static{Hints: map[string][]string{"inc": {"first hint"}}}
	// Backend down → the deterministic mentor answers (ADR-009: no dependency).
	m := NewModel("http://127.0.0.1:1/nope", "", "x", static)
	hint, ok, err := m.NextHint(context.Background(), HintContext{IncidentKey: "inc", Shown: 0})
	if err != nil || !ok || hint != "first hint" {
		t.Fatalf("fallback failed: %q %v %v", hint, ok, err)
	}
}

func TestModelMentorUsesBackend(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"What does kubectl describe say?"}}]}`))
	}))
	defer srv.Close()
	m := NewModel(srv.URL, "", "test", &Static{})
	hint, ok, err := m.NextHint(context.Background(), HintContext{IncidentKey: "inc", Shown: 0})
	if err != nil || !ok || hint != "What does kubectl describe say?" {
		t.Fatalf("backend path failed: %q %v %v", hint, ok, err)
	}
}

func TestStaticExhausts(t *testing.T) {
	s := &Static{Hints: map[string][]string{"inc": {"a", "b"}}}
	if _, ok, _ := s.NextHint(context.Background(), HintContext{IncidentKey: "inc", Shown: 2}); ok {
		t.Fatal("static mentor must exhaust, never dump the answer")
	}
}
