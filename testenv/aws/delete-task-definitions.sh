#!/usr/bin/env bash
# Deletes every revision of an ECS task definition family: deregisters the
# active ones, then deletes them all. bh registers a new revision on each
# deploy, and terraform only knows the first, so `terraform destroy` leaves
# the rest behind. Run after the destroy (make testenv-aws-down does).
#
# Usage: delete-task-definitions.sh <region> <family>
set -euo pipefail

if [ $# -ne 2 ]; then
  echo "usage: $0 <region> <family>" >&2
  exit 2
fi
region=$1
family=$2

list() {
  aws ecs list-task-definitions --region "$region" --family-prefix "$family" \
    --status "$1" --query 'taskDefinitionArns[]' --output text | tr '\t' '\n' |
    grep -E ":task-definition/${family}:[0-9]+$" || true
}

for arn in $(list ACTIVE); do
  aws ecs deregister-task-definition --region "$region" --task-definition "$arn" >/dev/null
done
count=0
for arn in $(list INACTIVE); do
  aws ecs delete-task-definitions --region "$region" --task-definitions "$arn" >/dev/null
  count=$((count + 1))
done
echo "Deleted $count revision(s) of task definition family $family in $region."
