// Package brand holds the product name in one place so the tool can be renamed
// by editing this file only (SPEC section 1 and the 2026-12-06 decisions).
package brand

const (
	// Name is the display name.
	Name = "GP Studio"
	// Tagline goes with the name wherever it is shown: it also explains "GP".
	Tagline = "The golden path to secure delivery."
	// ID is the name as one word, for HTTP headers and other identifiers.
	ID = "GPStudio"
	// Command is the binary and command name.
	Command = "gpstudio"
	// Dir is the per-repo folder for policy, lock and exceptions files.
	Dir = ".gpstudio"
	// VarPrefix prefixes CI variables the generated pipelines read.
	VarPrefix = "GPSTUDIO"
	// OutputDir is where generated files go unless --dir says otherwise,
	// relative to the folder the tool is run from.
	OutputDir = "output"
	// DefaultPort is where the local UI listens unless --port says otherwise,
	// so the address stays the same between runs.
	DefaultPort = 8000
	// Repository is where releases are published (GitHub Releases), for
	// `version --check` (owner decision 2026-12-06).
	Repository = "magnuscloud/assets-gp-studio"
)

// Earlier names, read (never written) so projects made before a rename keep
// opening: the settings file <LegacyCommand>.yaml, its -defaults file and
// the <LegacyDir>/lock file.
const (
	LegacyName      = "SecureFlow"
	LegacyCommand   = "secureflow"
	LegacyDir       = ".secureflow"
	LegacyVarPrefix = "SECUREFLOW"
)

// Version is the binary version, set at release time with -ldflags.
var Version = "0.1.0-dev"
