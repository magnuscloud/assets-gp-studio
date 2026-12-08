// Package templates embeds the versioned template set into the binary.
// Templates are plain files so non-Go developers can review and edit them.
package templates

import "embed"

//go:embed catalog.yaml tools.yaml verification.yaml schema common ci lang cloud registry deploy samples assess all:demos
var FS embed.FS
