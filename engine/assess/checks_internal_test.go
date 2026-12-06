package assess

import "testing"

// The final stage must not run as root; distroless :nonroot images and AWS
// Lambda base images (Lambda picks the user) pass without a USER line.
func TestCheckNonRoot(t *testing.T) {
	for _, c := range []struct {
		image, user string
		want        string
	}{
		{"node:24", "", Fail},
		{"node:24", "root", Fail},
		{"node:24", "1000", Pass},
		{"gcr.io/distroless/nodejs24-debian13:nonroot@sha256:1", "", Pass},
		{"public.ecr.aws/lambda/python:3.13@sha256:1", "", Pass},
		{"public.ecr.aws/lambda/python:3.13@sha256:1", "root", Fail},
	} {
		o := &Observed{Repo: Repo{Dockerfiles: []Dockerfile{{Path: "Dockerfile", Final: 3, User: c.user, From: []FromLine{{Image: c.image, Line: 3}}}}}}
		if got := checkNonRoot(newAnalysis(o, "high")).result; got != c.want {
			t.Errorf("%s with USER %q: %v, want %v", c.image, c.user, got, c.want)
		}
	}
}
