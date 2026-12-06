package engine

import "strings"

// Cloud specifics of the publish and deploy jobs: how a job signs in, what
// a tool container needs to reach the cloud, and the signing key. AWS uses
// an OIDC role session; Azure a federated token file read by the Azure CLI
// and by Cosign (docs/design/azure.md, owner decision 2026-12-06).

// azureTokenPath is where the federated token is mounted in tool containers.
const azureTokenPath = "/var/run/azure/token"

// cloudEnvFlags are the docker run flags that hand a tool container the
// job's cloud session.
func cloudEnvFlags(azure bool) string {
	if azure {
		return `-e AZURE_CLIENT_ID -e AZURE_TENANT_ID -e AZURE_FEDERATED_TOKEN_FILE=` + azureTokenPath +
			` -v "$AZURE_FEDERATED_TOKEN_FILE:` + azureTokenPath + `:ro"`
	}
	return `-e AWS_REGION -e AWS_ACCESS_KEY_ID -e AWS_SECRET_ACCESS_KEY -e AWS_SESSION_TOKEN`
}

// signingKeyURI is Cosign's --key for the cloud's signing key.
func signingKeyURI(cfg map[string]any, azure bool) string {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	if azure {
		return "azurekms://" + str("cloud.key_vault") + ".vault.azure.net/" + str("cloud.signing_key")
	}
	return "awskms:///" + str("cloud.kms_key_alias")
}

// signingKeyText names the signing key for documents.
func signingKeyText(cfg map[string]any, azure bool) string {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	if azure {
		return "Azure Key Vault key " + str("cloud.signing_key") + " in " + str("cloud.key_vault")
	}
	return "AWS KMS (" + str("cloud.kms_key_alias") + ")"
}

// azRun runs one Azure CLI command in the pinned image, signed in with the
// job's federated token. args is a shell command line for sh -c.
func azRun(img func(string) string, args string) string {
	return `docker run --rm -i ` + cloudEnvFlags(true) + ` --entrypoint sh \` + "\n" +
		"  " + img("azcli") + ` -c 'az login --service-principal --username "$AZURE_CLIENT_ID" --tenant "$AZURE_TENANT_ID" \` + "\n" +
		`    --federated-token "$(cat ` + azureTokenPath + `)" --allow-no-subscriptions --output none && ` + args + `'`
}

// cloudLogin is the sign-in step of a job: for AWS the role session, for
// Azure the federated token file and the identity's ids.
func cloudLogin(cfg map[string]any, azure bool, name, roleVar, env, connection string) Step {
	str := func(k string) string { s, _ := lookup(cfg, k).(string); return s }
	if azure {
		w := map[string]string{"cloud": "azure", "client_id_var": roleVar, "tenant_id": str("cloud.tenant_id"), "environment": env, "connection": connection}
		if w["tenant_id"] == "" {
			w["tenant_var"] = ev("AZURE_TENANT_ID")
		}
		return Step{ID: "cloud-login", Name: name, Kind: StepCloudLogin, With: w}
	}
	return Step{ID: "cloud-login", Name: name, Kind: StepCloudLogin, With: map[string]string{
		"role_var": roleVar, "region": str("cloud.region"), "environment": env, "connection": connection}}
}

// refreshLogin renews the Azure federated token before a late step (the
// CI system's tokens live minutes, a long push can outlast them).
func refreshLogin(s Step) Step {
	s.ID, s.Name = "cloud-refresh", "Renew the Azure token (OIDC)"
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
var azureOnlyTargets = map[string]bool{"container-apps": true, "functions": true, "app-service": true, "app-service-zip": true, "vmss": true}

// awsOnly reports Azure deploy targets chosen with another cloud.
func awsOnly(sel Selection) error {
	if sel.Deploy != nil && azureOnlyTargets[sel.Deploy.ID] {
		return &ConfigError{[]Problem{{"deploy.target", sel.Deploy.Title + " needs cloud provider azure"}}}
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
