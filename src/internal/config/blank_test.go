package config_test

import (
	"testing"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/exitcode"
)

// Each of these used to load and then crash the run.
func TestBlankValuesAreConfigErrors(t *testing.T) {
	for name, raw := range map[string]string{
		"install":             "version: 1\njobs:\n  - {name: t, kind: test, tiers: [pre-push], run: 'true', install: ' '}\n",
		"extra_skip_markers":  "version: 1\nguardrails: {extra_skip_markers: ['']}\njobs: []\n",
		"extra_lint_disables": "version: 1\nguardrails: {extra_lint_disables: [' ']}\njobs: []\n",
	} {
		if _, err := config.Parse([]byte(raw), "x"); err == nil || exitcode.Of(err) != exitcode.ConfigError {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := config.Parse([]byte("version: 1\nguardrails: {extra_skip_markers: [skipIt]}\njobs: []\n"), "x"); err != nil {
		t.Errorf("a real marker must load: %v", err)
	}
}
