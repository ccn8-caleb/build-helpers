// Package e2e runs bh release against real clouds: the reference
// environments in terraform-nexus's environments/bh-e2e (aws and azure),
// which the Makefile checks out into testenv/.nexus. The tests are behind the
// e2e build tag, so `go test ./...` never touches a cloud. Run them with
// `make e2e-aws` or `make e2e-azure`, which create the environment, test
// and destroy it; see docs/guides/reference-environments.md.
package e2e
