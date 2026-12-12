package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/PaulTizzone/droptrace/cmd/droptrace/about"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/analyser"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/human"
	"github.com/PaulTizzone/droptrace/cmd/droptrace/logstore"
)

// ---- `droptrace export` ----

// cmdExport is `droptrace export pdf|zip|ai|csv|txt|log|hits|viewer [--days N | --from WHEN [--to WHEN]]
// [--table T] [--out FILE]`: everything the Export page makes, from the command line.
func cmdExport(cfgPath string, opts []string) int {
	if len(opts) == 0 {
		fmt.Fprintln(os.Stderr, "usage: export pdf|zip|ai|csv|txt|log|hits|viewer [--days N | --from WHEN [--to WHEN]] [--table incidents|events|minutes|speedtests] [--out FILE]")
		fmt.Fprintln(os.Stderr, "  WHEN is a day (YYYY-MM-DD) or a day and time (\"YYYY-MM-DD HH:MM\"), in the logs' time zone")
		return 1
	}
	kind := strings.ToLower(opts[0])
	days, table, out, fromS, toS := 7, "incidents", "", "", ""
	for i := 1; i < len(opts); i++ {
		arg := func() string {
			if i+1 >= len(opts) {
				fmt.Fprintf(os.Stderr, "%s: %s needs a value\n", about.Name, opts[i])
				os.Exit(1)
			}
			i++
			return opts[i]
		}
		switch o := opts[i]; o {
		case "--days":
			n, err := strconv.Atoi(arg())
			if err != nil || n < 1 {
				fmt.Fprintf(os.Stderr, "%s: --days takes a number of days\n", about.Name)
				return 1
			}
			days = n
		case "--from":
			fromS = arg()
		case "--to":
			toS = arg()
		case "--table":
			table = arg()
		case "--out", "-o":
			out = arg()
		default:
			fmt.Fprintf(os.Stderr, "%s: export doesn't take %q\n", about.Name, o)
			return 1
		}
	}
	cfg := mustConfig(cfgPath) // first: it sets the logs' time zone (TIMEZONE), which the dates are in
	now := time.Now()
	from, to := human.StartOfDay(now).AddDate(0, 0, -(days-1)), now
	if fromS != "" {
		var err error
		if from, err = analyser.ParseWhen(fromS, false); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
			return 1
		}
		if toS != "" {
			if to, err = analyser.ParseWhen(toS, true); err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", about.Name, err)
				return 1
			}
		}
		if !to.After(from) {
			fmt.Fprintf(os.Stderr, "%s: --to must be after --from\n", about.Name)
			return 1
		}
	}
	store := &logstore.Store{Dir: cfg.LogDir}
	ext := map[string]string{"pdf": ".pdf", "zip": ".zip", "ai": ".zip", "csv": ".csv", "txt": ".txt", "log": ".log", "hits": ".log", "viewer": ".zip"}[kind]
	if ext == "" {
		fmt.Fprintf(os.Stderr, "%s: export makes pdf, zip, ai, csv, txt, log, hits or viewer (got %q)\n", about.Name, kind)
		return 1
	}
	if out == "" {
		what := map[string]string{"pdf": "report", "zip": "evidence", "ai": "ai", "txt": "summary", "log": "log", "hits": "hits", "csv": table, "viewer": "viewer"}[kind]
		out = analyser.ExportName(what, from, to) + ext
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
	var err error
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
		if fromS != "" && (!from.Equal(human.StartOfDay(from)) || !to.Equal(human.StartOfDay(to))) {
			span = from.Format("2006-01-02 15:04") + " to " + to.Format("2006-01-02 15:04") // times asked for (#76)
		}
		fmt.Fprintf(os.Stderr, "Saved %s (%s)\n", out, span)
	}
	return 0
}
