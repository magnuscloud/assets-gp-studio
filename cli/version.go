package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/magnuscloud/assets-gp-studio/internal/brand"
)

// releasesURL is the GitHub API address of the latest release; tests point
// it at a local server.
var releasesURL = "https://api.github.com/repos/" + brand.Repository + "/releases/latest"

func newVersion() *cobra.Command {
	var check bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version; --check looks for a newer release",
		Long: "Print the version of " + brand.Name + ".\n" +
			"With --check, ask GitHub for the latest release of " + brand.Repository + " and say whether it is newer.\n" +
			"That is the only time " + brand.Name + " contacts anything: it sends no data about you or your projects,\n" +
			"downloads nothing and never checks by itself. A private repository needs a token in GH_TOKEN or GITHUB_TOKEN.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s\n", brand.Command, brand.Version)
			if !check {
				return nil
			}
			tag, url, err := latestRelease()
			if err != nil {
				return fmt.Errorf("update check: %w", err)
			}
			if newer(tag, brand.Version) {
				fmt.Fprintf(out, "A newer release is available: %s\n%s\n", tag, url)
			} else {
				fmt.Fprintf(out, "Up to date (latest release %s).\n", tag)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "look for a newer release on GitHub")
	return cmd
}

func latestRelease() (tag, url string, err error) {
	req, err := http.NewRequest(http.MethodGet, releasesURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", brand.Command) // no version, no host details
	for _, v := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if t := os.Getenv(v); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
			break
		}
	}
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return "", "", fmt.Errorf("no release found (a private repository needs GH_TOKEN or GITHUB_TOKEN)")
	case resp.StatusCode != http.StatusOK:
		return "", "", fmt.Errorf("GitHub answered %s", resp.Status)
	}
	var rel struct {
		Tag string `json:"tag_name"`
		URL string `json:"html_url"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return "", "", err
	}
	if rel.Tag == "" {
		return "", "", fmt.Errorf("the latest release has no tag")
	}
	return rel.Tag, rel.URL, nil
}

// newer reports whether release tag a (v1.2.3) is newer than version b. A
// development build (b has a suffix such as -dev) counts as older than its
// release.
func newer(a, b string) bool {
	pa, sa := semver(a)
	pb, sb := semver(b)
	for i := range 3 {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return sa == "" && sb != ""
}

func semver(v string) ([3]int, string) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	core, suffix, _ := strings.Cut(v, "-")
	var n [3]int
	for i, part := range strings.SplitN(core, ".", 3) {
		n[i], _ = strconv.Atoi(part)
	}
	return n, suffix
}
