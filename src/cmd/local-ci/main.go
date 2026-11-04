// Command local-ci runs a project's CI locally. See the README.
package main

import (
	"os"

	"github.com/simtabi/local-ci/src/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
