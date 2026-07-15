package infra

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// Repo content access for the workspace editor (FRONTEND_SPEC §3 Files panel):
// reads and commits go through Gitea's real contents API, so every save is a
// REAL commit the evaluator's repo-check probes see (SIMULATION_ENGINE §7.4).

type RepoEntry struct {
	Path string `json:"path"`
	Type string `json:"type"` // file | dir
	Size int64  `json:"size"`
}

func (p *Provider) giteaJSON(ctx context.Context, method, path string, body any, out any) error {
	if p.gitea.token == "" {
		return fmt.Errorf("gitea not bootstrapped")
	}
	var rdr *bytes.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	} else {
		rdr = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.gitea.baseURL+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+p.gitea.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := p.gitea.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode >= 300 {
		return fmt.Errorf("gitea %s %s: status %d", method, path, res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// RepoTree lists a directory of the seeded repo at HEAD.
func (p *Provider) RepoTree(ctx context.Context, repo, dir string) ([]RepoEntry, error) {
	var raw []struct {
		Path string `json:"path"`
		Type string `json:"type"`
		Size int64  `json:"size"`
	}
	path := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s", giteaAdminUser, url.PathEscape(repo), escapePath(dir))
	if err := p.giteaJSON(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return nil, err
	}
	out := make([]RepoEntry, len(raw))
	for i, e := range raw {
		out[i] = RepoEntry{Path: e.Path, Type: e.Type, Size: e.Size}
	}
	return out, nil
}

// RepoFile returns a file's content and blob SHA (needed to commit updates).
func (p *Provider) RepoFile(ctx context.Context, repo, filePath string) (content []byte, sha string, err error) {
	var raw struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		SHA      string `json:"sha"`
	}
	path := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s", giteaAdminUser, url.PathEscape(repo), escapePath(filePath))
	if err := p.giteaJSON(ctx, http.MethodGet, path, nil, &raw); err != nil {
		return nil, "", err
	}
	data, err := base64.StdEncoding.DecodeString(raw.Content)
	if err != nil {
		return nil, "", err
	}
	return data, raw.SHA, nil
}

// CommitRepoFile updates (or creates) a file with a REAL commit on main.
func (p *Provider) CommitRepoFile(ctx context.Context, repo, filePath, message string, content []byte) error {
	_, sha, err := p.RepoFile(ctx, repo, filePath)
	body := map[string]any{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
		"branch":  "main",
		"author":  map[string]string{"name": "oncall", "email": "oncall@acme.local"},
	}
	method := http.MethodPost // create
	if err == nil {
		method = http.MethodPut // update needs the current blob sha
		body["sha"] = sha
	}
	path := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s", giteaAdminUser, url.PathEscape(repo), escapePath(filePath))
	return p.giteaJSON(ctx, method, path, body, nil)
}

func escapePath(pth string) string {
	// Gitea wants each segment escaped but the slashes kept.
	u := &url.URL{Path: pth}
	return u.EscapedPath()
}
