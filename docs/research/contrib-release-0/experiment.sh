#!/usr/bin/env bash
# Internal driver. Always run through reproduce.sh.
set -euo pipefail
here=$(dirname "$0")
w=$PWD
results=$w/results
[[ $HOME == "$w/home" && -d $w/base/.git && -d $w/pr/.git ]]
go version
goreleaser --version | grep -E 'GitVersion|GitCommit'
make -C base install-tools BINDIR="$w/bin" > install.log 2>&1 || { tail install.log; exit 1; }
go build -o bin/generate "$here/generate.go"
go -C pr/tools test -mod=readonly -c -o "$w/bin/gh" .
[[ $(command -v gh) == "$w/bin/gh" ]]
export GIT_ALLOW_PROTOCOL=file
git config --global user.name Fixture
git config --global user.email fixture@example.org
export GIT_AUTHOR_DATE=2026-12-16T00:00:00Z GIT_COMMITTER_DATE=2026-12-16T00:00:00Z
ssh-keygen -q -t ed25519 -N '' -f "$w/key"
echo "fixture@example.org $(cat key.pub)" > allowed
git config --global gpg.format ssh
git config --global user.signingkey "$w/key"
git config --global gpg.ssh.allowedSignersFile "$w/allowed"

copy_commit() {
    git init -q -b main "$2"
    git -C "$2" fetch -q --no-tags "$1" HEAD
    git -C "$2" checkout -q --detach FETCH_HEAD
    cd "$2"
}
preview() {
    make -s release-check > "$w/$1.preview" 2> "$w/$1.verify"
    version=$(awk '$1=="version"{print $2}' "$w/$1.preview")
    sha=$(awk '$1=="commit"{print $2}' "$w/$1.preview")
    [[ $sha == "$(git rev-parse HEAD)" && -n $version ]]
}
configure() {
    generate "$w/$1.dist" < "$w/$2.preview" > "$w/$1.yaml"
    goreleaser check "$w/$1.yaml" > "$w/$1.check" 2>&1
}
oss() {
    local id=$1
    shift
    goreleaser release -f "$w/$id.yaml" -p 1 --skip=publish,announce,sign,changelog "$@" > "$w/$id.log" 2>&1
}
# The handoff copies only consumer files and preserves the generated checksums.
select_assets() {
    local dist=$w/$1.dist
    mkdir "$w/$1"
    cp "$dist"/waitfor-*.{tar.gz,zip} "$dist/checksums.txt" "$w/$1/"
}
pair() {
    local set=$1
    preview "$set"
    cat "$w/$set.preview"
    for i in 1 2; do
        make release-artifacts OUT="$w/$set-custom$i" > "$w/$set-custom$i.log" 2>&1
        configure "$set-oss$i" "$set"
        oss "$set-oss$i" --snapshot
        select_assets "$set-oss$i"
    done
    python3 "$here/verify.py" "$w" "$set" "$version" | tee "$results/$set.tsv"
    [[ -z $(git status --porcelain) ]]
}

cd "$w/base"
pair one
cd "$w/pr"
go -C tools test -mod=readonly -count=1 -v -run '^Test(AttributionAtCommit|ArtifactFailures|ArtifactRelease|Release)$' . > "$w/tests.log" 2>&1 || { tail -50 "$w/tests.log"; exit 1; }
grep -E 'lost create|atomic push rejected|^--- PASS' "$w/tests.log"

# Reuse the production filesystem integration (including tests and license).
# Only the module identity, command name and attribution differ.
for m in alpha bravo; do
    cp -R fs "$m"
    mv "$m/cmd/waitfor-fs" "$m/cmd/waitfor-$m"
    sed -i "s|contrib/fs|contrib/$m|g" "$m/go.mod"
    sed -i -E "/^\/\//!s/\bfs\b/$m/g; s/package fs_test/package ${m}_test/" "$m"/*.go "$m"/cmd/*/*.go
    sed -i "1,/^## Source and license/s/\bfs\b/$m/g" "$m/README.md"
    notice=NOTICE.txt
    if [[ $m == bravo ]]; then notice=NOTICES.out; fi
    echo "$m fixture derived from fs at $(git rev-parse HEAD:fs). Renamed module and command." > "$m/$notice"
    git add -f "$m/$notice"
    sed -i "/contrib\/fs$/a\      - github.com/go-waitfor/contrib/$m" versions.yaml
    sed -i "/^| Filesystem/a| $m | \`file\` | \`github.com/go-waitfor/contrib/$m\` | [Usage]($m/README.md) | [Apache 2.0]($m/LICENSE) |" README.md
    git add .
    git commit -qm "Add $m"
done
git diff --find-copies-harder -C HEAD^ HEAD > "$w/onboard.diff"
git diff --stat --find-copies-harder -C HEAD^ HEAD > "$results/onboarding.txt"
git diff -U0 HEAD^ HEAD -- README.md versions.yaml >> "$results/onboarding.txt"
sed -i 's/version: v1.0.0/version: v1.23.4/' versions.yaml
git commit -qam 'Select v1.23.4'
make check > "$w/check.log" 2>&1 || { tail -40 "$w/check.log"; exit 1; }
pair three

source "$here/tags.sh" | tee "$results/tags.txt"
source "$here/hybrid.sh" | sed -E 's#https://(uploads\.)?github.com/[^ ]*#<fake-gh>#g' | tee "$results/hybrid.txt"
source "$here/failures.sh" | tee "$results/failures.txt"
cd "$w/plain"
python3 "$here/recorder.py" "$w" | tee "$results/recorder.txt"
echo "Verified both build pairs and local rehearsals. Evidence: $results"
