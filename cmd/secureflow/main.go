// Command secureflow generates secure CI/CD pipelines into a repository.
package main

import (
	"os"

	"github.com/magnuscloud/secureflow/cli"
)

func main() {
	os.Exit(cli.Execute())
}
