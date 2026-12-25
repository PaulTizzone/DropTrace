// SPDX-License-Identifier: GPL-3.0-or-later

package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/netprobe"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/web"
)

// Runner is one running monitor: what `run` and the service both start,
// with the web page when WEB_PORT is set.
type Runner struct {
	cfg     *config.Config
	Store   *logstore.Store `json:"-"`
	pinger  *netprobe.Pinger
	Mon     *engine.Monitor `json:"-"`
	live    *analyser.Live
	notify  *analyser.Notifier
	cancel  context.CancelFunc
	done    chan struct{}
	stopWeb func()
}

// RestartInApp restarts the monitor on the active profile, in user mode: the
// desktop app running it sets it.
var RestartInApp func() error

// switcher is how the monitor switches profiles by itself (#118): through
// the settings helper, which restarts the service, or in user mode directly.
func switcher(action, name string) (string, error) {
	if !platform.UserMode() {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		res, err := system.SubmitWebSave(ctx, system.WebSaveRequest{Kind: system.WebSaveAuto, Action: action, Name: name})
		switch {
		case err != nil:
			return "", err
		case !res.OK:
			return "", errors.New(res.Error)
		}
		return res.Warn, nil
	}
	var warn string
	var err error
	switch action {
	case engine.AutoUse:
		warn, err = system.AutoProfileUse(name)
	case engine.AutoNew:
		err = system.AutoProfileNew(name)
	case engine.AutoDrop:
		return "", system.AutoProfileDrop(name)
	}
	if err != nil {
		return "", err
	}
	go func() { // it stops this monitor first, which is still waiting for the answer
		if err := RestartInApp(); err != nil {
			platform.LogError("The monitor didn't start again after switching profiles: " + err.Error())
		}
	}()
	return warn, nil
}

func StartMonitor(cfg *config.Config) (*Runner, error) {
	system.RestrictLogUmask(cfg)
	// Before anything reads or writes the logs: what the last run held, or was
	// asked to merge, goes in them.
	var auto *engine.AutoSwitch
	if !platform.UserMode() || RestartInApp != nil {
		if auto = engine.PrepareAuto(cfg); auto != nil {
			auto.Do = switcher
		}
	}
	store, err := logstore.NewStore(cfg.LogDir)
	if err != nil {
		return nil, fmt.Errorf("can't use LOG_DIR %s: %v", cfg.LogDir, err)
	}
	want6 := cfg.IPv6 == "on" || (cfg.IPv6 == "auto" && netprobe.HasGlobalIPv6())
	pinger, err := netprobe.NewPinger(cfg.Interface, want6)
	if err != nil {
		store.Close()
		return nil, err
	}
	notify := analyser.NewNotifier(cfg)
	// Reports work out at most 2 days at a time here, whatever the
	// processor count: memory the recording might need (Docker's limit is
	// 256 MB) isn't spent on a report.
	analyser.BatchWorkers = 2
	// The analyser reads the log back to where the last run left off, then
	// follows it as the engine writes (dev-docs/design/architecture.md).
	live := analyser.StartLive(cfg, notify, analyser.LiveOut{Events: store.Events, System: store.System})
	mon := engine.NewMonitor(cfg, store, pinger)
	mon.Live, mon.Signal, mon.Auto = live, live.Signal, auto
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{cfg: cfg, Store: store, pinger: pinger, Mon: mon, live: live, notify: notify, cancel: cancel, done: make(chan struct{})}
	go func() { mon.Run(ctx); close(r.done) }()
	go mon.StatusLoop(ctx)
	// The service runs the speed tests the desktop app asks for (#36), and
	// logs the update checks it reports (#48).
	if dir := config.RequestsDir(); about.Service && dir != "" {
		go engine.WatchSpeedRequests(ctx, mon.Speed, dir, cfg.LogDir, mon)
	} else if about.Service && platform.Docker() {
		// Docker: Diagnostics changes from `docker exec … diagnostics` (#100).
		if err := os.Mkdir(config.DockerRequestsDir, 0o700); err == nil || os.IsExist(err) {
			go engine.WatchSpeedRequests(ctx, mon.Speed, config.DockerRequestsDir, cfg.LogDir, mon)
		}
	}
	engine.StartPlatformWatchers(ctx, mon, cfg)
	// A web page that can't start (say, the port is taken) is logged, but the
	// monitor keeps recording: the evidence matters more than the page.
	if stop, err := web.StartWebServer(cfg, r.Mon); err != nil {
		platform.LogWarn("the web page didn't start: " + err.Error())
		store.System(time.Now(), "WARNING the web page didn't start: "+err.Error())
	} else {
		r.stopWeb = stop
	}
	return r, nil
}

// Stop ends the monitor cleanly: the engine writes its STOP line, and the
// analyser reads it and closes what's still going.
func (r *Runner) Stop() {
	if r.stopWeb != nil {
		r.stopWeb()
	}
	r.Mon.Speed.Stop() // a test that's running is stopped, not recorded half-way
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
	r.live.Stop()
	r.Mon.WriteFinalStatus()
	r.notify.Close()
	r.pinger.Close()
	r.Store.Close()
}
