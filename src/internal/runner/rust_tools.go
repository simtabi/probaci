package runner

import (
	"regexp"

	"github.com/simtabi/probaci/src/internal/config"
)

var (
	rustTool  = regexp.MustCompile(`\bcargo (?:clippy|fmt)\b`)
	cargoCall = regexp.MustCompile(`\bcargo\b`)
)

// fetchRustTools is shell for a job of a Rust project whose image lacks what it needs: the
// official images have neither rustfmt nor clippy, and only their own version of Rust. The
// install step fetches those into cargo's cache, as an image's own folder is read-only.
func fetchRustTools(j config.Job) string {
	if !cargoCall.MatchString(j.Install + "\n" + j.Run) {
		return ""
	}
	have, parts := "cargo --version", ""
	if rustTool.MatchString(j.Install + "\n" + j.Run) {
		have, parts = "cargo clippy --version && cargo fmt --version", " -c clippy -c rustfmt"
	}
	// A project that names a version in rust-toolchain.toml keeps it; any other gets the image's.
	return `if command -v rustup >/dev/null 2>&1 && ! { ` + have + `; } >/dev/null 2>&1; then
  version=$(rustc --version 2>/dev/null | cut -d' ' -f2)
  export RUSTUP_HOME="${CARGO_HOME:-$HOME/.cargo}/probaci-rustup"
  [ -z "$version" ] || export RUSTUP_TOOLCHAIN="$version"
  if ! { ` + have + `; } >/dev/null 2>&1; then
    if [ -n "$version" ]; then
      rustup toolchain install "$version" --profile minimal --no-self-update` + parts + ` >&2
    else
      rustup toolchain install --no-self-update >&2 && rustup component add clippy rustfmt >&2
    fi || { echo 'probaci: the Rust tools this job needs cannot be installed; run the job with its install: step' >&2; exit 1; }
  fi
fi
`
}
