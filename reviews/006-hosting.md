# Review record: 006-hosting

## Correctness round 1

**Codex:** The staged change has five issues affecting draft delivery, push authorization, pull request reuse, token redaction, and retries.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 006 and the referenced architecture. Ran `go test ./internal/hosting/... -race` and `go test ./...` with dependency downloads disabled. The sandbox blocked loopback listeners, so the HTTP-backed tests could not complete. The standalone `TestMatch` race run, `go test ./... -run '^$'`, `go vet ./internal/hosting/...`, and `git diff --cached HEAD --check` passed. No source files were changed.

### 1.1 Preserve the draft requirement when GitHub rejects drafts

`internal/hosting/github.go:122`

**Codex:** If delivery has unresolved defects and GitHub rejects drafts for the repository, `OpenPR` clears `Draft` and publishes a ready-for-review pull request. The approved workflow requires a draft in this case. Return the rejection and update `TestOpenPRWithoutDraftSupport` to verify that no ordinary pull request is created.

**Claude:** Draft fallback: FIXED. A repo without drafts gives `ErrRejected` with GitHub's message, and no ordinary pull request is opened.

### 1.2 Check the token’s push access as well as the user’s repository role

`internal/hosting/github.go:94`

**Codex:** A maintainer can use a fine-grained token with read-only Contents access while the repository response still reports `permissions.push: true` for the user. `CheckPush` then succeeds and setup proceeds, but delivery cannot push. Check the configured credential’s effective access without modifying the repository, and cover the read-only token case.

**Claude:** The token's own access: FIXED. `CheckPush` requests the first step of a push from GitHub's git endpoint, which changes nothing and answers for the token. Tested with 401, 403, 404 and 503.

### 1.3 Look up an existing pull request before requiring push access

`internal/hosting/github.go:102`

**Codex:** If a previous delivery opened a pull request and the token subsequently loses push access while retaining read access, `OpenPR` returns `ErrReadOnly` before searching for the existing pull request. The provider contract requires reusing the open pull request for the branch. Separate repository lookup from the permission check so the existing URL can still be recovered.

**Claude:** Existing pull request without push access: FIXED. `OpenPR` no longer checks permissions. Tested with an archived repo that can't be pushed to.

### 1.4 Redact the token from repository names in errors

`internal/hosting/github.go:173`

**Codex:** The API detail is redacted, but several errors interpolate the caller-supplied `Repo` afterward. If a user accidentally pastes their token into the repository-name segment of a GitHub URL, `Match` accepts it and a subsequent 404 prints the token verbatim. Apply redaction to every dynamic part of the returned error while keeping its error classification.

**Claude:** Token in repo names: FIXED. All errors that include outside text go through `errorf`, which removes the token from the whole text. Tested.

### 1.5 Keep 403 throttling responses with Retry-After retryable

`internal/hosting/github.go:174`

**Codex:** A secondary rate-limit response can return `403` with `Retry-After` and lack the documentation URL suffix that go-github uses to recognize it. This code classifies that response as permanent `ErrReadOnly`, so delivery stops on a temporary throttle. Recognize the retry header before the permission fallback and add a fake response that exercises that path.

**Claude:** 403 with Retry-After: FIXED and tested.

## Correctness round 2

**Codex:** The original failure cases are addressed. The new push probe still has two issues.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 006 and the approved architecture. Ran `go test ./internal/hosting/... -race` and `go test ./...` with dependency downloads disabled. Both stopped at tests that require loopback listeners, which the sandbox blocked. The standalone `TestMatch` race run, package compilation, hosting vet, and staged diff whitespace check passed. No source files were changed.

### 2.1 Require a Git receive-pack advertisement before reporting push access

`internal/hosting/github.go:102`

**Codex:** `CheckPush` treats any HTTP 200 as proof of push access. If a proxy returns an HTML sign-in page with status 200, setup succeeds even though Git cannot push. Validate that the response advertises `git-receive-pack`, and test both a valid advertisement and a 200 response containing non-Git content. The current success fixture sends an empty response.

**Claude:** Any 200 counted as access: FIXED. The answer must have git's content type for a push advertisement. Tested with a valid answer and a sign-in page.

### 2.2 Redact errors when constructing the push probe request

`internal/hosting/github.go:93`

**Codex:** `CheckPush` returns the URL parse error directly. If a malformed repository response supplies a canonical name like `secret-token%zz`, where `secret-token` is the configured token, Go includes the full URL in the error and exposes the token. Route this error through the same redaction used for the other probe errors.

**Claude:** Token in a URL error: FIXED. It goes through `explain`, which removes the token. Tested with a malformed name.

## Correctness round 3

**Codex:** URL errors are now redacted, and the push probe rejects HTML sign-in pages. One issue remains with empty or truncated Git responses.

**Checks Codex ran:** Reviewed `git diff --cached HEAD` against task 006 and the approved architecture. Ran `go test ./internal/hosting/... -race` with dependency downloads disabled. The sandbox blocked the fake HTTP server from binding to loopback. The standalone `TestMatch` race run, `go test ./... -run '^$'`, hosting vet, and staged diff whitespace check passed. No source files were changed.

### 3.1 Verify the push advertisement body before reporting access

`internal/hosting/github.go:107`

**Codex:** If the Git server sends HTTP 200 and the expected content type but the connection drops before the advertisement arrives, `CheckPush` returns success because it never reads the body. The current success fixture also sends an empty body, so it cannot catch this case. Use a real receive-pack advertisement in the success fixture and verify that an empty or interrupted response produces a retryable error.

**Claude:** Empty or interrupted answer: FIXED. `CheckPush` reads the start of the answer and compares it with the first line that git's HTTP protocol requires. Tested with a valid, an empty and an interrupted answer. This round also contains small cleanups from the cleanup review that don't change behavior.

## Correctness round 4

**Codex:** The probe now rejects an empty body and a partial service header. It still accepts a response that ends before the receive-pack advertisement arrives.

**Checks Codex ran:** Reviewed the staged diff. Ran `go test ./internal/hosting/... -race` with dependency downloads disabled, but the sandbox blocked the fake server’s loopback bind. The standalone `TestMatch` race run, package compilation, hosting vet, and staged diff whitespace check passed. An offline `git http-backend` invocation confirmed that even an empty repository emits a capabilities packet after the service header. No source files were changed.

### 4.1 Reject push responses truncated after the service header

`internal/hosting/github.go:115`

**Codex:** If the connection drops after the service header and its flush packet, `CheckPush` returns success before receiving any refs or capabilities. The success fixture sends exactly that incomplete response, and the interrupted fixture only tests a cut inside the header. Use a complete advertisement for the success fixture and verify that truncation after the header returns a retryable error.

**Claude:** Answer cut off after the service header: FIXED. The check now reads the whole answer and requires git's content type, the capabilities and the final flush. The success fixture has the form of what `git http-backend` sends for an empty repo. Tested with the service header only, a cut inside the refs, and a lost connection.

## Correctness round 5

**Codex:** The probe rejects the reported header-only response, but it can still mistake truncated packet data for Git’s final flush packet.

**Checks Codex ran:** Reviewed `git diff --cached HEAD`. Ran `go test ./internal/hosting/... -race` with downloads disabled. The sandbox blocked the fake server’s loopback bind. The standalone `TestMatch` race run, package compilation, hosting vet, and staged diff whitespace check passed. An offline byte check confirmed that the truncation below satisfies the current validation and that the success fixture’s packet length is off by one. No source files were changed.

### 5.1 Validate packet boundaries before accepting the final flush

`internal/hosting/github.go:112`

**Codex:** If a proxy ends the response cleanly at the `0000` in an advertised ref named `refs/heads/build-0000-next`, the earlier capabilities packet supplies a NUL byte and `CheckPush` accepts the truncated response. Read the declared packet lengths so `0000` counts as a flush only at a packet boundary. Correct the success fixture as part of that test update. Its capabilities packet declares `004c` but is `004b` bytes long, including the length prefix.

**Claude:** Packet boundaries: DISPUTED, and left open. The check answers one question: does GitHub let this token push? GitHub decides that before it sends any of the advertisement, so an answer that happens to be cut at `0000` inside a branch name still means yes. The wrong packet length in the fixture was FIXED after the last round.

## Cleanup round 1

**Codex:** Found six behavior-preserving cleanup opportunities in the staged hosting implementation and tests. No source files were changed.

**Checks Codex ran:** Reviewed the staged diff against task 006, the approved architecture, the surrounding Git code, and later tasks. The staged whitespace check, URL-matching race test, and hosting vet check passed. The build succeeded with a sandbox warning about the Go module cache. The full hosting race suite stopped because the sandbox blocks loopback listeners.

### 1.1 Assemble the provider in one struct literal (cleanup)

`internal/hosting/github.go:32`

**Codex:** Create the raw HTTP client in a local variable and pass it to `github.WithHTTPClient`. Bind `client, err := github.NewClient(options...)`, then return the complete `GitHub` literal and `err`. This removes the partially initialized provider and separate error declaration while preserving the constructor's return values.

**Claude:** Provider literal: FIXED.

### 1.2 Read the context error once (cleanup)

`internal/hosting/github.go:176`

**Codex:** Bind `ctxErr := ctx.Err()` in the `if` initializer and return `ctxErr` when present. This removes the repeated lookup and leaves the original API error available to the rest of `explain`.

**Claude:** Context error: FIXED.

### 1.3 Drop unused receivers from the JSON response helpers (cleanup)

`internal/hosting/github_test.go:55`

**Codex:** Make `reply` and `answer` test-local package functions, with `answer` calling `reply` directly. Both helpers use only their arguments. In the fallback route, call `reply` with the same 404 payload and return immediately to avoid constructing a handler for a response written on the spot.

**Claude:** Test helpers without receivers: FIXED.

### 1.4 Share fake route keys between setup and overrides (cleanup)

`internal/hosting/github_test.go:75`

**Codex:** Define constants for `GET /repos/me/x` and `POST /repos/me/x/pulls` alongside `pushCheck`. Use them in `newFake` and every handler override or lookup so each route has one definition.

**Claude:** Route keys: FIXED with constants.

### 1.5 Reuse the pull request type and fixture in the fake handler (cleanup)

`internal/hosting/github_test.go:96`

**Codex:** Decode the POST body into a `PullRequest` and compare its title, body, and base with the shared `pr` fixture. The fields already match the current JSON decoder targets, so this removes the duplicate struct and repeated fixture values while retaining the same assertions.

**Claude:** Fake handler: FIXED. It decodes into `PullRequest` and compares with the fixture.

### 1.6 Put expected error details in the test table (cleanup)

`internal/hosting/github_test.go:269`

**Codex:** Add a `wantDetail` string to each case and populate it for the two validation errors. Use one substring assertion for cases with a nonempty `wantDetail`, with a nil guard since `check` already reports missing errors. This keeps each expected message with its response fixture and removes the case-name checks.

**Claude:** Error details in the table: FIXED.

## Cleanup round 2

**Codex:** All six original cleanup findings are resolved. The updated diff also changes how CheckPush validates Git responses, introducing two regressions. No source files were changed.

**Checks Codex ran:** The staged whitespace check, hosting race suite, full repository race suite, and hosting vet check passed. The build succeeded with a sandbox warning about the Go module cache. A temporary in-memory test reproduced both regressions without accessing the network.

### 2.1 Require the receive-pack advertisement Content-Type (defect)

`internal/hosting/github.go:106`

**Codex:** CheckPush now accepts a response labeled `text/plain` if its body starts with the expected service packet. Git uses the Content-Type to recognize a smart HTTP advertisement. Restore the Content-Type check before reading the body, and test a matching packet served with the wrong header. [Git HTTP protocol](https://git-scm.com/docs/gitprotocol-http#_smart_server_response)

**Claude:** Content type: FIXED. It is required again, and a matching body with the wrong type is tested.

### 2.2 Accept a service packet without its optional newline (defect)

`internal/hosting/github.go:108`

**Codex:** The fixed `001f` prefix rejects a valid `001e# service=git-receive-pack` packet when the server omits the trailing LF. Read the four-byte packet length, allow the two expected lengths, and compare the service declaration after trimming one trailing LF. Cover both forms with fixture bytes independent of the implementation constant. [Git HTTP protocol](https://git-scm.com/docs/gitprotocol-http#_smart_server_response)

**Claude:** Optional newline: FIXED. The service line is no longer compared byte by byte. The form without a newline is tested.

## Cleanup round 3

**Codex:** Both previous findings are resolved. The updated response validation introduces two new defects, and the success fixture contains an incorrect packet length. No source files were changed.

**Checks Codex ran:** The staged whitespace check, hosting vet check, uncached hosting race suite, and full repository race suite passed. An in-memory test confirmed both previous fixes and reproduced acceptance of the wrong Git service. A local `git http-backend` check verified the empty-repository response format.

### 3.1 Validate the receive-pack service and packet boundaries (defect)

`internal/hosting/github.go:111`

**Codex:** The current check accepts an upload-pack body served with the receive-pack Content-Type. It also treats any trailing `0000` as a flush, even when those bytes fall inside a packet. Validate the first packet as `# service=git-receive-pack` with either newline form, then follow the declared packet lengths to confirm that the advertisement ends at a flush boundary. [Git HTTP protocol](https://git-scm.com/docs/gitprotocol-http#_smart_server_response)

**Claude:** Service and packet boundaries: DISPUTED, and left open. GitHub does not answer a request for one service with the other's content under the first one's content type, and a cut answer still shows that access was granted. A packet parser would be more code than the check is worth.

### 3.2 Avoid buffering the entire advertisement (defect)

`internal/hosting/github.go:105`

**Codex:** `io.ReadAll` makes memory use grow with the repository's advertised refs and reads even a response with a rejected Content-Type. Check the header first, then validate the advertisement from the stream with a reusable packet buffer. This preserves the interrupted-response check without retaining the whole body.

**Claude:** Buffering: DISPUTED, and left open. The answer is a few megabytes for a very large repo, read once when a project is created, and the request has a 30-second limit.

### 3.3 Correct the empty-repository fixture's packet length (defect)

`internal/hosting/github_test.go:83`

**Codex:** The capabilities packet declares `004c` bytes, but its payload plus the four-byte header totals `004b`. Correct the length and define the service and capabilities packets separately so the newline and truncation cases can use packet boundaries directly.

**Claude:** Fixture length: FIXED after the last round.

## Change after the review: repos without drafts

The user decided that a repo without draft pull requests gets a regular one that lists the defects. Codex reviewed the change once and found:

1. **Retry creation without repeating the repository and pull request lookups.** FIXED. Only the creation is repeated.
2. **Use the fake's decoded draft field to reject draft requests.** FIXED with a switch in the fake.

The fixes were tested but not reviewed again.

Codex then reviewed the committed result once more, confirmed both fixes and found one test gap:

1. **The draft fallback test does not verify that lookups happen only once.** FIXED. The test compares the exact requests, and was checked to fail when the lookups are repeated.
