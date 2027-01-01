package fleet

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/simtabi/probaci/src/internal/exitcode"
)

// ciVMLine is one setting of ci-vm's file, as ci-vm itself reads it.
var ciVMLine = regexp.MustCompile(`^\s*([a-z]+)\s*=\s*(.*\S)\s*$`)

// CIVMFile is where ci-vm keeps its settings.
func CIVMFile() (string, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", exitcode.New(exitcode.Environment, "%v", err)
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "ci-vm", "config"), nil
}

// FromCIVM makes the pool that does what ci-vm does with the settings in file, and says
// what probaci does differently. No file means ci-vm's own defaults.
func FromCIVM(file string) (Pool, []string, error) {
	set := map[string]string{
		"vm": "ci-runner-golden", "mode": "single", "labels": "self-hosted,linux,arm64,ci-vm", "cpus": "4", "memory": "8",
		"disk": "80", "system": "", "timeout": "3h", "group": "1", "poll": "30",
	}
	notes := []string{}
	raw, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		notes = append(notes, "ci-vm has no settings file, so its defaults were taken")
	} else if err != nil {
		return Pool{}, nil, exitcode.New(exitcode.Environment, "%v", err)
	}
	for i, line := range strings.Split(string(raw), "\n") {
		line, _, _ = strings.Cut(line, "#")
		if strings.TrimSpace(line) == "" {
			continue
		}
		m := ciVMLine.FindStringSubmatch(line)
		if m == nil {
			return Pool{}, nil, exitcode.New(exitcode.ConfigError, "%s:%d: expected key = value", file, i+1)
		}
		if _, ok := set[m[1]]; !ok {
			return Pool{}, nil, exitcode.New(exitcode.ConfigError, "%s:%d: ci-vm has no setting %q", file, i+1, m[1])
		}
		set[m[1]] = m[2]
	}
	if set["group"] != "1" {
		return Pool{}, nil, exitcode.New(exitcode.Usage, "ci-vm uses runner group %s, and probaci can use only the default one, 1", set["group"])
	}
	if set["mode"] != "single" && set["mode"] != "clone" {
		return Pool{}, nil, exitcode.New(exitcode.ConfigError, "%s: mode is %q, not single or clone", file, set["mode"])
	}
	for _, key := range []string{"disk", "poll"} { // not carried over, but a wrong one is a wrong file
		if n, err := strconv.Atoi(set[key]); err != nil || n < 1 {
			return Pool{}, nil, exitcode.New(exitcode.ConfigError, "%s: %s is %q, not a number", file, key, set[key])
		}
	}
	cpus, err := strconv.Atoi(set["cpus"])
	if err != nil {
		return Pool{}, nil, exitcode.New(exitcode.ConfigError, "%s: cpus is %q, not a number", file, set["cpus"])
	}
	longest, err := ciVMTime(set["timeout"])
	if err != nil {
		return Pool{}, nil, exitcode.New(exitcode.ConfigError, "%s: %v", file, err)
	}
	if d, err := time.ParseDuration(longest); err == nil && d > longestVM {
		notes = append(notes, fmt.Sprintf("timeout %s became 22h, the longest a job in a clone of a VM can take", set["timeout"]))
		longest = longestVM.String()
	}
	if set["mode"] == "single" {
		notes = append(notes, "ci-vm ran every job in the one VM; probaci runs each in a clone of it, so nothing is kept between jobs")
	}
	if set["poll"] != "30" {
		notes = append(notes, "probaci chooses how often to look for jobs, so poll was left out")
	}
	notes = append(notes, fmt.Sprintf("ready the VM once before up: probaci runners vm prepare %q", set["vm"]))
	return Pool{
		Name: "ci-vm", Backend: "vm", Max: 1, Labels: strings.Split(set["labels"], ","),
		CPUs: cpus, Memory: set["memory"] + "g", Timeout: longest, VM: set["vm"],
	}, notes, nil
}

// ciVMTime turns ci-vm's 90m, 3h, 1d or 5400 (seconds) into a time of probaci's.
func ciVMTime(s string) (string, error) {
	n, unit := strings.TrimRight(s, "smhd"), strings.TrimLeft(s, "0123456789")
	count, err := strconv.Atoi(n)
	if err != nil || len(unit) > 1 {
		return "", fmt.Errorf("timeout is %q, not a time like 90m or 3h", s)
	}
	switch unit {
	case "d":
		return strconv.Itoa(count*24) + "h", nil
	case "":
		return (time.Duration(count) * time.Second).String(), nil
	}
	return s, nil
}
