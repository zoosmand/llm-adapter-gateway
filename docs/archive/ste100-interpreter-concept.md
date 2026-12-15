# STE100 Interpreter — Research Concept

**Date:** 2026-12-14  
**Status:** Proposed research project; deferred until reliable agent–model interaction is established.  
**Working name:** `ste100-interpreter`

## 1. Vision

Establish a predictable communication boundary between probabilistic intelligence and deterministic software. The model should retain freedom to reason, select operations and construct arguments, while the communication language, validation rules and execution semantics are explicitly defined.

> Semantic freedom within a deterministic communication protocol.

Explore combining ASD-STE100 (Simplified Technical English), grammar-constrained LLM inference and a deterministic interpreter. The resulting controlled language could be human-readable, machine-interpretable and independent of a particular model.

ASD-STE100 is an inspiration, not an executable language specification. The proposed language is a domain-specific subset with additional formal syntax and semantics. Compliance with the official standard has not been assessed.

## 2. Motivation and existing evidence

Our local inference environment uses llama.cpp and Qwen2.5-Coder models (7B, 14B and 32B). Experiments with the 7B model showed that understanding a task does not necessarily imply compliance with its communication protocol.

| Controlled experiment | `auto` | `required` |
|---|---:|---:|
| Prompt tokens | 223 | 223 |
| Completion tokens | 22 | 1024 |
| Generation time | ~194 ms | ~9694 ms |
| Finish reason | stop | length |
| Native tool calls | None | None |

Only tool choice changed. The auto response contained a semantically appropriate Markdown-fenced JSON invocation; required mode produced repetitive output. Direct requests to the model-serving child reproduced the behaviour, excluding the gateway and model router as necessary causes. The root cause is not yet established.

Source inspection revealed differential Jinja template analysis, request-specific PEG construction, GBNF generation and lazy grammar activation. These mechanisms motivate investigating constrained decoding rather than relying exclusively on prompt instructions.

## 3. Proposed architecture

```text
Human / agent intent
        |
        v
LLM semantic interpretation
        |  GBNF-constrained decoding
        v
Controlled English expression
        |
        v
ste100-interpreter
  lexer -> parser -> AST -> semantic validation
        |
        v
Authorized execution plan
        |
        +--> JISP / CMBC adapter (future)
        +--> MCP or other deterministic tools (optional)
        |
        v
Structured execution result -> agent / model
```

The language definition should be the single authoritative source for both grammar generation and interpreter behaviour. The gateway should remain model-independent; model-specific adaptations and future CMBC integration should be isolated behind interfaces.

## 4. Responsibility boundary

| Probabilistic environment | Deterministic environment |
|---|---|
| Interpret intent | Define the protocol and vocabulary |
| Decide whether an operation is necessary | Parse and validate expressions |
| Select an operation and arguments | Resolve identifiers and enforce types |
| Interpret results and reason about next steps | Enforce authorization and execution limits |
| Request clarification when uncertain | Return structured results and errors |

A syntactically valid expression is not necessarily semantically correct, authorized or safe. No generated expression should be executed merely because it satisfies a grammar.

## 5. Illustrative language and AST

Example intent: check production servers for certificates expiring within ten days.

```text
SELECT ALL PRODUCTION SERVERS.
CHECK THE CERTIFICATES.
REPORT CERTIFICATES THAT EXPIRE WITHIN 10 DAYS.
```

Illustrative AST (not a JISP specification):

```json
{
  "operations": [
    {"action": "select", "resource": "server", "environment": "production"},
    {"action": "check", "resource": "certificate"},
    {"action": "report", "condition": {
      "property": "days_until_expiration",
      "operator": "less_than_or_equal",
      "value": 10
    }}
  ]
}
```

The interpreter must define scope, references, units and operation ordering explicitly. The example is not verified STE100-compliant and is beyond the minimal grammar below.

## 6. Minimal GBNF experiment

```gbnf
root ::= instruction ("\n" instruction)*
instruction ::= action " " resource "."
action ::= "CHECK" | "LIST" | "REPORT"
resource ::= "THE SERVERS" | "THE CERTIFICATES" | "THE DATABASES"
```

This toy grammar constrains surface syntax only. A production grammar should restrict action/resource combinations, typed parameters and available capabilities. Test whether a complete expression can terminate reliably, including EOS handling and token limits.

Two modes merit investigation:

- Eager grammar: every response belongs to a defined protocol, including answer, operation, clarification and completion alternatives.
- Lazy grammar: ordinary text remains unconstrained until a recognized protocol marker activates the grammar. Trigger reliability must be tested separately.

Grammar constraints do not consume prompt context directly, but they introduce sampling overhead and do not eliminate the need for semantic instructions. Controlled English is not necessarily more token-efficient than JSON.

## 7. Proposed standalone Go project

```text
ste100-interpreter/
  vocabulary/
  grammar/
  lexer/
  parser/
  ast/
  semantic/
  compiler/
    gbnf/
    jisp/
  tests/
  cmd/
```

This is a provisional layout, not an implementation commitment. Prefer a small typed language definition and a pure parser/validator before introducing execution or gateway integration. Define versioning, canonical serialization, structured errors and capability negotiation as the protocol matures.

## 8. Research and qualification plan

1. Complete the existing Qwen PEG/GBNF investigation and establish predictable agent–model interaction, including streaming and multi-turn tool results.
2. Review the official ASD-STE100 specification and applicable usage/licensing terms; identify a suitable formal subset.
3. Define a small read-only domain, vocabulary, syntax and unambiguous semantics.
4. Implement deterministic parsing, AST construction and validation in Go.
5. Generate GBNF from the same language definition and test constrained inference independently of native tool calling.
6. Compare unconstrained prompts, JSON/tool calling and controlled English on identical tasks across Qwen 7B, 14B and 32B.
7. Investigate JISP compilation and CMBC integration only after the protocol is qualified and its interface is agreed.

Measure syntax validity, semantic accuracy, successful termination, clarification behaviour, token usage, latency and grammar overhead. Include malformed input, unsupported operations, ambiguous references, unauthorized actions, incomplete output and adversarial tool results. Reject incomplete or invalid expressions before execution. Use read-only mock tools initially.

## 9. Open questions and limitations

- Which STE100 rules can be encoded in a formal grammar, and which require semantic checks?
- Is controlled English more reliable or auditable than structured JSON for our models and tasks?
- How should uncertainty, errors, completion and multi-step plans be represented?
- Can dynamic capability-specific grammars remain small and efficient?
- How should protocol versions and model capabilities be negotiated?
- What is the precise JISP/CMBC integration contract? Its formal specification has not been examined for this concept.
- Our inspected llama.cpp request handler rejects custom request grammar combined with active native tool calling. Independent controlled-language generation is therefore a candidate experiment, not established compatibility.

## 10. Decision and roadmap

Preserve this idea for future expansion. Do not divert the current gateway investigation or prematurely refactor its OpenAI-compatible path. The immediate priority remains a predictable agent–model contract; the interpreter, JISP adapter and CMBC integration are subsequent research and engineering objectives.

No implementation, standards-compliance claim or model qualification is implied by this concept document.
