package runner

import (
	"bytes"
	"context"
	"fmt"

	"github.com/simtabi/local-ci/src/internal/config"
)

// image is the reference a job's container is started from.
func (e *engine) image(j config.Job) string { return e.cfg.Mirrored(e.cfg.Image(j)) }

// unsigned says why an image may not be used, when runner.image_signer names who
// must have signed it. Each image is checked once in a run, before anything of it
// starts. The tools image is built on this machine, so nobody signed it, and one that
// runner.allow_unpinned lists has no digest a signature could stand for.
func (e *engine) unsigned(ctx context.Context, name string) string {
	who := e.cfg.Runner.Signer
	if who == nil || name == config.ToolsImage || !config.Pinned(name) && e.cfg.UnpinnedAllowed(name) {
		return ""
	}
	ref := e.cfg.Mirrored(name)
	e.signMu.Lock()
	defer e.signMu.Unlock()
	if why, ok := e.signChecked[ref]; ok {
		return why
	}
	if !config.Pinned(ref) {
		// The tag could name another image by the time the job starts.
		return fmt.Sprintf("image %s has no digest, so its signature proves nothing; pin it, or list it under runner.allow_unpinned", ref)
	}
	if _, err := LookPath("cosign"); err != nil {
		return "runner.image_signer needs cosign, which is not installed"
	}
	var out bytes.Buffer
	code, err := Container{}.cli(nil)(ctx, &out, "cosign", "verify", "--certificate-identity", who.Identity, "--certificate-oidc-issuer", who.Issuer, ref)
	why := ""
	if err != nil || code != 0 {
		why = fmt.Sprintf("image %s is not signed by %s: %s", ref, who.Identity, lastLine(e.masker.String(out.String())))
	}
	if ctx.Err() == nil {
		e.signChecked[ref] = why
	}
	return why
}
