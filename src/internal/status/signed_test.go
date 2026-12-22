package status_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"strings"
	"testing"

	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/status"
	"github.com/simtabi/local-ci/src/internal/testutil"
)

// Only a record this machine signed is evidence; the hash alone has no secret.
func TestOnlyThisMachinesSignatureCanBePosted(t *testing.T) {
	testutil.Isolate(t)
	dir := testutil.Repo(t, map[string]string{"a": "1"})
	testutil.Git(t, dir, "remote", "add", "origin", "https://github.com/acme/app.git")
	r := passing(testutil.Git(t, dir, "rev-parse", "HEAD"))
	post := func() error { _, err := status.Prepare(dir, r, "local-ci/pre-push", ""); return err }

	if err := post(); err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Errorf("no key on this machine: %v", err)
	}
	mine, err := report.SigningKey(os.Getenv("LOCAL_CI_CONFIG_DIR"))
	if err != nil {
		t.Fatal(err)
	}
	_, theirs, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	report.Finalize(r, nil)
	if post() == nil {
		t.Error("an unsigned record was accepted")
	}
	report.Finalize(r, theirs)
	if post() == nil {
		t.Error("a record signed by another key was accepted")
	}
	report.Finalize(r, mine)
	if err := post(); err != nil {
		t.Errorf("this machine's own record: %v", err)
	}
}
