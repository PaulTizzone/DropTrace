// SPDX-License-Identifier: GPL-3.0-or-later

package analyser

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
)

// The TLS checks and the path MTU test (#105).

// MTULive is the latest path MTU test, for the status.
type MTULive struct {
	netprobe.MTUResult
	At int64 `json:"at"`
}

// tls is a set of TLS checks. "Any check fails" watches each one; a TLS
// outage is connections opening but no handshake completing, which tells it
// apart from a TCP outage (no connection at all). A set where no connection
// opened says nothing about the handshakes, so it neither starts nor ends one.
func (a *Analyser) tls(t time.Time, cs []logstore.TLSCheck) {
	a.tlsNow = append([]logstore.TLSCheck(nil), cs...)
	var failed []string
	anyOK, anyConn := false, false
	for _, c := range cs {
		anyOK = anyOK || c.OK
		anyConn = anyConn || c.Connected
		switch {
		case !c.Connected:
			failed = append(failed, c.Label+" (no connection: "+c.Err+")")
		case !c.OK:
			failed = append(failed, c.Label+" (handshake: "+c.Err+")")
		}
	}
	text := "TLS checks working again"
	if len(failed) > 0 {
		text = fmt.Sprintf("%d of %d TLS checks failed: %s", len(failed), len(cs), strings.Join(failed, ", "))
	}
	a.Eng.Signal(t, config.WatchTLS, config.CondAnyFails, len(failed) > 0, false, text)
	if anyConn {
		// As with TCP (#98), working again counts from when the first
		// handshake completed: the line has the time its checks started.
		at := t
		if anyOK {
			first := -1.0
			for _, c := range cs {
				if c.OK && (first < 0 || c.ConnectMs+c.Ms < first) {
					first = c.ConnectMs + c.Ms
				}
			}
			at = t.Add(time.Duration(first * float64(time.Millisecond))).Truncate(time.Second)
		}
		a.trackOutage(at, &a.tlsOut, !anyOK, a.inetUp(), "tls", "TLS FAILING", "TLS handshakes failing",
			"connections opened, but no TLS handshake completed",
			"Pings kept working and connections opened, but no TLS handshake completed.")
	}
}

// mtu is a path MTU test: a change in the largest size that got through is
// an event. The last size carries on from one run of the monitor to the next.
func (a *Analyser) mtu(t time.Time, r netprobe.MTUResult) {
	a.mtuNow = &MTULive{MTUResult: r, At: t.Unix()}
	if r.Largest == 0 {
		return
	}
	if a.mtuLast != 0 && r.Largest != a.mtuLast {
		d := fmt.Sprintf("from %d to %d bytes (to %s)", a.mtuLast, r.Largest, r.Dst)
		a.linef(t, "PATH MTU CHANGED %s", d)
		a.Eng.Signal(t, config.WatchMTU, config.CondChanges, false, true, d)
		a.event(t, logstore.Rec{Type: "mtu", Title: "Path MTU changed", Detail: d, Verdict: mtuVerdict(r)})
	}
	a.mtuLast = r.Largest
}

// mtuVerdict says what the test measured, in a sentence.
func mtuVerdict(r netprobe.MTUResult) string {
	s := "The largest ping that got through to " + r.Dst + " with don't-fragment set was " + strconv.Itoa(r.Largest) + " bytes"
	switch {
	case r.Next == 0:
		return s + ", the most tested."
	case r.By == netprobe.MTUHere:
		return s + "; " + strconv.Itoa(r.Next) + " bytes was too big for this computer's own adapter."
	case r.By != "":
		s += "; " + r.By + " refused " + strconv.Itoa(r.Next) + " bytes"
		if r.NextHop > 0 {
			s += ", giving its next hop's MTU as " + strconv.Itoa(r.NextHop)
		}
		return s + "."
	}
	return s + "; " + strconv.Itoa(r.Next) + " bytes got no reply."
}
