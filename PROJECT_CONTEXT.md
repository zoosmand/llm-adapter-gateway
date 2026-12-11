# LLM Adapter Gateway — Project Context

**Handover date:** 2026-12-03  
**Current checkpoint:** 6.43.5.3.52 — Investigate llama.cpp implementation  
**Status:** Non-streaming gateway implemented and extensively tested; live native-tool-call scenario blocked upstream.

## 1. Instructions for the coding agent

This project is a collaborative learning and engineering exercise. The developer wants to understand every function and architectural decision, not simply receive generated code.

- Inspect the actual repository before making claims about implementation, signatures or line numbers. This document is historical context, not a substitute for source code.
- Work one function, experiment or verified checkpoint at a time. Preserve the numbered checkpoint convention.
- Explain purpose, inputs, outputs, ownership, failure paths and design tradeoffs before proposing changes.
- Do not edit files, commit, push, restart services, change configuration or install dependencies without explicit approval. Ask before running state-changing commands. Read-only inspection is the preferred starting point.
- Prefer small, reviewable changes and focused tests, followed by full tests, race detection, vet and formatting checks.
- Change one experimental variable at a time. Separate observations, hypotheses and verified conclusions.
- Use VS Code/Delve for interactive debugging and manually configured Postman requests for live HTTP tests. Do not generate Postman collections unless requested.
- Preserve client request semantics. Never silently weaken mandatory tool selection or execute a tool on behalf of the client.
- Maintain Markdown progress notes at the end of substantial sessions. Record unresolved issues and the next checkpoint.
- Do not expose credentials or assume access to prior ChatGPT conversations. Ask for missing information when repository inspection cannot establish it.

## 2. Purpose and scope

Build a standalone Go HTTP reverse proxy between Pi coding agent (client) and llama.cpp (local inference server). Some local models emit a tool call as ordinary assistant text rather than a native OpenAI-compatible `message.tool_calls` array. The gateway recognizes a narrowly defined textual representation, validates it against the original request, and reconstructs a native tool call when safe.

The gateway does not execute tools, invent arguments, repair arbitrary malformed JSON, or silently change the request. Pi remains responsible for executing tools and managing the conversation. The long-term goal is to support local coding models and reduce dependence on external inference, while retaining a separate review workflow if needed.

Current implementation targets non-streaming chat completions. SSE normalization is a separate future stage and is important for real Pi integration.

## 3. Environment

| Component | Last known configuration |
|---|---|
| Repository | `/home/dslobodchikov/dev/llm-adapter-gateway` |
| Branch | `issue-1` |
| Last confirmed commit | `fb4028b` — test: verify request completeness and body ownership |
| Earlier commits | `8a8b68b` — Cover validation review; `8525000` — Apply standard Go source formatting |
| Go | 1.27.4 (previously observed; verify locally) |
| Host | `hvm-ai`, Debian 13, `172.18.10.6` |
| GPU | ASUS Radeon AI PRO R9700, 32 GB VRAM, gfx1201 |
| Runtime | ROCm 7.2, Docker |
| Inference container | `llama-server`, image `hvm-ai/llama-rocm:7.2` |
| llama.cpp | 0.9.0-dev, build 12230, commit `a4d4f2fd4` |
| Upstream | `http://172.18.10.6:8080` |
| Gateway | `http://172.18.10.6:8081` |
| Debug mode | `NORMALIZATION_MODE=compatibility` |
| Active model | `Qwen2.5-Coder-7B-Instruct-Q4_K_M` |
| Other available models | Qwen2.5-Coder 14B and 32B Instruct Q4_K_M (previously unloaded) |

Last observed llama-server invocation:

```sh
/opt/llama.cpp/build/bin/llama-server \
  --models-dir /models --host 0.0.0.0 --port 8080 \
  --n-gpu-layers 99 --ctx-size 16384 --parallel 1 --models-max 1
```

Container mounts `/srv/llm/models:/models:ro`, exposes `/dev/kfd` and `/dev/dri/renderD129`, and binds port 8080 on the host address. Router autoload enabled, one model instance maximum. Jinja enabled by default; embedded model template used. No LLAMA_ARG_ environment overrides were observed. Verify all of this before relying on it.

Pi was previously tested on macOS with provider `hvm-ai`, OpenAI completions API, base URL `http://172.18.10.6:8080/v1`, context window 16384, maxTokens 4096, reasoning disabled. Earlier tests used `--no-extensions --no-skills --no-session`. Do not assume Pi is currently configured to use the gateway or that the agent reading this file is the same model as ChatGPT.

## 4. Architecture and invariants

```text
Pi / Postman
    | HTTP POST /v1/chat/completions
    v
Gateway :8081
    inspectRequest middleware
    request validation + context attachment
    httputil.ReverseProxy / Rewrite
    protectiveTransport.RoundTrip
    | unchanged request payload
    v
llama.cpp :8080
    | original HTTP response
    v
protectiveTransport: inspect original headers
    ModifyResponse: policy + eligibility + validation
    plan transformations -> reconstruct -> revalidate -> commit
    | original response OR validated normalized response
    v
Pi / Postman
```

- Fail open for unsupported or invalid semantic content: preserve original response bytes and metadata rather than guessing.
- Fail closed at transport integrity boundaries: incomplete request body is HTTP 400; upstream read/forwarding failure is a proxy error (observed 502).
- Transformation is atomic: do not commit a partially reconstructed response.
- Preserve unknown fields and unselected choices. Preserve native tool calls, IDs and opaque argument strings.
- Distinguish physical choice position from the declared choice index.
- Do not normalize incomplete generations (`finish_reason: length`), arbitrary prose, ambiguous candidates, or responses already containing native calls.
- Do not bypass `Cache-Control: no-transform` or invalidate protected representation metadata.

## 5. Implementation map

The following contracts reflect the last reviewed implementation. Exact file inventory and current signatures must be checked against the repository.

### main.go — wiring and response orchestration

`newGatewayHandler` wires `/health` and `/v1/`; `newReverseProxy` clones the default HTTP transport, sets `DisableCompression=true`, wraps it in `protectiveTransport`, sets the upstream URL in `Rewrite`, and registers `ModifyResponse`.

`/health` is gateway liveness, not upstream readiness. GET and HEAD supported; other methods rejected. Future `/ready` may check upstream availability separately.

Response processing order: early nil/protection/context checks; normalization policy; read original body; restore body for bypass; HTTP eligibility; duplicate-key check; raw response validation; typed decode; per-choice eligibility and extraction; candidate validation; build native call; validate plan IDs; reconstruct raw JSON; duplicate-key and raw validation of transformed JSON; commit HTTP response.

### request.go — request inspection

Only POST `/v1/chat/completions` is inspected. Other routes/methods and request `no-transform` bypass inspection. Read full body, restore it using `io.NopCloser(bytes.NewReader(body))`, validate duplicate keys and raw fields, decode typed request and attach it using `context.WithValue` and `requestContextKey`. Semantic validation failure forwards unchanged request without normalization context.

Read failure returns 400 `Cannot read request body\n` without contacting upstream. The HTTP server owns and closes the original inbound request body; middleware must not close it redundantly.

Known request fields: model, tools, tool_choice, stream. Validate exact canonical names; reject case-folded aliases of known fields; allow unknown fields. Tool definitions require type function, function name and parameters object; description optional. Function names use ASCII letters, digits, underscore and hyphen, length 1–64.

### completion.go — typed representations

Last reviewed types include `ChatCompletion`, `Choice`, `Message`, `ToolCall`, `FunctionCall`, `ChatCompletionRequest`, `Tool`, `ToolDefinition`, `ToolChoiceFunction`. Request tool choice and schema parameters are raw JSON. Message content is nullable. Native function arguments are a JSON-encoded string, treated as opaque when preserving existing calls. Verify pointer/value details in source.

### policy.go — normalization policy

`NormalizationMode` has disabled, strict and compatibility modes. Strict permits required/named tool selection; compatibility additionally permits auto/omitted choice. None is prohibited. Invalid mode, missing request context and streaming requests are rejected for normalization. Named tool selection must match the candidate. Do not silently rewrite tool_choice.

### parser.go — candidate extraction

`extractMarkdownJSON` accepts a single complete Markdown-fenced JSON object, after trimming surrounding whitespace; requires closing fence and valid object JSON. It does not scan arbitrary prose for commands or accept repeated blocks. Verify exact fence-header rules in source.

`parseToolCall` checks duplicate keys, validates raw candidate, and decodes name and arguments. Candidate has exactly the fields name and arguments, non-null, name string and arguments object.

### validator.go — candidate and choice validation

Candidate validation sequence: validate tool call; validate tool choice; validate arguments; validate tool schema. `findToolDefinition` returns a pointer to the matching function definition in the request slice, not a copy.

Choice eligibility requires assistant role, stop finish reason, no existing calls, and non-null, nonblank content. Only eligible candidates are considered.

### schema.go — JSON integrity and schema validation

`validateUniqueObjectKeys` uses decoder tokens and UseNumber, requires root object, detects duplicate decoded keys recursively in objects and arrays, limits depth to 64 and rejects trailing data. Known-field validation rejects aliases without rejecting unrelated metadata.

Supported schema subset: type, description, properties, required, additionalProperties, items. Unknown schema keywords rejected; null keyword values rejected. Required names unique; properties and items recursively validated. Types: string, boolean, number, integer, object, array, null; omitted type permitted. Explicit empty type rejected. Object-specific constraints require object type; items requires array type. `additionalProperties` supports boolean or schema. Integer validation uses exact numeric representation (json.Number and big.Rat); consider resource bounds for extreme exponents later.

### response.go — raw response validation

Root choices required non-null array; optional id/model strings; unknown fields retained. Each choice requires nonnegative integer index, string finish_reason, object message. Declared indices unique. Message requires role string; content optional string/null; tool_calls optional non-null array.

Native call validation: nonblank opaque ID, exact uniqueness within message, type function, valid function name, arguments string. Existing native argument strings are not required to contain valid JSON; preservation is not execution validation.

### transform.go — native call construction and raw response reconstruction

`buildNativeToolCall` generates `call_` plus 32 lowercase hex characters from 16 random bytes; type function; preserves candidate argument JSON as string. `validateTransformationCallIDs` reserves existing IDs and checks generated IDs for collisions across choices.

`transformRawMessage` permits absent or empty existing tool_calls, sets content null and inserts exactly one native call. `transformRawChoice` requires stop, transforms message, sets finish_reason tool_calls. `transformRawResponse` uses raw maps and arrays, validates selected physical positions, reconstructs only selected choices, preserves unrelated fields. Empty plan returns original data. Transformed result must pass duplicate-key and raw response validation before commit.

### transport.go — original HTTP representation protection

Inspect response before ReverseProxy strips hop-by-hop headers. Reject forwarding if Connection nominates a nonblank Content-Encoding, Content-Type or Content-Range header. Close upstream body on forwarding rejection. Attach protection reason through response request context when normalization is unsafe but forwarding remains valid.

Original response protection checks include automatic decompression, nonempty Content-Encoding, no-transform, Signature, Signature-Input, Content-Range, Trailer headers and trailers.

### response_http.go — HTTP eligibility and response commit

Later eligibility checks protect request and response no-transform directives, Signature, Signature-Input, Content-Range, Trailer headers, and final trailers. Header presence may be significant even with empty values. The Cache-Control parser handles quoted commas and escaped quotes conservatively; malformed quoted directives cause bypass.

`commitTransformedResponse` replaces body with a bytes reader, updates ContentLength and Content-Length header, initializes header map if needed, clears TransferEncoding, and deletes stale headers: Transfer-Encoding, ETag, Content-MD5, Digest, Content-Digest, Repr-Digest, Last-Modified, Accept-Ranges.

Original upstream body ownership: close after successful read; on read failure return error and let ReverseProxy close the original body. Previous tests caught redundant close on both inbound and upstream error paths. Do not reintroduce it.

## 6. Test status and development checkpoints

Last recorded automated baseline (2026-11-27): full tests pass, race tests pass, vet and diff checks clean, statement coverage 92.6%. Approximately 100 real HTTP scenarios were exercised across integration work. These are historical results, not a fresh run against the current checkout.

Key tested areas:

- Duplicate keys, canonical field names, request/response raw validation, candidate and schema validation.
- Native ID validation, random ID generation (10k sequential and 16k concurrent), collision handling and atomic reconstruction.
- Policy modes, no-transform parsing, protected headers, compressed responses, Connection-nominated headers, announced/unannounced trailers, chunked responses.
- Read failures and body ownership, complete malformed JSON versus incomplete HTTP bodies, end-to-end truncated request/response tests.
- Health endpoint routing and methods; request inspection bypass paths.

Last known commits listed in section 3. Six defensive request validation statements remained uncovered; reachability not established. Repeated/shuffled stability runs were proposed but not confirmed. Verify current state with read-only commands first:

```sh
git status --short --branch
git log -5 --oneline
go version
```

With approval, run:

```sh
go test ./...
go test -race ./...
go vet ./...
go test -cover ./...
git diff --check
gofmt -l .
```

### Live acceptance scenarios (6.43)

| Scenario | Status | Contract |
|---|---|---|
| A — ordinary response | Passed 2026-11-30 | No tools; preserve ordinary response and metadata. Displayed payload matched; no automated byte-level comparison. |
| B — textual tool call | Passed 2026-12-03 | Normalize fenced JSON into native call; preserve unrelated metadata; update HTTP framing. |
| C — existing native call | Blocked | Preserve actual upstream native call unchanged, including ID and argument string; no new ID or commit. |
| D — Pi integration | Pending | Validate real client interaction; do not assume non-streaming support is sufficient. |
| E — SSE streaming | Future | Separate design and implementation stage. |

Scenario B observed original body 731 bytes, transformed body 805 bytes, HTTP 200, Content-Length 805, chunked framing removed. Choice changed from stop/text to tool_calls/null content/one native call. Root metadata and timings retained. Debugger and Postman argument whitespace differed in copied representations; exact byte equality not independently verified. Header initialization and stale-header deletion branches were covered by automated tests, not exercised by that live response.

## 7. Current investigation — Scenario C

### 7.1 Verified gateway request path

On 2026-12-03, Delve inspection verified original POST body, restoration at reader offset zero, typed tool definition and tool_choice context, Rewrite destination, transport headers and full consumption of the restored 1199-byte request. Upstream returned HTTP 200 with chunked JSON. No structural defect observed. Independent upstream receipt of those exact bytes was not established by that inspection alone.

Direct requests to port 8080 reproduced the problem without the gateway, establishing that the gateway is not necessary to trigger it.

### 7.2 Template inspection

`GET /props?model=Qwen2.5-Coder-7B-Instruct-Q4_K_M` reported model template capabilities including tools and tool calls; BOS `<|endoftext|>`, EOS `<|im_end|>`. Default chat_format Content-only is not proof of per-request parser selection. Jinja embedded template includes system instructions, tool signatures in `<tools>`, instructions for `<tool_call>` JSON, user message, and assistant generation prefix.

`POST /apply-template` directly to port 8080 returned 200 in 15.56 ms. Rendered prompt structurally correct. It instructs the model to emit:

```xml
<tool_call>
{"name": "bash", "arguments": {"command": "ls -la"}}
</tool_call>
```

The rendered template says tools *may* be called even for required choice. Mandatory selection may be enforced outside the template. Do not assume that equal prompt token counts prove byte-identical rendered prompts or identical sampler configuration.

### 7.3 Exact current experiment request

Direct endpoint: `POST http://172.18.10.6:8080/v1/chat/completions`.

```json
{
  "model": "Qwen2.5-Coder-7B-Instruct-Q4_K_M",
  "messages": [
    {
      "role": "system",
      "content": "You are a tool-calling assistant. Return exactly one tool call enclosed in <tool_call> and </tool_call> tags. The enclosed content must be a JSON object containing name and arguments. End your response immediately after the closing </tool_call> tag. Do not generate Markdown, explanations, or any other text."
    },
    {
      "role": "user",
      "content": "Use the bash tool to list the current directory with the command ls -la."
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
          "properties": {"command": {"type": "string"}},
          "required": ["command"],
          "additionalProperties": false
        }
      }
    }
  ],
  "tool_choice": "required",
  "stream": false,
  "temperature": 0,
  "max_tokens": 1024
}
```

Do not execute the generated shell command. This is a protocol test only. Earlier experiments used repeat_penalty 1.15 and repeat_last_n 256, but those are deliberately absent from the controlled A–B–A experiment.

### 7.4 A–B–A results (6.43.5.3.51)

Only tool_choice changed between these three direct requests.

| Metric | A: required | B: auto | A: required |
|---|---:|---:|---:|
| Prompt tokens | 223 | 223 | 223 |
| Completion tokens | 1024 | 22 | 1024 |
| HTTP elapsed | 10.26 s | 299.97 ms | 10.16 s |
| Finish reason | length | stop | length |
| Native calls | absent | absent | absent |
| Repetition | yes | no | yes |
| Completion ID | chatcmpl-blNbQ4RdydTAKuw3KpMucH3anGyxfPA5 | chatcmpl-Zx7wnLWMltmBSOpKK5qLBPAu1aJmnn6X | chatcmpl-A6thxu9lDWKi4JKbJhaRkv1ZvuJfCNqQ |

Required produces alternating JSON/XML Markdown fences containing the same valid name and arguments until the token limit. Auto produces exactly one JSON Markdown block and stops. All requests HTTP 200, same build fingerprint `b12230-a4d4f2fd4`.

Earlier prompt engineering and repetition penalties altered generated text but did not solve required-mode termination. Auto output is eligible for our compatibility normalization (Scenario B), not a genuine native call (Scenario C).

**Verified:** reproducible behavioural dependency on tool_choice in this configuration. **Hypothesis:** mandatory tool selection changes grammar or sampling constraints and interferes with termination or protocol compliance. **Not verified:** exact grammar, EOG masking, parser configuration, model/tokenizer defect, or llama.cpp bug. Do not conflate these.

## 8. Resume here — 6.43.5.3.52

No gateway source or configuration changes were made during the latest investigation. Next step is read-only inspection of the exact llama.cpp source corresponding to the running build.

First verify source and revision:

```sh
docker exec llama-server \
    git -C /opt/llama.cpp rev-parse --short HEAD
```

Expected `a4d4f2fd4`. Then locate mandatory tool selection handling:

```sh
docker exec llama-server bash -lc '
    cd /opt/llama.cpp
    grep -Rn --include="*.cpp" --include="*.h" \
        "COMMON_CHAT_TOOL_CHOICE_REQUIRED" common tools/server
'
```

These commands were proposed but not yet executed. Source tree, Git metadata and symbol spelling are not confirmed. If missing, inspect available files and locate the matching revision or symbol before proceeding; do not substitute a different build without disclosure.

Trace the request field through chat-template application, grammar construction, sampler setup, EOG handling and output parsing. Inspect one relevant function at a time and explain it before any change. Compare required and auto configuration using evidence. If source inspection suggests another experiment, agree on one controlled variable first.

Possible later diagnostics (not yet approved): compare rendered prompts for both choices; inspect per-request grammar/debug logs; isolate raw generation from chat parsing; test another available model; use a controlled native response fixture for gateway acceptance if live native generation remains blocked. Clearly distinguish synthetic from live evidence.

Do not silently replace required with auto. Do not loosen response eligibility to accept length-truncated repetitions. Do not claim Scenario C passed until its preservation contract has been verified.

## 9. Backlog and production readiness

Agreed future items: SSE processing/normalization; extend typed structures only as required; investigate new RawMessage/jsontext.Value capabilities; consolidate redundant defensive checks; early no-tools bypass; configurable body-size limits. Minor cleanup: repeated tool_calls map lookup in raw message validation. Readiness endpoint is separate from liveness.

Before production, address unbounded ReadAll, request/response size limits, numeric exponent/resource limits, logging of potentially sensitive prompts and arguments, authentication and network access controls, timeout/cancellation policy, and deployment configuration. HTTP/2 and persistent connection reuse ownership behaviour were not explicitly verified in the prior HTTP/1 tests. Pi streaming behaviour and multi-turn tool response handling require dedicated tests. No production-readiness claim is made.

## 10. Handover limitations

This file is reconstructed from the collaborative conversation and recorded checkpoints, not from a fresh repository checkout or execution of tests. Exact signatures, filenames, line numbers, source revision, runtime configuration and test totals must be verified against current files. No credentials are included. Historical results are retained to avoid repeating work, but they are not a replacement for current evidence.

The developer may return to ChatGPT for architectural discussion or difficult technical questions. Keep this file and subsequent progress notes synchronized so either environment can resume the work without relying on hidden conversation history.

**Working principle:** Understand first, implement second, verify third. Πάμε σιγά σιγά.
