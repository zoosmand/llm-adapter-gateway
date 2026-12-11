# LLM Adapter Gateway — Engineering checkpoint

**Date:** 2026-11-22  
**Repository:** `/home/dslobodchikov/dev/llm-adapter-gateway`  
**Branch:** `issue-1`  
**Resume at:** Stage 6.29.1 — raw `required` array validation

## 1. Purpose and development approach

Build a standalone lightweight Go HTTP gateway between the Pi coding agent and a local llama.cpp server. The model sometimes emits textual representations of tool calls rather than native OpenAI-compatible `tool_calls`. The gateway should eventually normalize unambiguous, validated calls without executing tools itself. It currently observes and validates candidates; it does not rewrite responses.

The project is also a learning exercise: implement one small function or integration at a time, understand it in the debugger, test independently, integrate, and run regression tests. Avoid unnecessary dependencies. Use VS Code/Delve and manually constructed Postman requests; do not generate Postman collections unless requested. The local Git repository is the authoritative source code; this document is a conversation-derived checkpoint, not a verified repository snapshot.

## 2. Environment

| Component | Configuration |
|---|---|
| Host | `hvm-ai`, Debian 13, `172.18.10.6` |
| GPU | ASUS Radeon AI PRO R9700, 32 GB VRAM, ROCm 7.2 container |
| Upstream | llama.cpp router, `http://172.18.10.6:8080` |
| Gateway | `http://172.18.10.6:8081` |
| Models | Qwen2.5-Coder 7B, 14B and 32B Instruct Q4_K_M |
| Context | 16384 tokens, one parallel slot, one loaded model |
| Client | Pi coding agent, OpenAI completions API |

Upstream command used during development:

```bash
/opt/llama.cpp/build/bin/llama-server --models-dir /models \
  --host 0.0.0.0 --port 8080 --n-gpu-layers 99 \
  --ctx-size 16384 --parallel 1 --models-max 1
```

Pi initially used `http://172.18.10.6:8080/v1`; gateway testing uses port 8081. Pi configuration used contextWindow 16384, maxTokens 4096, reasoning false. Disable extensions, skills and session persistence for isolated experiments using `--no-extensions --no-skills --no-session`.

Observed model output includes fenced JSON, `<tools>` and `<function-call>` wrappers. Qwen template uses `<tool_call>` and `<tool_response>`. Root cause is not confirmed. Only standalone fenced JSON extraction is currently implemented. Pi uses streaming, which is not yet normalized.

## 3. Architecture and source layout

```text
Pi / Postman
  -> HTTP gateway :8081
     -> inspectRequest(): preserve body, decode selected request metadata,
        attach request context
     -> httputil.ReverseProxy (Rewrite / SetURL)
        -> llama.cpp :8080
     <- modifyResponse(): inspect eligible JSON responses
        -> extractMarkdownJSON()
        -> parseToolCall()
        -> validateCandidate()
        -> validateToolSchema()
     <- original response body (unchanged)
```

| File | Responsibility |
|---|---|
| main.go | HTTP server, GET /health, /v1/ proxy, response inspection |
| completion.go | Request/response and tool definition structures |
| request.go | inspectRequest middleware; typed context key |
| parser.go | Markdown extraction, candidate parsing, raw envelope checks |
| validator.go | Tool lookup, policy, arguments and schema validation |
| schema.go | JSON schema representation, structural JSON walker, schema and value validation |
| parser_test.go / validator_test.go / schema_test.go | Independent and integration tests |

Partial completion structs are for inspection only. Never marshal them back as the full response: unknown fields, usage and timing metadata would be lost. Later normalization should surgically modify raw JSON fields and maintain HTTP metadata.

### Current structures

```go
type ToolCallCandidate struct {
    Name string `json:"name"`
    Arguments json.RawMessage `json:"arguments"`
}
type JSONSchema struct {
    Type string `json:"type"`
    Description string `json:"description"`
    Properties map[string]JSONSchema `json:"properties"`
    Required []string `json:"required"`
    AdditionalProperties json.RawMessage `json:"additionalProperties"`
    Items *JSONSchema `json:"items"`
}
```

ChatCompletionRequest contains Model, Tools, ToolChoice (json.RawMessage) and Stream. Tool contains Type and Function; ToolDefinition contains Name, Description and Parameters (json.RawMessage). Response structures include ChatCompletion, Choice, Message (Content *string, ToolCalls), ToolCall and FunctionCall (Arguments string, not RawMessage, for native OpenAI representation).

## 4. Implemented validation chain

### Candidate parsing (parser.go)

`extractMarkdownJSON` trims whitespace, requires exact opening fence ` ```json\n ` and closing ` ``` ` and extracts the enclosed text. It does not detect intent reliably: an ordinary JSON example can look identical to a tool call.

```go
func parseToolCall(content string) (*ToolCallCandidate, error) {
    data := json.RawMessage(content)
    if err := validateUniqueObjectKeys(data); err != nil {
        return nil, fmt.Errorf("invalid tool call JSON: %w", err)
    }
    if err := validateRawToolCall(data); err != nil {
        return nil, err
    }
    var candidate ToolCallCandidate
    if err := json.Unmarshal(data, &candidate); err != nil {
        return nil, err
    }
    return &candidate, nil
}
```

`validateRawToolCall` decodes to `map[string]json.RawMessage`, rejects a nil map, allows only exact keys `name` and `arguments`, requires both fields, rejects explicit null values (bytes.TrimSpace + bytes.Equal), then calls `validateJSONType("string", fields["name"])` and `validateJSONType("object", fields["arguments"])`. Errors for incorrect types are wrapped as `invalid tool call name:` or `invalid tool call arguments:`. Application argument names are not restricted by the envelope parser. Empty name remains structurally valid but is rejected in semantic validation.

### Candidate validation (validator.go)

- `findToolDefinition`: look up function tool by exact name; reject nil request or unknown tool. Duplicate tool definitions still need a policy.
- `validateToolCall`: reject nil candidate and empty name, find declared tool.
- `validateToolChoice`: absent, auto and required permit a candidate; none prohibits it; named function must match. Unknown choices rejected. Explicit null is rejected. Full request policy integrity pending.
- `validateToolArguments`: reject nil candidate or absent arguments, run `validateUniqueObjectKeys`, decode map, reject nil map. Redundant decode retained intentionally for now.
- `validateCandidate`: sequentially calls the preceding tool name, choice and argument checks, wrapping errors.
- `validateToolSchema`: find tool, parse parameters, run `validateSchema`, require explicit root type object, decode arguments map and reject nil, then validate required properties, property types and additional properties. Currently called separately after validateCandidate. Direct callers should not assume this function independently checks duplicate argument keys; the current operational chain runs validateCandidate first.

### Structural JSON validation (schema.go)

`validateUniqueObjectKeys(data json.RawMessage) error` uses a json.Decoder with UseNumber. Requires root `{`, calls `walkJSONObject(decoder, 1)`, then requires EOF; rejects extra tokens or malformed trailing data.

`walkJSONObject` maintains a fresh `map[string]struct{}` for every object. For each key token, check uniqueness and walk its value. Require closing `}`. Wrap failures with the key name.

`walkJSONArray` walks each element, wrapping errors with the array index; require closing `]`.

```go
const maxJSONDepth = 64

func walkJSONValue(decoder *json.Decoder, depth int) error {
    token, err := decoder.Token()
    if err != nil { return err }
    delimiter, ok := token.(json.Delim)
    if !ok { return nil }
    if depth >= maxJSONDepth {
        return fmt.Errorf("maximum JSON nesting depth exceeded: %d", maxJSONDepth)
    }
    switch delimiter {
    case '{': return walkJSONObject(decoder, depth+1)
    case '[': return walkJSONArray(decoder, depth+1)
    default: return fmt.Errorf("unexpected JSON delimiter: %q", delimiter)
    }
}
```

**Important debugging lesson:** object/array walkers pass current depth to walkJSONValue; only opening a new container increments it. Initially both recursive calls passed `depth` instead of `depth+1`, causing depth 65 and 1000 to be accepted. Delve showed all depth values as 1. Corrected and verified. Root depth is 1, scalar values do not increase depth. Same keys in separate objects are valid; escaped equivalent keys are duplicates. UseNumber prevents float conversion while walking (e.g. 1e1000). Error wrapping can be verbose for deep inputs.

### Schema parsing and semantic validation

```go
func parseSchema(data json.RawMessage) (*JSONSchema, error) {
    if err := validateUniqueObjectKeys(data); err != nil {
        return nil, fmt.Errorf("invalid schema JSON: %w", err)
    }
    if err := validateRawSchema(data); err != nil { return nil, err }
    var schema JSONSchema
    decoder := json.NewDecoder(bytes.NewReader(data))
    decoder.DisallowUnknownFields()
    if err := decoder.Decode(&schema); err != nil {
        return nil, fmt.Errorf("invalid or unsupported schema: %w", err)
    }
    return &schema, nil
}
```

- `validateSchemaKeyword`: exact allowlist type, description, properties, required, additionalProperties, items. Unsupported keywords rejected, not silently ignored.
- `validateRawSchema`: map decode, reject nil and explicit null keywords; type must be a nonempty string when present. Recurse through properties and items. additionalProperties remains raw at this stage; its schema is parsed during semantic validation. Structural walker still checks its entire JSON for duplicate keys and depth.
- `validateSchemaType`: allows unspecified, string, boolean, number, integer, object, array, null.
- `validateSchemaStructure`: object constraints require explicit object type; items requires explicit array type. This is a deliberately restricted subset, not full JSON Schema.
- `validateSchema`: checks type and structure, recursively verifies every property and items schema, including optional unused properties. additionalProperties supports absent/true/false or a schema object which is parsed and validated recursively.
- `validateRequiredProperties`: check existence of each required name in arguments map.
- `validateJSONType`: decode with UseNumber, check Go type; integer uses exact math/big.Rat parsing and IsInt. Numeric exponent/resource bound remains outstanding. This helper on its own does not check trailing tokens; operational callers use validated raw JSON.
- `validatePropertyTypes`: validate present properties via validateValue.
- `validateAdditionalProperties`: absent/true permits, false rejects undeclared properties, object policy validates each additional property against parsed schema.
- `validateObject`: required, property types, additional properties.
- `validateValue`: type check then recurse through object/array; otherwise return success.
- `validateArray`: decode []json.RawMessage, reject nil; if Items present validate every element and wrap errors with index.

The tool schema root must explicitly declare object. Empty schema remains valid for general schema validation, but not for the tool root. Unsupported constraints must fail closed before normalization.

## 5. Progress and confirmed tests

| Stage | Result |
|---|---|
| 6.14–6.19 | Schema parsing, recursive semantic checks, supported types/structures, raw null and exact keyword checks; independently tested |
| 6.20 | Structural JSON walker; 37 subtests passed: 16 root, 12 recursive, 5 object-depth, 4 array/mixed-depth |
| 6.21 | Integrated walker into parseSchema; 7 duplicate-key integration and 2 depth boundary subtests passed |
| 6.22 | Integrated validateSchema into validateToolSchema; 3 semantic integration tests passed, including absent optional unsupported type and unused additionalProperties constraint |
| 6.23 | Explicit root object enforcement; 8 tests passed |
| 6.24 | Argument JSON integrity; 10 tests passed |
| 6.25 | Candidate JSON integrity; 7 tests passed |
| 6.26 | Exact candidate field names; 9 independent + 6 integration tests passed |
| 6.27 | Mandatory fields and null rejection; 8 independent + 4 integration tests passed |
| 6.28 | Candidate field types; 11 independent + 4 integration tests passed |
| 6.29.1 | Proposed validateRawRequired; implementation and tests not yet confirmed |

Last confirmed full regression: `go test ./...` succeeded in 0.004s after candidate field-type changes. Last focused test: `go test -v -run '^TestParseToolCallFieldTypes$'`, all four passed in 0.002s. Run the full suite again on resumption. These are user-reported terminal results, not tests run by this document's author.

## 6. Exact next step — Stage 6.29

Problem: `required` is represented as []string. JSON null array elements may silently become empty strings. Required entries must be unique strings. Empty arrays and empty property names are legal; names are case-sensitive; required names need not be listed in properties.

Stage 6.29.1 proposed adding this independent helper to schema.go (not yet integrated):

```go
func validateRawRequired(data json.RawMessage) error {
    var elements []json.RawMessage
    if err := json.Unmarshal(data, &elements); err != nil {
        return fmt.Errorf("invalid required array: %w", err)
    }
    if elements == nil {
        return fmt.Errorf("required must be a JSON array")
    }
    seen := make(map[string]struct{})
    for index, element := range elements {
        if err := validateJSONType("string", element); err != nil {
            return fmt.Errorf("required element [%d]: %w", index, err)
        }
        var name string
        if err := json.Unmarshal(element, &name); err != nil {
            return fmt.Errorf("invalid required element [%d]: %w", index, err)
        }
        if _, exists := seen[name]; exists {
            return fmt.Errorf("duplicate required property: %q", name)
        }
        seen[name] = struct{}{}
    }
    return nil
}
```

Resume by confirming whether this was added and running `go test ./...`. Then Stage 6.29.2: independent table-driven test TestValidateRawRequired. Accept `[]`, `["command"]`, `["command","timeout"]`, `["command","Command"]`, `[""]`; reject duplicate strings (including escaped equivalent names), null elements, numeric, boolean, object and array elements, null root and non-array root. Next integrate into validateRawSchema when fields["required"] exists, before decoding into JSONSchema. Test root and nested schemas, including items and additionalProperties during semantic validation. Do not mark this stage completed until confirmed.

## 7. Testing and operational troubleshooting

```bash
go test ./...
go test -count=1 ./...
go test -v -run '^TestValidateRawRequired$'  # once implemented
```

Use table-driven tests with `wantError string`: empty means success; otherwise require non-nil error containing the expected fragment. Parsing errors must return nil pointers. Check error cause, not merely existence. Integrate only after independent tests; run regression after each change; add targeted integration tests. Avoid dumping long wrapped errors for expected failures.

Postman baseline: POST `http://172.18.10.6:8081/v1/chat/completions`, Content-Type application/json:

```json
{"model":"Qwen2.5-Coder-7B-Instruct-Q4_K_M","messages":[{"role":"user","content":"Run pwd"}],"tools":[{"type":"function","function":{"name":"bash","description":"Run a shell command","parameters":{"type":"object","properties":{"command":{"type":"string","description":"Shell command to execute"}},"required":["command"],"additionalProperties":false}}}],"tool_choice":"auto","temperature":0,"max_tokens":256,"stream":false}
```

Earlier observations: model emitted fenced JSON candidate containing bash command; gateway logged extraction, name, arguments and validation. These were inspection tests; no actual tool execution or normalization. Latest strict chain has not been reconfirmed end-to-end in Postman.

## 8. Remaining roadmap / safety limitations

1. Complete required-array validation. Review schema subset and root argument integration (possibly consolidate via validateValue). Check malformed UTF-8/unpaired surrogates and numeric resource bounds; decide explicit policies.
2. Protect request and response envelopes before lossy decoding. Check duplicate keys, exact relevant protocol fields, tool definition ambiguity and tool_choice shape; preserve transparent forwarding when inspection cannot safely proceed. Do not inadvertently reject ordinary OpenAI extension fields.
3. Add explicit eligibility gates: successful nonstream completion, assistant role, appropriate finish reason, no existing native tool calls, no truncation, no mixed prose, valid request context and model/content format policy. Schema validity alone cannot establish tool-call intent. Ordinary fenced JSON examples should not automatically become executable calls. Prefer explicit tagged formats or opt-in policy for ambiguity.
4. Build surgical native tool_calls normalization preserving unknown JSON fields; generate IDs, use function.arguments as a JSON string, set finish_reason appropriately, fix content and Content-Length. Never execute commands in the gateway.
5. Implement SSE streaming separately (Pi uses it). Handle chunk boundaries, buffering and cancellation; preserve native streams and define safe fallback.
6. Production hardening: bounded request/response bodies (current io.ReadAll unbounded), timeouts, compression/encoding handling, authentication or network isolation, log redaction (current command/arguments logging can expose sensitive information), limits on numeric exponent and processing work, configuration and observability.
7. End-to-end tests with actual models and Pi, including ordinary JSON examples, ambiguous text, invalid schema, native calls and streaming; deployment documentation.

## 9. Future-session context restoration

Give this file to the assistant and say: “Continue llm-adapter-gateway from the engineering checkpoint, Stage 6.29.1. Work one small step at a time. I implement and run the tests locally.”

If local code differs from this checkpoint, inspect the actual relevant function before proposing edits. Do not assume pending code was implemented. The goal is understanding and a trustworthy adapter, not merely completing a large generated codebase.
