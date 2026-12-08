package engine_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Azure resource IDs are case-insensitive, and the Azure CLI prints some in
// lower case (az containerapp show gives .../Microsoft.App/containerapps/...).
// Found on Azure: the deploy scripts rejected the ID `az containerapp show`
// printed. Each script must accept any case and still reject a wrong type.
func TestAzureDeployScriptsAcceptResourceIDCase(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil || runtime.GOOS == "windows" {
		t.Skip("no bash")
	}
	cases := []struct{ script, variable, good, bad string }{
		{"gha-node-container-apps/golden/files/.gpstudio/deploy/containerapp-deploy.sh", "GPSTUDIO_CONTAINER_APP",
			"/subscriptions/s/resourceGroups/g/providers/Microsoft.App/containerapps/app",
			"/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/sites/app"},
		{"gha-python-functions/golden/files/.gpstudio/deploy/functionapp-deploy.sh", "GPSTUDIO_FUNCTION_APP",
			"/subscriptions/s/resourcegroups/g/providers/microsoft.web/sites/app",
			"/subscriptions/s/resourceGroups/g/providers/Microsoft.App/containerApps/app"},
		{"gha-node-app-service/golden/files/.gpstudio/deploy/webapp-deploy.sh", "GPSTUDIO_WEB_APP",
			"/subscriptions/s/resourcegroups/g/providers/Microsoft.Web/Sites/app",
			"/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/serverfarms/plan"},
		{"gha-node-app-service-zip/golden/files/.gpstudio/deploy/webapp-zip-deploy.sh", "GPSTUDIO_WEB_APP",
			"/subscriptions/s/resourcegroups/g/providers/microsoft.web/sites/app",
			"/subscriptions/s/resourceGroups/g/providers/Microsoft.Web/serverfarms/plan"},
	}
	dir := t.TempDir()
	// A package that matches the reference the zip scripts are given.
	if err := os.WriteFile(filepath.Join(dir, "package.zip"), []byte("zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := exec.Command("sha256sum", filepath.Join(dir, "package.zip")).Output()
	if err != nil {
		t.Skip("no sha256sum")
	}
	ref := "https://a.blob.core.windows.net/candidate/app/" + strings.Fields(string(sum))[0] + "/package.zip"
	// docker fails at once, so a script stops right after its checks.
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho DOCKER-REACHED >&2\nexit 9\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		script, err := filepath.Abs(filepath.Join("..", "testdata", "cases", c.script))
		if err != nil {
			t.Fatal(err)
		}
		arg := ref
		if strings.Contains(c.script, "containerapp-deploy") || strings.HasSuffix(c.script, "/webapp-deploy.sh") {
			arg = "r.azurecr.io/app@sha256:" + strings.Repeat("a", 64)
		}
		run := func(id string) string {
			cmd := exec.Command(bash, script, arg)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), c.variable+"="+id,
				"AZURE_FEDERATED_TOKEN_FILE="+filepath.Join(dir, "token"))
			out, _ := cmd.CombinedOutput()
			return string(out)
		}
		if out := run(c.good); !strings.Contains(out, "DOCKER-REACHED") {
			t.Errorf("%s: rejected %s:\n%s", c.script, c.good, out)
		}
		if out := run(c.bad); strings.Contains(out, "DOCKER-REACHED") || !strings.Contains(out, "resource ID") {
			t.Errorf("%s: accepted %s:\n%s", c.script, c.bad, out)
		}
	}
}

// Found on Azure: az functionapp reads the Function App's plan before it
// deploys, so the deploy identities need Reader on the plan.
func TestAzureFunctionsDeployNeedsPlanReader(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "testdata", "cases", "gha-python-functions", "golden", "files", ".gpstudio", "azure-permissions.md"))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "Function App's plan only"); n != 3 {
		t.Errorf("Reader on the plan listed for %d deploy identities, want 3", n)
	}
}
