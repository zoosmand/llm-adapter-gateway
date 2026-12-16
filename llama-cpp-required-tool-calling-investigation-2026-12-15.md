# llama.cpp — Native REQUIRED tool-calling investigation

**Date:** 15 December 2026  
**Status:** Primary functional milestone achieved; runtime evidence and regression tests pending.  
**Checkpoint:** 6.43.5.5.35 — Successful native REQUIRED inference evidence collection.

## 1. Executive summary

Qwen2.5-Coder-7B-Instruct-Q4_K_M repeatedly exhausted its 1024-token budget when native tool calling was required. The same request against a minimally patched llama.cpp implementation returned one correctly structured native `bash` tool call in 26 tokens, with `finish_reason: tool_calls` and no extraneous content.

Controlled grammar experiments and the native patched result strongly implicate the unrestricted content prefix in the eager REQUIRED grammar. This is a demonstrated fix for the tested request, not yet a production-qualified general fix.

## 2. Environment

- Host: hvm-ai, Debian 13, AMD Radeon AI PRO R9700 (gfx1201), ROCm 7.2.
- llama.cpp build 12230, version 0.9.0-dev, GNU 13.3.0.
- Base source revision: `a4d4f2fd4ec85ec6a0a9ece4870416c1b6cc24f5`.
- Model: `Qwen2.5-Coder-7B-Instruct-Q4_K_M.gguf`.
- Context 16384, GPU layers 99, parallel slots 1, models-max 1, verbosity 5.
- Original endpoint: `http://172.18.10.6:8080`; gateway: 8081; experimental endpoint: 8082.
- Working directory: `/srv/llm/llama-grammar-test`.

## 3. Investigation and causal evidence

1. The original native REQUIRED request produced repetitive Markdown/JSON/XML content and reached the token limit. Direct worker testing reproduced the failure, eliminating both the gateway and router as necessary causes.
2. AUTO returned fenced JSON in 22 tokens and stopped normally, but did not return native tool calls.
3. `/apply-template` produced the expected tool definitions and assistant generation prompt. REQUIRED is enforced separately from the rendered prompt.
4. Source inspection located the eager grammar construction in `common/chat-auto-parser-generator.cpp`, with supporting tool cardinality logic in `common/chat-peg-parser.cpp`.
5. The original REQUIRED root included an optional, unbounded prefix:

   ```gbnf
   root ::= "<|im_start|>assistant\n" space until-169? tool-calls
   ```

   The `until` productions allow arbitrary content before the required opening tool marker. EOS is unavailable until a complete mandatory tool call is accepted. This permits repetitive generation without progress toward the tool call. Actual rejected EOS proposals were not independently traced.
6. Raw `/completion` experiments used 223 explicit prompt tokens and an eager custom grammar. Strict grammar produced the correct tagged call in 26 tokens and stopped by EOS. Adding the unrestricted prefix reproduced the problematic behavior; repeating the strict test recovered the same output. A native-style strict grammar retaining repeated tool calls also succeeded in 26 tokens. Thus repetition in the native tool grammar was not sufficient to explain the failure.
7. A four-line source patch removed the optional content prefix specifically for REQUIRED in the applicable JSON_NATIVE path. The patched native endpoint succeeded with the original request unchanged.

### Relevant source locations

- `common/chat-auto-parser-generator.cpp`: JSON_NATIVE dispatch and `build_tool_parser_json_native` (around lines 195–236).
- `common/chat-peg-parser.cpp`: `standard_json_tools` (around lines 913–961), required vs optional section and parallel cardinality.
- `common/peg-parser.cpp` / PEG-to-GBNF conversion: exclusion grammar and `until` construction (investigation notes; confirm exact path before citing upstream).
- `common/sampling.cpp`: eager/lazy grammar setup, prefill, candidate-first sampling and acceptance.
- `src/llama-grammar.cpp`: grammar candidate masking, EOG acceptance and stack advancement.
- `tools/server/server-context.cpp`: slot initialization, token processing and termination. Slot debug snapshots can describe the previous task; do not treat the first snapshot as current request evidence.

## 4. Minimal source patch

File: `common/chat-auto-parser-generator.cpp`

```diff
@@ -233,6 +233,10 @@
         tool_start = format.per_call_start;
     }

+    if (inputs.tool_choice == COMMON_CHAT_TOOL_CHOICE_REQUIRED) {
+        return ctx.reasoning_parser + tools_parser + p.end();
+    }
+
     return ctx.reasoning_parser + p.optional(p.content(p.until(tool_start))) + tools_parser + p.end();
 }
```

Expected patched root (runtime confirmation pending):

```gbnf
root ::= "<|im_start|>assistant\n" space tool-calls
```

The patch retains reasoning parsing, tool parser and end condition. AUTO retains its original branch. The change affects both PEG parsing and generated grammar; it does not guarantee termination for arbitrary schemas or all model templates.

## 5. Isolated build and packaging

Build container: `llama-build-exp`, original image, network none, no GPU devices, `sleep infinity`. Source branch: `experiment/required-tool-no-prefix` (uncommitted patch at checkpoint).

Patch checked with `git apply --check` and `git diff --check`. CMake/Ninja incremental build: `ninja -C build -j4 -v llama-server`. Build completed in approximately 1.766 seconds. Existing UI assets were reused; no GPU backend recompilation was required.

The 18-artifact build manifest showed exactly two changes: parser generator object and common shared library. The packaged image showed exactly one change relative to baseline: the common shared library. Server executable, server implementation, inference and GGML libraries remained identical within the recorded inventory.

### Fingerprints (SHA-256)

| Artifact | Original | Experimental |
|---|---|---|
| libllama-common.so.0.9.0 | `6320ae67375f7b9ff9d5ebf0addfee0d69b7a6ca4ad21715c48dd25fc7361c2c` | `d5d443d733c342140763316903dc5996c26e36f5bec6b965b764595c673ce8e1` |
| Parser generator object (build only) | `7df309e13ba06b48ab02209ca21aab24b3b4e536831a8a187e2358a036d53296` | `41ecc0a69e89e5c19debaf24fc9dadd635eb2f20240c33bd5fc94d5a7f6dbf1e` |
| llama-server (unchanged) | `9e19b4337a894aceba462d5f80b61a0983befcdb753e71e00a7cb86b61e57408` | Same |
| libllama-server-impl.so (unchanged) | `08419360536da8105506003a289cd1efd047c10e093bd2c67774f48780865af5` | Same |

Original image ID: `sha256:8ce0ae766ec27caf06afacd16ef54bbbbe8141b701ef55e065ec640d85cf6f12`

Experimental image ID: `sha256:8a023cde6e01472f13622d6f56469d753eed03b8fd065bd26e8e2e271afb3e14`

### Dockerfile

```dockerfile
FROM hvm-ai/llama-rocm:7.2
LABEL org.opencontainers.image.title="llama.cpp REQUIRED tool calling experiment"
LABEL org.opencontainers.image.description="Remove unrestricted content prefix for required JSON_NATIVE tool calls"
LABEL org.opencontainers.image.revision="a4d4f2fd4ec85ec6a0a9ece4870416c1b6cc24f5"
COPY --chown=0:0 --chmod=0755 libllama-common.so.0.9.0 /opt/llama.cpp/build/bin/libllama-common.so.0.9.0
RUN echo "d5d443d733c342140763316903dc5996c26e36f5bec6b965b764595c673ce8e1  /opt/llama.cpp/build/bin/libllama-common.so.0.9.0" | sha256sum -c -
```

`.dockerignore`:

```
*
!Dockerfile
!libllama-common.so.0.9.0
```

```bash
cd /srv/llm
docker build --pull=false --network=none --progress=plain \
  -t hvm-ai/llama-rocm:7.2-required-no-prefix \
  llama-grammar-test/experimental-image
```

Verify the base image ID before rebuilding. `--network=none` applies to build execution steps, not necessarily metadata resolution. The overlay contains the compiled library only; source and intermediate object inside the packaged image remain original. The reported revision is therefore the base revision, not a unique patched revision.

## 6. Runtime deployment

The original and experimental containers were compared across selected runtime configuration fields. Only image ID and published host port differed.

```bash
docker create --name llama-server-exp --network llm_default \
  --device /dev/kfd:/dev/kfd \
  --device /dev/dri/renderD129:/dev/dri/renderD129 \
  --group-add 992 --restart no -e LLAMA_ARG_LOG_VERBOSITY=5 \
  -p 172.18.10.6:8082:8080 \
  -v /srv/llm/models:/models:ro \
  -v /srv/llm/llama-grammar-test:/llama-grammar-test:ro \
  --entrypoint /opt/llama.cpp/build/bin/llama-server \
  hvm-ai/llama-rocm:7.2-required-no-prefix \
  --models-dir /models --host 0.0.0.0 --port 8080 \
  --n-gpu-layers 99 --ctx-size 16384 --parallel 1 --models-max 1
```

Original server stopped gracefully (router and worker exit code 0). GPU memory fell from 6,220,345,344 to 544,243,712 bytes; no KFD processes remained. Experimental router started successfully and mapped the patched library; runtime checksum passed. Router-only VRAM was 544,284,672 bytes. After the operator restored firewall rules with `iptables-restore < /etc/iptables/rules.v4`, health returned HTTP 200 and model discovery listed all three models unloaded. The specific firewall rule responsible was not identified. Do not blindly repeat firewall restoration; it can affect Docker networking and other services.

## 7. Decisive native experiment

Original request: `requests/native-required.json`.
SHA-256: `e7b1b463c59a20b96fab54ecb7aa9a613c7d76a6fd34f97f99ecdc2f816282cb`.

Request content (formatting below is illustrative; use saved original bytes for reproduction):

```json
{"model":"Qwen2.5-Coder-7B-Instruct-Q4_K_M","messages":[{"role":"system","content":"You are a tool-calling assistant. Return exactly one tool call enclosed in <tool_call> and </tool_call> tags. The enclosed content must be a JSON object containing name and arguments. End your response immediately after the closing </tool_call> tag. Do not generate Markdown, explanations, or any other text."},{"role":"user","content":"Use the bash tool to list the current directory with the command ls -la."}],"tools":[{"type":"function","function":{"name":"bash","description":"Execute a shell command","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"],"additionalProperties":false}}}],"tool_choice":"required","stream":false,"temperature":0,"max_tokens":1024}
```

```bash
cd /srv/llm/llama-grammar-test
curl --noproxy '*' --silent --show-error --fail-with-body --max-time 180 \
  -H 'Content-Type: application/json' \
  --data-binary @requests/native-required.json \
  --output runtime/native-required-exp-response.json \
  --write-out 'HTTP status: %{http_code}\nTotal time: %{time_total}s\n' \
  http://172.18.10.6:8082/v1/chat/completions
```

Observed HTTP 200, total time 1.483598 s, response 790 bytes. Native choice:

```json
{"finish_reason":"tool_calls","index":0,"message":{"role":"assistant","content":"","tool_calls":[{"type":"function","function":{"name":"bash","arguments":"{\"command\": \"ls -la\"}"},"id":"jWfd3xy1PsWYHG4ysmj9eu3VaNHGb6ia"}]}}
```

No command was executed by this inference test. The response merely requests a tool call.

| Metric | Original native REQUIRED | Custom native-style strict | Patched native REQUIRED |
|---|---:|---:|---:|
| Prompt tokens | 223 | 223 | 223 |
| Cached prompt tokens | 222 | 222 | 0 |
| Completion tokens | 1024 | 26 | 26 |
| Generation ms | 9693.517 | 251.599 | 340.348 |
| Native tool calls | No | N/A (raw completion) | Yes |
| Finish | length | EOS | tool_calls |

Patched usage: 249 total tokens; prompt evaluation 118.914 ms. System fingerprint `b12230-a4d4f2fd4`. Token reduction 97.46%; observed generation time ratio 28.48x. Different cache conditions make this a functional comparison, not a controlled throughput benchmark.

## 8. Evidence inventory and tomorrow's first steps

Host evidence under `/srv/llm/llama-grammar-test/`:

- `experimental-image/required-tool-no-prefix.patch`, replacement library, Dockerfile, `.dockerignore`, `docker-build.log`.
- `experimental-image/llama-build-before.sha256`, `llama-build-after.sha256`, `llama-image-after.sha256` (18 entries each).
- `runtime/original-container.json`, `original-image.json`, `experimental-image.json`, `experimental-container.json`.
- `requests/native-required.json`, `runtime/native-required-exp-response.json`.
- `runtime/native-required-exp.log` — capture was requested; completeness and existence still to be checked.
- Raw grammar and tokenization evidence under `grammars/`, `prompts/`, `requests/`.

### Resume at 6.43.5.5.35 — before another inference

Stop live log capture if still running. Inspect and preserve current evidence:

```bash
cd /srv/llm/llama-grammar-test
wc -lc runtime/native-required-exp.log
grep -inE 'grammar|prefill|stopped by|parsed message|prompt eval time|eval time' \
  runtime/native-required-exp.log
```

Verify router and worker mappings:

```bash
docker exec llama-server-exp bash -c '
for p in /proc/[0-9]*; do
  [ "$(cat "$p/comm" 2>/dev/null || true)" = llama-server ] || continue
  echo "=== PID ${p##*/} ==="
  tr "\0" " " < "$p/cmdline"; echo
  grep libllama-common "$p/maps"
done
sha256sum /opt/llama.cpp/build/bin/libllama-common.so.0.9.0'
```

Preserve evidence hashes after log capture is closed:

```bash
sha256sum requests/native-required.json \
  runtime/native-required-exp-response.json \
  runtime/native-required-exp.log \
  experimental-image/required-tool-no-prefix.patch \
  experimental-image/libllama-common.so.0.9.0 \
  > runtime/native-required-exp-evidence.sha256
```

Pending acceptance criteria: explicit EOS log confirmation, current generated grammar confirmation, worker library mapping. If slot snapshot is stale, use a subsequent identical warm request and correlate task IDs. Preserve the first response and log under their existing names; use new filenames for repeats.

### Regression plan (not yet executed)

- Repeat identical REQUIRED request with warm model; compare semantic response and termination.
- AUTO and ordinary no-tool conversation; AUTO fenced JSON is a known baseline limitation, not a promised fix.
- Multiple declared tools, named choice, parallel_tool_calls false, sequential calls and tool results.
- Streaming, larger 14B/32B models, reasoning and wrapped tool formats.
- Gateway scenario C: native response preservation, then Pi integration.
- Consider a clean source rebuild and upstream regression test before production adoption.

## 9. Operational state and rollback

Last observed state: original `llama-server` stopped; experimental `llama-server-exp` running with 7B inference completed; isolated `llama-build-exp` retained. Port 8080 service is interrupted. No evidence that it has been restored since the successful test.

If the original endpoint is needed overnight, stop the experiment and restore the original (after preserving evidence where possible):

```bash
docker stop --timeout 30 llama-server-exp
docker start llama-server
curl --noproxy '*' --fail-with-body --max-time 5 http://172.18.10.6:8080/health
```

Do not remove either container or the build evidence. If restoring the baseline, worker mapping verification will need a fresh experimental startup and request tomorrow. Both endpoints lack API authentication; restrict access to trusted networks. Verbosity 5 can expose prompts and tool arguments; protect logs and restore normal verbosity after investigation.

## 10. Conclusion

The successful native response supports our architectural principle: **semantic freedom within a deterministic communication protocol**. The model was unchanged; correcting the communication constraints resolved this observed failure. This is a foundation for the gateway, CMBC integration and controlled-language interpreter work, not a claim that those integrations are complete.

Report compiled from the investigation conversation and reported terminal outputs. Host files were not independently accessed or rehashed while preparing this report. Exact runtime grammar and EOS evidence for the patched request remain pending; binary equivalence is limited to the recorded inventory.
