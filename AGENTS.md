# Project Poutine V2 workflow

Follow the [AI build guide](build_docs_v2/AI_BUILD_GUIDE.md) for product requirements and acceptance checks. Use this workflow for each task so completed work stays easy to review, reproduce and publish.

## Keep the interface contract current

For every UI addition, change, removal or redesign, update the affected [V2 interface inventory](build_docs_v2/Workspaces/V2_INTERFACES.md) and its linked Markdown rows in the same change. Keep stable feature keys, required behavior, English and Canadian French names and actionable hints aligned with the actual entry point. Update the corresponding label catalogues, anchors and tests. Run the catalogue and affected browser checks in the guide. Treat missing documentation or an untranslated authored control as unfinished work.

## Keep Swagger and Postman current

**API-1 is mandatory for V2.** For every new, changed, deprecated or removed HTTP operation, follow the [API contract guide](postman/README.md#maintain). Include changes behind existing URLs, such as actions, permissions, request fields, responses and errors. Update the OpenAPI source, generated Swagger document, grouped Postman reference, affected runnable collections and tests in the same change. Group by what a caller is doing. Reuse the same purpose for the Swagger tag and Postman folder.

Run `node postman/collection.mjs --write` after editing the source. Verify with `node postman/collection.mjs`, `node --test --test-isolation=none postman/api.test.mjs` and `go test -count=1 ./postman`. Run the affected service and collection checks. Missing or stale documentation blocks completion. Never add an exception to the pre-existing route backlog. Document a backlog operation when you change it.

## Prevent invalid changes

- Enforce prerequisites in the service for every write path and disable invalid actions in the UI. Explain what must be fixed first. A warning, confirmation or documented order of operations can never substitute for enforcement.
- Evaluate the resulting state. Allow an authorized change or deletion when all dependencies remain valid, even if the item is in use and the change has an impact. Remove optional associations atomically. Deleting an assigned ordinary permission group removes only its grants and memberships. Users retain their account permissions and grants from other groups.
- Block an operation that would leave a broken reference, violate a required invariant or rely on an unverifiable dependency. Test both safe removal and blocked operations, including direct requests and concurrent changes.

## Start with a baseline

- Run `git status -sb -uall` and `git branch -vv`. Identify existing edits and unpublished commits. Keep unrelated changes out of the task.
- Identify the affected services, tests and deployment steps. For long tasks, plan a commit for each independently reviewable change.

## Build and test

- Run focused tests as you work. For example, queue position changes use `go test ./internal/queueposition`. Build the affected commands and run the relevant regression suite before committing. For broad Go changes use `go build ./...` and `go test ./...` in the supported build environment.
- Exercise affected JavaScript tests and deployment checks too. Follow the [Docker setup guide](build_docs_v2/DOCKER_SETUP_GUIDE.md) for integration work. Check prerequisites and target environment before running installed tests. Keep live operations within the user's authorization.
- For documentation-only edits, verify links, examples and the diff. Record the checks run, failures and anything skipped. Distinguish local test results from installed verification.

## Keep build and test output local

- Track source, migrations, deployment definitions, reusable tests and minimal synthetic fixtures alongside their consumers. Keep required, sanitized acceptance evidence under `build_docs_v2/evidence/`.
- Use a shared Go build cache for routine runs. Use a separate temporary directory for each test that needs isolation. Put generated binaries in `bin/` and local scratch work in `.cache/` or `.local-work/`. Keep snapshots, logs, raw captures, credentials and customer data out of Git.
- Clean up task-owned temporary files, test processes and disposable resources on success and failure. Check for large leftovers after image builds or repeated test runs. Preserve installed assets, rollback files, offline dependencies and active caches. Never wipe an ignored directory just because Git ignores it.
- When adding a build or test dependency, verify a clean checkout can obtain it. Track the input or document how to generate it. Check for hidden dependencies on local files before publishing.

## Commit and publish

1. Review `git status -sb -uall` and `git diff`. Stage only intended paths with `git add -- <paths>`. Inspect `git diff --cached --stat`, `git diff --cached --check` and the staged patch for secrets, large artifacts and unrelated changes.
2. Commit completed, verified work at each reviewable checkpoint unless the user asked to leave it uncommitted. Include applicable requirement IDs. Report failed checks and any work left pending.
3. Before pushing, confirm the destination and review **all** outgoing commits with `git log --oneline '@{upstream}..HEAD'`. Check the outgoing files and history for sensitive data. Push only when authorized for that work. Stop on divergence and preserve both histories.
4. After pushing, compare `git rev-parse HEAD` with the branch SHA from `git ls-remote <remote> refs/heads/<branch>`. Run `git status -sb -uall` again. Report the commit, push status, checks and remaining changes. If work is local only, state how many commits await publication.
