// Command ft-shutdown-check lists your OpenAI fine-tuned models (ft:...) and,
// with -base, the base models named in your code, and tells you when each one
// stops working, from files you saved. It makes no network calls and reads no
// credentials.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/numoru-ia/ft-shutdown-check/internal/check"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("ft-shutdown-check", flag.ContinueOnError)
	fl.SetOutput(stderr)
	models := fl.String("models", "", "saved GET /v1/models response (JSON)")
	files := fl.String("files", "", "saved GET /v1/files response (JSON): lists training and result files to download")
	deps := fl.String("deprecations", "", "CSV model,shutdown_date,replacement,notice_date (default: embedded snapshot of "+check.SnapshotDate+")")
	today := fl.String("today", "", "evaluate as of this date, YYYY-MM-DD (default: today, UTC)")
	warn := fl.Int("warn", 30, "days before shutdown that count as critical")
	asJSON := fl.Bool("json", false, "JSON output")
	asMD := fl.Bool("md", false, "Markdown table output")
	base := fl.Bool("base", false, "also find base model IDs (gpt-4o, tts-1, claude-opus-4-5...) that are in the deprecations table; needs a directory")
	ci := fl.Bool("ci", false, "exit 2 if any model is shut down or within -warn days")
	fl.Usage = func() {
		fmt.Fprintf(stderr, "usage: ft-shutdown-check [-models models.json] [-files files.json] [flags] [dir ...]\n\n")
		fl.PrintDefaults()
	}
	if err := fl.Parse(args); err != nil {
		return 1
	}
	if *models == "" && fl.NArg() == 0 && *files == "" {
		fmt.Fprintln(stderr, check.ErrNothing)
		fl.Usage()
		return 1
	}

	if *base && fl.NArg() == 0 {
		fmt.Fprintln(stderr, "-base needs at least one directory to scan")
		return 1
	}

	day := time.Now().UTC()
	if *today != "" {
		t, err := time.Parse("2006-01-02", *today)
		if err != nil {
			fmt.Fprintf(stderr, "bad -today: %v\n", err)
			return 1
		}
		day = t
	}

	var table map[string]check.Deprecation
	var err error
	if *deps == "" {
		table, err = check.DefaultDeprecations()
	} else {
		var f *os.File
		if f, err = os.Open(*deps); err == nil {
			table, err = check.LoadDeprecations(f)
			f.Close()
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	in := check.Input{Deps: table, Today: day, WarnDays: *warn}
	if *models != "" {
		f, err := os.Open(*models)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		in.Models, err = check.LoadModels(f)
		f.Close()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	for _, dir := range fl.Args() {
		refs, err := check.ScanDir(dir)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		in.Refs = append(in.Refs, refs...)
		if *base {
			refs, err := check.ScanDirBase(dir, table)
			if err != nil {
				fmt.Fprintln(stderr, err)
				return 1
			}
			in.Refs = append(in.Refs, refs...)
		}
	}
	var training []check.File
	if *files != "" {
		f, err := os.Open(*files)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		training, err = check.LoadTrainingFiles(f)
		f.Close()
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}

	findings := check.Evaluate(in)
	switch {
	case *asJSON:
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		enc.Encode(struct {
			Today         string          `json:"today"`
			Snapshot      string          `json:"deprecations_snapshot"`
			Findings      []check.Finding `json:"findings"`
			TrainingFiles []check.File    `json:"training_files,omitempty"`
		}{day.Format("2006-01-02"), snapshotLabel(*deps), findings, training})
	case *asMD:
		writeMD(stdout, findings, training)
	default:
		writeText(stdout, findings, training, day, *deps)
	}
	if *ci && check.Failing(findings) {
		return 2
	}
	return 0
}

func snapshotLabel(deps string) string {
	if deps != "" {
		return deps
	}
	return "embedded " + check.SnapshotDate
}

func days(f check.Finding) string {
	if f.DaysLeft == nil {
		return "-"
	}
	return fmt.Sprint(*f.DaysLeft)
}

func where(f check.Finding) string {
	var w []string
	if f.InModels {
		w = append(w, "models.json")
	}
	w = append(w, f.Locations...)
	return strings.Join(w, ", ")
}

func writeText(w io.Writer, fs []check.Finding, training []check.File, day time.Time, deps string) {
	fmt.Fprintf(w, "as of %s, deprecations: %s\n\n", day.Format("2006-01-02"), snapshotLabel(deps))
	if len(fs) == 0 {
		fmt.Fprintln(w, "no matching model IDs found")
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "STATUS\tDAYS\tSHUTDOWN\tMODEL\tBASE\tREPLACEMENT\tWHERE")
		for _, f := range fs {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", f.Status, days(f), dash(f.Shutdown), f.ID, dash(f.Base), dash(f.Replacement), where(f))
		}
		tw.Flush()
	}
	if len(training) > 0 {
		fmt.Fprintf(w, "\n%d training/result files still listed: download them now (GET /v1/files/{id}/content)\n", len(training))
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "FILE\tPURPOSE\tBYTES\tNAME\tEXPIRES")
		for _, f := range training {
			exp := "-"
			if f.ExpiresAt != nil {
				exp = time.Unix(*f.ExpiresAt, 0).UTC().Format("2006-01-02")
			}
			fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s\n", f.ID, f.Purpose, f.Bytes, f.Filename, exp)
		}
		tw.Flush()
	}
}

func writeMD(w io.Writer, fs []check.Finding, training []check.File) {
	fmt.Fprintln(w, "| Status | Days | Shutdown | Model | Base | Replacement | Where |")
	fmt.Fprintln(w, "|---|---|---|---|---|---|---|")
	for _, f := range fs {
		fmt.Fprintf(w, "| %s | %s | %s | `%s` | `%s` | %s | %s |\n", f.Status, days(f), dash(f.Shutdown), f.ID, dash(f.Base), dash(f.Replacement), where(f))
	}
	if len(training) > 0 {
		fmt.Fprintln(w, "\n| File | Purpose | Bytes | Name |")
		fmt.Fprintln(w, "|---|---|---|---|")
		for _, f := range training {
			fmt.Fprintf(w, "| `%s` | %s | %d | %s |\n", f.ID, f.Purpose, f.Bytes, f.Filename)
		}
	}
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
