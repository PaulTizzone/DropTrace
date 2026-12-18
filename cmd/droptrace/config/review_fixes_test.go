// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"testing"
)

func TestSaveRejectsBadKeyNames(t *testing.T) {
	for _, k := range []string{"FOO\nLOG_DIR", "A=B", "A B", "", "_X", "1X"} {
		if validKeyName(k) {
			t.Errorf("validKeyName(%q) = true", k)
		}
	}
	for _, k := range []string{"TARGETS", "EVENT_MY_RULE_2", "dt_x"} {
		if !validKeyName(k) {
			t.Errorf("validKeyName(%q) = false", k)
		}
	}
	if err := SaveConfigSet(t.TempDir()+"/droptrace.conf", map[string]string{"X\nLOG_DIR": "/tmp"}, false); err == nil {
		t.Error("a key with a newline was saved")
	}
}

func TestNaNAndInfinityAreRefused(t *testing.T) {
	for k, v := range map[string]string{"PING_EVERY": "NaN", "PING_TIMEOUT": "Inf", "LATENCY_HIGH": "nan", "MAX_LOG_SIZE": "Inf", "DISK_MIN_FREE": "NaN%", "KEEP_DAYS": "NaN"} {
		if _, err := BuildConfig(map[string]string{k: v}, false); err == nil {
			t.Errorf("%s=%q was accepted", k, v)
		}
	}
	if _, err := parseRule("EVENT_X", "medium | internet | latency over NaNms for 1m"); err == nil {
		t.Error("a rule with a NaN limit was accepted")
	}
}
