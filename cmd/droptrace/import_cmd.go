package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/platform"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/system"
)

// `droptrace import FILE [--name NAME]`: a Viewer export becomes a new
// profile, with its settings and logs (dev-docs/design/architecture.md,
// "Swapping between editions and machines").

const importUsage = `usage: droptrace import FILE [--name NAME]

Makes a new profile from a Viewer export (droptrace export viewer, or the
Export tab), named after the computer it came from unless --name: its
settings, and its logs byte for byte. Every file must match the export's
manifest. The export never holds the web page's settings, the webhook or
passwords. The active profile doesn't change: "droptrace profile use NAME"
monitors the new one here.
`

func cmdImport(opts []string) int {
	var file, name string
	for i := 0; i < len(opts); i++ {
		switch o := opts[i]; {
		case o == "--name" && i+1 < len(opts):
			name = opts[i+1]
			i++
		case strings.HasPrefix(o, "--name="):
			name = strings.TrimPrefix(o, "--name=")
		case file == "" && !strings.HasPrefix(o, "--"):
			file = o
		default:
			fmt.Fprint(os.Stderr, importUsage)
			return 1
		}
	}
	fail := func(msg string) int {
		fmt.Fprintln(os.Stderr, about.Name+": "+msg)
		return 1
	}
	switch {
	case file == "":
		fmt.Fprint(os.Stderr, importUsage)
		return 1
	case config.CfgExplicit:
		return fail("import makes a profile, and profiles aren't used with --config")
	case platform.Docker():
		return fail("in Docker, profiles are made on the host: unzip the Viewer export there, its config/ files into ./config/profiles/NAME/ and its logs/ files into ./data/NAME/, then start a container with DT_PROFILE=NAME (docs/docker.md#profiles)")
	case !system.ProfileAdmin():
		return fail("importing makes a profile, which needs administrator rights. " + system.AdminHint())
	}
	im, err := analyser.OpenImport(file)
	if err != nil {
		return fail("can't import " + filepath.Base(file) + ": " + err.Error())
	}
	defer im.Close()
	if name == "" {
		name = im.ProfileName()
	}
	if err := config.ValidProfileName(name); err != nil {
		return fail(err.Error())
	}
	if p := config.FindProfile(config.ConfigRoot(), name); p != "" || strings.EqualFold(name, config.DefaultProfile) {
		if p == "" {
			p = config.DefaultProfile
		}
		return fail("there's already a profile called " + p + ": pick another name with --name")
	}
	zone := im.Zone()
	_, err = system.ProfileImport(name, func(cfgPath, logDir string) error {
		if err := im.WriteConfig(cfgPath); err != nil {
			return err
		}
		if zone != "" {
			if err := config.SaveConfigSet(cfgPath, map[string]string{"TIMEZONE": zone}, false); err != nil {
				return err
			}
		}
		if err := im.WriteLogs(logDir); err != nil {
			return err
		}
		store, err := logstore.NewStore(logDir)
		if err != nil {
			return err
		}
		store.System(time.Now(), "NOTE imported "+filepath.Base(file)+", a Viewer export: "+im.Summary()+" (its manifest is "+analyser.ImportedFile+")")
		store.Close()
		return nil
	})
	if err != nil {
		return fail("can't import " + filepath.Base(file) + ": " + err.Error())
	}
	fmt.Printf("Imported into the profile %s: %s.\n", name, im.Summary())
	fmt.Println("Its settings came too, except the web page's settings, the webhook and passwords: a Viewer export never holds them.")
	if zone != "" {
		fmt.Printf("Its times show in %s, as recorded (TIMEZONE in its settings).\n", zone)
	}
	fmt.Printf("\nReport on it:       %s --profile %s export pdf\n", about.Name, name)
	fmt.Printf("Check its settings: %s --profile %s check\n", about.Name, name)
	fmt.Printf("Monitor it here:    %s profile use %s\n", about.Name, name)
	return 0
}
