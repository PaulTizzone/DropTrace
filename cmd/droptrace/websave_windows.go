// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
)

// The web page's settings helper on Windows (#80): the droptrace-settings
// service, which the main service starts after leaving a request. Windows
// runs it as LocalSystem with a write-restricted token and no privileges but
// passing through folders, so it can write only DropTrace's own folders. It
// saves what's waiting, looks once more, and stops.

var (
	helperMainCallback = syscall.NewCallback(helperMain)
	helperCtlCallback  = syscall.NewCallback(helperCtl)
	helperState        struct {
		handle  uintptr
		cfgPath string
	}
)

// cmdSettingsService is what the Service Control Manager runs for
// droptrace-settings.
func cmdSettingsService(cfgPath string, _ []string) int {
	helperState.cfgPath = cfgPath
	table := []serviceTableEntry{{platform.U16(platform.SettingsSvcName), helperMainCallback}, {nil, 0}}
	if r, _, err := platform.ProcStartServiceCtrlDispatcherW.Call(uintptr(unsafe.Pointer(&table[0]))); r == 0 {
		fmt.Fprintf(os.Stderr, "%s: settings-service is for Windows to run, as the droptrace-settings service (%v)\n", about.Name, err)
		return 1
	}
	return 0
}

func helperStatus(state uint32) {
	st := platform.ServiceStatus{ServiceType: 0x10, CurrentState: state}
	if state == platform.SvcStartPending {
		st.CheckPoint, st.WaitHint = 1, 10000
	}
	platform.ProcSetServiceStatus.Call(helperState.handle, uintptr(unsafe.Pointer(&st)))
}

func helperMain(argc uint32, argv uintptr) uintptr {
	h, _, _ := platform.ProcRegisterServiceCtrlHandlerExW.Call(uintptr(unsafe.Pointer(platform.U16(platform.SettingsSvcName))), helperCtlCallback, 0)
	if h == 0 {
		return 0
	}
	helperState.handle = h
	helperStatus(platform.SvcRunning)
	// Until two looks a second apart find nothing: a request left while
	// this was stopping is taken by the next start (the service asks again
	// every two seconds while it waits).
	for quiet := 0; quiet < 2; {
		if processWebSaves(helperState.cfgPath) {
			quiet = 0
		} else {
			quiet++
		}
		time.Sleep(time.Second)
	}
	helperStatus(platform.SvcStopped)
	return 0
}

func helperCtl(ctl, evType, evData, ctx uintptr) uintptr { return 0 } // it stops by itself within seconds
