package assess

import "io/fs"

// ControlsInfo is the control catalogue as front ends show it (the UI's
// Settings > Control catalogue): categories in report order, the controls,
// and the weight of each severity.
type ControlsInfo struct {
	Categories []Category     `json:"categories"`
	Controls   []*Control     `json:"controls"`
	Weights    map[string]int `json:"weights"`
	Levels     map[int]string `json:"levels"`
}

// LoadControlsInfo reads assess/controls.yaml from fsys for display.
func LoadControlsInfo(fsys fs.FS) (*ControlsInfo, error) {
	c, err := LoadCatalogue(fsys)
	if err != nil {
		return nil, err
	}
	return &ControlsInfo{Categories: c.Categories, Controls: c.Controls, Weights: Weights, Levels: map[int]string{1: LevelTitles[1], 2: LevelTitles[2], 3: LevelTitles[3]}}, nil
}
