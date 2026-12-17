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
   bump the single version and commit the intended changes. Keep v1.0.0 for
   the initial batch.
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

## Prepare the approved batch

One additional signed annotated tag, `contrib-<version>`, gives the GitHub
Release a stable URL. Sign every module tag in the preview and the
batch tag (for example, `contrib-v1.0.0`).
Only module tags belong to Multimod. The GitHub title is
`Waitfor Contrib v1.0.0`. The batch tag signs the SHA-256 of the complete
`checksums.txt`, including its final newline. That file binds all compressed
archives to the approved commit.

Use Bash on Linux amd64 with the [documented tools](CONTRIBUTING.md#commands),
a trusted Git signing key and signature verification configured. Use one
maintainer at a time. Set `APPROVED` to the full reviewed merge SHA and
`NOTES` to the absolute path of one nonempty Markdown file outside the
checkout and output directory. Keep the same shell, checkout, keys, notes,
plan and exact output until publication is verified. Do not set `MODULE`.

```bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local
: "${APPROVED:?set the approved full SHA}" "${NOTES:?set the notes path}"
work=$(mktemp -d)
git clone https://github.com/go-waitfor/contrib.git "$work/repo"
cd "$work/repo"
git fetch origin main --tags
git merge-base --is-ancestor "$APPROVED" origin/main
git switch --detach "$APPROVED"
test "$(git rev-parse HEAD)" = "$APPROVED"
make check FULL=1
```

### Prepare CLI archives

Before signing, build and verify the whole set at the reviewed commit.
On Linux amd64 with the [documented tools](CONTRIBUTING.md#commands), run
the following from the repository root. This step also works independently
in a clean checkout before the first tag. Only normal dependency downloads
may need network access. Record the toolchain, version, commit and archive
count printed by the build.

```bash
set -euo pipefail
export GOWORK=off GOTOOLCHAIN=local
make -s release-check > "$work/preview"
cat "$work/preview"
git show-ref > "$work/refs"
make release-artifacts OUT="$work/dist"
(cd "$work/dist" && sha256sum -c checksums.txt)
make -s release-check | cmp "$work/preview" -
git show-ref | cmp "$work/refs" -
git diff --exit-code HEAD
test -z "$(git status --porcelain)"
```

Use a fresh absolute `OUT` under an existing writable directory outside the
checkout. Keep temporary files and Go caches outside both the checkout and
`OUT`. Leave `MODULE` unset. Each integration, including unchanged members, gets
Linux and macOS tarballs and Windows ZIPs for amd64 and arm64. Each archive
contains the command, its module's `LICENSE` and applicable notices.
`checksums.txt` covers the compressed archives.

A clean Git status and matching preview can hide ignored Go sources. Release
targets check for extra `.go` files under `tools` before running repository
code. The builder checks every integration directory, including imported
packages, before loading commands and again before exposing the batch.
This conservative check includes ignored Go files regardless of build tags.
Use a fresh checkout if it names a local file. Leave local files in place.
Licenses and notices come from the approved Git tree, so an ignored local
notice is harmless and a committed notice still ships.

Extract each command into its own fresh directory to keep licenses separate.
For example, verify the Linux amd64 filesystem command against the preview.

```bash
version=$(awk '$1=="version" {print $2}' "$work/preview")
mkdir "$work/fs"
tar -xzf "$work/dist/waitfor-fs_${version#v}_linux_amd64.tar.gz" -C "$work/fs"
bin="$work/fs/waitfor-fs"
test "$("$bin" --version)" = "waitfor-fs $version"
"$bin" --help
"$bin" --attempts 1 fs/LICENSE
```

The builder never runs an integration. Cross-compilation and archive
inspection alone do not verify execution on the other platforms.

If a build fails, correct the reported problem and retry with a fresh
destination. The builder stages beside `OUT`, cleans its temporary directory
on ordinary failure and exposes the batch in one rename. Existing paths
are refused. After an interruption, inspect any leftover staging directory
before removing it. If verification fails, stop before signing and rebuild
the entire set from a clean, reviewed commit.

### Review the local plan

Use the **same installed Go toolchain** as the original build. The plan first
checks the approved HEAD, membership, exact filenames and canonical checksums.
Those checks alone cannot establish which source produced the archives.
Before printing anything to sign, the plan fetches the approved commit from
the local repository into a private detached checkout beside `OUT`. It runs
`release-artifacts` there, compares every archive and the checksum file byte
for byte, then rechecks the retained batch and the caller's clean HEAD.
No public tag or GitHub login is required. Normal Go dependency downloads
may still be needed.

Budget one extra full build and temporary space for a checkout and batch
**each time** you run the plan, including the repeat before pushing. The
temporary build is removed on success or ordinary failure. Keep the original
batch unchanged. Check the version, SHA, proposed refs and exact upload list
against the approved set.
There must be six archives per member and one `checksums.txt`. Do not put
notes or other files in the batch.

```bash
OUT="$work/dist"
make release-plan APPROVED="$APPROVED" OUT="$OUT" | tee "$work/plan"
test "$(awk '$1=="commit" {print $2}' "$work/plan")" = "$APPROVED"
batch=$(awk '$1=="batch" {print $2}' "$work/plan")
test "$batch" = "contrib-$version"
message=$(grep '^checksums.txt SHA256 ' "$work/plan")
test "$message" = "checksums.txt SHA256 $(sha256sum "$OUT/checksums.txt" | cut -d' ' -f1)"
mapfile -t refs < <(awk '$1=="ref" {print $2}' "$work/plan")
test "${#refs[@]}" -gt 1
local_tags=$(git tag --list "${refs[@]#refs/tags/}")
remote_tags=$(git ls-remote --tags origin "${refs[@]}")
printf '%s\n' "$local_tags" "$remote_tags"
test -z "$local_tags"
test -z "$remote_tags"
```

On any verification failure, stop before signing or pushing. Preserve the
supplied files for inspection, check the toolchain and reported difference,
and retry from a fresh checkout of the approved SHA. If the batch is wrong,
build into a new destination and repeat the entire review. After an
interruption inspect any leftover `.waitfor-verify-*` directory before
removing it. Stop if any proposed tag exists locally or remotely. For a
previous attempt, use [recovery](#recovery).

### Build and inspect local OCI images

This optional step writes a local OCI layout for every release member.
[Publication](#publish-container-images) later pushes exactly these files.
It needs neither Docker nor registry access. Use the
same installed Go toolchain, clean checkout, full approved SHA and retained
batch as above. For a pre-tag rehearsal, set `APPROVED=$(git rev-parse HEAD)`
in the clean candidate checkout. Leave `MODULE` unset.

```bash
set -euo pipefail
OUT="$work/dist"
IMAGES="$work/local images"
make release-images APPROVED="$APPROVED" OUT="$OUT" IMAGES="$IMAGES"
```

Choose a fresh absolute destination under an existing writable parent,
outside both the checkout and `OUT`. Existing paths, including symlinks,
are refused. Budget one independent rebuild of the whole batch per
invocation, just as for `release-plan`. After comparison, assembly copies
the retained Linux archives without recompiling or repacking. It stages
beside `IMAGES`, rechecks the inputs and exposes the set in one rename.
On error, keep the inputs for inspection. After an interruption, inspect
any leftover `.waitfor-images-*` or `.waitfor-verify-*` directories.

Each `waitfor-<directory>` layout has one version reference. The reported
index digest identifies the referenced multi-platform index. The outer
`index.json` maps the local reference to that digest. Each platform
manifest has one gzip layer. Its SHA-256 covers the original archive.
The config's DiffID covers the entire uncompressed tar stream.

Use Skopeo and jq to resolve both platforms and compare the original layer
blobs before any Docker conversion. This example uses the filesystem
command and the version from the release preview.

```bash
version=$(awk '$1=="version" {print $2}' "$work/preview")
layout="$IMAGES/waitfor-fs"
ref="oci:$layout:$version"
blobs="$layout/blobs/sha256"
(cd "$OUT" && sha256sum -c checksums.txt)
skopeo inspect --raw "$ref" > "$work/fs-index.json"
sha256sum "$work/fs-index.json"
for arch in amd64 arm64; do
  skopeo --override-os linux --override-arch "$arch" inspect --config "$ref" > "$work/$arch.json"
  jq -e --arg arch "$arch" '.os == "linux" and .architecture == $arch' "$work/$arch.json"
  manifest=$(jq -er --arg arch "$arch" '.manifests[] | select(.platform.os == "linux" and .platform.architecture == $arch) | .digest' "$work/fs-index.json")
  layer=$(jq -er '.layers[0].digest' "$blobs/${manifest#sha256:}")
  archive="waitfor-fs_${version#v}_linux_$arch.tar.gz"
  grep -Fx "${layer#sha256:}  $archive" "$OUT/checksums.txt"
  cmp "$blobs/${layer#sha256:}" "$OUT/$archive"
  diffid=$(gzip -dc "$OUT/$archive" | sha256sum | cut -d' ' -f1)
  test "$(jq -r '.rootfs.diff_ids[0]' "$work/$arch.json")" = "sha256:$diffid"
done
```

A matching checksum authenticates the layer only after you verify the
signed batch tag and its checksum-file digest. The signature does not
cover the image configuration, manifests or index. Images stay outside
the GitHub Release asset list and `checksums.txt`.

### Run or copy a local command

For a Linux amd64 Docker engine, import one platform under an unused local
name. Skopeo can convert the transport on import. Keep the OCI layout for
the digest comparisons above. Use a readable fixture (0644) in a
traversable directory (0755) for the default numeric user `65532:65532`.
Bind only the directory the command needs.

```bash
image="waitfor-fs-local:$version"
skopeo --override-os linux --override-arch amd64 copy "$ref" "docker-archive:$work/fs.tar:$image"
docker load -i "$work/fs.tar"
mkdir "$work/fixture"
touch "$work/fixture/ready"
chmod 0755 "$work/fixture"
chmod 0644 "$work/fixture/ready"
opts=(--platform linux/amd64 --pull=never --network none --read-only
      --mount "type=bind,src=$work/fixture,dst=/fixture,readonly")
docker run --rm "${opts[@]}" "$image" --version
docker run --rm "${opts[@]}" "$image" --help
docker run --rm "${opts[@]}" "$image" --attempts 1 /fixture/ready
```

The executable is PID 1 with working directory `/` and no default arguments.
A missing path with `--attempts 1` exits 1. No operand exits 2. To check
cancellation, send SIGTERM while a wait is active and confirm exit 1 and
the cancellation diagnostic.

```bash
cid=$(docker run -d "${opts[@]}" "$image" --timeout 1m /fixture/missing)
sleep 1
docker kill --signal TERM "$cid"
test "$(docker wait "$cid")" = 1
docker logs "$cid"
docker rm "$cid"
```

To copy the command into an application, use a builder that sees the
imported local image and match its platform and version. Add these lines
to the application stage for v1.0.0. Keep the module license and copy
each applicable root `NOTICE` or `NOTICES` file, including files with
extensions, into the same dedicated attribution directory.

```dockerfile
COPY --from=waitfor-fs-local:v1.0.0 /waitfor-fs /usr/local/bin/waitfor-fs
COPY --from=waitfor-fs-local:v1.0.0 /LICENSE /usr/share/doc/waitfor-fs/LICENSE
```

## Sign and push all tags together

Sign the module tags and then the separate batch tag. Use exactly the one
message line printed by the plan, with no other text. Verify every signature,
object and target. Repeat the plan and remote availability checks immediately
before one atomic push of only the listed refs.

```bash
multimod tag --module-set-name stable-v1 --commit-hash "$APPROVED" --print-tags
git tag -s "$batch" "$APPROVED" -m "$message"
for ref in "${refs[@]}"; do
  git verify-tag "$ref"
  test "$(git rev-parse "$ref^{}")" = "$APPROVED"
done
test "$(git tag -l --format='%(contents:subject)' "$batch")" = "$message"
make -s release-plan APPROVED="$APPROVED" OUT="$OUT" | cmp "$work/plan" -
remote_tags=$(git ls-remote --tags origin "${refs[@]}")
test -z "$remote_tags"
git push --atomic --no-follow-tags origin "${refs[@]}"
published=$(git ls-remote --tags origin)
for ref in "${refs[@]}"; do
  grep -Fx "$(git rev-parse "$ref")"$'\t'"$ref" <<<"$published"
  grep -Fx "$APPROVED"$'\t'"$ref^{}" <<<"$published"
done
```

Stop on any error, including lack of atomic push support. Verify a tagged
[consumer](CONTRIBUTING.md#verify-a-consumer) for each module at the planned
version before creating the draft. Use a subshell for the consumer variables
so `MODULE` stays unset here. Check the graph and command behavior.

## Create and review one draft

Use an authenticated GitHub CLI (`gh` with `release create --verify-tag`
and `api --paginate`) with write access to `go-waitfor/contrib` on github.com.
Keep `origin` pointed directly at that repository. No publishing step creates
or pushes Git tags. No workflow depends on tag push events.

```bash
make release-draft APPROVED="$APPROVED" OUT="$OUT" NOTES="$NOTES"
```

Record the returned numeric ID and URL. Open the draft and compare its tag,
title, notes, commit, full command list and verification instructions with the
approved plan. Review the uploaded filenames and count. GitHub's automatic
source downloads are separate. Check the draft downloads against the retained
checksums. Stop if any detail differs.

## Publish the reviewed draft

Set `DRAFT_ID` manually to the reviewed numeric ID. Invoke this separately,
with the same files. The publisher rechecks signatures, remote tag objects,
peeled commits, metadata and every asset before changing the draft state.

```bash
: "${DRAFT_ID:?set the reviewed draft ID}"
make release-publish APPROVED="$APPROVED" OUT="$OUT" NOTES="$NOTES" DRAFT_ID="$DRAFT_ID"
```

Record the published URL and verified count. Check the
[single-archive download](README.md#install-one-command-without-go) with the
published tag and version.

## Publish container images

Images are a separate destination. Push them only after `release-publish`
has reported the published release. GitHub publication never depends on
registry availability, and this step never writes to GitHub or to local
files. Invoke it alone, in the same shell and checkout, with the same files
and reviewed ID. `IMAGES` must be the directory that `release-images` wrote
for this `APPROVED` and `OUT`. Never rebuild or regenerate it for
publication: the publisher derives every expected byte from the signed
archives and refuses any other layout.

Each member gets exactly one reference,
`ghcr.io/go-waitfor/waitfor-<directory>:<version>`. No `latest`, moving alias
or architecture tag is written. The namespace is fixed in the tool, with no
override.

Credentials come from the standard Docker configuration
(`$DOCKER_CONFIG/config.json`, by default `~/.docker/config.json`). Configure
a credential helper for `ghcr.io` beforehand. Use a classic personal access
token with the `write:packages` scope only. GitHub Packages accepts only
classic tokens, and GitHub's form also selects `repo` with `write:packages`,
so follow the Container registry guide to avoid that broader scope.
Authorize the token for SSO if the organization requires it. The publisher
asks the helper only for `get ghcr.io`. It never logs in, stores, erases or
prints credentials. Without a credential it stops before any registry request.

```bash
: "${DRAFT_ID:?set the reviewed release ID}" "${IMAGES:?set the retained release-images path}"
make release-publish-images APPROVED="$APPROVED" OUT="$OUT" IMAGES="$IMAGES" NOTES="$NOTES" DRAFT_ID="$DRAFT_ID" | tee "$work/images"
```

Before any registry request, the publisher repeats the publication checks
read-only: clean checkout at `APPROVED`, the whole `stable-v1` set, signed
local and remote tags, the retained batch and notes, and the published
release with this ID and every asset. A draft, an unrecognized ID or an
incomplete release stops it. It never repairs GitHub. Every retained layout
file must then equal the bytes derived from the signed archives.

Next it reads every tag before writing anything. A tag that already holds
the expected index, with a complete and identical graph, stays untouched.
Only a structured `404` (`MANIFEST_UNKNOWN` or `NAME_UNKNOWN`) counts as
absent. Different content, a malformed or incomplete graph, denied access,
rate limits, server errors, bare `404` responses and network failures stop
the whole set before the first write. Absent members are then published in
sorted order: layers, configurations and platform manifests, then the index
by digest. After a read-back of that graph, the tag is rechecked, assigned
once and read back. A final pass verifies every reference and both platform
graphs. Progress goes to standard error. Only success prints the summary:

```text
ghcr.io/go-waitfor/waitfor-fs:v1.0.0@sha256:<index> published
  linux/amd64 sha256:<manifest>
  linux/arm64 sha256:<manifest>
```

`present` marks a tag that already held the exact index. Compare every index
and manifest digest with the local layouts before you record them.

### Check package ownership and visibility

The first push to each repository creates a package in the `go-waitfor`
organization. New packages are private. The pushing maintainer and
organization owners get admin access. Command-line pushes are not linked to
a repository by default. Each platform configuration carries the
`org.opencontainers.image.source` label for this repository. A package
inherits repository access only if the link exists before its first push.
After the first publication, open each package's settings and check the
owner, the repository source (`go-waitfor/contrib`; connect it there if it is
missing), access and visibility.

A successful summary confirms authenticated registry state only. Anonymous
pulls work only for public packages, and a public package cannot be made
private again. Making packages public is a separate maintainer decision.
Until then, public image availability is pending and nothing should
advertise the images. Afterwards, check an anonymous pull by digest, without
any credentials:

```bash
index=$(awk '/waitfor-fs:/ {split($1, ref, "@"); print ref[2]}' "$work/images")
skopeo inspect --no-creds --raw "docker://ghcr.io/go-waitfor/waitfor-fs@$index" | sha256sum
```

Consumers should pin the index digest. Registry tags stay mutable for anyone
with write access. Only the digest identifies the reviewed bytes.

```dockerfile
COPY --from=ghcr.io/go-waitfor/waitfor-fs:v1.0.0@sha256:<index> /waitfor-fs /usr/local/bin/waitfor-fs
```

### Limitations

- Use one maintainer at a time. The tag recheck before each assignment
  narrows a race with another writer but cannot exclude one. Registries
  offer no conditional tag write.
- There is no atomicity across repositories and no rollback. When a run
  stops, verified references stay in place and a rerun finishes the rest.
- No request is retried automatically. A transient failure stops the run.
- The fixture models GHCR's token flow and structured `404` responses on
  loopback. Live GHCR responses for packages that do not exist yet are
  unverified. If the first live run stops on a denied or inconclusive
  response for a missing package, it has written nothing. Investigate
  instead of working around the check.
- GHCR limits each layer to 10 GB and each upload to 10 minutes.

See GitHub's guides to the
[Container registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry),
[package visibility](https://docs.github.com/en/packages/learn-github-packages/configuring-a-packages-access-control-and-visibility)
and [repository links](https://docs.github.com/en/packages/learn-github-packages/connecting-a-repository-to-a-package),
and the [OCI Distribution Specification](https://github.com/opencontainers/distribution-spec/blob/main/spec.md).

## Recovery

The Git push is atomic. GitHub draft creation, individual uploads and
publication are separate operations. A failed response can follow a
successful write. Keep the original files and inspect remote state first.

- **Uncertain push.** Repeat the remote object and peeled-target comparisons
  above. If none landed, recheck availability and retry the same signed refs
  atomically. If all match, continue with consumer verification. Stop on a
  partial or conflicting set. Never move, force or delete published tags.
- **Missing or changed local output.** Restore the retained batch. A rebuild
  can only be used if the complete canonical checksum file matches the signed
  digest and every archive verifies. Neither `release-draft` nor
  `release-publish` rebuilds. Both verify the retained files against the
  signed refs and reconcile the observed GitHub state on every retry.
- **Interrupted draft or upload.** Inspect the draft-aware release list and
  the selected ID's assets, including all pages. If creation is uncertain and
  no draft is visible, resolve visibility and permissions before trying again.
  Rerun `release-draft` with identical inputs for a single matching draft.
  Matching uploads remain untouched. Only missing files are uploaded.
- **Uncertain publication.** Inspect the same ID and rerun `release-publish`
  with the reviewed ID. An identical published batch is a read-only success.
  Missing digests require downloading and hashing the remote bytes.
- **Uncertain image publication.** Rerun `release-publish-images` with
  identical inputs. Matching tags are verified and left untouched. Missing
  members are finished. A completed set performs zero registry writes and
  reports `present`. After a lost reply the publisher reads the target back.
  The exact expected state continues the run. Anything else stops with
  "Rerun with the same inputs". Blobs or manifests left by an interrupted
  run are reused. Never delete or move a registry tag or push a rebuilt
  image. A conflicting tag needs maintainer review and a new patch version.
- **Conflict.** Stop for maintainer review on ambiguous records, unexpected
  IDs, notes, incomplete uploads, sizes, digests or other mismatches.
  Never create a second release, delete or replace assets, or overwrite notes
  to recover. For a superseded published batch, review a new patch version
  and document the correction.
