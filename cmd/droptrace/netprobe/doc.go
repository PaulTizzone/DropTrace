// SPDX-License-Identifier: GPL-3.0-or-later

// Package netprobe sends the probes: pings and traceroutes (raw ICMP
// sockets on Linux, with unprivileged ping sockets and their error queue as
// a fallback; the IP
// Helper API on Windows), the default gateway and its MAC address, and
// connections bound to one interface.
package netprobe
