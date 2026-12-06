# GP Studio

GP Studio (Golden Path Studio), formerly SecureFlow. Tagline: "The golden path to secure delivery." The name lives in `internal/brand/brand.go`. Repository: `magnuscloud/assets-gp-studio` (Go module `github.com/magnuscloud/assets-gp-studio`); the owner prefixes all asset repositories with `assets-`.

Cross-platform CLI (plus optional local web UI) that generates secure CI/CD pipeline templates into an engineer's repo.

Read `SPEC.md` first. It holds the decisions, scope, architecture, security requirements, and build order.

## Working rules
- One engine (`engine/`); CLI and local UI are thin front ends. No generation logic elsewhere.
- Forms and wizard prompts are generated from each template's JSON Schema.
- Local UI binds to 127.0.0.1 only and requires a one-time token. Restrict writes to the chosen repo directory.
- No telemetry, no credentials, no client-specific data anywhere in templates or tests.
- Add golden-file tests for every template. Run tests before reporting a step done.
- Follow the build order in SPEC.md section 8. Show generated output after steps 1-2 before building the UI.
- Ask the owner before changing anything marked OPEN in SPEC.md.
- Git: commit and push directly to `main`. Do not create other branches.
