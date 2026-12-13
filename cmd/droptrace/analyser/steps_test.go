package analyser

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
)

// The steps already taken are in summary.txt, and the Viewer reads them back
// from an evidence ZIP's copy (#94).
func TestStepsInSummary(t *testing.T) {
	svc := config.ServiceDetails{ISP: "Example ISP",
		Steps: []config.ServiceStep{
			{Key: "STEP_RESTARTED", Label: "Restarted the modem and router", Date: "2026-12-10"},
			{Key: "STEP_NBN_LIGHTS", Label: "Checked the NBN connection box's lights", Date: "2026-12-11"}},
		StepsOther: "New power pack: no change"}
	text := SummaryText(&Report{Service: svc, Host: "pc"})
	for _, want := range []string{"Steps already taken:\n  2026-12-10  Restarted the modem and router\n  2026-12-11  Checked the NBN connection box's lights\n  Also: New power pack: no change\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("summary.txt lacks %q:\n%s", want, text)
		}
	}
	p := filepath.Join(t.TempDir(), "summary.txt")
	os.WriteFile(p, []byte(strings.ReplaceAll(text, "\n", "\r\n")), 0o600)
	_, got := readSummaryText(p)
	if !reflect.DeepEqual(got, svc) {
		t.Errorf("read back:\n got %+v\nwant %+v", got, svc)
	}
}
