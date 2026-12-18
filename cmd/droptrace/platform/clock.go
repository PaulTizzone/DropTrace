// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// The clock check's wording on Windows (sys_windows.go), kept here so it's
// tested everywhere.

// W32TimeStopped is why the clock's state is unknown while Windows Time
// isn't running: on most desktops it starts only to sync, then stops.
const W32TimeStopped = "Windows Time only runs while it syncs"

// W32ConfirmNotSynced takes w32tm's answer (ok, why) and its answer the time
// before (prev), and says the clock isn't synchronised only when both did.
// Windows Time that has just started (to sync) says so until its first sync
// a few seconds later, and then often stops: a check at that moment would
// leave "not synchronised" standing until the next sync (#88).
func W32ConfirmNotSynced(prev, ok int, why string) (int, string) {
	if ok == 0 && prev != 0 {
		return -1, "Windows Time hadn't synchronised yet: checked again in 10 minutes"
	}
	return ok, why
}
