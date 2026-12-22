// Package notices holds the licences of everything compiled into the binary, so a
// copy of the binary alone still carries them.
package notices

import _ "embed"

// Text is written by `make notices`; a test fails when a dependency changes and it
// was not written again.
//
//go:embed THIRD_PARTY_NOTICES.txt
var Text string
