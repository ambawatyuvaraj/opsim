package infra

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Gitea holds the real Git server (ADR-005). The api seeds scenario repos into it
// as the admin user; the user clones/pushes from the jump box over the same URL.
const (
	giteaAdminUser = "opsim"
	// Local-only synthetic credential (SYSTEM_ARCHITECTURE §8): Gitea is bound to
	// localhost/compose network and holds no real secrets.
	giteaAdminPass = "opsim-local-admin"
)

type giteaClient struct {
	baseURL string
	token   string
	http    *http.Client
}

func newGiteaClient(baseURL, token string) *giteaClient {
	return &giteaClient{baseURL: strings.TrimRight(baseURL, "/"), token: token,
		http: &http.Client{Timeout: 15 * time.Second}}
}

// Bootstrap ensures the admin user and an API token exist. Idempotent; called at
// api startup. The admin user is created by exec'ing the real gitea CLI inside the
// gitea container (found via the compose service label) — no manual setup step.
func (p *Provider) BootstrapGitea(ctx context.Context) error {
	if p.gitea.token != "" {
		return nil // operator supplied GITEA_ADMIN_TOKEN
	}
	giteaCtr, err := p.findComposeService(ctx, "gitea")
	if err != nil {
		return fmt.Errorf("gitea bootstrap: %w", err)
	}
	// Create admin (ignore "already exists").
	res, err := p.docker.execCapture(ctx, giteaCtr, []string{"su", "git", "-c",
		fmt.Sprintf("gitea admin user create --admin --username %s --password %s --email opsim@localhost --must-change-password=false",
			giteaAdminUser, giteaAdminPass)})
	if err != nil {
		return fmt.Errorf("gitea admin create: %w", err)
	}
	combined := string(res.Stdout) + string(res.Stderr)
	if res.ExitCode != 0 && !strings.Contains(combined, "already exists") {
		return fmt.Errorf("gitea admin create failed: %s", combined)
	}

	tok, err := p.gitea.createToken(ctx)
	if err != nil {
		return err
	}
	p.gitea.token = tok
	p.log.Info("gitea bootstrapped", "user", giteaAdminUser)
	return nil
}

// createToken mints a fresh API token via basic auth (name is time-suffixed so
// restarts don't collide with earlier tokens).
func (g *giteaClient) createToken(ctx context.Context) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"name":   fmt.Sprintf("opsim-api-%d", time.Now().UnixNano()),
		"scopes": []string{"write:repository", "write:user", "write:admin"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		g.baseURL+"/api/v1/users/"+giteaAdminUser+"/tokens", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.SetBasicAuth(giteaAdminUser, giteaAdminPass)
	req.Header.Set("Content-Type", "application/json")
	res, err := g.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("gitea token: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		return "", fmt.Errorf("gitea token: status %d", res.StatusCode)
	}
	var out struct {
		SHA1 string `json:"sha1"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.SHA1, nil
}

// getJSON does an authenticated GET against the Gitea API and decodes into v.
func (g *giteaClient) getJSON(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.baseURL+"/api/v1"+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+g.token)
	res, err := g.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("gitea GET %s: status %d", path, res.StatusCode)
	}
	return json.NewDecoder(res.Body).Decode(v)
}

// findComposeService locates a platform container by compose service label.
func (p *Provider) findComposeService(ctx context.Context, service string) (string, error) {
	ctrs, err := p.docker.listByLabel(ctx, "com.docker.compose.service="+service)
	if err != nil {
		return "", err
	}
	if len(ctrs) == 0 {
		return "", fmt.Errorf("no running container for compose service %q", service)
	}
	return ctrs[0], nil
}

// SeedRepo creates the repo in Gitea and pushes FromDir as the initial commit
// using the real git CLI — the repo the user works with has real history.
func (p *Provider) SeedRepo(ctx context.Context, spec RepoSpec) (RepoRef, error) {
	if p.gitea.token == "" {
		return RepoRef{}, fmt.Errorf("gitea not bootstrapped")
	}
	// 1. Create (idempotent: 409 = already there; delete + recreate for a clean seed).
	if err := p.gitea.ensureFreshRepo(ctx, spec.Name); err != nil {
		return RepoRef{}, err
	}

	// 2. Push the seed directory as one commit.
	tmp, err := os.MkdirTemp("", "opsim-seed-*")
	if err != nil {
		return RepoRef{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := copyTree(spec.FromDir, tmp); err != nil {
		return RepoRef{}, err
	}

	u, err := url.Parse(p.gitea.baseURL)
	if err != nil {
		return RepoRef{}, err
	}
	pushURL := fmt.Sprintf("%s://%s:%s@%s/%s/%s.git",
		u.Scheme, giteaAdminUser, p.gitea.token, u.Host, giteaAdminUser, spec.Name)

	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"add", "-A"},
		{"commit", "-m", "seed: initial import (scenario content)"},
		{"push", pushURL, "main"},
	} {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = tmp
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=opsim", "GIT_AUTHOR_EMAIL=opsim@localhost",
			"GIT_COMMITTER_NAME=opsim", "GIT_COMMITTER_EMAIL=opsim@localhost")
		if out, err := cmd.CombinedOutput(); err != nil {
			return RepoRef{}, fmt.Errorf("git %s: %w\n%s", args[0], err, redact(string(out), p.gitea.token))
		}
	}

	clone := fmt.Sprintf("%s/%s/%s.git", p.gitea.baseURL, giteaAdminUser, spec.Name)
	return RepoRef{Name: spec.Name, CloneURL: clone}, nil
}

// ensureFreshRepo deletes any prior copy and creates an empty repo.
func (g *giteaClient) ensureFreshRepo(ctx context.Context, name string) error {
	del, _ := http.NewRequestWithContext(ctx, http.MethodDelete,
		g.baseURL+"/api/v1/repos/"+giteaAdminUser+"/"+name, nil)
	del.Header.Set("Authorization", "token "+g.token)
	if res, err := g.http.Do(del); err == nil {
		_ = res.Body.Close()
	}

	body, _ := json.Marshal(map[string]any{"name": name, "private": false, "auto_init": false})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.baseURL+"/api/v1/user/repos", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "token "+g.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := g.http.Do(req)
	if err != nil {
		return fmt.Errorf("gitea create repo: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		return fmt.Errorf("gitea create repo %s: status %d", name, res.StatusCode)
	}
	return nil
}

// CloneURLWithAuth returns an authenticated clone URL for platform-side checks
// (eval repo-check probe). Never expose this to the user surface.
func (p *Provider) CloneURLWithAuth(repo string) (string, error) {
	u, err := url.Parse(p.gitea.baseURL)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s://%s:%s@%s/%s/%s.git",
		u.Scheme, giteaAdminUser, p.gitea.token, u.Host, giteaAdminUser, repo), nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		info, _ := d.Info()
		return os.WriteFile(target, data, info.Mode().Perm())
	})
}

func redact(s, secret string) string {
	if secret == "" {
		return s
	}
	return strings.ReplaceAll(s, secret, "***")
}
