// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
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

Names use letters, numbers, - and _ only. "default" always exists.
A new profile copies the active one's settings unless --blank or --copy-from.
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
	readOnly := sub == "list" || sub == "help"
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
		syncAutoUpdate()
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
		syncAutoUpdate()
		if logs {
			fmt.Printf("Deleted the profile %s and its logs.\n", p)
		} else {
			fmt.Printf("Deleted the profile %s. Its logs are still in %s.\n", p, config.ProfileLogDir(p))
		}
		return 0
	case "help", "--help", "-h":
		fmt.Print(profileUsage)
		return 0
	}
	fmt.Fprint(os.Stderr, profileUsage)
	return 1
}
