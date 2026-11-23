# LLM Adapter Gateway --- Development Progress

**Date:** 2026-11-23\
**Host:** hvm-ai\
**Repository:** `/home/dslobodchikov/dev/llm-adapter-gateway`\
**Branch:** `issue-1`\
**Checkpoint:** Stage 6.39.14 verified; 6.39.15 proposed, verification pending.

## 1. Objective

Build a lightweight standalone Go HTTP reverse proxy between Pi and the local llama.cpp server. Identify textual tool-call candidates in model responses and eventually normalize eligible candidates into native OpenAI-compatible tool calls without executing tools in the gateway.

The development approach is incremental: implement one responsibility, test it independently, integrate it, and run regression tests. Understanding the implementation takes precedence over premature optimization.

## 2. Environment

-   Debian 13 host `hvm-ai`, AMD Radeon AI PRO R9700 32 GB, ROCm-based llama.cpp runtime.
-   Upstream: `http://172.18.10.6:8080`.
-   Gateway: `http://172.18.10.6:8081`.
-   Main endpoint: `/v1/chat/completions`; health: `/health`.
-   Go standard library, VS Code/Delve, manually configured Postman requests.

## 3. Established architecture

  -----------------------------------------------------------------------------------------------------------
  File                                Responsibility
  ----------------------------------- -----------------------------------------------------------------------
  main.go                             HTTP server, reverse proxy, response inspection

  completion.go                       Request and response data structures

  request.go                          Request inspection, raw JSON field validation

  parser.go                           Standalone fenced JSON extraction and candidate parsing

  policy.go                           Normalization modes and tool-choice policy

  validator.go                        Candidate eligibility, tool lookup, argument and schema checks

  schema.go                           Restricted JSON Schema validation and recursive JSON integrity checks

  request_test.go                     Request and tool validation tests
  -----------------------------------------------------------------------------------------------------------

Current normalization modes: `disabled` (default), `strict` (required or explicit named tool choice), `compatibility` (also automatic or omitted choice). `none` prohibits normalization. Streaming is not yet supported. The gateway currently inspects and validates candidates but does not rewrite responses or execute tools.

## 4. Session progress

  -----------------------------------------------------------------------------------------------------------------------------------
  Stage                   Work                                                                  Status
  ----------------------- --------------------------------------------------------------------- -------------------------------------
  6.39.1--2               Duplicate-key integrity check in middleware; eight middleware tests   Verified

  6.39.3--4               Canonical field names, including case-folding ambiguity; 13 tests     Verified

  6.39.5--6               Raw root request object validation; 19 tests                          Verified

  6.39.7--8               Root field-type validation; 26 tests                                  Verified

  6.39.9                  Integrate root type checks                                            Regression passed, 0.008s

  6.39.10                 Combined root validation and priority tests                           14/14 passed, 0.002s

  6.39.11                 Implement individual raw tool object validator                        Regression passed, 0.008s

  6.39.12                 Individual raw tool structure tests                                   26/26 passed, 0.002s

  6.39.13                 Implement semantic tool type validator                                Regression passed, 0.008s

  6.39.14                 Semantic tool type tests                                              12/12 passed, 0.002s

  6.39.15                 Integrate semantic tool type check and update two existing tests      Instructions supplied; not verified

  6.39.16                 Combined structural and semantic tool tests                           Next after verification
  -----------------------------------------------------------------------------------------------------------------------------------

Timings reflect reported terminal output, not a performance benchmark. The file records conversation evidence, not an independent inspection of the repository.

## 5. Request validation contracts

### Root request

`validateRawRequest` decodes a `map[string]json.RawMessage`, rejects nonobjects and null, checks canonical names, then invokes `validateRequestFieldTypes`.

  Recognized field   Allowed JSON type
  ------------------ -------------------
  model              string
  stream             boolean
  tools              array
  tool_choice        string or object

These fields are optional at this layer. Explicit null is rejected for recognized fields. Unknown fields are allowed, including null. Canonical case is required: `Stream` and `STREAM` are rejected, rather than silently matched by Go's traditional JSON decoder. `strings.EqualFold` also catches relevant Unicode case-folding aliases. Escaped canonical names are accepted after decoding.

`validateUniqueObjectKeys` checks duplicate decoded object keys recursively, trailing data, and a maximum nesting depth of 64. It is already called by request middleware. The new raw request validation pipeline has not yet been connected to that middleware.

### Individual tool object

`validateRawTool` requires an object with canonical mandatory `type` and `function` fields. The former must be a string, the latter an object; neither may be null. Unknown fields are currently permitted. Nested function contents are not yet checked.

`validateToolType` is verified independently:

``` go
func validateToolType(toolType string) error {
    switch toolType {
    case "function":
        return nil
    default:
        return fmt.Errorf("unsupported tool type: %q", toolType)
    }
}
```

Only the exact decoded string `function` is supported. No whitespace trimming or case conversion is performed.

## 6. Resume tomorrow --- Stage 6.39.15

If not already applied, insert the following after structural checks in `validateRawTool`, immediately before its final `return nil`:

``` go
var toolType string
if err := json.Unmarshal(fields["type"], &toolType); err != nil {
    return fmt.Errorf("cannot decode tool type: %w", err)
}
if err := validateToolType(toolType); err != nil {
    return err
}
```

Update `TestValidateRawTool` expectations:

``` go
{"Unknown_tool_type", `{"type":"custom","function":{}}`,
    `unsupported tool type: "custom"`},
{"Empty_tool_type", `{"type":"","function":{}}`,
    `unsupported tool type: ""`},
```

Run:

``` bash
go test -run '^TestValidateRawTool$' -v
go test -count=1 ./...
```

Expected: 26 existing subtests pass (3 accepted, 23 rejected inputs), and all regression tests pass.

Then proceed to **6.39.16**: add integrated tests for uppercase/mixed-case tool types, whitespace, escaped canonical value, and precedence of structural errors over unsupported type errors. Do not integrate into middleware yet.

## 7. Remaining work

1.  Validate nested function definitions: canonical name, description, parameters; require nonempty string name and object parameters for the gateway's supported subset; optional description must be a string when present. Decide handling of additional semantic fields such as strict.
2.  Traverse raw tools array and report element index on error.
3.  Detect duplicate decoded tool names; exact case-sensitive comparison is the proposed policy.
4.  Integrate nested checks into `validateRawRequest`; update the explicit `Nested_tool_not_validated_yet` test.
5.  Integrate raw validation into `inspectRequest` before typed decoding. For ineligible requests, forward original bytes unchanged without normalization context, rather than rejecting HTTP requests solely because normalization is unsupported.
6.  Middleware integration tests: exact body preservation, context presence/absence, malformed and ambiguous requests.
7.  Add raw response ambiguity checks and named-choice candidate integration tests before modifying responses.
8.  Implement surgical response normalization, retaining unknown fields and correct response metadata; then address SSE streaming.

## 8. Go and engineering lessons

-   Structural validation answers whether a value has the right shape; semantic validation answers whether its value is supported.
-   `json.RawMessage` helps inspect fields before typed decoding loses distinctions such as omitted versus explicit null.
-   Go's traditional JSON decoder can match struct fields case-insensitively and accept duplicate keys; neither behaviour is appropriate for ambiguous normalization inputs.
-   Slices have defined iteration order; map iteration order is unspecified. Use ordered slices for mandatory-check error priority.
-   Table-driven tests and `t.Run` isolate individual scenarios. Exact errors are useful for fixed deterministic diagnostics; prefixes are useful for wrapped contextual errors.
-   Test validation order with inputs containing independent defects at different layers.
-   `%q` exposes whitespace and control characters in externally supplied strings, unlike `%s`; it is not a substitute for a full logging policy.
-   `%w` preserves underlying errors for inspection; return an existing contextual error directly when another wrapper provides no useful information.
-   Repeated decoding is consciously retained for clarity: the type validator returns an error, not the decoded value. Optimize only when justified.
-   `go test -count=1 ./...` bypasses cached test results; focused `-run` tests verify the current responsibility.

## 9. Limitations and production readiness

-   No response rewriting or SSE normalization yet.
-   Raw request pipeline and nested tool validation are incomplete; current standalone validators depend on the earlier integrity check for duplicate keys.
-   The schema validator supports a conservative subset, not full JSON Schema. Unsupported constraints must not silently authorize normalization.
-   Strict policy reduces ambiguity but does not establish independent execution authorization or user intent.
-   Before production: bound request/response reads, constrain numeric exponent processing, review malformed Unicode handling, sensitive logs, authentication/network exposure, timeouts, compression and resource limits.
-   Unknown fields are preserved by design; review those that may alter semantics before allowing normalization.
-   No source checkout was inspected in preparing this checkpoint. Verification is based on shared test output; the latest integration remains unconfirmed.
