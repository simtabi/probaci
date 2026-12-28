// Package status posts a commit status to GitHub or GitLab for a passing local run,
// generates the trimmed remote workflow, estimates hosted-CI cost, and reads the logs of
// failed GitHub and GitLab jobs. It is the only part of probaci that depends on either.
package status

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/report"
)

// Payload is the commit-status body, which GitHub and GitLab read alike.
type Payload struct {
	State       string `json:"state"`
	TargetURL   string `json:"target_url,omitempty"`
	Description string `json:"description"`
	Context     string `json:"context"`
}

// Post is the result of a post.
type Post struct {
	Repo        string  `json:"repo"`
	SHA         string  `json:"sha"`
	Payload     Payload `json:"payload"`
	ConfigHash  string  `json:"config_hash"`
	ImageDigest string  `json:"image_digest"`
	RecordHash  string  `json:"record_hash"`
	DryRun      bool    `json:"dry_run"`
	HTTPStatus  int     `json:"http_status,omitempty"`
}

// remoteRe splits https://user@host:port/owner/repo.git and git@host:owner/repo.git.
var remoteRe = regexp.MustCompile(`^(?:[a-z+]+://)?(?:[^@/]+@)?([^:/@]+)(?::\d+/|[:/])([^/]+)/([^/]+?)(?:\.git)?/?$`)

const publicHost = "github.com"

// webHost is the server that the API at apiURL belongs to: github.com, NAME.ghe.com
// or the host of a GitHub Enterprise server.
func webHost(apiURL string) string {
	u, err := url.Parse(apiURL)
	if apiURL == "" || err != nil {
		return publicHost
	}
	return strings.TrimPrefix(strings.ToLower(u.Hostname()), "api.")
}

// Repo parses owner/repo from a remote URL on github.com or on apiURL's server.
func Repo(remote, apiURL string) (string, error) {
	m := remoteRe.FindStringSubmatch(strings.TrimSpace(remote))
	if m == nil {
		return "", errors.New("origin is not a GitHub remote")
	}
	host := strings.ToLower(m[1])
	if host != publicHost && host != webHost(apiURL) {
		return "", fmt.Errorf("origin is on %s, not on %s; for GitHub Enterprise pass --api-url https://%s/api/v3, and for GitLab https://%s/api/v4", host, webHost(apiURL), host, host)
	}
	return m[2] + "/" + m[3], nil
}

// ImagesDigest is one stable hash over every image reference the run used.
func ImagesDigest(images map[string]string) string {
	keys := make([]string, 0, len(images))
	for k := range images {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s=%s\n", k, images[k])
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Postable reports whether a run of tier can be posted as a commit status.
func Postable(tier string) bool { return tier == "pre-push" || tier == "full" }

// Eligible checks that a record may be posted for sha, signed with key's private half. Every reason is one an
// agent could otherwise exploit to post a green status for code that was not
// actually tested.
func Eligible(r *report.Record, sha string, key ed25519.PublicKey) error {
	switch {
	case r.ExitCode != 0:
		return fmt.Errorf("run %s did not pass (%s)", r.ID, r.ExitName)
	case !Postable(r.Tier):
		return fmt.Errorf("run %s is tier %s; only pre-push or full runs can be posted", r.ID, r.Tier)
	case r.Selection.Partial:
		return fmt.Errorf("run %s was partial (%s); run the whole tier with the committed configuration", r.ID, narrowedBy(r.Selection))
	case r.Dirty:
		return fmt.Errorf("run %s ran with uncommitted changes; commit, then re-run", r.ID)
	case r.Commit != sha:
		return fmt.Errorf("run %s tested %s, not %s", r.ID, short(r.Commit), short(sha))
	}
	if err := report.Verify(*r); err != nil {
		return fmt.Errorf("run record failed verification: %w", err)
	}
	// Anyone can write a record and hash it, so only our own signature is evidence.
	if !report.SignedBy(*r, key) {
		return fmt.Errorf("run %s was not signed by this machine's key; run the tier here", r.ID)
	}
	return nil
}

// narrowedBy says what made a run partial.
func narrowedBy(s report.Selection) string {
	var by []string
	for _, f := range []struct {
		on   bool
		name string
	}{{len(s.Jobs) > 0, "--job"}, {len(s.Skip) > 0, "--skip"}, {s.ChangedOnly, "--changed-only"}, {s.OnlyFailed, "--only-failed"}, {s.TIA, "--tia"}} {
		if f.on {
			by = append(by, f.name)
		}
	}
	return strings.Join(append(by, s.Relaxed...), ", ")
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// Build makes the payload. GitHub's docs give no length limit for description;
// it is kept under 140 characters, which is what the web UI shows in full.
func Build(r *report.Record, ctxName string) Payload {
	d := fmt.Sprintf("%s pass; cfg %s; img %s; rec %s", r.Tier, hash8(r.ConfigHash), hash8(ImagesDigest(r.Images)), hash8(r.RecordHash))
	if len(d) > 140 {
		d = d[:140]
	}
	return Payload{State: "success", Description: d, Context: ctxName}
}

func hash8(h string) string {
	h = strings.TrimPrefix(h, "sha256:")
	if len(h) > 8 {
		return h[:8]
	}
	return h
}

// Token reads the token for the server behind apiURL from the environment, under the
// names gh uses, then from `gh auth token`. As with gh, GH_TOKEN is for github.com and
// the companies GitHub hosts at *.ghe.com; a server of one's own has other names.
func Token(apiURL string) (string, error) {
	host, names := webHost(apiURL), []string{"GITHUB_TOKEN", "GH_TOKEN"}
	if strings.HasSuffix(host, ".ghe.com") {
		names = []string{"GH_TOKEN", "GITHUB_TOKEN"}
	} else if host != publicHost {
		names = []string{"GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}
	}
	for _, k := range names {
		if v := os.Getenv(k); v != "" {
			return v, nil
		}
	}
	if p, err := exec.LookPath("gh"); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, p, "auth", "token", "--hostname", host).Output()
		if err == nil && len(bytes.TrimSpace(out)) > 0 {
			return string(bytes.TrimSpace(out)), nil
		}
	}
	return "", fmt.Errorf("no token for %s: set %s or sign in with `gh auth login --hostname %s`", host, names[0], host)
}

var (
	repoRe = regexp.MustCompile(`^[A-Za-z0-9-]+/[A-Za-z0-9._-]+$`)
	shaRe  = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)
)

// Client posts statuses.
type Client struct {
	BaseURL string // https://api.github.com
	Token   string
	HTTP    *http.Client
}

// ErrNotPushed is in the error for a commit the server does not have. git runs the
// pre-push hook before it sends the commit, so the hook's own post can meet it.
var ErrNotPushed = errors.New("when the push is through, run `probaci status post`")

// Send posts p for sha.
func (c Client) Send(ctx context.Context, repo, sha string, p Payload) (int, error) {
	if !shaRe.MatchString(sha) {
		return 0, fmt.Errorf("%q is not a commit SHA", sha)
	}
	b, _ := json.Marshal(p)
	body, status, err := c.fetch(ctx, http.MethodPost, repo, "/statuses/"+sha, bytes.NewReader(b), 4096)
	if err != nil {
		return status, err
	}
	if status == http.StatusUnprocessableEntity && strings.Contains(string(body), "No commit found") {
		return status, fmt.Errorf("GitHub does not have this commit yet; %w", ErrNotPushed)
	}
	if status != http.StatusCreated {
		return status, answered(status, body)
	}
	return status, nil
}

// Sender returns what posts to the server that root's remote is on, the one Prepare
// chose. Its only fault is a missing token.
func Sender(root, apiURL string) (func(ctx context.Context, repo, sha string, p Payload) (int, error), error) {
	if remote := gitx.PushURL(root); IsGitLab(remote, apiURL) {
		server, _, err := NewGitLab(remote, apiURL)
		return server.Send, err
	}
	token, err := Token(apiURL)
	return Client{BaseURL: apiURL, Token: token}.Send, err
}

// Prepare checks eligibility and builds the post for the current HEAD.
func Prepare(root string, r *report.Record, ctxName, apiURL string) (*Post, error) {
	sha := gitx.HEAD(root)
	if sha == "" {
		return nil, errors.New("no commit to post a status for")
	}
	if err := gitx.Clean(root); err != nil {
		return nil, fmt.Errorf("the status would describe code that is not in the commit: %w", err)
	}
	key, err := report.PublicKey(report.KeyDir())
	if err != nil {
		return nil, fmt.Errorf("no usable signing key on this machine: %w", err)
	}
	if err := Eligible(r, sha, key); err != nil {
		return nil, err
	}
	remote := gitx.PushURL(root)
	repo, err := Repo(remote, apiURL)
	if IsGitLab(remote, apiURL) {
		_, repo, err = gitLabProject(remote, apiURL)
	}
	if err != nil {
		return nil, err
	}
	return &Post{Repo: repo, SHA: sha, Payload: Build(r, ctxName), ConfigHash: r.ConfigHash, ImageDigest: ImagesDigest(r.Images), RecordHash: r.RecordHash}, nil
}
