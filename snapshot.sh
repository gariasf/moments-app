#!/bin/sh
set -eu

if [ $# -ne 1 ]; then
	cat >&2 <<-'USAGE'
		usage: ./snapshot.sh <ref>
		  ./snapshot.sh v0.3.0         a release's tag
		  ./snapshot.sh origin/main    unreleased work, after a git fetch
	USAGE
	exit 2
fi
ref=$1
url=https://github.com/gariasf/moments-app.git
cd "$(dirname "$0")"

# Keeps out trees from before the snapshots, whose fixtures name commercial titles.
git cat-file -e "$ref:LICENSE" 2>/dev/null || { echo "$ref has no LICENSE: it predates the snapshots (#52)" >&2; exit 1; }

# By version, not by ancestry: a release's tag sits on a squashed PR's head, outside main's history.
if tag=$(git describe --tags --exact-match --match 'v*' "$ref" 2>/dev/null); then
	message="Moments $tag"
else
	latest=$(git for-each-ref --count=1 --sort=-version:refname --format='%(refname:short)' 'refs/tags/v*')
	message="Moments: unreleased work after $latest"
fi
# Never forced: the refusal is what stops a snapshot whose fetch of main failed.
parent=$(git fetch --quiet "$url" refs/heads/main 2>/dev/null && git rev-parse FETCH_HEAD) || parent=
[ -n "$parent" ] || echo "No main fetched from $url: a first snapshot, with no parent" >&2
snapshot=$(git commit-tree "$ref^{tree}" ${parent:+-p "$parent"} -m "$message")
# Push nothing to the public repo but this snapshot, and no tags: any other push sends this repo's history.
git push "$url" "$snapshot:refs/heads/main"
echo "Published $message: ${url%.git}/commit/$snapshot"
