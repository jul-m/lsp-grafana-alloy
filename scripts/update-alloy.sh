#!/bin/bash
#
# Moves the project to another Alloy release: submodule, schema, registry, README and changelog.
# Run by new-alloy-version.yml, and usable locally. Compiles Alloy, which takes several minutes the
# first time.
#
# Usage: update-alloy.sh <tag>, for example v1.23.0

set -euo pipefail

TAG="${1:-}"
if [[ ! "$TAG" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
	echo "Usage: $0 <tag>, for example v1.23.0" >&2
	exit 2
fi

cd "$(dirname "${BASH_SOURCE[0]}")/.."

git -C submodules/alloy fetch --quiet --depth 1 origin "refs/tags/$TAG:refs/tags/$TAG"
git -C submodules/alloy checkout --quiet "$TAG"
make generate-full

# README.md names the version once; the changelog keeps a single entry when updates accumulate.
python3 - "$TAG" <<'PY'
import pathlib
import re
import sys

tag = sys.argv[1]

readme = pathlib.Path("README.md")
content, count = re.subn(r"Alloy v\d+\.\d+\.\d+", f"Alloy {tag}", readme.read_text())
if count != 1:
    raise SystemExit(f"README.md must name the Alloy version once, found {count}")
readme.write_text(content)

changelog = pathlib.Path("CHANGELOG.md")
content = changelog.read_text()
start = content.index("## [Unreleased]\n") + len("## [Unreleased]\n")
end = content.index("\n## [", start)
unreleased = content[start:end]
entry = f"- Components, arguments and documentation updated to Alloy {tag}.\n"
pattern = r"- Components, arguments and documentation updated to Alloy .*\n"
if re.search(pattern, unreleased):
    unreleased = re.sub(pattern, entry, unreleased)
elif "### Changed\n\n" in unreleased:
    unreleased = unreleased.replace("### Changed\n\n", f"### Changed\n\n{entry}", 1)
else:
    unreleased = f"\n### Changed\n\n{entry}" + unreleased
changelog.write_text(content[:start] + unreleased + content[end:])
PY
echo "Updated to Alloy $TAG."
