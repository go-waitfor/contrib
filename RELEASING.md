# Synchronized releases

[versions.yaml](versions.yaml) is the only release inventory. Every member of
`stable-v1` receives its own `<directory>/v1.x.y` tag at one commit, even for
a fix to just one module. For example, a two-member patch release could
produce `fs/v1.0.1` and `http/v1.0.1`. Core and the CLI version independently.
A breaking change requires a separate design decision. Multimod rejects
multiple sets with the same nonzero major version.

## Prepare and review

1. Follow the [tool installation and checks](CONTRIBUTING.md#commands).
   Use a clean, disposable clone on a branch. Review the release membership,
   bump the single version and commit the intended changes. Start with
   v1.0.0 when the first integration is ready.
2. Run the following in that clone. The preview refuses empty or dirty
   releases. Preparation creates a local branch and can run go mod tidy.

   ```sh
   export GOWORK=off GOTOOLCHAIN=local
   preview=$(make -s release-check)
   printf '%s\n' "$preview"
   version=$(printf '%s\n' "$preview" | awk '$1=="version" {print $2}')
   multimod prerelease --module-set-names stable-v1
   git diff HEAD "prerelease_stable-v1_$version"
   ```

3. Inspect the resulting tree. Independent modules normally need no rewrites.
   Multimod v0.32.0 can create an empty preparation commit. Leave it behind
   and submit the actual version-file change for review. If there are real
   changes, review and include them before rerunning checks. Never add
   sibling requirements or runtime version constants to create a diff.
4. After approval and merge, record the full approved commit SHA on main.
   Write one set of notes covering the complete batch, including unchanged
   members. The following steps are manual maintainer operations.

## Sign and publish

Use a clean release clone with all tags, a trusted signing key configured
for Git and signature verification set up. In Bash, set `APPROVED` to the
exact reviewed merge SHA. Confirm `origin` is the intended repository.

```bash
set -euo pipefail
git fetch origin main --tags
git merge-base --is-ancestor "$APPROVED" origin/main
git switch --detach "$APPROVED"
test "$(git rev-parse HEAD)" = "$APPROVED"
make check FULL=1
preview=$(make -s release-check)
printf '%s\n' "$preview"
test "$(awk '$1=="commit" {print $2}' <<<"$preview")" = "$APPROVED"
mapfile -t tags < <(awk '$1=="tag" {print $2}' <<<"$preview")
test "${#tags[@]}" -gt 0
refs=("${tags[@]/#/refs\/tags\/}")
local_tags=$(git tag --list "${tags[@]}")
remote_tags=$(git ls-remote --tags origin "${refs[@]}")
printf '%s\n' "$local_tags" "$remote_tags"
test -z "$local_tags" && test -z "$remote_tags" || exit 1
```

Stop if any proposed tag exists locally or remotely. Compare the preview
with the approved set. Sign locally and verify every signature and target.

```bash
multimod tag --module-set-name stable-v1 --commit-hash "$APPROVED" --print-tags
for ref in "${refs[@]}"; do
  git verify-tag "$ref"
  test "$(git rev-parse "$ref^{}")" = "$APPROVED"
done
```

Recheck the remote immediately before publishing. Use one atomic push of
the explicit refs. A server without atomic push support must fail closed.

```bash
remote_tags=$(git ls-remote --tags origin "${refs[@]}")
test -z "$remote_tags"
git push --atomic --no-follow-tags origin "${refs[@]}"
published=$(git ls-remote --tags origin)
for ref in "${refs[@]}"; do
  grep -Fx "$(git rev-parse "$ref")"$'\t'"$ref" <<<"$published"
  grep -Fx "$APPROVED"$'\t'"$ref^{}" <<<"$published"
done
```

Verify a tagged [consumer](CONTRIBUTING.md#verify-a-consumer), then publish
the shared release notes once. GitHub suppresses tag push events for batches
larger than three. Publication must never depend on a workflow per tag.

## Recovery

After a failure or uncertain push, inspect remote refs and peeled targets
again. If none landed, correct the problem and retry from a fresh clone.
If the complete signed batch matches, continue with verification and notes.
For a partial or conflicting batch, stop and record the discrepancy. Never
move, delete or force-push published tags. Review a new patch version and
publish a complete corrected batch, documenting the superseded version.
