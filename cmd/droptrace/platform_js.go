//go:build js

// The browser build: only the configurator runs there (configurator_js.go),
// so the parts that need the operating system are stand-ins that say so.

package main

import (
	"errors"
	"net"
	"time"
)

var errBrowser = errors.New("not available in the browser")

type Pinger struct{}

func isNoRawSocket(err error) bool                        { return false }
func NewPinger(iface string, want6 bool) (*Pinger, error) { return nil, errBrowser }
func (p *Pinger) Unprivileged() bool                      { return false }
func (p *Pinger) Has6() bool                              { return false }
func (p *Pinger) Close()                                  {}
func (p *Pinger) Probe(ip net.IP, ttl int, timeout time.Duration) (icmpReply, bool, error) {
	return icmpReply{}, false, errBrowser
}
func defaultGateway(iface string) net.IP                  { return nil }
func diskSpace(dir string) (free, total int64, err error) { return 0, 0, errBrowser }
