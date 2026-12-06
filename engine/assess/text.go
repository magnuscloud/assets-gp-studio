package assess

import (
	"fmt"
	"io"
	"sort"
	"strings"
)

// resultOrder sorts findings for reading: gaps first, worst first.
var resultOrder = map[string]int{Fail: 0, Partial: 1, Unknown: 2, Accepted: 3, Equivalent: 4, Pass: 5, NA: 6}

// Sorted returns the findings ordered by result, then severity, then id.
func (r *Report) Sorted() []*Finding {
	out := append([]*Finding(nil), r.Findings...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if resultOrder[a.Result] != resultOrder[b.Result] {
			return resultOrder[a.Result] < resultOrder[b.Result]
		}
		if Weights[a.Severity] != Weights[b.Severity] {
			return Weights[a.Severity] > Weights[b.Severity]
		}
		return a.ID < b.ID
	})
	return out
}

// Count returns the number of findings with result.
func (r *Report) Count(result string) int {
	n := 0
	for _, f := range r.Findings {
		if f.Result == result {
			n++
		}
	}
	return n
}

// WriteText writes the report for a terminal. With all, passing and n/a
// controls are listed too.
func (r *Report) WriteText(w io.Writer, brandName string, all bool) {
	var plats []string
	for _, p := range r.Platforms {
		plats = append(plats, fmt.Sprintf("%s (%d %s)", p.Title, p.Files, plural(p.Files, "pipeline")))
	}
	fmt.Fprintf(w, "%s assess  %s\n", brandName, r.Repo)
	fmt.Fprintf(w, "Platforms: %s   Profile: %s\n\n", strings.Join(plats, ", "), r.Profile)

	next := ""
	if r.Level < 3 && len(r.Blocked) > 0 {
		next = fmt.Sprintf(" (Level %d blocked by %d %s)", r.Level+1, len(r.Blocked), plural(len(r.Blocked), "control"))
	}
	fmt.Fprintf(w, "Level %d %s%s   Score %d/100   Coverage %d%%\n", r.Level, r.LevelTitle, next, r.Score, r.Coverage)
	if len(r.Confirm) > 0 {
		fmt.Fprintf(w, "Confirm by hand to hold this level: %s\n", strings.Join(r.Confirm, ", "))
	}
	fmt.Fprintln(w)

	fmt.Fprintf(w, "  %-20s %5s  %4s  %7s  %4s  %7s\n", "Category", "Score", "Pass", "Partial", "Fail", "Unknown")
	for _, c := range r.Categories {
		score := "  -"
		if c.Score >= 0 {
			score = fmt.Sprint(c.Score)
		}
		fmt.Fprintf(w, "  %-20s %5s  %4d  %7d  %4d  %7d\n", c.Title, score, c.Pass, c.Partial, c.Fail, c.Unknown)
	}
	fmt.Fprintln(w)

	shown := 0
	for _, f := range r.Sorted() {
		if !all && (f.Result == Pass || f.Result == Equivalent || f.Result == NA) {
			continue
		}
		shown++
		label := strings.ToUpper(f.Result)
		if f.Result == Unknown && f.Settings {
			label = "CONFIRM"
		}
		fmt.Fprintf(w, "%-10s %-8s %s  %s\n", label, f.Severity, f.ID, f.Title)
		if f.Message != "" {
			fmt.Fprintf(w, "           %s\n", f.Message)
		}
		for i, e := range f.Evidence {
			if i == 5 {
				fmt.Fprintf(w, "           ... %d more\n", len(f.Evidence)-5)
				break
			}
			fmt.Fprintf(w, "           %s\n", strings.TrimSpace(where(e.Pos)+e.Text))
		}
		switch {
		case f.Result == Accepted:
			fmt.Fprintf(w, "           accepted until %s: %s\n", f.Exception.Expires, f.Exception.Reason)
		case f.Expired:
			fmt.Fprintf(w, "           exception expired %s\n", f.Exception.Expires)
		}
		if f.Result == Fail || f.Result == Partial || (f.Result == Unknown && !f.Settings) {
			fmt.Fprintf(w, "           golden path: %s\n", f.Golden)
		}
		fmt.Fprintln(w)
	}
	if shown == 0 {
		fmt.Fprintln(w, "No gaps found.")
		fmt.Fprintln(w)
	}
	if len(r.Unresolved)+len(r.Opaque) > 0 {
		fmt.Fprintln(w, "Not analysed (controls that depend on them may be unknown):")
		for _, x := range append(append([]Ref(nil), r.Unresolved...), r.Opaque...) {
			fmt.Fprintf(w, "  %s%s: %s\n", where(x.Pos), x.Ref, x.Why)
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintf(w, "%d pass, %d equivalent, %d partial, %d fail, %d unknown, %d accepted, %d n/a.\n",
		r.Count(Pass), r.Count(Equivalent), r.Count(Partial), r.Count(Fail), r.Count(Unknown), r.Count(Accepted), r.Count(NA))
	fmt.Fprintln(w, "Read from files only; nothing was run or sent anywhere. The report names files and lines of this repository: share it accordingly.")
}

func where(p Pos) string {
	switch {
	case p.File == "":
		return ""
	case p.Line > 0:
		return fmt.Sprintf("%s:%d  ", p.File, p.Line)
	}
	return p.File + "  "
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
