GO      ?= go
BIN     ?= bin/bh
TF      ?= terraform
# The e2e runs create EKS or AKS (10-15 minutes) and wait out failing
# rollouts, so they get a long timeout.
E2E_TIMEOUT ?= 150m

.PHONY: build test vet fmt check cover install clean docs docs-export testenv-check

build:
	$(GO) build -trimpath -ldflags "-s -w" -o $(BIN) ./cmd/bh

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

# check fails if total coverage drops below tools/coverage-floor.
check: vet cover

cover:
	tools/coverage.sh

install:
	$(GO) install ./cmd/bh

docs:
	$(GO) run ./cmd/docs

docs-export:
	rm -rf _site
	$(GO) run ./cmd/docs -export _site

clean:
	rm -rf bin _site cover.out

# Reference environments (testenv/, docs/guides/reference-environments.md).
# testenv-check needs terraform but no cloud access; the rest need a cloud
# sign-in and create real, billed resources.

testenv-check:
	$(GO) run ./cmd/bh tf fmt-check testenv
	$(GO) run ./cmd/bh tf validate-all testenv
	$(GO) vet -tags e2e ./testenv/e2e

# make testenv-aws-up / testenv-azure-up: create an environment.
testenv-%-up:
	$(TF) -chdir=testenv/$* init -input=false
	$(TF) -chdir=testenv/$* apply -input=false -auto-approve

# make testenv-aws-down / testenv-azure-down: destroy it.
# On AWS, also delete the task definition revisions bh registered, which
# terraform doesn't know about. The family and region are read before the
# destroy removes the outputs.
testenv-aws-down:
	$(TF) -chdir=testenv/aws init -input=false
	@family=$$($(TF) -chdir=testenv/aws output -raw ecs_task_family 2>/dev/null || true); \
	region=$$($(TF) -chdir=testenv/aws output -raw region 2>/dev/null || true); \
	$(TF) -chdir=testenv/aws destroy -input=false -auto-approve || exit 1; \
	if [ -n "$$family" ] && [ -n "$$region" ]; then \
	  testenv/aws/delete-task-definitions.sh "$$region" "$$family" || \
	  { echo "Task definitions left behind. Run: testenv/aws/delete-task-definitions.sh $$region $$family"; exit 1; }; \
	fi

testenv-%-down:
	$(TF) -chdir=testenv/$* init -input=false
	$(TF) -chdir=testenv/$* destroy -input=false -auto-approve

# make e2e-aws-test / e2e-azure-test: run the tests against an environment
# that's already up.
e2e-%-test:
	$(GO) test -tags e2e -count=1 -timeout $(E2E_TIMEOUT) -v -run 'Test(?i:$*)$$' ./testenv/e2e

# make e2e-aws / e2e-azure: create, test and always destroy. With
# E2E_SECRETS=openbao, the whole run gets short-lived credentials from
# Kintsugi's OpenBao (testenv/cmd/baoenv; set OPENBAO_TOKEN_FILE), instead of
# your own aws/az sign-ins.
E2E_SECRETS ?=
e2e-%:
ifeq ($(E2E_SECRETS),openbao)
	$(GO) run ./testenv/cmd/baoenv -cloud $* -- $(MAKE) testenv-$*-cycle
else
	@$(MAKE) testenv-$*-cycle
endif

testenv-%-cycle:
	@$(MAKE) testenv-$*-up; status=$$?; \
	if [ $$status -eq 0 ]; then $(MAKE) e2e-$*-test; status=$$?; fi; \
	$(MAKE) testenv-$*-down || { echo "DESTROY FAILED: resources may be left running. Run: make testenv-$*-down"; status=1; }; \
	exit $$status
