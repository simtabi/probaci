package fleet

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/store"
)

// Server is what a pool with --backend server rents for each job: a new server at Hetzner
// Cloud, which does one job, switches itself off and is deleted. It costs money from the
// moment it is made until it is deleted, by the hour that has begun.
type Server struct {
	Type   string `yaml:"type" json:"type"`                       // cx33, cax21
	Region string `yaml:"region,omitempty" json:"region"`         // nbg1; "" leaves the choice to Hetzner
	Token  string `yaml:"token" json:"token"`                     // where the token is kept, as in Connection
	Image  string `yaml:"image,omitempty" json:"image,omitempty"` // "" is ServerImage
}

// ServerImage is Hetzner's Ubuntu with Docker.
const ServerImage = "docker-ce"

// serverAPI is another address in tests.
var serverAPI = "https://api.hetzner.cloud/v1"

var (
	serverTypeRe  = regexp.MustCompile(`^[a-z]{2,4}[0-9]{1,3}[a-z]{0,2}$`)
	regionRe      = regexp.MustCompile(`^[a-z]{3}[0-9]?$`)
	serverImageRe = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,62}$`)
)

func (s Server) check() error {
	switch {
	case !serverTypeRe.MatchString(s.Type):
		return fmt.Errorf("%q is not a type of server, such as cx33 or cax21", s.Type)
	case s.Region != "" && !regionRe.MatchString(s.Region):
		return fmt.Errorf("%q is not a region, such as nbg1", s.Region)
	case s.Image != "" && !serverImageRe.MatchString(s.Image):
		return fmt.Errorf("%q is not an image of Hetzner's, such as %s", s.Image, ServerImage)
	case !envRe.MatchString(s.Token) && !refRe.MatchString(s.Token):
		return errors.New("--server-token-from says where the token of Hetzner is kept: env:NAME, keychain:NAME or op://VAULT/ITEM/FIELD, and never the token")
	}
	return nil
}

// processor of the type: only Hetzner's cax servers have arm64.
func (s Server) processor() string {
	if strings.HasPrefix(s.Type, "cax") {
		return "arm64"
	}
	return "x64"
}

type serverFile struct {
	vmFile
	Token string `json:"token"` // where it is kept: the pool can be gone before its servers are
}

// ServerScript is what a new server does at its first start: one job, then it switches
// itself off, whatever happens and after limit at the latest. Exposed for tests: nothing
// can sign in to the server, and the job is not root on it, though Docker lets it become so.
func ServerScript(processor, registration string, limit time.Duration) string {
	f := catalog[slices.IndexFunc(catalog, func(it Item) bool { return it.ID == "github" })].Files["linux-"+processor]
	return fmt.Sprintf(`#!/bin/sh
systemctl disable --now ssh.socket ssh.service >/dev/null 2>&1
shutdown -h +%d
trap 'shutdown -h now' EXIT
set -e
useradd --create-home --shell /bin/bash runner
usermod --append --groups docker runner
mkdir /opt/runner && cd /opt/runner
curl --fail --silent --show-error --location --retry 5 --output runner.tar.gz '%s'
echo '%s  runner.tar.gz' | sha256sum --check
tar -xzf runner.tar.gz && rm runner.tar.gz
./bin/installdependencies.sh
chown -R runner: /opt/runner
runuser -u runner -- env -i HOME=/home/runner USER=runner LANG=C.UTF-8 PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin ACTIONS_RUNNER_INPUT_JITCONFIG='%s' ./run.sh
`, int((limit + idleServer + 15*time.Minute).Minutes()), f.URL, f.SHA256, registration)
}

// idleServer is how long a server waits for its job. Then another takes its place, and if
// probaci is not there to see to that, the server switches itself off.
const idleServer = 5 * time.Hour

type hetzner struct{ token string }

type rented struct {
	ID     int64             `json:"id"`
	Name   string            `json:"name"`
	Status string            `json:"status"` // initializing, starting, running, stopping, off, …
	Labels map[string]string `json:"labels"`
}

// do sends one request. What Hetzner says of an error is shown, never what it says of
// success, which has the password of a new server.
func (h hetzner) do(ctx context.Context, method, path string, body, into any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, serverAPI+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+h.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, exitcode.New(exitcode.Environment, "Hetzner cannot be reached: %v", err)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode/100 == 2 {
		if into != nil {
			if err := json.Unmarshal(answer, into); err != nil {
				return resp.StatusCode, exitcode.New(exitcode.Environment, "Hetzner answered in a form probaci does not know")
			}
		}
		return resp.StatusCode, nil
	}
	var said struct {
		Error struct{ Message string } `json:"error"`
	}
	_ = json.Unmarshal(answer, &said)
	return resp.StatusCode, exitcode.New(exitcode.Environment, "Hetzner answered %d: %s", resp.StatusCode, clean(cmp.Or(said.Error.Message, http.StatusText(resp.StatusCode))))
}

// list finds the servers that this program rented and that are still there.
func (h hetzner) list(ctx context.Context, fleet string) ([]rented, error) {
	var all []rented
	for page := 1; page > 0; {
		var out struct {
			Servers []rented `json:"servers"`
			Meta    struct {
				Pagination struct {
					Next int `json:"next_page"`
				} `json:"pagination"`
			} `json:"meta"`
		}
		if _, err := h.do(ctx, http.MethodGet, fmt.Sprintf("/servers?per_page=50&page=%d&label_selector=%s", page, url.QueryEscape("probaci-fleet="+fleet)), nil, &out); err != nil {
			return nil, err
		}
		all, page = append(all, out.Servers...), out.Meta.Pagination.Next
	}
	return all, nil
}

func rentedWith(token string) (hetzner, error) {
	secret, err := Connection{Name: "hetzner", Token: token}.Secret()
	return hetzner{secret}, err
}

func (s *Supervisor) launchServer(ctx context.Context, p Pool, m machine, registration string) error {
	h, err := rentedWith(p.Server.Token)
	if err != nil {
		return err
	}
	file, err := vmPath(m.name, "server")
	if err != nil {
		return err
	}
	// First, so that a server is looked for if this is cut off.
	note := serverFile{vmFile{Pool: m.pool, On: m.on, Place: m.place, Limit: p.Timeout, Runner: m.runner, Started: m.started.Unix()}, p.Server.Token}
	if err := store.WriteJSON(file, note); err != nil {
		return err
	}
	ask := map[string]any{
		"name": m.name, "server_type": p.Server.Type, "image": cmp.Or(p.Server.Image, ServerImage), "start_after_create": true,
		"labels": map[string]string{"probaci-fleet": s.id, "probaci-pool": p.Name, "probaci-on": m.on, "probaci-limit": p.Timeout,
			"probaci-runner": strconv.FormatInt(m.runner, 10), "probaci-started": strconv.FormatInt(m.started.Unix(), 10)},
		"user_data": ServerScript(p.Server.processor(), registration, m.limit),
	}
	if p.Server.Region != "" {
		ask["location"] = p.Server.Region
	}
	_, err = h.do(ctx, http.MethodPost, "/servers", ask, nil)
	return err
}

// servers finds the runners on rented servers. One whose file was lost is found by its
// labels as long as a pool still has the token. While Hetzner cannot be asked, the known
// ones count as there.
func (s *Supervisor) servers(ctx context.Context, setup *Setup) ([]machine, error) {
	dir, err := Dir()
	if err != nil {
		return nil, err
	}
	notes, tokens := map[string]serverFile{}, map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(dir, prefix+"*.server"))
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".server")
		if part := runnerRe.FindStringSubmatch(name); part == nil || part[2] != s.id {
			continue
		}
		var n serverFile
		if err := store.ReadJSON(file, &n); err != nil {
			return nil, exitcode.New(exitcode.Environment, "%s: %v", file, err)
		}
		notes[name], tokens[n.Token] = n, true
	}
	for _, p := range setup.Pools {
		if p.Server != nil {
			tokens[p.Server.Token] = true
		}
	}
	there, unseen := map[string]rented{}, map[string]bool{}
	for token := range tokens {
		var list []rented
		h, err := rentedWith(token)
		if err == nil {
			list, err = h.list(ctx, s.id)
		}
		if err != nil {
			unseen[token] = true
			s.problem("servers "+token, fmt.Errorf("the rented servers cannot be seen, and may still cost money: %w", err))
			continue
		}
		delete(s.said, "servers "+token)
		for _, r := range list {
			part := runnerRe.FindStringSubmatch(r.Name)
			if part == nil || part[2] != s.id {
				continue // it only carries our label
			}
			there[r.Name] = r
			if _, ok := notes[r.Name]; !ok {
				n := serverFile{vmFile{Pool: part[1], On: r.Labels["probaci-on"], Limit: r.Labels["probaci-limit"]}, token}
				n.Runner, _ = strconv.ParseInt(r.Labels["probaci-runner"], 10, 64)
				n.Started, _ = strconv.ParseInt(r.Labels["probaci-started"], 10, 64)
				notes[r.Name] = n
			}
		}
	}
	var found []machine
	for name, n := range notes {
		if s.Only != "" && n.Pool != s.Only {
			continue
		}
		m := machine{name: name, pool: n.Pool, on: n.On, place: n.Place, rent: n.Token, runner: n.Runner, started: time.Unix(n.Started, 0)}
		m.limit, _ = time.ParseDuration(n.Limit)
		r, ok := there[name]
		m.alive = unseen[n.Token] || ok && r.Status != "off" && r.Status != "stopping"
		found = append(found, m)
	}
	slices.SortFunc(found, func(a, b machine) int { return strings.Compare(a.name, b.name) })
	return found, nil
}

// rentedNow is the server of a runner, if it is there.
func (s *Supervisor) rentedNow(ctx context.Context, m machine) (hetzner, rented, bool, error) {
	h, err := rentedWith(m.rent)
	if err != nil {
		return h, rented{}, false, err
	}
	list, err := h.list(ctx, s.id)
	i := slices.IndexFunc(list, func(r rented) bool { return r.Name == m.name })
	if err != nil || i < 0 {
		return h, rented{}, false, err
	}
	return h, list[i], true, nil
}

func (s *Supervisor) haltServer(ctx context.Context, m machine) error {
	h, r, ok, err := s.rentedNow(ctx, m)
	if err != nil || !ok {
		return err
	}
	_, err = h.do(ctx, http.MethodPost, fmt.Sprintf("/servers/%d/actions/poweroff", r.ID), nil, nil)
	return err
}

// removeServer deletes the server, which ends what it costs, and then the note of it.
func (s *Supervisor) removeServer(ctx context.Context, m machine) error {
	h, r, ok, err := s.rentedNow(ctx, m)
	if err != nil {
		return err
	}
	if ok {
		if code, err := h.do(ctx, http.MethodDelete, fmt.Sprintf("/servers/%d", r.ID), nil, nil); err != nil && code != http.StatusNotFound {
			return fmt.Errorf("the server %s is still there and still costs money: %w", m.name, err)
		}
	}
	file, err := vmPath(m.name, "server")
	if err != nil {
		return err
	}
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// noLog is what is said where a container or a VM has a log.
const noLog = "a rented server keeps no log here; the job's log is at GitHub"

func isServer(name string) bool {
	file, err := vmPath(name, "server")
	if err != nil {
		return false
	}
	_, err = os.Stat(file)
	return err == nil
}

// Price asks Hetzner what a server of this kind costs an hour, which also shows that the
// token works. It rents nothing.
func (s Server) Price(ctx context.Context) (string, error) {
	h, err := rentedWith(s.Token)
	if err != nil {
		return "", err
	}
	var out struct {
		Types []struct {
			Prices []struct {
				Location string `json:"location"`
				Hourly   struct {
					Net string `json:"net"`
				} `json:"price_hourly"`
			} `json:"prices"`
		} `json:"server_types"`
		Pricing struct {
			Currency string `json:"currency"`
		} `json:"pricing"`
	}
	if _, err := h.do(ctx, http.MethodGet, "/server_types?name="+url.QueryEscape(s.Type), nil, &out); err != nil {
		return "", err
	}
	if _, err := h.do(ctx, http.MethodGet, "/pricing", nil, &out); err != nil {
		return "", err
	}
	if len(out.Types) == 0 {
		return "", exitcode.New(exitcode.Usage, "Hetzner has no type of server called %s", s.Type)
	}
	dearest, most := "", 0.0
	for _, p := range out.Types[0].Prices {
		if each, err := strconv.ParseFloat(p.Hourly.Net, 64); err == nil && each > most && (s.Region == "" || p.Location == s.Region) {
			most, dearest = each, fmt.Sprintf("%.4f %s an hour in %s, without tax", each, clean(out.Pricing.Currency), clean(p.Location))
		}
	}
	if dearest == "" {
		return "", exitcode.New(exitcode.Usage, "Hetzner has no %s in %s", s.Type, cmp.Or(s.Region, "any region"))
	}
	return dearest, nil
}
