package analyser

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// SpeedFileData is speedtests.json.
type SpeedFileData struct {
	Format int                     `json:"format"` // config.StateFormat
	Tests  []*logstore.SpeedResult `json:"tests"`
}

// readSpeedFile reads speedtests.json. One in another format is refused; a
// damaged one counts as empty, so the next result replaces it.
func readSpeedFile(logDir string) ([]*logstore.SpeedResult, error) {
	p := filepath.Join(logDir, config.SpeedFile)
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var d SpeedFileData
	if json.Unmarshal(b, &d) != nil {
		return nil, nil
	}
	if err := config.StateFormatError(p, d.Format); err != nil {
		return nil, err
	}
	return d.Tests, nil
}

// LoadSpeedTests reads the saved results (the latest 200), oldest first.
func LoadSpeedTests(logDir string) []*logstore.SpeedResult {
	list, _ := readSpeedFile(logDir)
	return list
}

// AppendSpeedTest adds a result to speedtests.json. A file in another format
// is never written over.
func AppendSpeedTest(logDir string, r *logstore.SpeedResult) error {
	p := filepath.Join(logDir, config.SpeedFile)
	old, err := readSpeedFile(logDir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	list := append(old, r)
	if len(list) > 200 {
		list = list[len(list)-200:]
	}
	b, _ := json.MarshalIndent(SpeedFileData{Format: config.StateFormat, Tests: list}, "", " ")
	if err := os.WriteFile(p+".new", b, 0o640); err != nil {
		return err
	}
	return platform.ReplaceFile(p+".new", p)
}
