package secrets

import (
	"strings"
	"testing"
)

// Shapes probaci 0.1 masked. The values are built here so no file holds one.
func TestCredentialShapesAreMaskedWithoutBeingDeclared(t *testing.T) {
	fill := strings.Repeat("aB3", 14)
	for name, v := range map[string]string{
		"GitHub":         "ghp" + "_" + fill,
		"GitLab":         "glpat" + "-" + fill,
		"GitLab runner":  "glrt" + "-t1_" + fill,
		"JSON web token": "eyJ" + fill + ".eyJ" + fill + "." + fill,
		"bearer":         fill,
	} {
		line := "token " + v + " end"
		if name == "bearer" {
			line = "curl -H 'X-Auth: Bearer " + v + "'"
		}
		if got := new(Masker).String(line); strings.Contains(got, v) {
			t.Errorf("%s printed in full", name)
		}
	}
}
