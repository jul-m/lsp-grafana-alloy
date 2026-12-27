#!/bin/bash
#
# Prints the next version (X.Y.Z), computed from the latest published version. Used by ci.yml
# to set the version on feat/* and fix/* branches (see docs/CONTRIBUTING.md).
#
# Usage: compute-next-version.sh <minor|patch>
#   minor - feat/* branches
#   patch - fix/* branches
#
# Until a first release exists, prints the version of the extension's package.json unchanged.

set -euo pipefail

BUMP="${1:-}"
if [[ "$BUMP" != "minor" && "$BUMP" != "patch" ]]; then
	echo "Usage: $0 <minor|patch>" >&2
	exit 2
fi

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

latest=$(gh release list --exclude-drafts --exclude-pre-releases --limit 1 --json tagName --jq '.[0].tagName // ""')
if [[ -z "$latest" ]]; then
	node -p "require('$ROOT/ide-plugins/vscode-grafana-alloy-lsp/package.json').version"
	exit 0
fi

# main may hold a newer version than the latest release: the one release.yml is publishing right now.
merged=$(gh api "repos/{owner}/{repo}/contents/ide-plugins/vscode-grafana-alloy-lsp/package.json?ref=main" \
	-H "Accept: application/vnd.github.raw" --jq .version)
base=$(printf '%s\n' "${latest#v}" "$merged" | sort -V | tail -n 1)

IFS='.' read -r major minor patch <<< "$base"
if [[ "$BUMP" == "minor" ]]; then
	echo "$major.$((minor + 1)).0"
else
	echo "$major.$minor.$((patch + 1))"
fi
