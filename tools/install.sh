#!/bin/sh
# Install outside the repository so Multimod never discovers its own sources.
set -eu
bin=${BINDIR:-"$HOME/.local/bin"}
mkdir -p "$bin"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# The module replaces go.opentelemetry.io/build-tools with its parent.
git clone -q --depth 1 --branch multimod/v0.32.0 \
    https://github.com/open-telemetry/opentelemetry-go-build-tools.git "$tmp/src"
test "$(git -C "$tmp/src" rev-parse HEAD)" = 79899577703a64cc1b425f77aaecb82de0b37344
GOWORK=off go -C "$tmp/src/multimod" build -mod=readonly -trimpath -o "$bin/multimod" .

if [ "${FULL:-}" = 1 ]; then
    # Official Linux amd64 release for the full CI job.
    archive=golangci-lint-2.16.0-linux-amd64
    curl -fsSL "https://github.com/golangci/golangci-lint/releases/download/v2.16.0/$archive.tar.gz" -o "$tmp/lint.tgz"
    echo "9bb2f6f4a1d527a30f4dbf185efcb6435e86578f3bef62eb0a476467ca15e758  $tmp/lint.tgz" | sha256sum -c -
    tar -xzf "$tmp/lint.tgz" -C "$tmp" "$archive/golangci-lint"
    install -m 755 "$tmp/$archive/golangci-lint" "$bin/golangci-lint"
fi
