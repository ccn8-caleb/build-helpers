#!/usr/bin/env bash
# Deletes the load balancers Kubernetes created in an EKS cluster, and waits
# until AWS has removed them. Terraform doesn't know about them: a
# LoadBalancer Service (infra-nexus's public Gateway) makes the cluster's
# cloud provider create an NLB and security groups, and if the cluster is
# destroyed first they're left behind, billed, and they stop terraform from
# deleting the VPC. Run before the destroy (make testenv-aws-down does).
#
# Flux is suspended first and the Gateways deleted, so neither recreates the
# Service. A Service of type LoadBalancer is only gone once its load
# balancer is (Kubernetes' cleanup finalizer), so waiting for the Services
# waits for the load balancers.
#
# Usage: delete-load-balancers.sh <region> <cluster>
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "usage: $0 <region> <cluster>" >&2
  exit 2
fi
region=$1
cluster=$2

kubeconfig=$(mktemp)
trap 'rm -f "$kubeconfig"' EXIT
export KUBECONFIG=$kubeconfig
aws eks update-kubeconfig --region "$region" --name "$cluster" --kubeconfig "$kubeconfig" >/dev/null

has_crd() { kubectl get crd "$1" >/dev/null 2>&1; }

if has_crd kustomizations.kustomize.toolkit.fluxcd.io; then
  for k in $(kubectl get kustomizations -A -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name} {end}'); do
    kubectl -n "${k%%/*}" patch kustomization "${k#*/}" --type merge -p '{"spec":{"suspend":true}}' >/dev/null
  done
fi
if has_crd gateways.gateway.networking.k8s.io; then
  kubectl delete gateways --all -A --wait --timeout 5m
fi

lb_services() {
  kubectl get services -A \
    -o jsonpath='{range .items[?(@.spec.type=="LoadBalancer")]}{.metadata.namespace}/{.metadata.name} {end}'
}
for s in $(lb_services); do
  kubectl -n "${s%%/*}" delete service "${s#*/}" --ignore-not-found --wait --timeout 5m
done
left=$(lb_services)
if [ -n "$left" ]; then
  echo "LoadBalancer Services still there: $left" >&2
  exit 1
fi
echo "No LoadBalancer Services left in $cluster"
