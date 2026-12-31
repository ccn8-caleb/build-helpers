package kubernetes

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

// kubectlNames runs a quick kubectl query for shell completion and returns
// its output lines. Any failure (no kubectl, no cluster, timeout) yields no
// suggestions rather than an error, so completion never hangs or breaks.
func kubectlNames(args ...string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "kubectl", append(args, "--request-timeout=1s")...).Output()
	if err != nil {
		return nil
	}
	return strings.Fields(string(out))
}

// filterPrefix keeps the items that start with prefix: what the user has
// typed so far.
func filterPrefix(items []string, prefix string) []string {
	var out []string
	for _, it := range items {
		if strings.HasPrefix(it, prefix) {
			out = append(out, it)
		}
	}
	return out
}
