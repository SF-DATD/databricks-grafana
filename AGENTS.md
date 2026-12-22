# Agent instructions

Grafana data source plugin for Databricks SQL. The Go backend lives in `pkg/`, and the React/TypeScript config editor and query editor live in `src/`. User documentation is in `README.md`, mirrored in `docs/README.md`. Keep both in sync.

## Commands

- Frontend: `yarn install --frozen-lockfile` (Yarn 1.22.21, from `packageManager`), then `yarn build`, `yarn test:ci`, `yarn typecheck` and `yarn lint`.
- Backend: `go vet ./pkg/...` and `go test -race -count=1 ./pkg/...`. The Go version comes from `go.mod`.
- `yarn typecheck` and `yarn lint` already report errors on `main`. Compare against `main` before treating a new error as yours.
- `Magefile.go` holds the build targets. Read it before changing build flags.
- The tests do not contact a live Databricks workspace or Grafana. Check changes against a real workspace before release.

## Conventions

- Commits use Conventional Commits. The title describes the change accurately: a fix is `fix:`, not `refactor:`. The body says why the change is needed. Sign commits (`git commit -S`).
- CHANGELOG entries go under `## Unreleased`, one line per user-visible change, using the existing prefixes (`Bugfix:`, `Feature:`, `Refactor:`, `Security:`, `Documentation:`, `Chore:`).
- A change to user-visible behaviour also updates `README.md` and `docs/README.md`.
- Request logs never contain OAuth tokens, cookies or decrypted secrets. Redact them to a short prefix and the length.

## Decisions to keep

- Datasource creators are trusted. OAuth pass-through sends each signed-in user's access token to the datasource's Server Hostname, and the plugin does not validate that hostname. Treat this as settled. If a change seems to need a host check or an HTTPS-only check, raise it with the user first.

## Gotchas

- Working copies on this machine use `core.autocrlf=true`. The "LF will be replaced by CRLF" warnings are harmless. Before judging `gofmt -l` output, compare with `tr -d '\r'`, because CRLF files are flagged.
