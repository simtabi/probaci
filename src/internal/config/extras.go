package config

import (
	"maps"
	"slices"
)

// extra is a check that init adds only when someone asks for it: what it finds depends
// on a service on the internet, or repeats what another check does.
type extra struct {
	job  Job
	host string // it reaches, besides the package registries
}

// Semgrep's own rules may not be shipped with probaci, so that job fetches them on
// each run. Its "auto" rules need telemetry, which stays off; p/default does not.
var extras = map[string]extra{
	"semgrep-registry": {host: "semgrep.dev", job: Job{
		Name: "sast-registry", Kind: "sast", Tool: "semgrep", Image: "semgrep", Tiers: []string{"full"},
		Run:   `semgrep scan --error --metrics off --disable-version-check --no-git-ignore --config p/default --sarif --sarif-output "$PROBACI_OUT/semgrep.sarif" .`,
		SARIF: "$PROBACI_OUT/semgrep.sarif",
	}},
	"fs-scan": {job: Job{
		Name: "fs-scan", Kind: "image-scan", Tool: "trivy", Image: "tools", Tiers: []string{"pre-push", "full"},
		Run: "trivy fs --scanners vuln,misconfig --exit-code 1 --severity HIGH,CRITICAL .",
	}},
	"osv": {job: Job{
		Name: "osv", Kind: "audit", Tool: "/osv-scanner", Image: "osv-scanner", Tiers: []string{"pre-push", "full"},
		Run: "/osv-scanner scan source --recursive --allow-no-lockfiles .",
	}},
	"workflows": {job: Job{
		Name: "workflows", Kind: "sast", Tool: "zizmor", Image: "zizmor", Tiers: []string{"pre-push", "full"}, Network: "none",
		Run: `zizmor --offline --no-progress --format sarif --no-exit-codes . > "$PROBACI_OUT/zizmor.sarif"`, SARIF: "$PROBACI_OUT/zizmor.sarif",
	}},
	"grype": {host: "grype.anchore.io", job: Job{
		Name: "grype", Kind: "audit", Tool: "grype", Image: "tools", Tiers: []string{"pre-push", "full"},
		Run: "GRYPE_CHECK_FOR_APP_UPDATE=false grype dir:. --fail-on high",
	}},
}

// Extras are the names AddExtra knows.
func Extras() []string { return slices.Sorted(maps.Keys(extras)) }

// AddExtra adds an optional check, and says whether there is one of that name.
func (c *Config) AddExtra(name string) bool {
	e, ok := extras[name]
	if !ok {
		return false
	}
	if slices.ContainsFunc(c.Jobs, func(j Job) bool { return j.Name == e.job.Name }) {
		return true
	}
	j := e.job
	if j.Network == "" {
		j.Network = "registry"
	}
	c.Jobs = append(c.Jobs, j)
	if v := DefaultImages[j.Image]; v != "" {
		if c.Images == nil {
			c.Images = map[string]string{}
		}
		if c.Images[j.Image] == "" {
			c.Images[j.Image] = v
		}
	}
	if e.host != "" {
		if len(c.Runner.Registry) == 0 {
			c.Runner.Registry = DefaultRegistries
		}
		c.Runner.Registry = mergeUnique(c.Runner.Registry, []string{e.host})
	}
	return true
}
