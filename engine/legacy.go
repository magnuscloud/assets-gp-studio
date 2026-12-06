package engine

import (
	"os"
	"path/filepath"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// LegacyNotes reports files in dir that an earlier version wrote under the
// tool's previous name (SecureFlow). New files use the current names, so
// these would otherwise be left behind: a second workflow that still runs,
// and an exceptions file the new pipeline no longer reads. Nothing is moved
// or deleted automatically; the user owns these files.
func LegacyNotes(dir string) []string {
	var notes []string
	isFile := func(rel string) bool {
		fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		return err == nil && fi.Mode().IsRegular()
	}
	isDir := func(rel string) bool {
		fi, err := os.Lstat(filepath.Join(dir, filepath.FromSlash(rel)))
		return err == nil && fi.IsDir()
	}
	if isDir(brand.LegacyDir) {
		n := brand.LegacyDir + "/ was created by " + brand.LegacyName + ", this tool's earlier name. New files go to " + brand.Dir + "/."
		if isFile(brand.LegacyDir + "/trivyignore.yaml") {
			n += " Move any exceptions from " + brand.LegacyDir + "/trivyignore.yaml to " + brand.Dir + "/trivyignore.yaml"
			if isFile(brand.Dir + "/trivyignore.yaml") {
				n += " (merge them: both files exist)"
			}
			n += ","
		}
		n += " then delete " + brand.LegacyDir + "/."
		notes = append(notes, n)
	}
	if wf := ".github/workflows/" + brand.LegacyCommand + "-ci.yml"; isFile(wf) {
		notes = append(notes, wf+" is the old pipeline: delete it, or both pipelines will run. "+
			"Also rename the CI variables and secrets "+brand.LegacyVarPrefix+"_* to "+brand.VarPrefix+"_*.")
	}
	if isFile(legacyConfigFileName) {
		notes = append(notes, legacyConfigFileName+" holds settings saved under the earlier name. They were read; saving writes "+ConfigFileName+", and the old file can then be deleted.")
	}
	return notes
}
