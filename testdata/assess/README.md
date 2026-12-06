# Assess fixtures

Each folder holds `repo/`, a small fake repository with pipelines GP Studio did
not generate, and `expect.yaml`, the level and the control results the test
(`engine/assess/assess_test.go`) checks. Names, accounts and SHAs are fake.
GitHub does not run these workflows: it only reads `.github/workflows` at the
root of this repository. `gitlab-team`, `azure-team` and `jenkins-team` hold
hand-written GitLab, Azure Pipelines and Jenkins pipelines.
