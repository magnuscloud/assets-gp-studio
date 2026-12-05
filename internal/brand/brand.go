// Package brand holds the product name in one place so the tool can be renamed
// by editing this file only (SPEC section 1: name is still OPEN).
package brand

const (
	// Name is the display name.
	Name = "SecureFlow"
	// Command is the binary and command name.
	Command = "secureflow"
	// Dir is the per-repo folder for policy, lock and exceptions files.
	Dir = ".secureflow"
	// VarPrefix prefixes CI variables the generated pipelines read.
	VarPrefix = "SECUREFLOW"
	// OutputDir is where generated files go unless --dir says otherwise,
	// relative to the folder the tool is run from.
	OutputDir = "output"
	// DefaultPort is where the local UI listens unless --port says otherwise,
	// so the address stays the same between runs.
	DefaultPort = 8000
)

// Version is the binary version, set at release time with -ldflags.
var Version = "0.1.0-dev"
