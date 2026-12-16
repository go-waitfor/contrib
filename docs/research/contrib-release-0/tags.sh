set -euo pipefail
[[ $HOME == "$w/home" && $GIT_ALLOW_PROTOCOL == file && -d $w/base/.git ]]
# Sourced by experiment.sh. Every history is private and has no live remote.
probe() {
    local id=$1 rc=0
    configure "$id" "$id"
    oss "$id" || rc=$?
    echo "$id ($version), exit $rc"
    grep -E 'using tags|release failed|failed to parse|not a valid|not semver' "$w/$id.log" | sed -E 's/ +/ /g'
    if [[ $rc == 0 ]]; then
        python3 -c 'import json,sys; m=json.load(open(sys.argv[1])); print("version",m["version"]); assert m["version"] == sys.argv[2][1:]' "$w/$id.dist/metadata.json" "$version"
        select_assets "$id"
    fi
}
for style in prefixed plain; do
    copy_commit "$w/base" "$w/$style"
    for round in first next; do
        if [[ $round == next ]]; then
            sed -i 's/version: v1.0.0/version: v1.0.1/' versions.yaml
            git commit -qam 'Patch'
        fi
        id=$style-$round
        preview "$id"
        batch=$version
        if [[ $style == prefixed ]]; then batch=contrib-$version; fi
        git tag -s "fs/$version" -m fixture
        git tag -s "$batch" -m fixture
        probe "$id"
        if [[ $style == prefixed ]]; then
            cp "$w/$id.preview" "$w/$id-explicit.preview"
            GORELEASER_CURRENT_TAG=$batch probe "$id-explicit"
        else
            if [[ $round == first ]]; then diff -qr "$w/$id" "$w/one-oss1"; fi
            [[ $("$w/$id.dist"/fs_linux_amd64_v1/waitfor-fs --version) == "waitfor-fs $version" ]]
        fi
    done
done
copy_commit "$w/pr" "$w/triple"
for id in triple-first triple-next; do
    if [[ $id == triple-next ]]; then
        echo 'Patch only alpha.' >> alpha/README.md
        sed -i 's/version: v1.23.4/version: v1.23.5/' versions.yaml
        git commit -qam 'Patch alpha'
        git diff --exit-code HEAD^ HEAD -- bravo
    fi
    preview "$id"
    multimod tag --module-set-name stable-v1 --commit-hash "$sha" --print-tags > "$w/$id.tags" 2>&1
    git tag -s "$version" -m fixture
    probe "$id"
    [[ $(find "$w/$id" -type f | wc -l) == 19 ]]
    [[ $("$w/$id.dist"/bravo_linux_amd64_v1/waitfor-bravo --version) == "waitfor-bravo $version" ]]
done
diff -qr "$w/triple-first" "$w/three-oss1"
echo "Unchanged bravo received $version, 19 files"
cd "$w/base"
{ cat "$w/one-oss1.yaml"; echo 'monorepo: {tag_prefix: "contrib-"}'; } > "$w/pro.yaml"
if goreleaser check "$w/pro.yaml" > "$w/pro.log" 2>&1; then exit 1; fi
grep -i 'monorepo' "$w/pro.log"
if goreleaser release --prepare --skip=publish,announce,sign > "$w/prepare.log" 2>&1; then exit 1; fi
grep -i 'prepare' "$w/prepare.log"
