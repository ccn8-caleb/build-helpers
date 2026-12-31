package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// commands returns root and every documented descendant, depth first.
// Hidden commands (e.g. __complete) and the built-in help command are skipped.
func commands(root *cobra.Command) []*cobra.Command {
	out := []*cobra.Command{root}
	for _, c := range root.Commands() {
		if c.IsAvailableCommand() {
			out = append(out, commands(c)...)
		}
	}
	return out
}

// refURL maps "bh terraform plan-summary" to /reference/bh/terraform/plan-summary/.
func refURL(c *cobra.Command) string {
	return "/reference/" + strings.Join(strings.Fields(c.CommandPath()), "/") + "/"
}

// commandMarkdown renders a command's reference page from its Cobra
// definition: Short, Long, Use, Aliases, Example, flags and subcommands.
func commandMarkdown(c *cobra.Command) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", c.CommandPath())
	if c.Short != "" {
		fmt.Fprintf(&b, "%s\n\n", escapeProse(c.Short))
	}
	if long := strings.TrimSpace(strings.TrimPrefix(c.Long, c.Short)); long != "" {
		b.WriteString(terminalTextToMarkdown(long))
		b.WriteString("\n\n")
	}

	b.WriteString("## Usage\n\n```text\n")
	if c.HasAvailableSubCommands() {
		fmt.Fprintf(&b, "%s <command> [flags]\n", c.CommandPath())
	} else {
		fmt.Fprintf(&b, "%s\n", c.UseLine())
	}
	b.WriteString("```\n\n")

	if len(c.Aliases) > 0 {
		fmt.Fprintf(&b, "**Aliases:** `%s`\n\n", strings.Join(c.Aliases, "`, `"))
	}

	if c.Example != "" {
		b.WriteString("## Examples\n\n```sh\n")
		for _, line := range strings.Split(c.Example, "\n") {
			b.WriteString(strings.TrimPrefix(line, "  ") + "\n")
		}
		b.WriteString("```\n\n")
	}

	if rows := flagRows(c.LocalFlags()); rows != "" {
		b.WriteString("## Flags\n\n| Flag | Default | Description |\n| --- | --- | --- |\n" + rows + "\n")
	}
	if rows := flagRows(c.InheritedFlags()); rows != "" {
		b.WriteString("## Inherited flags\n\n| Flag | Default | Description |\n| --- | --- | --- |\n" + rows + "\n")
	}

	var subs []*cobra.Command
	for _, sc := range c.Commands() {
		if sc.IsAvailableCommand() {
			subs = append(subs, sc)
		}
	}
	if len(subs) > 0 {
		b.WriteString("## Commands\n\n| Command | Description |\n| --- | --- |\n")
		for _, sc := range subs {
			fmt.Fprintf(&b, "| [`%s`](%s) | %s |\n", sc.Name(), refURL(sc), cell(sc.Short))
		}
		b.WriteString("\n")
	}

	if c.HasParent() && !c.HasAvailableSubCommands() {
		b.WriteString("**Exit codes:** `0` success, `1` the task failed or found problems, `2` invalid usage. " +
			"See [exit codes](/#exit-codes).\n\n")
	}
	b.WriteString("---\n\n*Generated from this command's definition in the code: its `Short`, `Long`, " +
		"`Example` and flag help text. Edit those to change this page.*\n")
	return b.String()
}

// runnerEnv are the GitHub Actions variables bh uses as flag defaults when
// it builds its command tree (`bh github comment`).
var runnerEnv = []string{"GITHUB_REF", "GITHUB_REPOSITORY", "GITHUB_API_URL"}

// clearRunnerEnv unsets [runnerEnv]. Call it before building the command
// tree: the site is exported by a workflow, and the reference would show
// that run's repository and pull request as every reader's defaults.
func clearRunnerEnv() {
	for _, name := range runnerEnv {
		os.Unsetenv(name)
	}
}

// flagRows renders a flag set as Markdown table rows: name with its short
// form and value placeholder, default, and help. Hidden flags and --help are
// left out, and so are defaults that say nothing (empty, false, 0).
func flagRows(fs *pflag.FlagSet) string {
	var b strings.Builder
	fs.VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" {
			return
		}
		varname, usage := pflag.UnquoteUsage(f)
		name := "--" + f.Name
		if f.Shorthand != "" {
			name = "-" + f.Shorthand + ", " + name
		}
		if varname != "" {
			name += " " + varname
		}
		def := ""
		switch f.DefValue {
		case "", "false", "[]", "0":
		default:
			def = "`" + f.DefValue + "`"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", name, def, cell(usage))
	})
	return b.String()
}

// cell escapes text for a Markdown table cell: [escapeProse], then pipes
// and line breaks.
func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(escapeProse(s), "|", `\|`), "\n", " ")
}

// markdownPunct is the punctuation escapeProse escapes: what Markdown would
// read as HTML (<registry>), emphasis (CI_REGISTRY_*, a__b), links or
// escapes, rather than text. Not #: it only matters at the start of a line,
// where Cobra's own help text (completion) uses it for headings.
const markdownPunct = `\<>*_[]&`

// escapeProse makes help text written for the terminal appear in the
// rendered page exactly as typed. It backslash-escapes [markdownPunct]
// outside `code spans`, which help text uses on purpose and which Markdown
// shows literally anyway.
func escapeProse(s string) string {
	var b strings.Builder
	parts := strings.Split(s, "`")
	for i, part := range parts {
		if i > 0 {
			b.WriteByte('`')
		}
		// Odd parts are inside a code span, except after a final unmatched
		// backtick, which Markdown shows as a plain backtick.
		if i%2 == 1 && !(i == len(parts)-1 && len(parts)%2 == 0) {
			b.WriteString(part)
			continue
		}
		for _, r := range part {
			if strings.ContainsRune(markdownPunct, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
	}
	return b.String()
}

// terminalTextToMarkdown converts help text written for the terminal:
// indented lines (two spaces, as bh writes them, or a tab, as Cobra's own
// completion help does) become code blocks; everything else stays prose,
// escaped with [escapeProse] so it shows as typed.
func terminalTextToMarkdown(s string) string {
	var b strings.Builder
	inCode := false
	for _, line := range strings.Split(s, "\n") {
		indented := strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")
		switch {
		case indented && !inCode:
			b.WriteString("\n```sh\n")
			inCode = true
		case !indented && inCode:
			b.WriteString("```\n\n")
			inCode = false
		}
		if inCode {
			line = strings.TrimPrefix(strings.TrimPrefix(line, "\t"), "  ")
		} else {
			line = escapeProse(line)
		}
		b.WriteString(line + "\n")
	}
	if inCode {
		b.WriteString("```\n")
	}
	return b.String()
}
