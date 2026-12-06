package engine_test

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

type mxFile struct {
	Diagram struct {
		Model struct {
			Cells []mxCell `xml:"root>mxCell"`
		} `xml:"mxGraphModel"`
	} `xml:"diagram"`
}

type mxCell struct {
	ID     string `xml:"id,attr"`
	Value  string `xml:"value,attr"`
	Parent string `xml:"parent,attr"`
	Vertex string `xml:"vertex,attr"`
	Edge   string `xml:"edge,attr"`
	Source string `xml:"source,attr"`
	Target string `xml:"target,attr"`
	Style  string `xml:"style,attr"`
	RawGeo struct {
		X float64 `xml:"x,attr"`
		Y float64 `xml:"y,attr"`
		W float64 `xml:"width,attr"`
		H float64 `xml:"height,attr"`
	} `xml:"mxGeometry"`
}

// TestDrawioStructure checks every case's draw.io file: well-formed, every
// edge joins two existing boxes, every box lies inside its container, and no
// two boxes in the same container overlap.
func TestDrawioStructure(t *testing.T) {
	cases, err := os.ReadDir(casesDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, cs := range cases {
		if !cs.IsDir() {
			continue
		}
		t.Run(cs.Name(), func(t *testing.T) {
			cfg, err := os.ReadFile(filepath.Join(casesDir, cs.Name(), "config.yaml"))
			if err != nil {
				t.Fatal(err)
			}
			r := generate(t, string(cfg))
			var f mxFile
			if err := xml.Unmarshal([]byte(r.Pipeline.ArchitectureDrawio()), &f); err != nil {
				t.Fatalf("not valid XML: %v", err)
			}
			cells := map[string]*mxCell{}
			for i := range f.Diagram.Model.Cells {
				c := &f.Diagram.Model.Cells[i]
				if cells[c.ID] != nil {
					t.Errorf("duplicate cell id %q", c.ID)
				}
				cells[c.ID] = c
			}
			if cells["0"] == nil || cells["1"] == nil {
				t.Fatal("missing root cells 0 and 1")
			}
			boxes := 0
			for _, c := range cells {
				if c.ID == "0" {
					continue
				}
				if cells[c.Parent] == nil {
					t.Errorf("%s: parent %q does not exist", c.ID, c.Parent)
				}
				if c.Edge == "1" {
					for _, end := range []string{c.Source, c.Target} {
						if e := cells[end]; e == nil || e.Vertex != "1" {
							t.Errorf("edge %s (%q): end %q is not a box", c.ID, c.Value, end)
						}
					}
					continue
				}
				if c.Vertex != "1" {
					continue
				}
				boxes++
				g := c.RawGeo
				if g.W <= 0 || g.H <= 0 {
					t.Errorf("%s: no size", c.ID)
				}
				if p := cells[c.Parent]; c.Parent != "1" && p != nil {
					pg := p.RawGeo
					if g.X < 0 || g.Y < 0 || g.X+g.W > pg.W || g.Y+g.H > pg.H {
						t.Errorf("%s lies outside its container %s", c.ID, p.ID)
					}
				}
			}
			for _, a := range cells {
				for _, b := range cells {
					if a.ID >= b.ID || a.Vertex != "1" || b.Vertex != "1" || a.Parent != b.Parent {
						continue
					}
					ga, gb := a.RawGeo, b.RawGeo
					if ga.X < gb.X+gb.W && gb.X < ga.X+ga.W && ga.Y < gb.Y+gb.H && gb.Y < ga.Y+ga.H {
						t.Errorf("%s and %s overlap", a.ID, b.ID)
					}
				}
			}
			if boxes < 6 {
				t.Errorf("only %d boxes", boxes)
			}
		})
	}
}
