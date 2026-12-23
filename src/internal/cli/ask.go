package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/simtabi/local-ci/src/internal/exitcode"
	"github.com/simtabi/local-ci/src/internal/store"
)

// question is one yes-or-no answer; answer holds what an empty line means.
type question struct {
	text   string
	answer *bool
}

// ask puts the questions to a person, one line each. The end of the input stops it.
func ask(in io.Reader, out io.Writer, all []question) error {
	r := bufio.NewReader(in)
	for _, q := range all {
		def := "y/N"
		if *q.answer {
			def = "Y/n"
		}
		for {
			fmt.Fprintf(out, "%s? [%s] ", q.text, def)
			line, err := r.ReadString('\n')
			if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
				fmt.Fprintln(out)
				return exitcode.New(exitcode.Cancelled, "nothing was written: the questions were not all answered")
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "":
			case "y", "yes":
				*q.answer = true
			case "n", "no":
				*q.answer = false
			default:
				fmt.Fprintln(out, "answer y or n")
				continue
			}
			break
		}
	}
	return nil
}

const envExampleHead = "# local-ci settings for this checkout"

// envExampleText lists what a project's .env can say to local-ci.
const envExampleText = envExampleHead + `. Copy a line to .env and remove its #.
# Speed only:
# LOCAL_CI_RUNTIME=podman         # auto | docker | podman | nerdctl
# LOCAL_CI_PULL=missing           # missing | always | never
# LOCAL_CI_CPUS=4
# LOCAL_CI_MEMORY=8g
# LOCAL_CI_PARALLEL=4
# LOCAL_CI_OCI_RUNTIME=runsc      # gVisor; kata-runtime for Kata
# These change what is checked, so the run is partial and cannot be posted:
# LOCAL_CI_NO_CONTAINER=1
# LOCAL_CI_PROFILE=hardened       # standard | hardened
# LOCAL_CI_NETWORK=none           # none | registry | open
# LOCAL_CI_ALLOW_NETWORK=1        # keeps the network under the hardened profile
# LOCAL_CI_TIMEOUT=20m
# LOCAL_CI_VERIFY_IMAGES=on       # on | off
`

// ensureEnvExample adds the settings to .env.example, after what is there.
func ensureEnvExample(root string) (bool, error) {
	p := filepath.Join(root, ".env.example")
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, exitcode.New(exitcode.Environment, "%v", err)
	}
	if strings.Contains(string(old), envExampleHead) {
		return false, nil
	}
	text := envExampleText
	if len(old) > 0 {
		text = strings.TrimRight(string(old), "\n") + "\n\n" + text
	}
	return true, store.WriteIn(root, p, []byte(text), 0o644)
}
