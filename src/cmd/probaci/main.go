// Command probaci runs a project's CI locally. See the README.
package main

import (
	"os"

	"github.com/simtabi/probaci/src/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
