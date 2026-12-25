# AI and paid APIs

Normal runs never spend money on model or API calls.

## Offline by default

When a project declares `ai:` (init does this when it detects an LLM SDK), probaci starts a replay server per run and gives every job `OPENAI_BASE_URL`, `ANTHROPIC_BASE_URL`, `MISTRAL_BASE_URL`, `GROQ_BASE_URL` and `GOOGLE_GEMINI_BASE_URL` pointing at it. Official SDKs read these variables.

How a container job reaches the server depends on its network:

- `network: registry`: through the egress proxy.
- `network: none`, or a job with `services`: through a small relay container started next to it, whose loopback the job shares. The relay passes requests to probaci over its stdin and stdout, so no route is added and the job still reaches nothing else outside. It uses the tools image (`make tools-image`); after upgrading probaci, build that image again. Without it the job runs, and its log says that recordings are not reachable.

- A request whose recording exists (keyed by provider, method, path, query without credentials, and canonical JSON body) is answered from `.probaci/recordings/<provider>/<key>.json`.
- A request with no recording fails with HTTP 501 and a `missing-recording` failure naming the key. It never reaches the real API.
- Recordings are protected; editing one trips `recording-edited`.

To record, a person sets `ai.record: true` (a protected change), runs once with the real key provided as a declared secret, commits the recordings and turns `record` off. Only successful answers are recorded, and neither an API key in the address nor one in a header is written.

## Local model

```yaml
ai:
  mode: local
  local_model: {backend: ollama, model: llama3.2:3b}   # url defaults to http://127.0.0.1:11434/v1
```

OpenAI-compatible requests are forwarded to the local server with the model name replaced. A small local model can check that the plumbing works (requests are well-formed, responses parse, tool calls round-trip), not that answers are as good as the production model's: quality, safety behaviour, long-context recall and exact formatting differ. Other providers' APIs are not translated; record them instead.

## The eval job

```yaml
ai:
  eval:
    enabled: false            # only a person turns this on
    run: python -m evals.run
    max_usd: 5
    max_requests: 200
    timeout: 10m
    price_per_mtok_in: 3
    price_per_mtok_out: 15
    secrets: [OPENAI_KEY]
jobs:
  - {name: eval, kind: eval, tiers: [full], builtin: eval}
```

Both prices are required and must be above 0, or the config is invalid (exit 3): without them nothing would count towards `max_usd`. The eval job forwards to the real API through a meter: requests beyond `max_requests`, or after estimated spend (from each response's `usage` tokens and the configured prices) reaches `max_usd`, get HTTP 429 and fail the job. Usage is read from plain and streamed answers of the OpenAI, Anthropic and Gemini formats. A successful answer that carries no usage, or a call cancelled before its answer arrives, stops the eval, because its cost is unknown; an OpenAI chat stream carries usage only when the request sets `stream_options.include_usage`. With `max_usd` set, calls go one at a time. The script runs in a fresh copy of the project without anything other jobs added, so it must install its own packages. The last call may still take spend past the cap. Anthropic prompt-cache tokens count at 1.25 times the input price when written, 2 times for the one-hour cache, and 0.1 times when read. `enabled` is in the protected config, so an agent cannot switch it on; no flag or variable can.

## Goldens

```yaml
ai:
  goldens: {outputs: out, expect: goldens, schema: schema/answer.schema.json, rubric: goldens/rubric.yml}
jobs:
  - {name: golden, kind: golden, tiers: [pre-push], builtin: golden}
```

Tests write model outputs to `outputs/`; the `golden` builtin compares each with the file of the same path under `expect/`, subfolders included (JSON compared structurally), validates JSON outputs against the schema, and, with a rubric, scores free text by weighted regular expressions:

```yaml
min: 0.8
criteria:
  - {name: mentions refund policy, pattern: "(?i)refund", weight: 2}
  - {name: no apology loop, pattern: "(?i)sorry.*sorry", absent: true}
```

## Egress guard

Paid hosts (`ai.paid_hosts`, defaulting to OpenAI, Anthropic, Google AI, Cohere, Mistral, Groq, Together, Fireworks, DeepSeek, xAI, OpenRouter, Perplexity, Replicate, Hugging Face Inference, Azure OpenAI, Bedrock, ElevenLabs, Stripe, Twilio and SendGrid) are refused and recorded by the egress proxy. The setting decides what the run says about it, and the call is refused either way. With `ai.egress: fail` (default) any attempt fails the run with `paid-api-egress`; `warn` adds a warning; `block` leaves it in the run record only. The check runs in every tier, whether or not the config has an `egress` job, once a job installs, has `network: registry` or `open`, or the config has an `ai` section.

---

[← Docs index](../README.md#documentation)
