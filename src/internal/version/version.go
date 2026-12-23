// Package version holds build metadata stamped by -ldflags.
package version

// Version is overwritten at build time: -X github.com/simtabi/probaci/src/internal/version.Version=...
var Version = "dev"

// SchemaVersion is the .probaci.yml schema version this binary reads and writes.
const SchemaVersion = 1

// RecordVersion is the run-record format version.
const RecordVersion = 1
