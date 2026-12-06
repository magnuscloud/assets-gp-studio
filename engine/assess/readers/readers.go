// Package readers registers every platform reader of Assess. Front ends
// import it once; a new platform adds its reader package here.
package readers

import (
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/azure"   // Azure Pipelines
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/github"  // GitHub Actions
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/gitlab"  // GitLab CI/CD
	_ "github.com/magnuscloud/assets-gp-studio/engine/assess/jenkins" // Jenkins
)
