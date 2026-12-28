package config

import (
	"strings"
	"testing"
)

func TestHooksThatAreRefused(t *testing.T) {
	t.Parallel()
	const head = "version: 1\nsecrets: {URL: {from: env}}\njobs: [{name: a, kind: test, tiers: [full], run: 'true'}]\nhooks: ["
	for hook, want := range map[string]string{
		"{name: a, at: after}":                                                       "exactly one",
		"{name: a, at: after, run: x, report: status}":                               "exactly one",
		"{name: a, at: after, run: x}, {name: a, at: after, run: x}":                 "duplicate",
		"{name: a, at: before, when: pass, run: x}":                                  "no result",
		"{name: a, at: before, run: x, secrets: [URL]}":                              "gets no secrets",
		"{name: a, at: job, report: status}":                                         "whole run",
		"{name: a, at: before, report: sange}":                                       "at is after",
		"{name: a, at: after, webhook: 'http://ci.example.com'}":                     "https://",
		"{name: a, at: after, webhook: 'https://me:pw@ci.example.com'}":              "holds a password",
		"{name: a, at: after, webhook: 'secret:NOPE'}":                               "not declared",
		"{name: a, at: after, webhook: 'https://ci.example.com', network: registry}": "belong to run",
		"{name: a, at: after, run: x, sign: URL}":                                    "belong to webhook",
		"{name: a, at: after, run: x, dir: ../b}":                                    "inside the project",
		"{name: a, at: later, run: x}":                                               "schema",
	} {
		_, err := Parse([]byte(head+hook+"]\n"), "test")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", hook, err, want)
		} else if strings.Contains(err.Error(), "me:pw") {
			t.Errorf("the password is in %v", err)
		}
	}
	for _, hook := range []string{"{name: a, at: after, webhook: 'secret:URL', format: slack}", "{name: a, at: before, report: status}", "{name: a, at: job, when: fail, run: x, secrets: [URL]}"} {
		if _, err := Parse([]byte(head+hook+"]\n"), "test"); err != nil {
			t.Errorf("%s: %v", hook, err)
		}
	}
}
