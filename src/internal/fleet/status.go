package fleet

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/simtabi/probaci/src/internal/diag"
	"github.com/simtabi/probaci/src/internal/exitcode"
	"github.com/simtabi/probaci/src/internal/store"
)

// Status is what the supervisor saw at its last look. It is only for showing: the
// supervisor itself never reads it, so an old or damaged one can mislead nobody but a reader.
type Status struct {
	Time     string            `json:"time"` // of the last look
	Started  string            `json:"started"`
	PID      int               `json:"pid"`
	Only     string            `json:"only,omitempty"` // the one pool it serves
	Service  bool              `json:"service"`        // this computer started it
	Draining bool              `json:"draining"`
	Ended    bool              `json:"ended"`
	Runners  []Seen            `json:"runners"`
	Waiting  map[string]int    `json:"waiting"`  // jobs, by pool
	Problems map[string]string `json:"problems"` // the last failure, by pool
	Unread   map[string]string `json:"unread"`   // why GitHub could not be asked, by connection
}

// Seen is one runner.
type Seen struct {
	Name    string `json:"name"`
	Pool    string `json:"pool"`
	On      string `json:"on"`
	Stage   string `json:"stage"` // starting | idle | busy | stopping | unknown
	Started string `json:"started"`
}

// Running reports whether the supervisor that wrote it is still there.
func (s Status) Running() bool { return s.PID != 0 && !s.Ended && store.Alive(s.PID) }

// Quiet reports whether a running supervisor has not looked for so long that what it saw
// says little. One look can take minutes, while an image is downloaded.
func (s Status) Quiet(now time.Time) bool {
	at, err := time.Parse(time.RFC3339, s.Time)
	return s.Running() && (err != nil || now.Sub(at) > 5*time.Minute)
}

// Last reads the status. A supervisor that never ran leaves an empty one.
func Last() (Status, error) {
	var s Status
	dir, err := Dir()
	if err != nil {
		return s, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "status.json"))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err == nil {
		err = json.Unmarshal(raw, &s)
	}
	if err != nil {
		return Status{}, exitcode.New(exitcode.Environment, "what probaci runners up wrote down cannot be read: %v", err)
	}
	return s, nil
}

// publish writes down what this look saw.
func (s *Supervisor) publish() {
	s.seen.Time = s.Now().UTC().Format(time.RFC3339)
	dir, err := Dir()
	if err == nil {
		err = store.WriteJSON(filepath.Join(dir, "status.json"), s.seen)
	}
	if err != nil {
		diag.Log().Warn("runners", "status", err)
	}
}
