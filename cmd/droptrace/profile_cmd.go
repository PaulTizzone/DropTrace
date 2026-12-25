// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/engine"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// `droptrace profile ...`: list, make, switch, rename and delete profiles
// (see config/profile.go). The desktop apps run the same commands through their
// admin prompt, so there's one way of doing each.

const profileUsage = `usage: droptrace profile [list]
       droptrace profile new NAME [--blank | --copy-from PROFILE]
       droptrace profile use NAME
       droptrace profile rename OLD NEW
       droptrace profile delete NAME... [--logs [--yes]]
       droptrace profile auto [on | off]
       droptrace profile merge NAME
       droptrace profile network [list | add | forget] [NAME]

Names use letters, numbers, - and _ only. "default" always exists.
A new profile copies the active one's settings unless --blank or --copy-from.
Each profile remembers the networks it's used on (by the router's MAC
address) and warns when it's on another one: "network add" remembers the
network the service sees now, "network forget" clears them (the next one is
learned). NAME is the active profile unless given.
"auto on" switches to the profile that knows the network when it changes, and
makes one for a network none knows. While that new one is being monitored,
"merge" adds it to the profile NAME, and "rename" keeps it under a name.
`

func cmdProfile(cfgPath string, opts []string) int {
	sub := "list"
	if len(opts) > 0 {
		sub, opts = opts[0], opts[1:]
	}
	if config.CfgExplicit && sub != "list" {
		fmt.Fprintf(os.Stderr, "%s: profiles aren't used with --config\n", about.Name)
		return 1
	}
	readOnly := sub == "list" || (sub == "auto" && len(opts) == 0) || sub == "help" || (sub == "network" && (len(opts) == 0 || opts[0] == "list"))
	if !readOnly && platform.Docker() {
		fmt.Fprintln(os.Stderr, about.Name+": "+config.ErrDockerProfiles.Error())
		return 1
	}
	if !readOnly && !system.ProfileAdmin() {
		fmt.Fprintf(os.Stderr, "%s: changing profiles needs administrator rights. %s\n", about.Name, system.AdminHint())
		return 1
	}
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, about.Name+": "+err.Error())
		return 1
	}
	switch sub {
	case "list", "ls":
		if config.CfgExplicit {
			fmt.Println("Profiles aren't used: the settings come from", cfgPath)
			return 0
		}
		active := config.ActiveProfile()
		for _, p := range config.ListProfiles() {
			mark, logs := " ", config.ProfileLogDir(p)
			if p == active {
				mark = "*"
			}
			if cfg, _, _ := config.LoadConfig(config.ProfileConfigPath(p)); cfg != nil {
				logs = cfg.LogDir
			}
			if config.IsAutomatic(p) {
				logs += "  (automatic)"
			}
			fmt.Printf("%s %-*s  %s\n", mark, config.MaxProfileName, p, logs)
		}
		fmt.Println("\n* = active (the one being monitored)")
		printAuto(active)
		return 0
	case "auto":
		return profileAuto(opts)
	case "merge":
		if len(opts) != 1 {
			fmt.Fprint(os.Stderr, profileUsage)
			return 1
		}
		from, to, restarted, err := engine.MergeInto(opts[0])
		if err != nil {
			return fail(err)
		}
		if restarted {
			fmt.Printf("Now monitoring %s: the service restarted, and adds %s's logs to %s's as it starts (its system log says when it's done).\n", to, from, to)
		} else {
			fmt.Printf("%s's logs are added to %s's when the service next starts.\n", from, to)
		}
		return 0
	case "new", "add", "create":
		var name, from string
		blank := false
		for i := 0; i < len(opts); i++ {
			switch o := opts[i]; {
			case o == "--blank":
				blank = true
			case o == "--copy-from" && i+1 < len(opts):
				from = opts[i+1]
				i++
			case strings.HasPrefix(o, "--copy-from="):
				from = strings.TrimPrefix(o, "--copy-from=")
			case name == "" && !strings.HasPrefix(o, "--"):
				name = o
			default:
				fmt.Fprint(os.Stderr, profileUsage)
				return 1
			}
		}
		if !blank && from == "" {
			from = config.ActiveProfile()
		}
		if blank {
			from = ""
		}
		if _, err := system.ProfileNew(name, from); err != nil {
			return fail(err)
		}
		how := "with the standard settings"
		if from != "" {
			how = "with " + from + "'s settings"
		}
		fmt.Printf("Made the profile %s %s. Start monitoring it with: %s profile use %s\n", name, how, about.Name, name)
		return 0
	case "use", "switch", "select":
		if len(opts) != 1 {
			fmt.Fprint(os.Stderr, profileUsage)
			return 1
		}
		name, restarted, err := system.ProfileUse(opts[0])
		if err != nil {
			return fail(err)
		}
		fmt.Printf("Now monitoring %s.", name)
		if restarted {
			fmt.Print(" The service restarted.")
		}
		fmt.Println()
		return 0
	case "rename", "mv":
		if len(opts) != 2 {
			fmt.Fprint(os.Stderr, profileUsage)
			return 1
		}
		if err := system.ProfileRename(opts[0], opts[1]); err != nil {
			return fail(err)
		}
		fmt.Printf("Renamed %s to %s.\n", opts[0], opts[1])
		return 0
	case "delete", "remove", "rm":
		var names []string
		logs, yes := false, false
		for _, o := range opts {
			switch {
			case o == "--logs":
				logs = true
			case o == "--yes" || o == "-y":
				yes = true
			case !strings.HasPrefix(o, "--"):
				names = append(names, o)
			default:
				fmt.Fprint(os.Stderr, profileUsage)
				return 1
			}
		}
		if len(names) == 0 {
			fmt.Fprint(os.Stderr, profileUsage)
			return 1
		}
		for i, name := range names { // all of them checked before any is deleted
			if names[i] = config.FindProfile(config.ConfigRoot(), name); names[i] == "" {
				return fail(fmt.Errorf("there's no profile called %s", name))
			}
		}
		in := bufio.NewReader(os.Stdin)
		for _, p := range names {
			if logs && !yes {
				fmt.Printf("This deletes %s's settings AND its logs (%s), which can't be undone.\nType the profile's name to go ahead: ", p, config.ProfileLogDir(p))
				line, _ := in.ReadString('\n')
				if strings.TrimSpace(line) != p {
					fmt.Printf("%s wasn't deleted.\n", p)
					return 1
				}
			}
			if err := system.DeleteProfile(p, logs); err != nil {
				return fail(err)
			}
			if logs {
				fmt.Printf("Deleted the profile %s and its logs.\n", p)
			} else {
				fmt.Printf("Deleted the profile %s. Its logs are still in %s.\n", p, config.ProfileLogDir(p))
			}
		}
		return 0
	case "network", "networks":
		return profileNetwork(opts)
	case "help", "--help", "-h":
		fmt.Print(profileUsage)
		return 0
	}
	fmt.Fprint(os.Stderr, profileUsage)
	return 1
}

// profileAuto is `profile auto [on | off]`: switching automatically (#118).
func profileAuto(opts []string) int {
	on := false
	switch {
	case len(opts) == 0:
		printAuto(config.ActiveProfile())
		return 0
	case len(opts) == 1 && opts[0] == "on":
		on = true
	case len(opts) == 1 && opts[0] == "off":
	default:
		fmt.Fprint(os.Stderr, profileUsage)
		return 1
	}
	if err := system.TurnAutoSwitch(on); err != nil {
		fmt.Fprintf(os.Stderr, "%s: switching automatically can't be used: %v\n", about.Name, err)
		return 1
	}
	printAuto(config.ActiveProfile())
	return 0
}

// printAuto says whether switching automatically is on, and what the monitor
// is doing about the network, or asking, if anything.
func printAuto(active string) {
	if !config.AutoSwitch() {
		fmt.Println("Switching automatically: off")
		return
	}
	if ok, why := system.AutoSwitchAvailable(); !ok {
		fmt.Println("Switching automatically: on, but it can't be done here: " + why)
		return
	}
	fmt.Println("Switching automatically: on")
	cfg, _, _ := config.LoadConfig(config.ProfileConfigPath(active))
	if cfg == nil {
		return
	}
	st, fresh := engine.ReadStatus(cfg.LogDir)
	if st == nil || !fresh || st.Auto == nil {
		return
	}
	a := st.Auto
	if a.Hold > 0 {
		fmt.Printf("  Since %s (%s) results are held apart, until the router is identified.\n", time.Unix(a.Hold, 0).Format("15:04:05"), a.HoldWhy)
	}
	if a.Warn != "" {
		fmt.Println("  WARNING: " + a.Warn)
	}
	if a.Prompt != "" {
		why := "a network no profile knew"
		if a.NoRouter {
			why = "a network whose router couldn't be identified"
		}
		into := "PROFILE"
		if a.Suggest != "" {
			into = a.Suggest
		}
		fmt.Printf("  %s was made for %s. Name it:  %s profile rename %s NAME\n", a.Prompt, why, about.Name, a.Prompt)
		fmt.Printf("  Or add it to another profile, while you're on this network:  %s profile merge %s\n", about.Name, into)
		if a.Suggest != "" {
			fmt.Printf("  (%s has been used on a network with the same Wi-Fi name.)\n", a.Suggest)
		}
	}
}

// profileNetwork is `profile network [list | add | forget] [NAME]`.
func profileNetwork(opts []string) int {
	action := "list"
	if len(opts) > 0 {
		action, opts = opts[0], opts[1:]
	}
	if len(opts) > 1 {
		fmt.Fprint(os.Stderr, profileUsage)
		return 1
	}
	name := config.ActiveProfile()
	if len(opts) == 1 {
		if name = config.FindProfile(config.ConfigRoot(), opts[0]); name == "" {
			fmt.Fprintf(os.Stderr, "%s: there's no profile called %s\n", about.Name, opts[0])
			return 1
		}
	}
	switch action {
	case "list", "ls":
		cfg, _, err := config.LoadConfig(config.ProfileConfigPath(name))
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		nets := engine.LoadNetworks(cfg.LogDir)
		if len(nets) == 0 {
			fmt.Printf("%s doesn't remember a network yet: it learns the first one it's used on.\n", name)
			return 0
		}
		fmt.Printf("%s's networks (by the router's MAC address):\n", name)
		for _, n := range nets {
			fmt.Printf("  %s  since %s\n", engine.NetworkText(n.Router, n.MAC, n.Wifi), time.Unix(n.Learned, 0).Format("2006-01-02 15:04"))
		}
		return 0
	case "add":
		n, err := engine.AddNetwork(name)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		fmt.Printf("%s remembers this network: router %s (at most %d networks).\n", name, engine.NetworkText(n.Router, n.MAC, n.Wifi), config.MaxNetworks)
		return 0
	case "forget", "clear":
		if err := engine.ForgetNetworks(name); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		fmt.Printf("%s's networks are forgotten: it learns the next one it's used on.\n", name)
		return 0
	}
	fmt.Fprint(os.Stderr, profileUsage)
	return 1
}
