// SPDX-License-Identifier: GPL-3.0-or-later

package engine

import (
	"context"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// mtuLoop runs the path MTU test (#105) to the first target: shortly after
// the start, then every MTU_EVERY. A test that falls in a dropout is put off
// until the connection is back (with the internet down, no size would get
// through, which says nothing about the path).
func (m *Monitor) mtuLoop(ctx context.Context) {
	every(ctx, 20*time.Second, m.Cfg.MTUEvery, func() {
		for {
			m.Mu.RLock()
			down := m.Inet.Down() || m.Inet.Missed() > 0
			m.Mu.RUnlock()
			if !down {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
		t0 := time.Now()
		r := m.Pinger.PathMTU(m.Cfg.Targets[0].IP, m.Cfg.PingTimeout)
		m.Store.Raw(t0, logstore.MTULine(r))
	})
}
