GO      ?= go
BIN     ?= bin/bh
TF      ?= terraform
# The e2e runs create EKS or AKS (10-15 minutes) and wait out failing
# rollouts, so they get a long timeout.
E2E_TIMEOUT ?= 150m

.PHONY: build test vet fmt check cover install clean docs docs-export testenv-check testenv-fetch e2e-local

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

# Reference environments (docs/guides/reference-environments.md). Their
# Terraform lives in infra-nexus (environments/bh-e2e); testenv-fetch
# checks out NEXUS_REF into testenv/.nexus (ignored by git) and the targets
# run terraform there. A run's state stays in that checkout, so don't delete
# it while an environment is up.
# testenv-check needs terraform and github.com but no cloud access; the rest
# need a cloud sign-in and create real, billed resources.

NEXUS_REPO ?= https://github.com/ccn8-caleb/infra-nexus.git
# The infra-nexus commit the e2e environments come from. Move it in a
# pull request of its own, and run the e2e tests on it.
NEXUS_REF  ?= 108b0bad193301c26f367935cabf888b8b788ee4
NEXUS_DIR  := testenv/.nexus
ENVS       := $(NEXUS_DIR)/environments/bh-e2e

# A repository of its own (git init), never the build-helpers one around it.
# Skips the network when NEXUS_REF is already checked out.
testenv-fetch:
	@test -d $(NEXUS_DIR)/.git || git init -q $(NEXUS_DIR)
	@if [ "$$(git -C $(NEXUS_DIR) rev-parse -q --verify HEAD 2>/dev/null)" != "$(NEXUS_REF)" ]; then \
	  echo "Fetching infra-nexus $(NEXUS_REF)"; \
	  git -C $(NEXUS_DIR) fetch -q --depth 1 $(NEXUS_REPO) $(NEXUS_REF) && \
	  git -C $(NEXUS_DIR) checkout -q --detach FETCH_HEAD; \
	fi

# infra-nexus's own CI checks formatting and runs the tests; this checks
# the pinned commit fetches and validates, and that the e2e tests compile.
testenv-check: testenv-fetch
	$(GO) run ./cmd/bh tf validate-all $(ENVS)
	$(GO) vet -tags e2e ./testenv/e2e

# EKS's node: infra-nexus's GitOps layer (Flux, Envoy Gateway, cert-manager,
# external-secrets, podinfo) needs more pods than a t3.medium takes (17, an
# ENI limit); a t3.large takes 35, for about the price of two t3.mediums.
export TF_VAR_eks_node_instance_type ?= t3.large
# AKS's node: AKS's own pods reserve most of 2 vCPUs, which leaves no room
# for all of podinfo's replicas. 4 vCPUs fit everything.
export TF_VAR_aks_node_vm_size ?= Standard_D4s_v4

# make testenv-aws-up / testenv-azure-up: create an environment.
testenv-%-up: testenv-fetch
	$(TF) -chdir=$(ENVS)/$* init -input=false
	$(TF) -chdir=$(ENVS)/$* apply -input=false -auto-approve

# make testenv-aws-down / testenv-azure-down: destroy it.
# On AWS, also clean up what terraform doesn't know about. Before the
# destroy: the load balancers Kubernetes created for EKS (the GitOps test's
# Gateway), which would block deleting the VPC and stay billed
# (testenv/delete-load-balancers.sh); if that fails the destroy still runs.
# After it: the task definition revisions bh registered. The names are read
# before the destroy removes the outputs. AKS needs neither: its load
# balancer lives in the node resource group, which goes with the cluster.
testenv-aws-down: testenv-fetch
	$(TF) -chdir=$(ENVS)/aws init -input=false
	@family=$$($(TF) -chdir=$(ENVS)/aws output -raw ecs_task_family 2>/dev/null || true); \
	region=$$($(TF) -chdir=$(ENVS)/aws output -raw region 2>/dev/null || true); \
	cluster=$$($(TF) -chdir=$(ENVS)/aws output -raw eks_cluster 2>/dev/null || true); \
	if [ -n "$$cluster" ] && [ -n "$$region" ]; then \
	  testenv/delete-load-balancers.sh "$$region" "$$cluster" || \
	  echo "Couldn't delete EKS's load balancers: the destroy may fail on the VPC, or leave an NLB behind"; \
	fi; \
	$(TF) -chdir=$(ENVS)/aws destroy -input=false -auto-approve || exit 1; \
	if [ -n "$$family" ] && [ -n "$$region" ]; then \
	  testenv/delete-task-definitions.sh "$$region" "$$family" || \
	  { echo "Task definitions left behind. Run: testenv/delete-task-definitions.sh $$region $$family"; exit 1; }; \
	fi

testenv-%-down: testenv-fetch
	$(TF) -chdir=$(ENVS)/$* init -input=false
	$(TF) -chdir=$(ENVS)/$* destroy -input=false -auto-approve

# make e2e-aws-test / e2e-azure-test: run the tests against an environment
# that's already up.
e2e-%-test:
	$(GO) test -tags e2e -count=1 -timeout $(E2E_TIMEOUT) -v -run 'Test(?i:$*)$$' ./testenv/e2e

# make e2e-local: the same release scenarios, and the autoscaler checks, on a
# throwaway kind cluster. Free; needs docker, kind and kubectl. Your own
# kubeconfig isn't touched.
LOCAL_KUBECONFIG := $(CURDIR)/testenv/.kind-kubeconfig
e2e-local:
	kind create cluster --name bh-e2e --kubeconfig $(LOCAL_KUBECONFIG) --wait 2m
	@E2E_LOCAL_KUBECONFIG=$(LOCAL_KUBECONFIG) $(MAKE) e2e-local-test; status=$$?; \
	kind delete cluster --name bh-e2e --kubeconfig $(LOCAL_KUBECONFIG); \
	rm -f $(LOCAL_KUBECONFIG); exit $$status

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
