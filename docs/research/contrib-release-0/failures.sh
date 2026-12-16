set -euo pipefail
[[ $HOME == "$w/home" && $GIT_ALLOW_PROTOCOL == file && -d $w/base/.git ]]
# In disposable repos, compare against clean builds from the identical SHA.
copy_commit "$w/base" "$w/dirty"
echo untracked > fs/NOTICE.out
preview ignored
make release-artifacts OUT="$w/ignored-custom" > "$w/ignored-custom.log" 2>&1
configure ignored ignored
oss ignored --snapshot
select_assets ignored
diff -qr "$w/one-custom1" "$w/ignored-custom"
diff -qr "$w/one-oss1" "$w/ignored"
echo "Ignored fs/NOTICE.out left both batches byte-identical."
echo /fs/cmd/waitfor-fs/local.go >> .git/info/exclude
echo 'package main
func init() { releaseVersion = "ignored-input" }' > fs/cmd/waitfor-fs/local.go
preview source
cmp "$w/one.preview" "$w/source.preview"
make release-artifacts OUT="$w/source-custom" > "$w/source-custom.log" 2>&1
configure source source
oss source --snapshot
select_assets source
for id in source-custom source; do
    mkdir "$w/$id.native"
    tar -C "$w/$id.native" -xzf "$w/$id"/*linux_amd64.tar.gz
    echo "$id with ignored source: $("$w/$id.native/waitfor-fs" --version)"
    [[ $("$w/$id.native/waitfor-fs" --version) == 'waitfor-fs ignored-input' ]]
done
copy_commit "$w/dirty" "$w/isolated"
preview isolated
cmp "$w/source.preview" "$w/isolated.preview"
[[ ! -e fs/NOTICE.out && ! -e fs/cmd/waitfor-fs/local.go ]]
echo "Fresh checkout of $sha excluded both ignored files."

echo 'package main
var _ = undefinedOnArm64' > fs/cmd/waitfor-fs/bad_linux_arm64.go
git add .
git commit -qm 'Break only Linux arm64'
preview broken
configure broken broken
if make release-artifacts OUT="$w/broken-custom" > "$w/broken-custom.log" 2>&1; then exit 1; fi
if oss broken --snapshot; then exit 1; fi
grep -m1 undefinedOnArm64 "$w/broken-custom.log" "$w/broken.log" | sed "s|$w|WORK|g"
[[ ! -e $w/broken-custom && ! -e $w/broken && ! -e $w/broken.dist/checksums.txt ]]
echo "OSS private staging after failure:"
(cd "$w/broken.dist" && find . -type f | sort)
git checkout -q --detach HEAD^
preview retry
make release-artifacts OUT="$w/retry-custom" > "$w/retry-custom.log" 2>&1
configure retry retry
oss retry --snapshot
select_assets retry
diff -qr "$w/one-custom1" "$w/retry-custom"
diff -qr "$w/one-oss1" "$w/retry"
echo "Both clean retries reproduced the original batches."
