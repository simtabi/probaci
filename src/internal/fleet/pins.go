package fleet

import (
	"context"
	"encoding/json"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/report"
)

// Pin is something probaci downloads, and the checksum it has to have.
type Pin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	For     string `json:"for"`
}

// Pins lists what runners are made from.
func Pins() []Pin {
	image, sum, _ := strings.Cut(Image, "@sha256:")
	pins := []Pin{{image, runnerVersion, sum, "pools of containers"}}
	listed := map[string]bool{}
	for _, of := range Systems {
		if listed[of.Guest] { // every Linux gets the same files
			continue
		}
		listed[of.Guest] = true
		for _, processor := range Processors {
			for _, it := range (Choice{Languages: true}).Items(of.Guest, processor) {
				f := it.Files[of.Guest+"-"+processor]
				pins = append(pins, Pin{path.Base(f.URL), it.Version, f.SHA256, it.Name + " in images with " + of.Guest + " for " + processor})
			}
		}
	}
	return pins
}

// Upstream is what GitHub says of its runner now.
type Upstream struct {
	Latest   string    `json:"latest"`
	Deadline time.Time `json:"deadline,omitzero"` // after it GitHub gives probaci's version no jobs
	Wrong    []string  `json:"wrong"`             // pins whose checksum is not the released one
	Clock    time.Time `json:"-"`                 // the time at GitHub
}

// refusedAfter is how long GitHub gives jobs to a version once a newer one is out.
const refusedAfter = 63 * 24 * time.Hour

// releasesURL is another address in tests.
var releasesURL = "https://api.github.com/repos/actions/runner/releases?per_page=30"

// Newest asks GitHub for the releases of its runner. It needs no token.
func Newest(ctx context.Context) (Upstream, error) {
	var u Upstream
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releasesURL, nil)
	if err != nil {
		return u, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return u, exitcode.New(exitcode.Environment, "GitHub cannot be reached: %v", err)
	}
	defer resp.Body.Close()
	u.Clock, _ = http.ParseTime(resp.Header.Get("Date"))
	if resp.StatusCode != http.StatusOK {
		return u, exitcode.New(exitcode.Environment, "GitHub answered %d for the releases of its runner", resp.StatusCode)
	}
	var all []struct {
		Tag       string    `json:"tag_name"`
		Published time.Time `json:"published_at"`
		Pre       bool      `json:"prerelease"`
		Assets    []struct {
			Name   string `json:"name"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, answerLimit)).Decode(&all); err != nil {
		return u, exitcode.New(exitcode.Environment, "GitHub's list of releases cannot be read: %v", err)
	}
	u.Wrong = []string{}
	var ours time.Time
	for _, r := range all {
		if r.Tag != "v"+runnerVersion {
			continue
		}
		ours = r.Published
		for _, f := range catalog[0].Files {
			name := path.Base(f.URL)
			i := slices.IndexFunc(r.Assets, func(a struct {
				Name   string `json:"name"`
				Digest string `json:"digest"`
			}) bool {
				return a.Name == name
			})
			if i < 0 || r.Assets[i].Digest != "" && r.Assets[i].Digest != "sha256:"+f.SHA256 {
				u.Wrong = append(u.Wrong, name)
			}
		}
	}
	var next, latest time.Time
	for _, r := range all {
		if r.Pre {
			continue
		}
		if r.Published.After(latest) {
			latest, u.Latest = r.Published, strings.TrimPrefix(report.Plain(r.Tag), "v")
		}
		if r.Published.After(ours) && (next.IsZero() || r.Published.Before(next)) {
			next = r.Published
		}
	}
	if u.Latest == "" {
		return u, exitcode.New(exitcode.Environment, "GitHub lists no release of its runner")
	}
	if !next.IsZero() {
		u.Deadline = next.Add(refusedAfter)
	}
	return u, nil
}
