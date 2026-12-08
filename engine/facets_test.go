package engine

import (
	"reflect"
	"testing"

	"github.com/magnuscloud/assets-gp-studio/templates"
)

// Every starter sample and sample existing pipeline has the labels its
// table row shows: CI system, app stack and target, and a cloud when it
// deploys.
func TestFacets(t *testing.T) {
	c, err := LoadCatalog(templates.FS)
	if err != nil {
		t.Fatal(err)
	}
	samples, err := c.Samples()
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, f Facets) {
		t.Helper()
		if f.CI == "" || f.Stack == "" || len(f.Targets) == 0 {
			t.Errorf("%s: missing labels: %+v", what, f)
		}
		if (f.Cloud == "") != (len(f.Targets) == 1 && f.Targets[0] == "None (CI only)") {
			t.Errorf("%s: cloud %q with targets %v", what, f.Cloud, f.Targets)
		}
	}
	for _, s := range samples {
		check("sample "+s.ID, s.Facets)
	}
	demos, err := c.Demos()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range demos {
		check("demo "+d.ID, d.Facets)
	}

	for _, tc := range []struct {
		ci, lang, cloud string
		targets         []string
		want            Facets
	}{
		{"jenkins", "java-maven", "aws", []string{"kubernetes", "ecs"}, Facets{CI: "Jenkins", Stack: "Java (Maven)", Cloud: "AWS", Targets: []string{"EKS", "ECS"}}},
		{"github-actions", "go", "gcp", []string{"kubernetes"}, Facets{CI: "GitHub Actions", Stack: "Go", Cloud: "GCP", Targets: []string{"GKE"}}},
		{"gitlab-ci", "node", "aws", []string{"none"}, Facets{CI: "GitLab CI", Stack: "Node.js (npm)", Targets: []string{"None (CI only)"}}},
	} {
		got, err := c.Facets(tc.ci, tc.lang, tc.cloud, tc.targets)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Facets(%s, %s, %s, %v) = %+v, %v; want %+v", tc.ci, tc.lang, tc.cloud, tc.targets, got, err, tc.want)
		}
	}
	if _, err := c.Facets("github-actions", "cobol", "", nil); err == nil {
		t.Error("an unknown language should fail")
	}
}
