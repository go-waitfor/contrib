set -euo pipefail
[[ $HOME == "$w/home" && $GIT_ALLOW_PROTOCOL == file && -d $w/base/.git ]]
# Reuse #6's exact production paths and fake service at its expected version.
cd "$w/pr"
[[ $HOME == "$w/home" && $GIT_ALLOW_PROTOCOL == file && $(command -v gh) == "$w/bin/gh" ]]
export APPROVED=$(git rev-parse HEAD)
export FAKE_GH=$w/service OUT=$w/three-oss1 NOTES=$w/notes.md
echo '{}' > "$FAKE_GH"
echo 'Three independent filesystem commands.' > "$NOTES"
reject() {
    local reason=$1
    shift
    if "$@" > "$w/rejected.log" 2>&1; then echo "Unexpected success: $*"; exit 1; fi
    grep -F "$reason" "$w/rejected.log" | sed "s|$w|WORK|g"
}
reject 'unexpected asset' make release-plan OUT="$OUT.dist"
make -s release-plan > "$w/plan" 2> "$w/plan.log"
head -9 "$w/plan"
[[ $(grep -c '^asset ' "$w/plan") == 19 ]]
cp -R "$OUT" "$w/tampered"
file=waitfor-fs_1.23.4_linux_amd64.tar.gz
mv "$w/tampered/$file" "$w/held"
reject 'missing asset' make release-plan OUT="$w/tampered"
cp "$w/tampered/${file/amd64/arm64}" "$w/tampered/$file"
reject 'canonical' make release-plan OUT="$w/tampered"
(cd "$w/tampered" && sha256sum waitfor-* > checksums.txt)
make -s release-plan OUT="$w/tampered" > "$w/changed" 2> "$w/changed.log"
echo "Wrong target with regenerated list passed the offline plan:"
grep '^checksums.txt SHA256' "$w/changed"

git init -q --bare "$w/local.git"
origin=https://github.com/go-waitfor/contrib
git config "url.file://$w/local.git.insteadOf" "$origin"
git remote add origin "$origin"
[[ $(git remote get-url origin) == "file://$w/local.git" ]]
multimod tag --module-set-name stable-v1 --commit-hash "$APPROVED" --print-tags > "$w/pr.tags" 2>&1
git tag -s "contrib-v1.23.4" -m "$(grep '^checksums.txt SHA256' "$w/plan")"
mapfile -t refs < <(awk '$1=="ref"{print $2}' "$w/plan")
git push -q --atomic --no-follow-tags origin "${refs[@]}"
reject 'signed checksum mismatch' make release-draft OUT="$w/tampered"
[[ $(cat "$FAKE_GH") == '{}' ]]
LOSE_RESPONSE=$file reject 'uncertain upload' make release-draft
make -s release-draft 2> "$w/draft.log"
reject 'expected reviewed ID' make release-publish DRAFT_ID=43
LOSE_RESPONSE=publish make -s release-publish DRAFT_ID=42 2> "$w/publish.log"
make -s release-publish DRAFT_ID=42 2> "$w/retry.log"
python3 - "$FAKE_GH" "$OUT" <<'PY'
import json, sys
from pathlib import Path
path, out = sys.argv[1:]
state = json.loads(Path(path).read_text())
files = sorted(Path(out).iterdir())
assert state["Writes"] == ["create", *(f.name for f in files), "publish"]
assert not state["Record"]["Draft"] and len(files) == 19
assert all(f.read_bytes() == Path(path+"."+f.name).read_bytes() for f in files)
print("One create, 19 distinct byte-identical uploads, one publish across retries.")
PY
