package config

import (
	"strings"
	"testing"
)

// The steps already taken are dates, listed oldest first; anything that
// isn't a date is refused, naming the setting (#94).
func TestServiceSteps(t *testing.T) {
	cfg, err := BuildConfig(map[string]string{"STEP_WIRED": "2026-12-11", "STEP_RESTARTED": " 2026-12-10 ", "STEPS_OTHER": " New power pack "}, false)
	if err != nil {
		t.Fatal(err)
	}
	s := cfg.Service
	if len(s.Steps) != 2 || s.Steps[0].Key != "STEP_RESTARTED" || s.Steps[0].Date != "2026-12-10" || s.Steps[1].Label != "Plugged a computer straight into the router" {
		t.Errorf("steps: %+v", s.Steps)
	}
	if s.StepsOther != "New power pack" || s.Empty() {
		t.Errorf("other: %q, empty %v", s.StepsOther, s.Empty())
	}
	for _, bad := range []string{"10/12/2026", "2026-13-01", "yes"} {
		if _, err := BuildConfig(map[string]string{"STEP_NBN_LIGHTS": bad}, false); err == nil || !strings.Contains(err.Error(), "STEP_NBN_LIGHTS") {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if cfg, _ := BuildConfig(nil, false); !cfg.Service.Empty() {
		t.Errorf("no report.conf: %+v", cfg.Service)
	}
}
