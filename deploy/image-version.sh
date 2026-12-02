#!/bin/sh
# image-version.sh COMMIT [REPO] - version baked into the beta image of a main
# commit (.github/workflows/image.yml, channel beta).
#
# The same rule as beta_version in deploy/homesphere (which only uses it for
# "homesphere update --build-local"): the next patch after the highest release
# tag vMAJOR.MINOR.PATCH (no pre-release suffix) that points to a commit,
# 0.6.0 while there is none, followed by -beta+<first 12 characters of the
# commit>. The workflow needs all tags (fetch-depth: 0). The image carries the
# result as the label org.opencontainers.image.version; the server takes the
# version from that label.
set -eu

[ $# -ge 1 ] || { echo "Aufruf: image-version.sh COMMIT [REPO]" >&2; exit 2; }
commit="$1"
repo="${2:-.}"
# Base of beta versions while the repository has no release tag yet.
BASE_VERSION=0.6.0

short="$(git -C "$repo" rev-parse --verify --short=12 "$commit^{commit}")"
t="$(git -C "$repo" tag --list 'v*' | grep -E '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' |
    sed 's/^v//' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)" || true
if [ -n "$t" ] && git -C "$repo" rev-parse -q --verify "refs/tags/v$t^{commit}" >/dev/null 2>&1; then
    rest="${t#*.}"
    t="${t%%.*}.${rest%%.*}.$((${rest#*.} + 1))"
else
    t="$BASE_VERSION"
fi
printf '%s-beta+%s\n' "$t" "$short"
