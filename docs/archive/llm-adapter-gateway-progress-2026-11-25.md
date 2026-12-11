# LLM Adapter Gateway — Development Progress

**Date:** 2026-11-25  
**Host:** hvm-ai  
**Repository:** llm-adapter-gateway  
**Branch:** issue-1  
**Checkpoint:** Stage 6.42.14 completed; resume at 6.42.15.

## 1. Objective and current state

Build a standalone Go HTTP gateway between the Pi coding agent and local llama.cpp/Qwen models. The gateway recognizes eligible textual tool-call candidates, validates them against the original request and converts them into OpenAI-compatible native tool calls. It never executes the tools itself.

The recursive request and response validation pipeline was completed previously. Today the JSON transformation engine was implemented and tested, and native tool-call construction was connected to `modifyResponse()`.

**The gateway still forwards the original HTTP response.** A transformation plan is prepared, but reconstruction and HTTP commitment have not yet been connected to live response handling. Streaming normalization is not implemented.

## 2. Stage inventory

| Stage | Deliverable | Status |
|---|---|---|
| 6.42.1 | Transformation contract and invariants | Complete |
| 6.42.2 | Random native tool-call ID generation | Complete |
| 6.42.3 | Identifier format, uniqueness and concurrency tests | 3 tests passed |
| 6.42.4 | Native tool-call construction | Complete |
| 6.42.5 | Native tool-call construction tests | 27 cases passed |
| 6.42.6 | Raw message transformation | Complete |
| 6.42.7 | Message transformation tests | 34 cases passed |
| 6.42.8 | Raw choice transformation | Complete |
| 6.42.9 | Choice transformation tests | 51 cases passed |
| 6.42.10 | Transactional raw response reconstruction | Complete |
| 6.42.11 | Response reconstruction tests | 46 cases passed |
| 6.42.12 | Prepare transformation plan in modifyResponse | Complete |
| 6.42.13 | Transformation plan integration tests | 16 cases passed |
| 6.42.14 | Standalone response-local ID collision validator | Compiles; full regression passes |
| 6.42.15 | Dedicated collision validator tests | Next |

## 3. Transformation contract

Only three logical fields may change for a selected choice:

- `message.content`: textual candidate becomes JSON null.
- `message.tool_calls`: absent or empty array becomes an array containing one native tool call.
- `finish_reason`: `stop` becomes `tool_calls`.

All other values, unknown metadata, choice indices and array positions must be preserved. Successful reconstruction may change whitespace, key order and escaping. No-op and failure paths must preserve the original HTTP body byte for byte. Existing native calls must never be overwritten. The nonempty-plan reconstruction is independent of the input storage and returns no partial output on error.

Eligibility, policy, tool availability and argument schema validation remain upstream preconditions. Only nonstreaming eligible assistant choices are handled by this phase.

## 4. Implemented functions in transform.go

```go
func generateToolCallID() (string, error)
func buildNativeToolCall(candidate ToolCallCandidate) (ToolCall, error)
func transformRawMessage(data json.RawMessage, call ToolCall) (json.RawMessage, error)
func transformRawChoice(data json.RawMessage, call ToolCall) (json.RawMessage, error)
func transformRawResponse(data json.RawMessage, calls map[int]ToolCall) (json.RawMessage, error)
func validateTransformationCallIDs(completion ChatCompletion, calls map[int]ToolCall) error
```

### Identifier and native call construction

- `crypto/rand` provides 16 random bytes; the identifier is `call_` plus 32 lowercase hexadecimal characters (37 characters total).
- The builder sets type `function`, preserves the validated candidate name and converts raw JSON argument bytes into a Go string. The JSON encoder performs escaping.
- Randomness alone does not guarantee uniqueness. Response-local protection has now been implemented separately.

### Raw JSON transformation

Use `map[string]json.RawMessage` rather than serializing the incomplete typed completion structures. This preserves unknown metadata and avoids converting JSON numbers to `float64`.

The message transformer rejects null, invalid or nonempty existing tool-call arrays. The choice transformer requires decoded finish reason `stop`, delegates to the message transformer and preserves the declared index.

The response transformer uses `map[int]ToolCall`, keyed by physical array position, not the declared choice index. It validates all positions before transformation, iterates the choices slice in order and returns nil data on any failure. Multiple invalid plan positions have unspecified error precedence because bounds checking iterates a map; nested transformation errors have deterministic precedence by position.

An empty plan returns the input slice directly without decoding or reconstructing it. This zero-copy no-op intentionally aliases input storage. Nonempty successful reconstruction produces independent bytes.

### Response-local collision protection

```go
func validateTransformationCallIDs(
    completion ChatCompletion,
    calls map[int]ToolCall,
) error {
    seen := make(map[string]struct{})
    for _, choice := range completion.Choices {
        for _, call := range choice.Message.ToolCalls {
            seen[call.ID] = struct{}{}
        }
    }
    for position := range completion.Choices {
        call, exists := calls[position]
        if !exists {
            continue
        }
        if _, exists := seen[call.ID]; exists {
            return fmt.Errorf(
                "tool call ID collision at choice [%d]: %q",
                position, call.ID,
            )
        }
        seen[call.ID] = struct{}{}
    }
    return nil
}
```

Reserve all upstream IDs first, then check newly generated IDs in physical choice order. Reject collisions rather than regenerate. Preserve existing duplicate IDs across different choices (the existing structural validator enforces uniqueness within a message). No global registry or shared mutable state is introduced. Invalid plan positions are checked by the response transformer, not this helper. This function is not yet integrated into `modifyResponse()` and dedicated tests are pending.

## 5. Integration into main.go

`modifyResponse()` now prepares a local plan before any body modification:

```go
calls := make(map[int]ToolCall)
// Existing response validation has already succeeded.
for position, choice := range completion.Choices {
    // Existing eligibility, extraction, parsing and candidate validation.
    // Rejected candidates continue to the next choice.
    call, err := buildNativeToolCall(*candidate)
    if err != nil {
        log.Printf("Cannot construct native tool call for choice [%d]: %v", position, err)
        return nil
    }
    calls[position] = call
}
if len(calls) == 0 {
    return nil
}
log.Printf("Transformation plan prepared: %d of %d choices",
    len(calls), len(completion.Choices))
return nil
```

This is an illustrative excerpt, not a standalone replacement for the existing function. `candidate` is declared by the existing parsing logic inside the loop.

Two integration issues were resolved today:

1. `parseToolCall()` returns `*ToolCallCandidate`, while `buildNativeToolCall()` accepts a value. Dereference at the call site (`*candidate`). This was a type mismatch, not a scope problem.
2. All eight positive plan tests initially failed because the plan was not populated correctly. The user moved the map assignment outside the condition; all 16 tests subsequently passed. Keep `calls[position] = call` after the successful construction error guard.

An invalid candidate skips only that choice. An internal construction failure aborts the complete plan and leaves the restored original HTTP body intact. Principle: fail open for proxying, fail closed for normalization.

## 6. Verification results

| Suite | Cases | Result |
|---|---:|---|
| Native ID tests | 3 top-level tests | PASS |
| Native builder | 27 | PASS |
| Raw message transformation | 34 | PASS (0.004s targeted) |
| Raw choice transformation | 51 | PASS (0.003s targeted) |
| Raw response transformation | 46 | PASS (0.007s targeted) |
| Transformation plan integration | 16 | PASS (0.003s targeted) |
| Latest full regression after collision helper | — | PASS (0.033s) |
| Full race-enabled regression after stage 6.42.11 | — | PASS (1.281s) |

The three JSON transformation layers account for 131 dedicated cases. Adding plan integration gives 147 cases. These are not totals for the entire repository.

The response suite covers 12 successful transformations, 4 no-op cases, 24 rejection cases, 4 atomicity cases (100 iterations each), and 2 memory independence cases. No partial output or input mutation was observed. Metadata and large/high-precision numeric values were preserved in the tested fixtures.

The plan integration suite verifies selected counts via logging and exact original body, headers, status and content length. It does not directly inspect plan keys or generated IDs; those must be verified after reconstruction is integrated. The latest race run predates plan integration and collision protection. No fresh coverage measurement was reported today.

## 7. Resume tomorrow: stage 6.42.15

Add deterministic unit tests for `validateTransformationCallIDs()` in `transform_test.go`. Use fixed IDs rather than waiting for a random collision.

Suggested scenarios:

- Nil and empty plans; no choices; unique generated IDs.
- Collision with upstream native ID in an earlier or later choice.
- Collision between two planned calls; nonadjacent positions.
- Multiple existing native calls; existing duplicate IDs across different choices without a new collision.
- Exact string equality, case-sensitive IDs, unordered/nonconsecutive declared indices.
- Deterministic first collision by physical position; original completion and plan unchanged.

Run:

```bash
gofmt -w transform_test.go
go test -count=1 -run '^TestValidateTransformationCallIDs$' -v
go test -count=1 ./...
```

Then continue incrementally:

1. Integrate collision validation after plan preparation; abort normalization on collision.
2. Invoke `transformRawResponse(body, calls)` without committing the HTTP body yet.
3. Validate reconstructed JSON integrity and recursive response structure; ensure the expected transformations and invariants hold.
4. Commit the validated body and synchronize `ContentLength`, `Content-Length` and affected integrity/framing/cache metadata. Review transfer encoding and trailers rather than leaving stale body-dependent metadata.
5. Extend integration tests to verify exact selected positions, generated IDs, native argument strings, unchanged unselected choices, preservation on rejection and HTTP metadata handling. Update preparation-only tests whose expected body changes after commitment.
6. Repeat full regression, race detector and vet; manually verify using Postman against the gateway.
7. Address SSE streaming separately before claiming Pi end-to-end compatibility.

## 8. Operational checkpoint

Suggested checks before the next stage or a Git commit:

```bash
git status --short
git diff --check
go vet ./...
go test -count=1 ./...
CGO_ENABLED=1 go test -race -count=1 ./...
```

Suggested commit message if the changes are not already committed:

```text
feat: prepare validated tool call transformation plans
```

No commit hash or clean working tree was confirmed at this checkpoint. No repository files were directly inspected for this report; it is based on the conversation, proposed implementations and user-reported command results.

## 9. Outstanding production concerns

- Unbounded request/response reads and resource limits (including JSON depth and numeric exponent handling).
- Sensitive candidate/argument logging in existing code; redaction or removal before production use.
- Authentication, network restrictions, upstream timeouts, compressed response handling.
- Final response validation and HTTP metadata consistency.
- SSE/streaming support and live Pi/llama.cpp end-to-end testing.
- Collision helper dedicated testing and integration.

## 10. Closing status

Five of the original eight transformation milestones are fully verified: identifier generation, native call construction, raw message transformation, raw choice transformation and complete response reconstruction. HTTP integration is in progress. HTTP metadata synchronization and end-to-end verification remain outstanding.

**Next session begins at 6.42.15. Do not skip directly to HTTP response commitment.**
