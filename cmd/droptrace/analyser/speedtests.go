package analyser

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// SpeedFileData is speedtests.json. ALPHA-v0.1.0 wrote the list on its own
// (format 0); it's read either way.
type SpeedFileData struct {
	Format int                     `json:"format"`
	Tests  []*logstore.SpeedResult `json:"tests"`
}

// LoadSpeedTests reads the saved results (the latest 200), oldest first.
func LoadSpeedTests(logDir string) []*logstore.SpeedResult {
	b, err := os.ReadFile(filepath.Join(logDir, config.SpeedFile))
	if err != nil {
		return nil
	}
	if t := bytes.TrimSpace(b); len(t) > 0 && t[0] == '[' {
		var out []*logstore.SpeedResult
		json.Unmarshal(b, &out)
		return out
	}
	var d SpeedFileData
	json.Unmarshal(b, &d)
	return d.Tests
}

func AppendSpeedTest(logDir string, r *logstore.SpeedResult) error {
	p := filepath.Join(logDir, config.SpeedFile)
	if b, err := os.ReadFile(p); err == nil {
		var d SpeedFileData
		if json.Unmarshal(b, &d) == nil {
			if err := config.StateTooNew(p, d.Format); err != nil {
				return err
			}
		}
	}
	list := append(LoadSpeedTests(logDir), r)
	if len(list) > 200 {
		list = list[len(list)-200:]
	}
	b, _ := json.MarshalIndent(SpeedFileData{Format: config.StateFormat, Tests: list}, "", " ")
	if err := os.WriteFile(p+".new", b, 0o640); err != nil {
		return err
	}
	return platform.ReplaceFile(p+".new", p)
}
