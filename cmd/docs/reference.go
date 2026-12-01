package main

import (
	"fmt"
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

// refURL maps "ci terraform plan-summary" to /reference/ci/terraform/plan-summary/.
func refURL(c *cobra.Command) string {
	return "/reference/" + strings.Join(strings.Fields(c.CommandPath()), "/") + "/"
}

// commandMarkdown renders a command's reference page from its Cobra
// definition: Short, Long, Use, Aliases, Example, flags and subcommands.
func commandMarkdown(c *cobra.Command) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", c.CommandPath())
	if c.Short != "" {
		fmt.Fprintf(&b, "%s\n\n", c.Short)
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

// cell escapes text for a Markdown table cell.
func cell(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

// terminalTextToMarkdown converts help text written for the terminal:
// indented lines become code blocks, everything else stays prose.
func terminalTextToMarkdown(s string) string {
	var b strings.Builder
	inCode := false
	for _, line := range strings.Split(s, "\n") {
		indented := strings.HasPrefix(line, "  ")
		switch {
		case indented && !inCode:
			b.WriteString("\n```sh\n")
			inCode = true
		case !indented && inCode:
			b.WriteString("```\n\n")
			inCode = false
		}
		if inCode {
			line = strings.TrimPrefix(line, "  ")
		}
		b.WriteString(line + "\n")
	}
	if inCode {
		b.WriteString("```\n")
	}
	return b.String()
}
