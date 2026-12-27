---
name: The check
does: says whether the project works, and is the only way into the main branch
kind: check
---
# The check

Locally: `go vet ./... && go test -race -count=1 ./...`, as `AGENTS.md` says under "Check your work". CI
(`.github/workflows/check.yml`) runs it again from a fresh checkout on every pull request, as the required checks `linux` and `macos`,
builds `./cmd/omacove` and runs `scripts/smoke.sh`, which uses the real program (`omacove check` on JSX widgets) in a throwaway HOME
with the Keychain swapped for memory. Read the result with
`gh pr checks <n>` and a failed log with `gh run view <run-id> --log-failed`.

Red means no merge, whoever asks. A test that fails now and then is a bug of its own: write it down as an issue. Never skip, delete or
loosen a test to get green; a test that only holds on one OS is guarded by `goos`/build tags in the test. A CI skip is allowed
only when it names an open issue next to it (as `check.yml` does for #10) and goes away in the PR that closes that issue.
