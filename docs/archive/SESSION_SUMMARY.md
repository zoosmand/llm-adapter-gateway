# LLM Adapter Gateway — Session Summary

This file provides durable context for coding-agent sessions. It is a navigation aid, not a substitute for inspecting the repository, GitHub issue, current branch, or test results.

## Start of every session

Read, in this order:

1. `docs/DEVELOPMENT_RULES.md`
2. `docs/archive/SESSION_SUMMARY.md`
3. `PROJECT_CONTEXT.md`
4. The latest `docs/archive/llm-adapter-gateway-progress-YYYY-MM-DD.md` file
5. `README.md`
6. The current GitHub issue and pull request, if any, using `gh`

Then verify the current state with read-only commands:

```sh
git status --short --branch
git log -5 --oneline
git worktree list
gh issue list --state open
gh pr list --state open
go version
```

Do not assume historical documentation describes the current checkout. Separate observations, hypotheses, historical reports, and freshly verified conclusions.

## Project purpose

The project is an educational Go HTTP reverse proxy between Pi and llama.cpp. Some local models emit textual tool-call representations instead of native OpenAI-compatible `message.tool_calls`. For eligible non-streaming responses, the gateway extracts a narrowly defined textual candidate, validates it against the original request and declared schema, and reconstructs a native tool call.

The gateway must not execute tools, invent arguments, repair arbitrary malformed JSON, weaken `tool_choice`, or transform ambiguous or incomplete output. Pi remains responsible for tool execution and conversation management.

## Core invariants

- Fail open for unsupported or semantically unsafe normalization: preserve the original response.
- Fail closed at transport-integrity boundaries such as incomplete request bodies or failed upstream reads.
- Transform atomically; never commit a partially reconstructed response.
- Preserve unknown fields, unselected choices, existing native calls, IDs, and opaque argument strings.
- Distinguish physical choice position from declared choice index.
- Do not normalize `finish_reason: "length"`, mixed prose, ambiguous candidates, streaming requests, or responses already containing native calls.
- Respect HTTP representation protection, including `no-transform`, content encoding, signatures, ranges, digests, connection-nominated protective headers, and trailers.
- Do not silently replace mandatory tool selection with automatic selection.

## Source map

- `main.go` — server wiring, health endpoint, reverse proxy, response orchestration.
- `completion.go` — typed request, response, tool, and candidate structures.
- `request.go` — request inspection, raw request validation, and context attachment.
- `policy.go` — disabled, strict, and compatibility normalization modes.
- `parser.go` — fenced JSON extraction and textual candidate parsing.
- `validator.go` — candidate, tool choice, argument, schema, and choice eligibility validation.
- `schema.go` — restricted JSON Schema validation and recursive JSON integrity checks.
- `response.go` — raw response, choice, message, and native tool-call validation.
- `transform.go` — native call generation, collision checks, and transactional reconstruction.
- `response_http.go` — HTTP transformation eligibility and response commitment.
- `transport.go` — original upstream representation protection.
- `*_test.go` — focused, integration, transport, and end-to-end tests.

## Development approach

This remains an educational project:

- Work one function, experiment, or numbered checkpoint at a time.
- Explain purpose, inputs, outputs, ownership, failure paths, and tradeoffs before changing behavior.
- Prefer small, reviewable changes and focused tests.
- Change one experimental variable at a time.
- Use actual source inspection before making implementation claims.
- Do not run state-changing commands, install dependencies, restart services, or change configuration without authorization.
- At the end of substantial work, create or update `docs/archive/llm-adapter-gateway-progress-YYYY-MM-DD.md`.

A progress report should include the issue, starting and ending checkpoints, implemented behavior, design decisions, files changed, verification actually performed, learning points, observations versus hypotheses, limitations, deferred work, and the exact next checkpoint.

## Git and GitHub workflow

The complete rules are in `docs/DEVELOPMENT_RULES.md`. Important constraints:

- Start from an up-to-date `dev` and use `issue-<number>`.
- Keep unrelated work out of the issue branch.
- Preserve misplaced tracked and untracked work with a named stash before moving it to the correct branch.
- Do not commit or push until the maintainer requests it.
- Do not rewrite shared history without explicit approval.
- Publish only the current issue branch unless direct `dev` publication is authorized.
- Open pull requests from `issue-<number>` into `dev`.
- Verify every review finding against current code; fix material findings or explain clearly why a recommendation is not appropriate.
- Merge only after approval and required testing, using the maintainer's requested merge method.
- Do not close an issue while accepted required work remains.
- Use `gh` for GitHub operations.
- Temporary worktrees may be created under a temporary directory when isolation is useful.

## Security

Never expose passwords, tokens, API keys, private keys, cookies, credentials, or confidential configuration. Do not print, log, quote, commit, push, or place secrets in issues, pull requests, comments, responses, command arguments, or files. Use `gh` authentication without reading its stored token. Redact unexpected sensitive output and notify the maintainer without reproducing the value.

## Current verified repository state

Verified when this file was created:

- Repository: `zoosmand/llm-adapter-gateway`
- GitHub default branch: `dev`
- Local branch: `issue-3`
- Open issue: `#3 — Refactore code, prepare for random testing.`
- Issue 3 currently has no body describing detailed acceptance criteria.
- Open pull requests: none.
- Go module: `llm-adapter-gateway`
- Declared and installed Go version: `1.27.4`
- Latest local commit: `b66d505` (`Merge pull request #2 from zoosmand/issue-1`)
- `docs/DEVELOPMENT_RULES.md` and this file were created locally and have not been committed or pushed.

Re-verify all of these facts at the start of a later session.

## Documented technical status

`PROJECT_CONTEXT.md` reports that non-streaming normalization is implemented and extensively tested. The latest documented technical checkpoint is `6.43.5.3.52`, a read-only investigation of llama.cpp mandatory tool-selection behavior.

The documented live A–B–A experiment found:

- `tool_choice: "auto"` produced one textual JSON call and stopped.
- `tool_choice: "required"` repeatedly emitted representations of the same call until the token limit.
- Neither response contained a genuine native `message.tool_calls` array.
- Direct requests to llama.cpp reproduced the behavior, so the gateway was not necessary to trigger it.

The suspected interaction with llama.cpp grammar, sampling, end-of-generation handling, or parsing remains a hypothesis until source inspection establishes the cause. Do not claim that the native-call preservation scenario passed.

Issue 3's title instead indicates refactoring and preparation for random testing. Its exact scope and acceptance criteria must be established from the maintainer or an updated issue before implementation begins. Do not mix the historical llama.cpp investigation into issue 3 unless the maintainer explicitly includes it.

## Known limitations and deferred work

- SSE/streaming normalization remains a separate future stage and is important for real Pi integration.
- Request and response reads need configurable bounds.
- Numeric exponent and schema complexity resource limits need review.
- Authentication, network controls, timeout policy, cancellation, deployment configuration, and sensitive logging need production hardening.
- HTTP/2, persistent connection reuse, Pi streaming behavior, and multi-turn tool responses need dedicated verification.
- `/health` is liveness, not upstream readiness.
- No production-readiness claim should be made.

## Authorization status at file creation

The maintainer requested creation of documentation files only. No commit, push, pull request, merge, issue closure, branch deletion, history rewrite, dependency installation, service restart, or test run has been requested as part of that documentation work.
