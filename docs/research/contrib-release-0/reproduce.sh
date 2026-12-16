#!/usr/bin/env bash
# Run from a checkout containing this research. Only setup fetches source/tools.
set -euo pipefail
umask 022
[[ $(uname -sm) == 'Linux x86_64' ]]
here=$(cd "$(dirname "$0")" && pwd)
repo=$(git -C "$here" rev-parse --show-toplevel)
work=$(mktemp -d)
work=$(cd "$work" && pwd)
echo "Retained experiment: $work"
cache=${XDG_CACHE_HOME:-$HOME/.cache}/contrib-release-0
mkdir -p "$cache" "$work"/{home,bin,results}
cd "$work"

download() {
    local file="$cache/${1##*/}"
    if [[ ! -f $file ]] || ! echo "$2  $file" | sha256sum --check --status; then
        curl -fsSL --retry 3 "$1" -o "$work/download"
        echo "$2  $work/download" | sha256sum -c -
        mv "$work/download" "$file"
    fi
    echo "$2  $file" | sha256sum -c -
    shift 2
    tar -xzf "$file" "$@"
}
download https://go.dev/dl/go1.26.12.linux-amd64.tar.gz \
    625e6b3f7170876645a980a9c5813c1bba8b3182ba2d06f002b8dcbb599b9f1f
download https://github.com/goreleaser/goreleaser/releases/download/v2.20.6/goreleaser_Linux_x86_64.tar.gz \
    73322553fcadde34cb79b8f889d97f08065d9eb33d54aa99a14500fd3c3def02 -C bin goreleaser

checkout() {
    local src=$repo
    git -C "$repo" cat-file -e "$2^{commit}" 2>/dev/null || src=https://github.com/go-waitfor/contrib.git
    git init -q -b main "$1"
    git -C "$1" fetch -q --no-tags "$src" "$2"
    git -C "$1" checkout -q --detach FETCH_HEAD
    [[ $(git -C "$1" rev-parse HEAD) == "$2" ]]
}
checkout base 8c374830a7714a04a1c0b7d0eb175ddf3774fcf9
checkout pr 610e004281ea87ea304e87ef3d79a922e7f5a97a

# No user configuration, real signing identity, API tokens or ambient Go flags.
exec env -i HOME="$work/home" PATH="$work/bin:$work/go/bin:$PATH" \
    GOCACHE="$cache/build" GOPATH="$cache/gopath" GOTOOLCHAIN=local GOWORK=off \
    GOMAXPROCS=4 GOENV=off GIT_CONFIG_NOSYSTEM=1 TZ=UTC LC_ALL=C \
    HTTPS_PROXY="${HTTPS_PROXY:-}" HTTP_PROXY="${HTTP_PROXY:-}" NO_PROXY="${NO_PROXY:-},127.0.0.1" \
    bash "$here/experiment.sh"
