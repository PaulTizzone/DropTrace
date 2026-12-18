// SPDX-License-Identifier: GPL-3.0-or-later

// Package engine measures: pings and traceroutes to the targets, the router
// and the ISP's hops, DNS, TCP and public IP checks, adapters and Wi-Fi,
// sleep and the clock, speed tests and the baseline's measuring. It writes
// what it measures, and its dropout trigger, to the raw log, and concludes
// nothing: the analyser does, from the raw log. It writes the live status
// file and cleans up old logs.
package engine
