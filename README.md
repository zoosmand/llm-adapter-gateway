# LLM Adapter Gateway

LLM Adapter Gateway is a conservative HTTP reverse proxy for OpenAI-compatible chat-completion clients and local inference servers such as [llama.cpp](https://github.com/ggml-org/llama.cpp).

Some local models describe a function call as ordinary assistant text instead of returning the native `message.tool_calls` structure expected by coding agents. The gateway recognizes a narrowly defined textual representation, validates it against the original request, and reconstructs a native tool call when the conversion is unambiguous and safe.

The gateway does **not** execute tools. The client remains responsible for authorization, tool execution, and conversation management.

## Why use it?

- **Improve local-model interoperability.** Adapt textual tool-call output to the OpenAI-compatible structure expected by clients such as Pi.
- **Preserve client semantics.** Validate the candidate against the requested tools, `tool_choice`, and declared argument schema without silently weakening the request.
- **Fail safely.** Forward unsupported, ambiguous, malformed, protected, or otherwise ineligible responses without semantic rewriting.
- **Keep the inference stack independent.** Run the adapter as a small standalone process between the client and the model server.
- **Retain response metadata.** Reconstruct selected raw JSON fields while preserving unknown fields and unselected choices.
- **Use a portable standard-library implementation.** The project has no third-party Go module dependencies and can be built for the operating systems and architectures supported by Go.

## How it works

```text
OpenAI-compatible client
        |
        | POST /v1/chat/completions
        v
LLM Adapter Gateway
  1. inspects and restores the original request body
  2. forwards the request to the configured upstream
  3. validates the upstream response and HTTP representation
  4. extracts and validates an eligible textual tool call
  5. reconstructs a native tool_calls response atomically
        |
        v
llama.cpp or another compatible upstream
```

An eligible textual response may contain a single fenced JSON object such as:

````text
```json
{"name":"bash","arguments":{"command":"pwd"}}
```
````

After validation, the selected choice is converted conceptually to:

```json
{
  "finish_reason": "tool_calls",
  "message": {
    "role": "assistant",
    "content": null,
    "tool_calls": [
      {
        "id": "call_<generated-id>",
        "type": "function",
        "function": {
          "name": "bash",
          "arguments": "{\"command\":\"pwd\"}"
        }
      }
    ]
  }
}
```

Only the required fields of an eligible choice are changed. Existing native calls, unrelated response metadata, and unselected choices are preserved.

## Safety model

Normalization is intentionally narrow:

- only `POST /v1/chat/completions` request context is inspected;
- only successful, non-streaming JSON completions are eligible;
- the choice must be an assistant response with `finish_reason: "stop"`;
- existing native tool calls are never overwritten;
- truncated output, arbitrary prose, repeated blocks, duplicate JSON keys, and ambiguous candidates are rejected;
- candidate names and arguments must match a tool definition from the original request;
- generated tool-call IDs are checked for response-local collisions;
- transformation is transactional—an invalid reconstruction is never partially committed;
- protected HTTP representations, including `Cache-Control: no-transform`, encodings, signatures, ranges, and trailers, bypass normalization.

Unsupported or semantically invalid content is normally forwarded unchanged. Transport-integrity failures, such as an incomplete body that cannot be safely forwarded, remain proxy errors.

## Tool customization

Tools are not compiled into the gateway. Clients define them in each OpenAI-compatible request using the standard `tools` array. This allows different clients and workflows to expose different functions without modifying the adapter.

Example tool definition:

```json
{
  "model": "Qwen2.5-Coder-7B-Instruct-Q4_K_M",
  "messages": [
    {
      "role": "user",
      "content": "Show the current directory."
    }
  ],
  "tools": [
    {
      "type": "function",
      "function": {
        "name": "bash",
        "description": "Execute a shell command",
        "parameters": {
          "type": "object",
          "properties": {
            "command": {
              "type": "string"
            }
          },
          "required": ["command"],
          "additionalProperties": false
        }
      }
    }
  ],
  "tool_choice": "required",
  "stream": false
}
```

The gateway supports a conservative JSON Schema subset:

- `type`
- `description`
- `properties`
- `required`
- `additionalProperties`
- `items`

Supported types are `string`, `boolean`, `number`, `integer`, `object`, `array`, and `null`. Unsupported schema keywords cause normalization to be skipped rather than being silently ignored.

Function names are case-sensitive and may contain ASCII letters, digits, underscores, and hyphens, with a length of 1–64 characters.

> A valid schema does not authorize tool execution. The client must still apply its own security and approval policy.

## Normalization modes

Set `NORMALIZATION_MODE` before starting the gateway:

| Mode | Behavior |
|---|---|
| `disabled` | Default. Proxy requests and responses without textual tool-call normalization. |
| `strict` | Normalize only explicit `required` or named function choices. |
| `compatibility` | Also permit omitted or `auto` tool choice. |

`tool_choice: "none"` always prohibits normalization. A named function choice must match the textual candidate exactly.

### Linux, macOS, BSD, and other POSIX shells

```sh
NORMALIZATION_MODE=strict go run .
```

### Windows PowerShell

```powershell
$env:NORMALIZATION_MODE = "strict"
go run .
```

An unsupported mode prevents startup instead of silently selecting another policy.

## Current network configuration

The current development entry point uses these addresses in `main.go`:

```text
Listen:   172.18.10.6:8081
Upstream: http://172.18.10.6:8080
```

Adjust these development values for your environment before running the gateway on another host. Runtime flags or environment variables for the listen and upstream addresses are planned configuration improvements; they are not implemented yet.

Configure the client to use the gateway as its OpenAI-compatible base URL, for example:

```text
http://172.18.10.6:8081/v1
```

The upstream inference server continues to listen separately, for example on port `8080`.

## Health endpoint

Gateway liveness is available at:

```text
GET /health
```

Example response:

```json
{"service":"llm-adapter-gateway","status":"ok"}
```

On POSIX systems:

```sh
curl http://172.18.10.6:8081/health
```

On Windows PowerShell:

```powershell
Invoke-RestMethod http://172.18.10.6:8081/health
```

The health endpoint reports gateway liveness, not upstream readiness.

## Build and multi-platform usage

### Requirements

- Go `1.27.4`, matching `go.mod`, or a compatible Go toolchain
- An OpenAI-compatible upstream chat-completion server
- An OpenAI-compatible client when exercising the complete workflow

Build for the current platform:

```sh
go build -o llm-adapter-gateway .
```

Windows PowerShell:

```powershell
go build -o llm-adapter-gateway.exe .
```

Because the application uses the Go standard library and does not require CGO, it can also be cross-compiled. Examples:

```sh
mkdir -p dist
GOOS=linux GOARCH=amd64 go build -o dist/llm-adapter-gateway-linux-amd64 .
GOOS=linux GOARCH=arm64 go build -o dist/llm-adapter-gateway-linux-arm64 .
GOOS=darwin GOARCH=arm64 go build -o dist/llm-adapter-gateway-darwin-arm64 .
GOOS=windows GOARCH=amd64 go build -o dist/llm-adapter-gateway-windows-amd64.exe .
```

PowerShell example:

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
$env:GOOS = "windows"
$env:GOARCH = "amd64"
go build -o dist/llm-adapter-gateway-windows-amd64.exe .
Remove-Item Env:GOOS, Env:GOARCH
```

Cross-compilation establishes that a binary can be produced for a target; deployment must still provide valid network addresses, firewall rules, and access to the upstream server.

## Model generation parameters

The gateway preserves ordinary request fields while inspecting only the metadata needed for normalization. Common upstream generation parameters include:

| Parameter | Purpose |
|---|---|
| `temperature` | Controls randomness during token selection. |
| `repeat_penalty` | Penalizes previously generated tokens. |
| `repeat_last_n` | Defines the recent token window for repetition penalties. |
| `frequency_penalty` | Penalizes tokens according to their occurrence frequency. |
| `presence_penalty` | Penalizes tokens that have already appeared. |
| `max_tokens` | Establishes a hard generation limit. |
| `stop` | Terminates generation when a specified sequence is encountered. |

Support for a particular parameter depends on the upstream server and model. The gateway does not reinterpret these values.

## Verification

Run the complete test suite:

```sh
go test ./...
```

Additional project checks:

```sh
go test -race ./...
go vet ./...
gofmt -l .
git diff --check
```

The tests cover request and response validation, normalization policy, JSON Schema checks, reconstruction, generated IDs, HTTP representation safeguards, body ownership, proxy behavior, and end-to-end HTTP scenarios.

## Current limitations

- Textual normalization is non-streaming; SSE normalization is future work.
- Request and response buffering is currently unbounded.
- Listen and upstream addresses are development constants in `main.go`.
- The supported JSON Schema vocabulary is intentionally limited.
- The gateway does not provide authentication, authorization, sandboxing, or tool execution.
- Production deployments still need explicit timeout, access-control, logging, secret-handling, and resource-limit policies.

See `PROJECT_CONTEXT.md` for detailed architecture, verified checkpoints, and deferred work.

## Development documentation

- `PROJECT_CONTEXT.md` — architecture, current technical status, and handover context.
- `docs/archive/SESSION_SUMMARY.md` — durable context for work across sessions.
- `docs/DEVELOPMENT_RULES.md` — branch, review, publication, and security workflow.
- `docs/archive/llm-adapter-gateway-progress-*.md` — dated educational development checkpoints.
- `docs/archive/go-slices-and-shallow-copy.md` — Go study notes produced during development.

This is an educational engineering project. Changes are developed incrementally, explained, tested, and recorded before production-readiness claims are made.

---

&copy; 2026 Dmitry Slobodchikov
