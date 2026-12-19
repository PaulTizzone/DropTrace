// SPDX-License-Identifier: GPL-3.0-or-later

//go:build js

// The browser build: only the configurator runs there (../configurator_js.go),
// so the parts that need the operating system are stand-ins that say so.

package netprobe

import (
	"net"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

type Pinger struct{}

func IsNoRawSocket(err error) bool                        { return false }
func NewPinger(iface string, want6 bool) (*Pinger, error) { return nil, platform.ErrBrowser }
func (p *Pinger) CanTrace() bool                          { return true }
func (p *Pinger) Has6() bool                              { return false }
func (p *Pinger) Close()                                  {}
func (p *Pinger) Probe(ip net.IP, ttl int, timeout time.Duration) (icmpReply, bool, error) {
	return icmpReply{}, false, platform.ErrBrowser
}
func (p *Pinger) ProbeDF(ip net.IP, size int, timeout time.Duration) (icmpReply, bool, error) {
	return icmpReply{}, false, platform.ErrBrowser
}
func DefaultGateway(iface string) net.IP { return nil }
