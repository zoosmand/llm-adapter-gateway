# LLM Adapter Gateway — Development Progress

**Date:** 2026-11-24  
**Host:** `hvm-ai`  
**Repository:** `llm-adapter-gateway`  
**Branch:** `issue-1`  
**Resume point:** Stage 6.41.8

## 1. Objective

Build a standalone Go HTTP gateway between the Pi coding agent and llama.cpp, conservatively normalizing textual tool-call candidates into native tool calls. The gateway must preserve upstream responses when normalization is not permitted. It does not execute tools.

## 2. Completed work

| Stage | Description | Verification |
|---|---|---|
| 6.40.1 | Restore response body immediately after successful read; add duplicate-key and JSON integrity guard | Regression passed |
| 6.40.2 | Response integrity integration tests | 24/24; full suite 0.010s |
| 6.41.1 | Standalone `validateRawResponse()` root object and canonical names | Full suite 0.011s |
| 6.41.2 | Root validator unit tests | 28/28, 0.002s |
| 6.41.3 | Standalone `validateResponseFieldTypes()` | Full suite 0.010s |
| 6.41.4 | Field type unit tests and deterministic error priority | 33/33; 100 repetitions (3,300 subtests); full suite 0.011s |
| 6.41.5 | Integrate type validation into root validator; update three fixtures | 28/28; full suite 0.011s |
| 6.41.6 | Combined root name/type validation tests | 24/24; full suite 0.018s |
| 6.41.7 | Implement standalone `validateRequiredResponseFields()` | Full suite 0.011s |
| 6.41.8 | Mandatory field presence tests | Test code supplied; execution not reported |

Latest reported full regression: `go test -count=1 ./...` — PASS, 0.011s.

## 3. Current response validation design

The existing response processing path restores the original body after reading it, then invokes `validateUniqueObjectKeys(body)` before typed decoding. Invalid integrity causes normalization to be skipped while preserving the original response. The 24 integrity integration tests verified body and content-length preservation, including malformed JSON and duplicate decoded keys. These are controlled tests, not live upstream verification.

The new `response.go` validators are not yet connected to `modifyResponse()`.

```go
func validateRawResponse(data json.RawMessage) error {
    var fields map[string]json.RawMessage
    if err := json.Unmarshal(data, &fields); err != nil {
        return fmt.Errorf("invalid response object: %w", err)
    }
    if fields == nil {
        return fmt.Errorf("response must be a JSON object")
    }
    knownFields := []string{"id", "model", "choices"}
    if err := validateFieldNames(fields, knownFields); err != nil {
        return fmt.Errorf("invalid response field: %w", err)
    }
    if err := validateResponseFieldTypes(fields); err != nil {
        return err
    }
    return nil
}

func validateResponseFieldTypes(fields map[string]json.RawMessage) error {
    expectedTypes := []struct {
        name string
        jsonType string
    }{
        {"id", "string"},
        {"model", "string"},
        {"choices", "array"},
    }
    for _, field := range expectedTypes {
        value, exists := fields[field.name]
        if !exists {
            continue
        }
        if err := validateJSONType(field.jsonType, value); err != nil {
            return fmt.Errorf("invalid response field %q: %w", field.name, err)
        }
    }
    return nil
}

func validateRequiredResponseFields(fields map[string]json.RawMessage) error {
    requiredFields := []string{"choices"}
    for _, name := range requiredFields {
        if _, exists := fields[name]; !exists {
            return fmt.Errorf("missing mandatory response field: %q", name)
        }
    }
    return nil
}
```

Imports for `response.go`: `encoding/json`, `fmt`.

### Rules and decisions

- `id` and `model` are optional strings used for logging; explicit null is rejected by the type validator.
- `choices` is intended to be mandatory, non-null and an array. Empty arrays are permitted because there are no candidates.
- Mandatory presence is not yet enforced by `validateRawResponse()`.
- Unknown metadata is permitted. Canonical names are enforced, including rejection of Unicode case-fold aliases; escaped canonical keys are accepted.
- Type validation uses an ordered slice, guaranteeing priority `id`, `model`, `choices`, independent of map and JSON field order.
- Presence, type and nested validation are separate responsibilities. Presence does not imply non-null or correct type.
- Duplicate keys are handled by the preceding integrity guard, not the standalone root validator.
- This is a normalization-specific validator, not full OpenAI API conformance validation.

## 4. Resume tomorrow — Stage 6.41.8

Add the following test to `response_test.go` if not already added. Existing imports `encoding/json`, `strings`, `testing` suffice.

```go
func TestValidateRequiredResponseFields(t *testing.T) {
    tests := []struct {
        name string
        data string
        wantError string
    }{
        {"Choices_only", `{"choices":[]}`, ""},
        {"All_known_fields", `{"id":"test","model":"qwen","choices":[]}`, ""},
        {"Missing_optional_id", `{"model":"qwen","choices":[]}`, ""},
        {"Missing_optional_model", `{"id":"test","choices":[]}`, ""},
        {"Unknown_metadata", `{"choices":[],"usage":{},"timings":{}}`, ""},
        {"Escaped_canonical_field", `{"\u0063hoices":[]}`, ""},
        {"Empty_object", `{}`, `missing mandatory response field: "choices"`},
        {"ID_only", `{"id":"test"}`, `missing mandatory response field: "choices"`},
        {"Model_only", `{"model":"qwen"}`, `missing mandatory response field: "choices"`},
        {"Optional_fields_only", `{"id":"test","model":"qwen"}`, `missing mandatory response field: "choices"`},
        {"Unknown_fields_only", `{"usage":{},"timings":{}}`, `missing mandatory response field: "choices"`},
        {"Uppercase_choices", `{"Choices":[]}`, `missing mandatory response field: "choices"`},
        {"Unicode_case_variant", `{"choice\u017f":[]}`, `missing mandatory response field: "choices"`},
        {"Escaped_noncanonical_field", `{"\u0043hoices":[]}`, `missing mandatory response field: "choices"`},
        {"Null_choices", `{"choices":null}`, ""},
        {"Numeric_choices", `{"choices":123}`, ""},
        {"String_choices", `{"choices":"invalid"}`, ""},
        {"Boolean_choices", `{"choices":false}`, ""},
        {"Object_choices", `{"choices":{}}`, ""},
        {"Invalid_nested_choice", `{"choices":[null]}`, ""},
        {"Canonical_and_noncanonical_fields", `{"choices":[],"Choices":[]}`, ""},
        {"Invalid_optional_field_types", `{"choices":[],"id":null,"model":123}`, ""},
    }
    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            var fields map[string]json.RawMessage
            if err := json.Unmarshal([]byte(tt.data), &fields); err != nil {
                t.Fatalf("invalid test fixture: %v", err)
            }
            err := validateRequiredResponseFields(fields)
            if tt.wantError == "" {
                if err != nil { t.Fatalf("unexpected error: %v", err) }
                return
            }
            if err == nil { t.Fatalf("expected error: %q", tt.wantError) }
            if !strings.HasPrefix(err.Error(), tt.wantError) {
                t.Errorf("expected error prefix %q, got %q", tt.wantError, err.Error())
            }
        })
    }
}
```

```bash
go test -count=1 -run '^TestValidateRequiredResponseFields$' -v
go test -count=1 ./...
```

Expected: 22/22 subtests, including 14 presence-accepted and 8 presence-rejected inputs. Invalid values are intentionally accepted by this isolated presence check.

### Stage 6.41.9 — after tests pass

Integrate the mandatory field check after canonical names and before field types. Update existing root tests that omit `choices`; for type-specific tests, supply a valid `choices` array when necessary so the intended type error remains reachable. Rename fixtures such as `Optional_choices` to reflect the new requirement. Add tests for precedence: canonical names, then presence, then types. Do not integrate the incomplete root validator into the HTTP pipeline yet.

## 5. Remaining roadmap

- [x] Root response structure implementation and tests
- [x] Root field type implementation, tests and integration
- [x] Combined root validation tests
- [ ] Mandatory root fields — implementation done, tests and integration pending
- [ ] Individual choice structure and field types
- [ ] Nested message validation
- [ ] Native tool-call handling and null semantics
- [ ] Choice array validation and unique, nonnegative integer indices compatible with Go int decoding
- [ ] Complete root response validation integration
- [ ] Integrate into `modifyResponse()` after integrity guard and before typed decoding
- [ ] Final response integration tests

Tracker at stopping point: 6 of 15 previously defined milestones complete (40% of response structural validation only). This is not a measure of overall gateway completion.

## 6. Wider project status and limitations

Request-side raw validation and JSON integrity checks were previously integrated and tested. Tool candidate extraction, schema checks, normalization modes (disabled by default, strict, compatibility) and eligibility checks exist. No response mutation has been implemented. Streaming normalization remains unsupported. Strict mode is not an authorization mechanism for actual tool execution.

Before production, address bounded request/response reads, sensitive logging, authentication/network restrictions, timeouts, compression, numerical resource limits and schema support boundaries. Preserve unknown response metadata when implementing mutation. Ensure ineligible or structurally invalid responses are forwarded without normalization.

This checkpoint is reconstructed from the conversation and reported test output, not a fresh checkout or independent execution of the repository. No commit or deployment has been performed by this report.
