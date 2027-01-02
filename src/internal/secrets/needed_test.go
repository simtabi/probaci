package secrets

import (
	"math/rand/v2"
	"strings"
	"testing"
)

// A shape is looked for only where the text it needs stands, so what is masked must be
// the same as when every shape is tried on everything.
func TestSkippingAShapeHidesNoLess(t *testing.T) {
	t.Parallel()
	if len(needed) != len(patterns)+len(keptAround) {
		t.Fatalf("%d entries for %d shapes", len(needed), len(patterns)+len(keptAround))
	}
	all := func(s string) string {
		for _, p := range patterns {
			s = p.ReplaceAllString(s, Mask)
		}
		for _, p := range keptAround {
			s = p.ReplaceAllString(s, "${1}"+Mask+"${2}")
		}
		return s
	}
	run := strings.Repeat("aB3", 14)
	upper := strings.Repeat("A7", 8)
	starts := []string{"sk-", "rk-proj-", "pk-ant-", "ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_", "AKIA", "ASIA",
		"sk_live_", "rk_test_", "pk_live_", "sk_test_", "xoxb-", "xoxa-", "npm_", "AIza", "glpat-", "eyJ", "Authorization: Bearer ",
		"AUTHORIZATION:basic ", "bEaReR ", "https://user:", "-----BEGIN " + "PRIVATE KEY-----", "-----BEGIN RSA " + "PRIVATE KEY BLOCK-----"}
	ends := []string{run, upper, run[:36], run[:35], run + ".eyJ" + run + "." + run, run + "@host", "\n" + run + "\n-----END PRIVATE KEY-----"}
	masker, hits := &Masker{}, make([]int, len(needed))
	check := func(s string) {
		t.Helper()
		if got, want := masker.String(s), all(s); got != want {
			t.Fatalf("%q became %q instead of %q", s, got, want)
		}
		for i, p := range patterns {
			if p.MatchString(s) {
				hits[i]++
			}
		}
		for i, p := range keptAround {
			if p.MatchString(s) {
				hits[len(patterns)+i]++
			}
		}
	}
	for _, start := range starts {
		for _, end := range ends {
			check("before " + start + end + " after")
		}
	}
	random := rand.New(rand.NewPCG(1, 2))
	pieces := append(append([]string{" ", "\n", "\"", ":", "@", "é", "K", "ſ", "İ"}, starts...), ends...)
	for range 3000 {
		var b strings.Builder
		for range 2 + random.IntN(6) {
			b.WriteString(pieces[random.IntN(len(pieces))])
		}
		check(b.String())
	}
	for i, n := range hits {
		if n == 0 {
			t.Errorf("no sample has shape %d, so nothing was compared for it", i)
		}
	}
}
