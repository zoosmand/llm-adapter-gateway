# Development Rules

## Branches and issue scope

- Create each implementation branch from an up-to-date `dev` branch.
- Name the implementation branch after the corresponding issue:

  ```text
  issue-<number>
  ```

  For example, issue 10 is implemented on `issue-10`.
- Keep an issue branch limited to the work accepted for that issue. Do not mix unrelated changes into it.
- If local work was started on the wrong branch:
  1. Preserve tracked and untracked files in a clearly named stash.
  2. Return to and update `dev`.
  3. Create the correct `issue-<number>` branch.
  4. Pop the stash on that branch.
  5. Resolve and verify all conflicts before continuing.

## Commits and publication

- Do not commit or push until the maintainer explicitly requests it.
- Use a concise, imperative commit subject that describes the outcome.
- Keep each commit scoped to the current issue.
- Never rewrite shared history without explicit maintainer approval.
- Publish only the current `issue-<number>` branch unless direct publication of `dev` was explicitly authorized.
- Before a requested commit or push, verify the current branch, working tree, diff scope, and publication destination.

## Pull requests

- Open the pull request from `issue-<number>` into `dev`.
- The pull request description or first comment must summarize:
  - the implemented behavior;
  - important design decisions;
  - verification performed;
  - memory impact when relevant;
  - known limitations and deferred work;
  - the corresponding issue.
- Reference the issue appropriately, using a closing reference such as `Closes #<number>` when completion of the pull request should close it.
- Read every review finding and verify it against the current code.
- Fix findings that affect correctness, security, reliability, maintainability, or meaningful resource usage.
- If a recommendation should not be implemented, explain the technical reason clearly in the pull request. Never silently ignore a review finding.
- After review changes, commit and push only when requested by the maintainer.
- After publishing requested changes, add a readable pull request comment describing what changed and how it was verified.

## Merge and cleanup

- Merge only after review approval and successful required testing.
- Use the merge method requested by the maintainer.
- After a successful merge:
  1. Comment on the corresponding issue with the final result and verification summary.
  2. Close the issue only when all accepted scope is complete.
  3. Delete the issue branch when requested.
  4. Return to `dev`.
  5. Pull the merged `dev` branch.
  6. Verify the resulting branch and working-tree state.
- Do not close an issue while required work remains.
- Record deferred work in a new issue or explicitly document it as an accepted limitation.

## Worktrees

- A temporary Git worktree may be created under a temporary directory when isolation is useful.
- A worktree must follow the same issue branch, scope, commit, publication, and review rules.
- Before creating one, check for branch and worktree conflicts.
- Report the worktree path and branch when it is created.
- Remove a temporary worktree when it is no longer needed, when requested, or when clearly safe to do so.

## Educational progress records

- At the end of substantial work, create or update a dated progress report in:

  ```text
  docs/archive/llm-adapter-gateway-progress-YYYY-MM-DD.md
  ```

- Record the issue and checkpoints, implemented behavior, design decisions, files changed, verification actually performed, learning points, observations versus hypotheses, known limitations, deferred work, and the exact next step.
- Keep historical progress reports in `docs/archive/` rather than the repository root.

## Sensitive information

- Protect passwords, tokens, API keys, private keys, credentials, cookies, confidential configuration, and all other sensitive information.
- Do not print, quote, log, commit, push, or include secrets in source files, generated files, issues, pull requests, review comments, command output, or responses.
- Do not disclose sensitive information to external or internal services or systems.
- Prefer authenticated tools such as `gh` without reading or displaying their stored credentials.
- Avoid commands that expose credential contents.
- Do not place credentials directly in command-line arguments where they may appear in shell history or process listings.
- Redact sensitive values if they appear unexpectedly in output.
- Inspect diffs for accidental secret inclusion before any requested commit or publication.
- If a suspected exposed secret is discovered, stop and notify the maintainer without reproducing the value.

## Authorization boundaries

- Do not commit, push, open or update a pull request, merge, close an issue, delete a branch, or rewrite history unless the maintainer has requested the relevant action.
- Use the GitHub CLI (`gh`) for GitHub issue, review, pull-request, and merge operations.
