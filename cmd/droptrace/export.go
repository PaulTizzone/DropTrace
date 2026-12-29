// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/config"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// ---- `droptrace export` ----

const exportUsage = "usage: export pdf|zip|ai|csv|txt|log|hits|viewer [--days N | --from WHEN [--to WHEN]] [--table incidents|events|minutes|speedtests] [--out FILE]\n" +
	"       export viewer [--all] [--all-profiles] [--out FOLDER]\n" +
	"  WHEN is a day (YYYY-MM-DD) or a day and time (\"YYYY-MM-DD HH:MM\"), in the logs' time zone"

// exportOpts are what `droptrace export` was asked for.
type exportOpts struct {
	kind, table, out string
	days             int
	fromS, toS       string
	all              bool // every day on record (viewer only, #96)
	allProfiles      bool // one export per profile (viewer only, #96)
}

// cmdExport is `droptrace export pdf|zip|ai|csv|txt|log|hits|viewer [--days N | --from WHEN [--to WHEN]]
// [--table T] [--out FILE]`: everything the Export page makes, from the command line.
// A Viewer export also takes --all (every day on record) and --all-profiles
// (one export per profile, into the folder --out names).
func cmdExport(cfgPath string, opts []string) int {
	if len(opts) == 0 {
		fmt.Fprintln(os.Stderr, exportUsage)
		return 1
	}
	o := exportOpts{kind: strings.ToLower(opts[0]), days: 7, table: "incidents"}
	daysGiven := false
	for i := 1; i < len(opts); i++ {
		arg := func() string {
			if i+1 >= len(opts) {
				fmt.Fprintf(os.Stderr, "%s: %s needs a value\n", about.Name, opts[i])
				os.Exit(1)
			}
			i++
			return opts[i]
		}
		switch opt := opts[i]; opt {
		case "--days":
			n, err := strconv.Atoi(arg())
			if err != nil || n < 1 {
				fmt.Fprintf(os.Stderr, "%s: --days takes a number of days\n", about.Name)
				return 1
			}
			o.days, daysGiven = n, true
		case "--from":
			o.fromS = arg()
		case "--to":
			o.toS = arg()
		case "--table":
			o.table = arg()
		case "--out", "-o":
			o.out = arg()
		case "--all":
			o.all = true
		case "--all-profiles":
			o.allProfiles = true
		default:
			fmt.Fprintf(os.Stderr, "%s: export doesn't take %q\n", about.Name, opt)
			return 1
		}
	}
	ext := exportExt(o.kind)
	if ext == "" {
		fmt.Fprintf(os.Stderr, "%s: export makes pdf, zip, ai, csv, txt, log, hits or viewer (got %q)\n", about.Name, o.kind)
		return 1
	}
	if (o.all || o.allProfiles) && o.kind != "viewer" {
		fmt.Fprintf(os.Stderr, "%s: --all and --all-profiles are for a Viewer export (export viewer)\n", about.Name)
		return 1
	}
	if o.all && (daysGiven || o.fromS != "" || o.toS != "") {
		fmt.Fprintf(os.Stderr, "%s: --all is every day on record: leave out --days, --from and --to\n", about.Name)
		return 1
	}
	if !o.allProfiles {
		return exportOne(mustConfig(cfgPath), o, o.out, "", "") // the config first: it sets the logs' time zone (TIMEZONE), which the dates are in
	}

	// One Viewer export per profile, each in its own time zone (#96).
	if config.CfgExplicit {
		fmt.Fprintf(os.Stderr, "%s: --all-profiles exports each profile; --config names one config instead\n", about.Name)
		return 1
	}
	dir := o.out
	switch fi, err := os.Stat(dir); {
	case dir == "":
		dir = "."
	case dir == "-":
		fmt.Fprintf(os.Stderr, "%s: --all-profiles makes a file for each profile, so it can't print to the terminal\n", about.Name)
		return 1
	case err != nil || !fi.IsDir():
		fmt.Fprintf(os.Stderr, "%s: with --all-profiles, --out names the folder to put the exports in (%s isn't one)\n", about.Name, dir)
		return 1
	}
	rc, made := 0, 0
	for _, p := range config.ListProfiles() {
		cfg, warnings, err := config.LoadConfig(config.ProfileConfigPath(p))
		for _, w := range warnings {
			fmt.Fprintf(os.Stderr, "warning (%s): %s\n", p, w)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: profile %s: the settings have problems:\n%s\n", about.Name, p, human.Indent(err.Error()))
			rc = 1
			continue
		}
		if len(logstore.ListDays(cfg.LogDir)) == 0 {
			fmt.Fprintf(os.Stderr, "Skipped %s: it has no logs\n", p)
			continue
		}
		config.ApplyTimezone(cfg)
		if exportOne(cfg, o, "", dir, p) != 0 {
			rc = 1
			continue
		}
		made++
	}
	if made == 0 && rc == 0 {
		fmt.Fprintf(os.Stderr, "%s: no profile has logs to export\n", about.Name)
		return 1
	}
	return rc
}

// exportExt is the file extension of an export.
func exportExt(kind string) string {
	return map[string]string{"pdf": ".pdf", "zip": ".zip", "ai": ".zip", "csv": ".csv", "txt": ".txt", "log": ".log", "hits": ".log", "viewer": ".zip"}[kind]
}

// exportPeriod works out the period asked for, in the logs' time zone.
func exportPeriod(cfg *config.Config, o exportOpts) (from, to time.Time, err error) {
	now := time.Now()
	from, to = human.StartOfDay(now).AddDate(0, 0, -(o.days-1)), now
	if o.all {
		// Every day on record: FirstDay gives the oldest day's start.
		if first := logstore.FirstDay(cfg.LogDir, time.Time{}); !first.IsZero() {
			from = first
		} else {
			from = human.StartOfDay(now)
		}
		return from, to, nil
	}
	if o.fromS != "" {
		if from, err = analyser.ParseWhen(o.fromS, false); err != nil {
			return
		}
		if o.toS != "" {
			if to, err = analyser.ParseWhen(o.toS, true); err != nil {
				return
			}
		}
		if !to.After(from) {
			err = errors.New("--to must be after --from")
		}
	}
	return
}

// exportOne makes one export of cfg's logs. out is the file ("" for the
// standard name, "-" for the terminal); with dir set, the standard name goes
// in that folder, with the profile's name in it.
func exportOne(cfg *config.Config, o exportOpts, out, dir, profile string) int {
	from, to, err := exportPeriod(cfg, o)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	kind, table := o.kind, o.table
	store := &logstore.Store{Dir: cfg.LogDir}
	if out == "" {
		what := map[string]string{"pdf": "report", "zip": "evidence", "ai": "ai", "txt": "summary", "log": "log", "hits": "hits", "csv": table, "viewer": "viewer"}[kind]
		if profile != "" {
			what += "-" + profile
		}
		out = analyser.ExportName(what, from, to) + exportExt(kind)
		if dir != "" {
			out = filepath.Join(dir, out)
		}
	}
	write := func(w io.Writer) error {
		if kind == "log" || kind == "hits" {
			analyser.WriteLogText(w, store, from, to, analyser.LogMatcher(map[string]string{"hits": "hits"}[kind], ""))
			return nil
		}
		if kind == "viewer" {
			return analyser.WriteViewerExport(w, cfg, store, from, to, false)
		}
		rep := analyser.BuildReport(cfg, store, from, to, nil)
		if kind != "csv" {
			analyser.AddBeforeSince(cfg, store, rep, nil)
		}
		var err error
		switch kind {
		case "pdf":
			_, err = w.Write(analyser.RenderPDF(rep))
		case "zip":
			err = analyser.WriteZip(w, cfg, store, rep)
		case "ai":
			err = analyser.WriteAIExport(w, cfg, store, rep)
		case "txt":
			_, err = io.WriteString(w, analyser.SummaryText(rep))
		case "csv":
			err = analyser.WriteCSV(w, table, rep, cfg, store)
		}
		return err
	}
	if out == "-" {
		err = write(os.Stdout)
	} else {
		err = human.WriteOutput(out, write)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
		return 1
	}
	if out != "-" {
		span := from.Format("2006-01-02") + " to " + to.Add(-time.Second).Format("2006-01-02")
		if o.fromS != "" && (!from.Equal(human.StartOfDay(from)) || !to.Equal(human.StartOfDay(to))) {
			span = from.Format("2006-01-02 15:04") + " to " + to.Format("2006-01-02 15:04") // times asked for (#76)
		}
		fmt.Fprintf(os.Stderr, "Saved %s (%s)\n", out, span)
	}
	return 0
}
