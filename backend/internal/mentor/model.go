// ModelMentor (Phase 7, ADR-009): the same Mentor interface backed by an
// OpenAI-compatible chat endpoint — which includes fully-local runtimes
// (Ollama, llama.cpp, vLLM) so the "no API key" principle can hold even here.
// The core NEVER depends on it: construction happens only when OPSIM_MENTOR_URL
// is set, and every failure falls back to the deterministic Static mentor.
package mentor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type Model struct {
	url      string // e.g. http://localhost:11434/v1/chat/completions
	apiKey   string // optional (local runtimes need none)
	model    string // e.g. llama3.1, gpt-4o-mini
	fallback Mentor // Static — used on any error
	http     *http.Client
}

var _ Mentor = (*Model)(nil)

func NewModel(url, apiKey, model string, fallback Mentor) *Model {
	return &Model{
		url: url, apiKey: apiKey, model: model, fallback: fallback,
		http: &http.Client{Timeout: 20 * time.Second},
	}
}

// systemPrompt keeps the mentor Socratic (ADR-009): question-first, never the
// answer, grounded in what the incident actually shows.
const systemPrompt = `You are a senior SRE mentoring a junior engineer through a live
incident in a training simulator. Rules, non-negotiable:
- Ask ONE guiding question or give ONE observation that points at the next
  diagnostic step. Never reveal the root cause or the fix directly.
- Ground yourself in real operational practice (kubectl, logs, probes, git).
- Two sentences maximum. No preamble, no encouragement filler.`

func (m *Model) NextHint(ctx context.Context, hc HintContext) (string, bool, error) {
	hint, err := m.ask(ctx, hc)
	if err != nil || strings.TrimSpace(hint) == "" {
		// The mentor is an enhancement, never a dependency (ADR-009).
		return m.fallback.NextHint(ctx, hc)
	}
	return strings.TrimSpace(hint), true, nil
}

func (m *Model) ask(ctx context.Context, hc HintContext) (string, error) {
	// Ground the model in LIVE state (phase + failing probes) so its nudge fits
	// where the learner actually is, not just how many hints they've taken.
	failing := "none"
	if len(hc.Failing) > 0 {
		failing = strings.Join(hc.Failing, ", ")
	}
	userMsg := fmt.Sprintf(
		"Incident %s. Phase: %s. Probes currently failing: %s. Hints already taken: %d. "+
			"Give the next single nudge for this phase.",
		hc.IncidentKey, hc.Phase, failing, hc.Shown)
	body, err := json.Marshal(map[string]any{
		"model": m.model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userMsg},
		},
		"max_tokens": 120,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if m.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+m.apiKey)
	}
	res, err := m.http.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("mentor backend: status %d", res.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("mentor backend: no choices")
	}
	return out.Choices[0].Message.Content, nil
}
