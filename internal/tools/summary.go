package tools

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Summary reads the counts from the output of argv: what the tool's own
// summary line says, or nil when bh doesn't know the command or there's no
// such line. It reads the output written for people, so a run that changes
// the format (terraform's -json) has none.
func Summary(argv []string, out string) map[string]int {
	parse := For(argv).Summaries
	if parse == nil {
		return nil
	}
	if read := parse[subcommand(argv)]; read != nil {
		return read(ansi.ReplaceAllString(out, ""))
	}
	return nil
}

var (
	// ansi matches terminal colour and style codes: terraform colours its
	// output unless -no-color is given, CI included.
	ansi = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	// countPart is one count of a summary's list: "3 passed" or "1 to add".
	countPart = regexp.MustCompile(`^(\d+) (?:to )?([a-z]+)$`)
)

// lastMatch reads the last line matching re as "N word, N word" counts.
func lastMatch(re *regexp.Regexp) func(string) map[string]int {
	return func(out string) map[string]int {
		all := re.FindAllStringSubmatch(out, -1)
		if len(all) == 0 {
			return nil
		}
		counts := map[string]int{}
		for _, part := range strings.Split(all[len(all)-1][1], ", ") {
			m := countPart.FindStringSubmatch(strings.TrimSpace(part))
			if m == nil {
				return nil
			}
			n, _ := strconv.Atoi(m[1])
			counts[m[2]] = n
		}
		return counts
	}
}

// FormatSummary prints counts for a status line in a fixed order: the
// order terraform prints them, then any others alphabetically.
func FormatSummary(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	order := []string{"passed", "failed", "skipped", "add", "change", "destroy", "added", "changed", "destroyed"}
	var keys []string
	seen := map[string]bool{}
	for _, k := range order {
		if _, ok := counts[k]; ok {
			keys, seen[k] = append(keys, k), true
		}
	}
	var rest []string
	for k := range counts {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)
	parts := make([]string, len(keys))
	for i, k := range keys {
		switch k {
		case "add", "change", "destroy":
			parts[i] = fmt.Sprintf("%d to %s", counts[k], k)
		default:
			parts[i] = fmt.Sprintf("%d %s", counts[k], k)
		}
	}
	return strings.Join(parts, ", ")
}
