// Package workload holds what the deploy targets (ECS, Azure Container Apps,
// Kubernetes) share, so they behave the same way everywhere: which
// container a deploy updates ([PickContainer]) and how it waits ([Waiter]).
package workload

import (
	"fmt"
	"slices"
	"strings"
)

// PickContainer chooses which container of a workload a deploy updates,
// from the container names in the task definition, app or pod template:
//
//   - container, when given, must be one of them;
//   - otherwise the only container;
//   - otherwise the one named like the workload (owner), e.g. the service;
//   - otherwise it's ambiguous, and the error lists the containers.
//
// It returns the index into names. Deploys stop on an error before
// changing anything.
func PickContainer(names []string, container, owner string) (int, error) {
	switch {
	case len(names) == 0:
		return -1, fmt.Errorf("it has no containers")
	case container != "":
		if i := slices.Index(names, container); i >= 0 {
			return i, nil
		}
		return -1, fmt.Errorf("no container named %q (it has %s)", container, strings.Join(names, ", "))
	case len(names) == 1:
		return 0, nil
	case slices.Contains(names, owner):
		return slices.Index(names, owner), nil
	}
	return -1, fmt.Errorf("it has %d containers (%s); choose one with --container", len(names), strings.Join(names, ", "))
}
