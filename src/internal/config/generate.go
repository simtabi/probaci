package config

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/simtabi/probaci/src/internal/detect"
	"github.com/simtabi/probaci/src/internal/version"
)

// Generate builds a config from detection results. Every value it writes is an
// ordinary field, so the result is fully overridable by editing the file.
func Generate(res *detect.Result) *Config {
	c := &Config{
		Version: version.SchemaVersion,
		Project: filepath.Base(res.Root),
		Runner:  Runner{Isolation: "container", Runtime: "auto", CPUs: "2", Memory: "4g", Timeout: "15m", Parallel: 2},
		Tiers:   map[string]Tier{"pre-commit": {Budget: "30s"}, "pre-push": {Budget: "10m"}, "full": {Budget: "2h"}},
		Images:  map[string]string{},
	}
	services := map[string]bool{}
	for _, p := range res.Packages {
		img := p.Image
		if v, ok := DefaultImages[img]; ok && v != "" {
			c.Images[img] = v
		}
		for _, ch := range p.Checks {
			j := Job{
				Name: ch.Name, Kind: ch.Kind, Tiers: ch.Tiers, Dir: p.Dir, Run: ch.Run, TIA: ch.TIA, Builtin: ch.Builtin,
				Image: img, Parser: ch.Parser, JUnit: ch.JUnit, SARIF: ch.SARIF, Paths: ch.Paths, Tool: ch.Tool, Network: ch.Network,
			}
			if ch.Image != "" {
				j.Image = ch.Image
				if v := DefaultImages[ch.Image]; v != "" {
					c.Images[ch.Image] = v
				}
			}
			for _, dep := range p.DependsOn {
				j.AffectedBy = append(j.AffectedBy, dep+"/**")
			}
			j.AffectedBy = append(j.AffectedBy, p.SharedFiles...)
			if j.Dir == "." {
				j.Dir = ""
			}
			if j.Network == "" {
				j.Network = "none"
			}
			// These formatters come with the language and read no package of the project.
			needsDeps := j.Kind != detect.KindFormat || p.Ecosystem != "go" && p.Ecosystem != "dart"
			if p.Install != "" && needsDeps && ch.Image == "" {
				j.Install = p.Install
			}
			if j.Kind == detect.KindTest && len(p.Services) > 0 {
				j.Services = p.Services
				for _, s := range p.Services {
					services[s] = true
				}
			}
			if j.Kind == detect.KindTest {
				j.Retries = 1
				if len(p.AIProviders) > 0 && len(j.Services) == 0 {
					// Containers reach the AI replay server through the egress proxy route.
					j.Network = "registry"
				}
			}
			if j.Parser == "generic" && j.JUnit != "" {
				j.Parser = "junit"
			}
			if img == "flutter" || img == "swift" && hasPlatform(p, "ios") {
				j.Explain = "No container image can build this target; set images." + img + " or route it to a macOS VM with vm:."
			}
			c.Jobs = append(c.Jobs, j)
		}
	}
	// Builtins: every project gets these regardless of stack.
	c.Jobs = append(c.Jobs,
		Job{Name: "secret-scan", Kind: detect.KindSecrets, Builtin: "secret-scan", Tiers: []string{"pre-commit", "pre-push", "full"}},
		Job{Name: "guardrails", Kind: detect.KindGuardrail, Builtin: "guardrails", Tiers: []string{"pre-commit", "pre-push", "full"}},
		Job{Name: "sbom", Kind: detect.KindSBOM, Builtin: "sbom", Tiers: []string{"pre-push", "full"}},
		Job{Name: "license", Kind: detect.KindLicense, Builtin: "license", Tiers: []string{"pre-push", "full"}},
		Job{Name: "egress", Kind: detect.KindGuardrail, Builtin: "egress", Tiers: []string{"pre-push", "full"}},
		Job{Name: "personal-data", Kind: "custom", Builtin: "personal-data", Tiers: []string{"full"}},
	)
	if cov := coverageFor(res); cov != nil {
		c.Coverage = cov
		c.Jobs = append(c.Jobs, Job{Name: "coverage", Kind: detect.KindCoverage, Builtin: "coverage", Tiers: []string{"pre-push", "full"}})
	}
	if len(res.AIProviders) > 0 {
		c.AI = AI{Mode: "offline", Egress: "fail", Recordings: ".probaci/recordings"}
	}
	if len(services) > 0 {
		c.Services = map[string]Service{}
		for s := range services {
			own := ServiceImages[s]
			own.Ready = nil // the built-in one is used while the file names none
			c.Services[s] = own
		}
	}
	c.Guardrails = Guardrails{BaseBranch: "main", ApprovalsFile: ".probaci/approvals.yml", MaxTestDrop: 0}
	sort.SliceStable(c.Jobs, func(i, k int) bool { return tierRank(c.Jobs[i]) < tierRank(c.Jobs[k]) })
	if len(c.Images) == 0 {
		c.Images = nil
	}
	return c
}

func hasPlatform(p detect.Package, plat string) bool {
	for _, x := range p.Platforms {
		if x == plat {
			return true
		}
	}
	return false
}

func tierRank(j Job) int {
	switch j.Tiers[0] {
	case "pre-commit":
		return 0
	case "pre-push":
		return 1
	}
	return 2
}

// coverageFor proposes a threshold only where a test job writes a report the
// builtin can read; it starts at 0 so init never fails an existing project, and
// raising it is a one-line human edit.
func coverageFor(res *detect.Result) *Coverage {
	for _, p := range res.Packages {
		for _, ch := range p.Checks {
			if strings.Contains(ch.Run, `coverprofile="$PROBACI_OUT/coverage.out"`) {
				return &Coverage{Min: 0, Format: "go", Report: "coverage.out"}
			}
		}
	}
	return nil
}
