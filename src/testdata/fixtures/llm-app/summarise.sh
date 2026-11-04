#!/bin/sh
# Calls the "OpenAI" chat API through OPENAI_BASE_URL, which local-ci points at its
# replay server, and writes the structured answer for the golden check.
set -e
mkdir -p out
curl -sf -X POST "$OPENAI_BASE_URL/chat/completions" -H 'Content-Type: application/json' \
  --data '{"model":"gpt-test","messages":[{"role":"user","content":"Summarise: local CI saves money."}]}' > response.json
sed -n 's/.*"content":"\({.*}\)".*/\1/p' response.json | sed 's/\\"/"/g' > out/answer.json
test -s out/answer.json
