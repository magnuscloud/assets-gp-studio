package cli

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVersionCheck(t *testing.T) {
	var auth, agent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth, agent = r.Header.Get("Authorization"), r.Header.Get("User-Agent")
		w.Write([]byte(`{"tag_name":"v9.0.0","html_url":"https://example.com/r/v9.0.0"}`))
	}))
	defer srv.Close()
	old := releasesURL
	releasesURL = srv.URL
	defer func() { releasesURL = old }()
	t.Setenv("GH_TOKEN", "test-token")

	out, err := run(t, "", "version", "--check")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "A newer release is available: v9.0.0") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if auth != "Bearer test-token" || agent != "gpstudio" {
		t.Errorf("request headers: auth %q, agent %q", auth, agent)
	}
}

func TestVersionNoCheckSendsNothing(t *testing.T) {
	old := releasesURL
	releasesURL = "http://127.0.0.1:1/never"
	defer func() { releasesURL = old }()
	if out, err := run(t, "", "version"); err != nil || !strings.HasPrefix(out, "gpstudio ") {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"v1.2.0", "1.1.9", true}, {"v1.2.0", "1.2.0", false}, {"v1.2.0", "1.2.0-dev", true},
		{"v0.9.0", "1.0.0", false}, {"v1.10.0", "1.9.0", true},
	} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
