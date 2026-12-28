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
       droptrace profile delete NAME [--logs [--yes]]
       droptrace profile network [list | add | forget] [NAME]

Names use letters, numbers, - and _ only. "default" always exists.
A new profile copies the active one's settings unless --blank or --copy-from.
Each profile remembers the networks it's used on (by the router's MAC
address) and warns when it's on another one: "network add" remembers the
network the service sees now, "network forget" clears them (the next one is
learned). NAME is the active profile unless given.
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
	readOnly := sub == "list" || sub == "help" || (sub == "network" && (len(opts) == 0 || opts[0] == "list"))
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
			fmt.Printf("%s %-*s  %s\n", mark, config.MaxProfileName, p, logs)
		}
		fmt.Println("\n* = active (the one being monitored)")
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
		var name string
		logs, yes := false, false
		for _, o := range opts {
			switch {
			case o == "--logs":
				logs = true
			case o == "--yes" || o == "-y":
				yes = true
			case name == "" && !strings.HasPrefix(o, "--"):
				name = o
			default:
				fmt.Fprint(os.Stderr, profileUsage)
				return 1
			}
		}
		p := config.FindProfile(config.ConfigRoot(), name)
		if p == "" {
			return fail(fmt.Errorf("there's no profile called %s", name))
		}
		if logs && !yes {
			fmt.Printf("This deletes %s's settings AND its logs (%s), which can't be undone.\nType the profile's name to go ahead: ", p, config.ProfileLogDir(p))
			line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
			if strings.TrimSpace(line) != p {
				fmt.Println("Nothing was deleted.")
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
		fmt.Printf("%s remembers this network: router %s (at most %d networks; the oldest goes first).\n", name, engine.NetworkText(n.Router, n.MAC, n.Wifi), config.MaxNetworks)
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
