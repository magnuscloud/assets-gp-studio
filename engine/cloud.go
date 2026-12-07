package engine

import "strings"

// Cloud specifics of the publish and deploy jobs: how a job signs in, what
// a tool container needs to reach the cloud, and the signing key. AWS uses
// an OIDC role session; Azure a federated token file read by the Azure CLI
// and by Cosign (docs/design/azure.md, owner decision 2026-12-06).

// azureTokenPath is where the federated token is mounted in tool containers.
const azureTokenPath = "/var/run/azure/token"

// gcpDir is where the Google Cloud credential configuration and the CI
// system's token are mounted in tool containers (docs/design/gcp.md).
const gcpDir = "/var/run/gcp"

// gcpCredentials is the external_account credential configuration that
// gcloud, Cosign and the Google client libraries read.
const gcpCredentials = gcpDir + "/credentials.json"

// cloudEnvFlags are the docker run flags that hand a tool container the
// job's cloud session.
func cloudEnvFlags(cloud string) string {
	if cloud == "gcp" {
		return `-e GOOGLE_APPLICATION_CREDENTIALS=` + gcpCredentials + ` -e CLOUDSDK_AUTH_CREDENTIAL_FILE_OVERRIDE=` + gcpCredentials +
			` -e CLOUDSDK_CONFIG=/tmp/gcloud -v "$` + ev("GCP_DIR") + `:` + gcpDir + `:ro"`
	}
	if cloud == "azure" {
		return `-e AZURE_CLIENT_ID -e AZURE_TENANT_ID -e AZURE_FEDERATED_TOKEN_FILE=` + azureTokenPath +
			` -v "$AZURE_FEDERATED_TOKEN_FILE:` + azureTokenPath + `:ro"`
	}
	return `-e AWS_REGION -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN`
}

// signingKeyURI is Cosign's --key for the cloud's signing key.
func signingKeyURI(cfg map[string]any, cloud string) string {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	if cloud == "gcp" {
		return "gcpkms://" + str("cloud.kms_key")
	}
	if cloud == "azure" {
		return "azurekms://" + str("cloud.key_vault") + ".vault.azure.net/" + str("cloud.signing_key")
	}
	return "awskms:///" + str("cloud.kms_key_alias")
}

// signingKeyText names the signing key for documents.
func signingKeyText(cfg map[string]any, cloud string) string {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	if cloud == "gcp" {
		return "Cloud KMS key " + str("cloud.kms_key")
	}
	if cloud == "azure" {
		return "Azure Key Vault key " + str("cloud.signing_key") + " in " + str("cloud.key_vault")
	}
	return "AWS KMS (" + str("cloud.kms_key_alias") + ")"
}

// azRun runs one Azure CLI command in the pinned image, signed in with the
// job's federated token. args is a shell command line for sh -c.
func azRun(img func(string) string, args string) string {
	return `docker run --rm -i ` + cloudEnvFlags("azure") + ` --entrypoint sh \` + "\n" +
		"  " + img("azcli") + ` -c 'az login --service-principal --username "$AZURE_CLIENT_ID" --tenant "$AZURE_TENANT_ID" \` + "\n" +
		`    --federated-token "$(cat ` + azureTokenPath + `)" --allow-no-subscriptions --output none && ` + args + `'`
}

// cloudLogin is the sign-in step of a job: for AWS the role session, for
// Azure the federated token file and the identity's ids.
func cloudLogin(cfg map[string]any, cloud string, name, roleVar, env, connection string) Step {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	if cloud == "gcp" {
		w := map[string]string{"cloud": "gcp", "account_var": roleVar, "environment": env, "connection": connection,
			"provider": gcpProviderPath(cfg), "dir_var": ev("GCP_DIR")}
		if str("cloud.project_number") == "" {
			w["project_number_var"] = ev("GCP_PROJECT_NUMBER")
		}
		return Step{ID: "cloud-login", Name: name, Kind: StepCloudLogin, With: w}
	}
	if cloud == "azure" {
		w := map[string]string{"cloud": "azure", "client_id_var": roleVar, "tenant_id": str("cloud.tenant_id"), "environment": env, "connection": connection}
		if w["tenant_id"] == "" {
			w["tenant_var"] = ev("AZURE_TENANT_ID")
		}
		return Step{ID: "cloud-login", Name: name, Kind: StepCloudLogin, With: w}
	}
	return Step{ID: "cloud-login", Name: name, Kind: StepCloudLogin, With: map[string]string{
		"role_var": roleVar, "region": str("cloud.region"), "environment": env, "connection": connection}}
}

// refreshLogin renews the federated token (Azure, Google Cloud) before a
// late step (the CI system's tokens live minutes, a long push can outlast
// them).
func refreshLogin(s Step) Step {
	s.ID, s.Name = "cloud-refresh", "Renew the Azure token (OIDC)"
	if s.With["cloud"] == "gcp" {
		s.Name = "Renew the Google Cloud token (OIDC)"
	}
	s.With = mapWith(s.With, "refresh", "true")
	return s
}

func mapWith(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for a, b := range m {
		if a != k {
			out[a] = b
		}
	}
	return out
}

// acrHost is the login server of an Azure Container Registry.
func acrHost(name string) string { return strings.ToLower(name) + ".azurecr.io" }

// azureTargets are the deploy targets that work on Azure; azureOnlyTargets
// work nowhere else.
var azureTargets = map[string]bool{NoModule: true, "kubernetes": true, "container-apps": true, "functions": true, "app-service": true, "app-service-zip": true, "vmss": true}
var gcpOnlyTargets = map[string]bool{"cloud-run": true}
var azureOnlyTargets = map[string]bool{"container-apps": true, "functions": true, "app-service": true, "app-service-zip": true, "vmss": true}

// awsOnly reports Azure deploy targets chosen with another cloud.
func awsOnly(sel Selection) error {
	if sel.Deploy != nil && azureOnlyTargets[sel.Deploy.ID] {
		return &ConfigError{[]Problem{{"deploy.target", sel.Deploy.Title + " needs cloud provider azure"}}}
	}
	if sel.Deploy != nil && gcpOnlyTargets[sel.Deploy.ID] {
		return &ConfigError{[]Problem{{"deploy.target", sel.Deploy.Title + " needs cloud provider gcp"}}}
	}
	return nil
}

// azureOnly reports settings Azure does not support yet.
func azureOnly(sel Selection) error {
	var probs []Problem
	if sel.Deploy != nil && !azureTargets[sel.Deploy.ID] {
		probs = append(probs, Problem{"deploy.target", "on Azure, deploy to AKS with GitOps (kubernetes), Azure Container Apps, Azure Functions, Azure App Service or VM Scale Sets; " + sel.Deploy.Title + " is AWS only so far"})
	}
	if len(probs) > 0 {
		return &ConfigError{probs}
	}
	return nil
}

// acrLoginRun logs Docker in to the registry with a short-lived ACR token
// for the job's identity, and records the registry address.
func acrLoginRun(img func(string) string, name string) string {
	return strings.Join([]string{
		`token=$(` + azRun(img, `az acr login --name `+name+` --expose-token --query accessToken --output tsv`) + `)`,
		`# ACR token logins use the all-zero GUID as the user name.`,
		`printf '%s' "$token" | docker login --username "00000000-0000-0000-0000-$(printf '%012d' 0)" --password-stdin ` + acrHost(name),
	}, "\n")
}

// gcpProviderPath is the workload identity provider's resource path, with
// $PROJECT_NUMBER where the project number is a CI variable:
// projects/<n>/locations/global/workloadIdentityPools/<pool>/providers/<id>.
// The CI token's audience is https://iam.googleapis.com/ + this path, the
// STS audience //iam.googleapis.com/ + it.
func gcpProviderPath(cfg map[string]any) string {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	num := str("cloud.project_number")
	if num == "" {
		num = "$PROJECT_NUMBER"
	}
	return "projects/" + num + "/locations/global/workloadIdentityPools/" + str("cloud.workload_pool") + "/providers/" + str("cloud.workload_provider")
}

// garHost is the Artifact Registry host of a location.
func garHost(location string) string { return location + "-docker.pkg.dev" }

// gcpTargets are the deploy targets built for Google Cloud so far
// (docs/design/gcp.md, option A, in build order).
var gcpTargets = map[string]bool{NoModule: true, "kubernetes": true, "cloud-run": true}

// gcpOnly reports settings Google Cloud does not support yet.
func gcpOnly(sel Selection) error {
	var probs []Problem
	if sel.CI.ID != "github-actions" && sel.CI.ID != "gitlab-ci" {
		probs = append(probs, Problem{"ci.system", "Google Cloud works with GitHub Actions and GitLab CI so far; " + sel.CI.Title + " comes next"})
	}
	if sel.Deploy != nil && !gcpTargets[sel.Deploy.ID] {
		probs = append(probs, Problem{"deploy.target", "on Google Cloud, deploy to GKE with GitOps (kubernetes) or Cloud Run so far; " + sel.Deploy.Title + " is not built for Google Cloud yet"})
	}
	if len(probs) > 0 {
		return &ConfigError{probs}
	}
	return nil
}

// garLoginRun logs Docker in to Artifact Registry with a short-lived access
// token of the job's service account.
func garLoginRun(img func(string) string, host string) string {
	return strings.Join([]string{
		`token=$(docker run --rm ` + cloudEnvFlags("gcp") + ` \`,
		`  ` + img("gcloud") + ` gcloud auth print-access-token)`,
		`printf '%s' "$token" | docker login --username oauth2accesstoken --password-stdin https://` + host,
	}, "\n")
}
