package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// A step can't be dated after today, but only a change is checked: reading
// the settings never refuses one, so a wrong clock at start-up can't stop
// the monitor (#94).
func TestStepsAfterToday(t *testing.T) {
	now := time.Date(2026, 12, 13, 23, 59, 0, 0, time.Local)
	got := StepsAfterToday(map[string]string{"STEP_WIRED": "2026-12-14", "STEP_RESTARTED": "2026-12-13", "STEP_NBN_LIGHTS": "bad", "STEPS_OTHER": "2099-01-01"}, now)
	if len(got) != 1 || !strings.Contains(got["STEP_WIRED"], "after today (2026-12-13") {
		t.Errorf("got %v", got)
	}
	if _, err := BuildConfig(map[string]string{"STEP_WIRED": "2099-01-01"}, false); err != nil {
		t.Errorf("reading refused a future step: %v", err)
	}

	path := filepath.Join(t.TempDir(), FileCore)
	if err := SaveConfigSet(path, nil, true); err != nil {
		t.Fatal(err)
	}
	err := ApplySettings(path, map[string]string{"STEP_WIRED": "2099-01-01", "KEEP_DAYS": "30"})
	if !IsInvalidSettings(err) || ErrorsByKey(err)["STEP_WIRED"] == "" {
		t.Fatalf("a future step was saved: %v", err)
	}
	if err := ApplySettings(path, map[string]string{"STEP_WIRED": "2026-12-01"}); err != nil {
		t.Fatal(err)
	}
	// A future date already in the file (a hand edit) doesn't block saving
	// something else.
	rep := filepath.Join(filepath.Dir(path), FileReport)
	b, _ := os.ReadFile(rep)
	if err := os.WriteFile(rep, []byte(strings.Replace(string(b), `STEP_WIRED="2026-12-01"`, `STEP_WIRED="2099-01-01"`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ApplySettings(path, map[string]string{"KEEP_DAYS": "30"}); err != nil {
		t.Errorf("an unrelated save was refused: %v", err)
	}

	s, _ := ConfLoad(ModePrograms, nil)
	if e := s.Check(MergeValues(s.Payload().Values, map[string]string{"STEP_DEVICES_OFF": "2099-01-01"})); e["STEP_DEVICES_OFF"] == "" {
		t.Errorf("the Configurator passed a future step: %v", e)
	}
}
