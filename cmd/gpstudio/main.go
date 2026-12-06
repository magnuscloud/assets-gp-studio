// Command gpstudio generates secure CI/CD pipelines into a repository.
package main

import (
	"os"

	"github.com/magnuscloud/assets-gp-studio/cli"
)

func main() {
	os.Exit(cli.Execute())
}
