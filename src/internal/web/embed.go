package web

import "embed"

// Templates and assets are part of the binary: `serve` needs no file on disk, and
// a page needs nothing from the network.
//
//go:embed templates
var templateFS embed.FS

//go:embed assets
var assetFS embed.FS
