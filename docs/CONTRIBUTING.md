# Contributing

Issues and pull requests are welcome. Use the issue templates to report a bug or suggest a feature, and search
existing issues first.

## Prerequisites

- Go, as declared in [`go.mod`](../go.mod)
- Node.js 24.5 or later, for the VS Code extension
- The Alloy submodule: `make submodule-init`

## Making a change

1. Create a branch from `main` named `feat/<description>` or `fix/<description>`.
2. Put semantic rules (parsing, validation, scopes, types) in `src/internal/parser/`. The protocol adapter in
   `src/internal/lsp/` and the editor clients stay thin.
3. Add a test that fails without your change. Behavior visible to editors is tested in
   `src/internal/lsp/tests/`.
4. Describe user-visible changes in [`CHANGELOG.md`](../CHANGELOG.md), under `[Unreleased]`.
5. Run `scripts/build-tests.sh`, then open a pull request.

`scripts/build-tests.sh` is what CI and the release run: checks, tests, builds for every platform, extension
packaging and tests in VS Code. During development, `make check test` covers the backend in a few seconds.

Never edit `src/registry/alloy_generated.go` by hand: run `make generate`. Corrections to the upstream
documentation go in the `src/registry/alloy_custom*.go` files.

Code, comments and commit messages are in English. Comment only what the code does not say.

## Versioning and releases

The server and the extension share one version, stored in the extension's `package.json`. Merging a pull request
publishes a release when its branch has one of these prefixes:

| Branch prefix | Version | Use for |
|---|---|---|
| `feat/*` | minor (`X.Y.0`) | New functionality |
| `fix/*` | patch (`X.Y.Z`) | Bug fixes |

Everything is automated, so never edit the version, date the changelog or push a tag yourself:

- **On each push,** `ci.yml` commits the next version, computed from the latest release, and runs
  `scripts/build-tests.sh`.
- **Once the pull request is ready,** `ci.yml` also dates the `[Unreleased]` entries for that version. It pushes them
  only if the tests pass. `pr-ready.yml` starts that run when a pull request is opened or leaves draft.
- **On merge,** `release.yml` runs the same script on `main`, then publishes the tag and the release. It then merges
  `main` into the other open `feat/*` and `fix/*` branches.

`new-alloy-version.yml` looks for a new Alloy release every day. It updates the project with `scripts/update-alloy.sh`, runs
the backend tests and opens a pull request, as a draft when they fail.

If a release fails, run the **Release** workflow manually: it publishes the version found on `main`. Other branches,
such as Dependabot's, are tested but do not publish anything.

On a fork, `ci.yml` runs in your fork: enable Actions there, and pull the version commit before pushing again.

## Security issues

Do not open a public issue. See [SECURITY.md](SECURITY.md).
