// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"reflect"
	"testing"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
)

// Settings an edition can't use are noted by `check` when they've been
// changed from their defaults, and kept (#31, step 7).
func TestUnusedSettings(t *testing.T) {
	if about.HasGUI {
		t.Skip("the desktop app's build uses UPDATE_CHECK")
	}
	vals := map[string]string{
		"UPDATE_CHECK": "on", "NOTIFY_SEVERITY": "medium", // changed / left at its default
		"TRACE_EVERY": "600", "HOP_COUNT": "AUTO", "WEB_FIREWALL": "on",
		"EVENT_WRONG_NETWORK": "low | router | not this profile's network",
	}
	unused := func() []string {
		t.Helper()
		c, err := BuildConfig(vals, false)
		if err != nil {
			t.Fatal(err)
		}
		return c.Unused()
	}
	t.Setenv("DT_USER_MODE", "")
	os.Unsetenv("DT_USER_MODE")
	if got, want := unused(), []string{"UPDATE_CHECK"}; !reflect.DeepEqual(got, want) {
		t.Errorf("installed: %v, want %v", got, want)
	}

	// With the web page on, the service checks for its banner (#81).
	vals["WEB_PORT"] = "8443"
	if got := unused(); len(got) != 0 {
		t.Errorf("installed, with the web page: %v, want none", got)
	}
	delete(vals, "WEB_PORT")

	t.Setenv("DT_USER_MODE", "1")
	if got, want := unused(), []string{"WEB_FIREWALL", "UPDATE_CHECK"}; !reflect.DeepEqual(got, want) { // user mode traces through ping sockets (#110)
		t.Errorf("user mode: %v, want %v", got, want)
	}

	dockerEnv(t)
	if got, want := unused(), []string{"WEB_FIREWALL", "UPDATE_CHECK", "EVENT_WRONG_NETWORK"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Docker: %v, want %v", got, want)
	}
	for k, why := range UnusedKeys() {
		if !IsKnownKey(k) || why == "" {
			t.Errorf("UnusedKeys: %s (%q) isn't a setting with a reason", k, why)
		}
	}
}

// A save keeps the settings this edition doesn't use.
func TestSaveKeepsUnusedSettings(t *testing.T) {
	profileEnv(t)
	path := ProfileConfigPath(DefaultProfile)
	if err := SaveConfigSet(path, map[string]string{"TRACE_EVERY": "600", "UPDATE_CHECK": "on"}, true); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfigSet(path, map[string]string{"KEEP_DAYS": "30"}, false); err != nil {
		t.Fatal(err)
	}
	vals, _, _ := FileValues(path)
	if vals["TRACE_EVERY"] != "600" || vals["UPDATE_CHECK"] != "on" || vals["KEEP_DAYS"] != "30" {
		t.Errorf("after a save: TRACE_EVERY=%q UPDATE_CHECK=%q KEEP_DAYS=%q", vals["TRACE_EVERY"], vals["UPDATE_CHECK"], vals["KEEP_DAYS"])
	}
}
