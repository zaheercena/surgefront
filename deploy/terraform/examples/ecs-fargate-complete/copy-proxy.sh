#!/bin/bash
# Copies the proxy object onto EFS by running the one-shot Fargate task.
set -euo pipefail
export AWS_PAGER=""

if ! command -v aws >/dev/null 2>&1; then
  echo "The AWS CLI is required on this machine." >&2
  exit 1
fi

run=$(aws ecs run-task \
  --cluster "$CLUSTER" \
  --task-definition "$TASK_DEF" \
  --launch-type FARGATE \
  --platform-version 1.4.0 \
  --network-configuration "awsvpcConfiguration={subnets=[$SUBNET],securityGroups=[$SG],assignPublicIp=DISABLED}" \
  --output json)

task_arn=$(printf '%s' "$run" | python3 -c '
import json, sys
payload = json.load(sys.stdin)
failures = payload.get("failures") or []
if failures:
    print(failures, file=sys.stderr)
    sys.exit(1)
tasks = payload.get("tasks") or []
if not tasks:
    print("ecs run-task returned no task", file=sys.stderr)
    sys.exit(1)
print(tasks[0]["taskArn"])
')

aws ecs wait tasks-stopped --cluster "$CLUSTER" --tasks "$task_arn"

exit_code=$(aws ecs describe-tasks \
  --cluster "$CLUSTER" \
  --tasks "$task_arn" \
  --query 'tasks[0].containers[0].exitCode' \
  --output text)
reason=$(aws ecs describe-tasks \
  --cluster "$CLUSTER" \
  --tasks "$task_arn" \
  --query 'tasks[0].stoppedReason' \
  --output text)

if [ "$exit_code" != "0" ]; then
  echo "Proxy copy failed. exit=$exit_code reason=$reason" >&2
  echo "Logs: /ecs/${CLUSTER}" >&2
  exit 1
fi
