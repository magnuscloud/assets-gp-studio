`gitlab-ci.json` is GitLab's JSON Schema for `.gitlab-ci.yml` (MIT licence),
copied on 2026-12-06 from gitlab-org/gitlab,
`app/assets/javascripts/editor/schema/ci.json`. `TestGitLabSchema` checks every
generated GitLab file against it offline. Refresh it when GitLab adds keywords
the templates use.

`azure-pipelines.json.gz` is Microsoft's JSON Schema for Azure Pipelines YAML
(MIT licence, schema v1.261.1), copied gzipped on 2026-12-06 from
microsoft/azure-pipelines-vscode, `service-schema.json`. `TestAzureSchema`
checks every generated Azure DevOps file against it offline. It lists only
built-in tasks, so the test checks AWS Toolkit tasks itself.
