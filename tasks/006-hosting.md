# 006: GitHub hosting

## Goal

`internal/hosting` recognizes GitHub repos, checks push access and opens pull requests.

## Context

- [03-backend.md](../docs/architecture/03-backend.md): hosting
- [01-workflow.md](../docs/architecture/01-workflow.md): Delivery and Failures
- `/Users/pengliu/code/codey/internal/hosting/github.go` is a useful reference.

## Scope

Build:

- The `Provider` interface and the GitHub implementation with `go-github`

Leave alone:

- Pushing, and writing the pull request text

## Expected behavior

- `Match` accepts HTTPS and SSH forms, with or without `.git`, and nothing from other hosts
- `CheckPush` gives separate, readable errors for a missing token, a repo that can't be seen and missing write access
- `OpenPR` returns an existing open pull request for the branch, supports drafts, falls back to a regular pull request where drafts are not supported, and can be repeated
- Errors say whether retrying can help
- The token never appears in an error

## Acceptance criteria

- Tests use a fake HTTP server and never contact GitHub
- URL tests include lookalike hosts such as `github.com.example.org`
- Two `OpenPR` calls create one pull request

## Verification

```sh
go test ./internal/hosting/... -race
```
