# Release Waitfor Contrib

Use [Actions](https://github.com/go-waitfor/contrib/actions) on `main` in
`go-waitfor/contrib`. Both workflows are manual. **The first release is
pending.** Run it only after separate maintainer approval of the post-merge
commit.

In the reviewed change, set the single `stable-v1` version in
[versions.yaml](versions.yaml) and include `docs/releases/<version>.md`
with the batch notes. Every member gets that version, even if only one
changed. Core and the general-purpose CLI version independently.
[First-release notes](docs/releases/v1.0.0.md) are ready for review.

The version must be the next patch or next minor after the highest
released `contrib-<version>` tag. Any stable version may start the
sequence. **Review release metadata** in the Check workflow enforces this
on every pull request. While a release is pending, its job summary shows
the exact title, tags, assets and release body that Prepare will use. Review
the notes there. Prepare pushes the tags before any draft exists, so after
that, changing the notes takes a new version. Run `make -s release-review`
for the same report locally.

## 1. Prepare release

Select [Prepare release](https://github.com/go-waitfor/contrib/actions/workflows/prepare-release.yml)
on `main` and enter the exact version, for example `v1.0.0`.

**This makes the Go versions public.** The workflow pins the dispatch
commit, checks all integrations, rejects a version that does not follow
the released sequence, verifies membership with Multimod and
checks that Multimod preparation leaves the reviewed tree unchanged.
It builds six archives per command, compares them and `checksums.txt`
byte for byte with an independent build, then pushes all annotated
`<directory>/<version>` tags and the `contrib-<version>` batch tag atomically.

Each tagged module must work in an isolated consumer. Each versioned
`go install` must report the expected command and version. The workflow
creates or resumes one draft, uploads missing files and verifies every
asset. Its summary links the draft and shows the **numeric draft ID**,
commit and asset count. For seven members expect eight tags and 43 assets,
including the checksum file. GitHub's automatic source downloads are separate.

Review the linked draft's version, commit, notes, commands and assets.
The notes come from Git at the release commit. Correct discrepancies
before proceeding. Editing the draft in GitHub will fail verification.

## 2. Publish release and images

Select [Publish release and images](https://github.com/go-waitfor/contrib/actions/workflows/publish-release.yml)
on `main` and enter the reviewed numeric ID. **This authorizes both GitHub
publication and GHCR uploads.**

A fresh runner resolves the ID to the batch tag and a release commit in
the first-parent history of `main`. It checks the release using that
revision's tooling and inventory, even if `main` has advanced. It compares
the title and body with the reviewed sources, checks each tag's identity
and target and downloads and hashes the exact asset set before publishing.
The summary links the confirmed release.

A separate job rechecks the published release and builds each image
directly from the verified Linux archives. The original gzip bytes are
the sole layer for each platform. It verifies every existing reference
before writing any missing ones, then reads back the entire set. The
summary lists each versioned index and both Linux manifest digests.
Pin the index digest when consuming an image.

**Package visibility is a separate decision.** Check package ownership,
the link to this repository, access and visibility in the
[organization's packages](https://github.com/orgs/go-waitfor/packages).
Authenticated read-back does not establish anonymous pull access. New
packages may be private. Making a package public is irreversible.

## Recovery

- **Prepare stopped or the push reply was lost.** Re-run the original
  workflow run so GitHub keeps its original SHA. An absent set can be
  pushed atomically. A complete matching set is reused. Allow time for
  Go module propagation. A matching draft resumes at missing assets.
- **Publication or an image upload stopped.** Re-run **Publish release
  and images** with the same ID. A completed GitHub release stays
  published. Existing matching images are verified and skipped. A
  completed retry performs no release writes.
- **Conflict or uncertain state.** Stop and inspect the reported ref,
  asset or package. Never move tags, replace assets, edit notes, create a
  duplicate release or overwrite a registry tag. Review a new patch version
  if public content needs correction.

## Permissions and integrity

The workflows share one concurrency group and never cancel an active
release. Avoid concurrent manual writes. GitHub and GHCR cannot commit
together, and a registry tag assignment cannot exclude an outside writer.

Only the Prepare and GitHub publish jobs have `contents: write`. The image
job has `contents: read` and `packages: write`. Each uses its job's
`GITHUB_TOKEN`. Repository and organization rules must allow these writes,
including access to any existing GHCR packages. An ambiguous registry
response stops publication. Only a structured unknown repository or
manifest response counts as absence.

The unsigned batch annotation is exactly `checksums.txt SHA256 <digest>`,
covering the complete file including its final newline. Its entries cover
the compressed archives. This binding detects mismatches. It does not
authenticate the publisher. Trust depends on repository access, reviewed
history and the integrity of published refs.

## Prepare CLI archives

For an optional local preview, use a clean checkout and the
[development tools](CONTRIBUTING.md#commands). Leave `MODULE` unset.
Keep output and Go caches outside the checkout. The following commands
write only local files.

```sh
set -eu
work=$(mktemp -d)
sha=$(git rev-parse HEAD)
make release-check
make -s release-review
make release-artifacts OUT="$work/dist"
(cd "$work/dist" && sha256sum -c checksums.txt)
make release-plan APPROVED="$sha" OUT="$work/dist"
make release-images APPROVED="$sha" OUT="$work/dist" IMAGES="$work/images"
```

The review reads tags from `origin` and writes nothing. The last two
commands each repeat the independent build with the same
toolchain. The image preview validates each OCI layout against the
expected image graph. Previews are disposable. Neither workflow takes
local files or saved runner artifacts as inputs.
