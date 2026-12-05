#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -ne 4 ]; then
  echo "usage: $0 CONVERSATION_ID REQUEST_ID OUTPUT_JSON MESSAGE" >&2
  exit 2
fi

routing_eval_conversation_id=$1
routing_eval_request_id=$2
routing_eval_output=$3
routing_eval_message=$4
routing_eval_base_url=${ROUTING_EVAL_BASE_URL:-http://172.17.0.2:18080}

mkdir -p "$(dirname "$routing_eval_output")"
routing_eval_started_ns=$(date +%s%N)
routing_eval_response=$(
  jq -n \
    --arg conversation_id "$routing_eval_conversation_id" \
    --arg request_id "$routing_eval_request_id" \
    --arg message "$routing_eval_message" \
    '{conversation_id:$conversation_id,request_id:$request_id,message:$message,wait_timeout_ms:30000}' |
    curl --fail --silent --show-error --max-time 35 \
      --header 'Content-Type: application/json' \
      --header "X-Request-ID: $routing_eval_request_id" \
      --data-binary @- \
      "$routing_eval_base_url/api/v1/assistant/chat"
)

for _ in $(seq 1 12); do
  routing_eval_status=$(jq -r '.status' <<<"$routing_eval_response")
  if [ "$routing_eval_status" != "in_progress" ]; then
    break
  fi
  routing_eval_response=$(
    jq -n \
      --arg conversation_id "$routing_eval_conversation_id" \
      --arg request_id "$routing_eval_request_id" \
      '{conversation_id:$conversation_id,request_id:$request_id,wait_timeout_ms:30000}' |
      curl --fail --silent --show-error --max-time 35 \
        --header 'Content-Type: application/json' \
      --header "X-Request-ID: $routing_eval_request_id" \
        --data-binary @- \
        "$routing_eval_base_url/api/v1/assistant/chat"
  )
done

routing_eval_finished_ns=$(date +%s%N)
routing_eval_duration_ms=$(((routing_eval_finished_ns-routing_eval_started_ns)/1000000))
jq -n \
  --arg request_id "$routing_eval_request_id" \
  --argjson duration_ms "$routing_eval_duration_ms" \
  --argjson response "$routing_eval_response" \
  '{request_id:$request_id,duration_ms:$duration_ms,response:$response}' >"$routing_eval_output"

jq '{duration_ms,status:.response.status,conversation_id:.response.conversation_id,answer:.response.answer,error:.response.error_message,activity:.response.activity}' "$routing_eval_output"
