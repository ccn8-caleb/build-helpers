// Package report is `bh report`: commands that read the JSON reports
// `bh run` and the commands built on it write (decision 004), for what
// jq doesn't do well.
package report

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/ccn8-caleb/build-helpers/internal/cli"
	records "github.com/ccn8-caleb/build-helpers/internal/report"
	"github.com/ccn8-caleb/build-helpers/internal/steps"
	"github.com/ccn8-caleb/build-helpers/internal/tools"
)

// Command returns the `bh report` command group.
func Command() *cobra.Command {
	return cli.Group("report", "Read the JSON reports of bh run and the commands built on it", nil,
		summaryCmd(),
	)
}

// summaryCmd is `bh report summary`: read the report, then print it with
// [Text] or [Markdown].
func summaryCmd() *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "summary [FILE]",
		Short: "Show a report's commands as a table of steps, outcomes and durations",
		Long: "Read the report in FILE (default: BH_REPORT; - for stdin) and print a table of the\n" +
			"commands it records, in order: each one's step, directory, outcome, duration, and its\n" +
			"exit code and summary when it has them, then a line of totals. UNFINISHED is a command that\n" +
			"bh didn't see end, because bh was killed or the command still runs. --format markdown prints\n" +
			"a heading and a markdown table, for bh github summary or bh github comment.\n\n" +
			"Run it last in a job, even when an earlier step failed (if: always() on GitHub, when:\n" +
			"always on GitLab), to see every step that recorded something. A Job column appears when\n" +
			"the records come from more than one CI job.\n\n" +
			"It exits 0 whatever the commands' outcomes, since the steps that ran them have already\n" +
			"failed the job; 1 when the report is missing or isn't a bh report.",
		Example: "  bh report summary bh-report.json\n" +
			"  BH_REPORT=bh-report.json bh report summary --format markdown | bh github summary",
		Args: cli.Args(cobra.MaximumNArgs(1)),
		ValidArgsFunction: func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
			return []string{"json"}, cobra.ShellCompDirectiveFilterFileExt
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "text" && format != "markdown" {
				return cli.Usagef("--format must be text or markdown, not %q", format)
			}
			path := os.Getenv("BH_REPORT")
			if len(args) == 1 {
				path = args[0]
			}
			if path == "" {
				return cli.Usagef("give a report FILE, or set BH_REPORT")
			}
			doc, err := read(cmd.InOrStdin(), path)
			if err != nil {
				return cli.Failf("%v", err)
			}
			if format == "markdown" {
				Markdown(cmd.OutOrStdout(), doc.Records)
			} else {
				Text(cmd.OutOrStdout(), doc.Records)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&format, "format", "o", "text", "output format: text or markdown")
	_ = cmd.RegisterFlagCompletionFunc("format", cli.FixedCompletions("text", "markdown"))
	return cmd
}

// read reads the report at path, or stdin for "-".
func read(stdin io.Reader, path string) (records.Document, error) {
	var data []byte
	var err error
	if path == "-" {
		data, err = io.ReadAll(stdin)
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return records.Document{}, fmt.Errorf("reading report: %w", err)
	}
	return records.Parse(path, data)
}

// Text prints recs as an aligned table and a line of totals:
//
//	STEP            DIR              OUTCOME  DURATION  DETAILS
//	terraform init  modules/aws/eks  ok       0.9s
//	terraform test  modules/aws/eks  FAILED   1.4s      exit 1; 2 passed, 1 failed
//
//	2 commands: 1 ok, 1 failed; 2.3s in all
func Text(w io.Writer, recs []records.Record) {
	if len(recs) == 0 {
		fmt.Fprintln(w, "no commands recorded")
		return
	}
	jobs := multipleJobs(recs)
	header := []string{"STEP", "DIR", "OUTCOME", "DURATION", "DETAILS"}
	if jobs {
		header = append([]string{"JOB"}, header...)
	}
	rows := [][]string{header}
	for _, r := range recs {
		row := []string{r.Name, r.Dir, outcomeWord(r.Outcome), duration(r), details(r)}
		if jobs {
			row = append([]string{job(r)}, row...)
		}
		rows = append(rows, row)
	}
	widths := make([]int, len(header))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], len(cell))
		}
	}
	for _, row := range rows {
		var line strings.Builder
		for i, cell := range row {
			if i == len(row)-1 {
				line.WriteString(cell)
				break
			}
			fmt.Fprintf(&line, "%-*s  ", widths[i], cell)
		}
		fmt.Fprintln(w, strings.TrimRight(line.String(), " "))
	}
	fmt.Fprintf(w, "\n%s\n", Totals(recs))
}

// Markdown prints recs as a heading that says whether everything passed,
// a table with a mark for each outcome, and the totals.
func Markdown(w io.Writer, recs []records.Record) {
	if len(recs) == 0 {
		fmt.Fprintln(w, "### bh report: no commands recorded")
		return
	}
	failed, unfinished := 0, 0
	for _, r := range recs {
		switch r.Outcome {
		case records.Failed, records.Error:
			failed++
		case records.Unfinished:
			unfinished++
		}
	}
	switch {
	case unfinished > 0:
		fmt.Fprintf(w, "### bh report: %d of %s failed or didn't finish\n\n", failed+unfinished, commands(len(recs)))
	case failed > 0:
		fmt.Fprintf(w, "### bh report: %d of %s failed\n\n", failed, commands(len(recs)))
	case len(recs) == 1:
		fmt.Fprint(w, "### bh report: the command passed\n\n")
	default:
		fmt.Fprintf(w, "### bh report: all %s passed\n\n", commands(len(recs)))
	}
	jobs := multipleJobs(recs)
	if jobs {
		fmt.Fprintln(w, "| | Job | Step | Directory | Duration | Details |")
		fmt.Fprintln(w, "| --- | --- | --- | --- | --- | --- |")
	} else {
		fmt.Fprintln(w, "| | Step | Directory | Duration | Details |")
		fmt.Fprintln(w, "| --- | --- | --- | --- | --- |")
	}
	for _, r := range recs {
		cells := []string{outcomeMark(r.Outcome), r.Name, code(r.Dir), duration(r), details(r)}
		if jobs {
			cells = append(cells[:1], append([]string{job(r)}, cells[1:]...)...)
		}
		for i := range cells {
			cells[i] = strings.ReplaceAll(cells[i], "|", `\|`)
		}
		fmt.Fprintf(w, "| %s |\n", strings.Join(cells, " | "))
	}
	fmt.Fprintf(w, "\n%s\n", Totals(recs))
}

// Totals is the line under a summary: how many commands, by outcome, and
// their time added up, such as "12 commands: 11 ok, 1 failed; 18.2s in
// all".
func Totals(recs []records.Record) string {
	counts := map[string]int{}
	var total time.Duration
	for _, r := range recs {
		counts[r.Outcome]++
		total += time.Duration(r.DurationMS) * time.Millisecond
	}
	var parts []string
	for _, o := range []struct{ outcome, label string }{
		{records.OK, "ok"}, {records.Changes, "with changes"}, {records.Failed, "failed"}, {records.Error, "couldn't start"},
		{records.Unfinished, "didn't finish"},
	} {
		if n := counts[o.outcome]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, o.label))
		}
	}
	return fmt.Sprintf("%s: %s; %s in all", commands(len(recs)), strings.Join(parts, ", "), steps.FormatDuration(total))
}

// commands is "1 command" or "n commands".
func commands(n int) string {
	if n == 1 {
		return "1 command"
	}
	return fmt.Sprintf("%d commands", n)
}

// details says what a record adds to its outcome: why it couldn't start,
// a non-zero exit code and signal, and the tool's summary.
func details(r records.Record) string {
	var parts []string
	switch {
	case r.Outcome == records.Unfinished:
		parts = append(parts, "bh didn't see it end: the job was cancelled or killed, or it's still running")
	case r.Error != "":
		parts = append(parts, r.Error)
	case r.Signal != "":
		parts = append(parts, fmt.Sprintf("exit %d (%s)", r.ExitCode, r.Signal))
	case r.ExitCode != 0:
		parts = append(parts, fmt.Sprintf("exit %d", r.ExitCode))
	}
	if r.OutOfMemory {
		parts = append(parts, "out of memory")
	}
	if s := tools.FormatSummary(r.Summary); s != "" {
		parts = append(parts, s)
	}
	for _, m := range r.Messages {
		parts = append(parts, strconv.Quote(m))
	}
	return strings.Join(parts, "; ")
}

// duration is a record's duration as bh's status lines print it.
func duration(r records.Record) string {
	if r.Outcome == records.Unfinished {
		return "?"
	}
	return steps.FormatDuration(time.Duration(r.DurationMS) * time.Millisecond)
}

// outcomeWord is a record's outcome as bh's status lines print it.
func outcomeWord(outcome string) string {
	switch outcome {
	case records.Failed, records.Error:
		return "FAILED"
	case records.Unfinished:
		return "UNFINISHED"
	}
	return outcome
}

// outcomeMark is a record's outcome as a mark for a markdown table.
func outcomeMark(outcome string) string {
	switch outcome {
	case records.OK:
		return "✅"
	case records.Changes:
		return "🟡"
	}
	return "❌"
}

// code formats s as inline code, or "" for "".
func code(s string) string {
	if s == "" {
		return ""
	}
	return "`" + strings.ReplaceAll(s, "`", "'") + "`"
}

// multipleJobs reports whether recs come from more than one CI job.
func multipleJobs(recs []records.Record) bool {
	seen := map[string]bool{}
	for _, r := range recs {
		seen[job(r)] = true
	}
	return len(seen) > 1
}

// job names the CI job of a record: its job and pipeline, or "local".
func job(r records.Record) string {
	if r.CI == nil {
		return "local"
	}
	if r.CI.Pipeline == "" {
		return r.CI.Job
	}
	return strings.TrimSpace(r.CI.Job + " #" + r.CI.Pipeline)
}
