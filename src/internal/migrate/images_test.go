package migrate_test

import (
	"slices"
	"testing"
)

func TestImageRulesAreCarriedOver(t *testing.T) {
	cfg, notes := convert(t, "probaci.json", `{"security": {"verify_images": "strict", "allow_unsigned": ["alpine:3"], "cosign_identity": "ci@example.test", "cosign_issuer": "https://issuer.example"}}`)
	r := cfg.Runner
	if r.Unpinned != "refuse" || !slices.Equal(r.AllowUnpinned, []string{"alpine:3"}) || r.Signer == nil || r.Signer.Identity != "ci@example.test" || r.Signer.Issuer != "https://issuer.example" {
		t.Errorf("runner %+v, listed %v", r, notes)
	}
	for k := range notes {
		if len(k) > 9 && k[:9] == "security." {
			t.Errorf("%s is carried over and listed too: %s", k, notes[k])
		}
	}
}
