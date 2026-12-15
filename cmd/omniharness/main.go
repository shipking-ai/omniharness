// Command omniharness is the agent harness that runs above OmniRoute.
package main

import (
	"os"

	"omniharness/internal/cli"
)

func main() {
	root := cli.NewRootCmd()
	if err := root.Execute(); err != nil {
		cli.PrintError(os.Stderr, err)
		os.Exit(1)
	}
}
