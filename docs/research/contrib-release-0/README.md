# Waitfor standalone releases · CONTRIB.RELEASE.0

**Keep CLI.1 and merge [PR #6](https://github.com/go-waitfor/contrib/pull/6) as written once the maintainer accepts the batch tag and approval procedure.** Keep one maintainer in control of each release. Rehearse from a fresh checkout before signing public tags.

GoReleaser OSS packaged all three modules correctly. All 24 executable pairs matched byte for byte. Switching packagers would still leave Waitfor responsible for membership, attribution, signed refs and safe recovery. Recovery decided the comparison. Against a recording server, OSS changed the title of an existing mutable public release before its uploads failed. In its retry tests, #6 checked remote state before writing and resumed only a matching draft. The maintainer can retry the same command with the reviewed files.

Revisit if a supported publisher can consume a reviewed batch, refuse conflicting state **before** editing it and resume a lost write without replacement, or if several distribution channels can demonstrably share enough machinery to pay for the generator and checks. If maintainers prefer manual recovery, first simplify the custom publisher [as described below](#manual-alternative).

## Reproduce locally

From the repository root on Linux amd64 with Bash, GNU Make and coreutils, Git with SSH signing, OpenSSH, curl, tar, sed, awk and Python 3.10+, run the following command.

```sh
bash docs/research/contrib-release-0/reproduce.sh
```

The runner needs public downloads for tools, Go dependencies and any missing pinned commits. It prints a fresh directory containing `results/`, configs, full logs, `onboard.diff` and disposable clones. It caches verified downloads and Go build/module data under `${XDG_CACHE_HOME:-$HOME/.cache}/contrib-release-0`. Keep a few GB free. The work directory can be discarded after review.

Experiments use a separate HOME, disposable SSH keys, file-only Git transport after setup, #6's compiled fake `gh` and a loopback HTTP server with a dummy token. Only that server receives native publisher requests. Local signed tags never leave the fixtures. No Pro license, registry, hosted workflow or real release is involved. The fake release ID 42 is local.

### Frozen inputs · 2026-12-16 UTC

| Ref | Full commit | Scope |
| --- | --- | --- |
| [main][main] | `8c374830a7714a04a1c0b7d0eb175ddf3774fcf9` | CLI.1, one member at v1.0.0 |
| [Draft #6][pr] | `610e004281ea87ea304e87ef3d79a922e7f5a97a` | CLI.2, open and unmerged, same base |
| [GoReleaser OSS v2.20.6][gr] | `2d96a9c89438b9655b82562b95d986f40caee54c` | Linux x86_64 distribution |

Neither project ref drifted from handoff. [The bootstrap](reproduce.sh) checks SHA-256 before extraction using pins from [Go's download metadata](https://go.dev/dl/?mode=json&include=all) and [GoReleaser's checksum list](https://github.com/goreleaser/goreleaser/releases/download/v2.20.6/checksums.txt). The latter matched the [release asset digest](https://api.github.com/repos/goreleaser/goreleaser/releases/tags/v2.20.6), `73322553fcadde34cb79b8f889d97f08065d9eb33d54aa99a14500fd3c3def02`. This checks hashes from upstream, without a separate signer verification.

Both packagers used Go 1.26.12. GoReleaser itself reported Go 1.27.4. Other tools were [Multimod v0.32.0][install] (commit `79899577703a64cc1b425f77aaecb82de0b37344`), Git 2.56.1, OpenSSH 10.0p2, Make 4.4.1 and Python 3.12.14. Evidence below is locally observed unless marked documented, estimated or unverified.

## Packaging and onboarding

[The driver](experiment.sh) runs `make -s release-check` and `make release-artifacts OUT=<new-absolute-path>`. [The generator](generate.go) consumes the validated version, commit and module tags in the preview. It emits one [Go build][builds] per owning directory, explicit IDs, the same trimpath, VCS, CGO and linker settings including `-X main.releaseVersion=v…`, one [archive rule][archives] per ID and one [SHA-256 list][sums]. No second integration list. `goreleaser check` passed.

| Input | Downloads | CLI.1 bytes | OSS bytes | Paired executable matches |
| --- | ---: | ---: | ---: | ---: |
| [Real fs · main](evidence/one.tsv) | 7 | 5,482,565 | 5,440,032 | 6/6 |
| [alpha, bravo, fs · #6 fixture](evidence/three.tsv) | 19 | 16,449,608 | 16,321,753 | 18/18 |

Totals include `checksums.txt`. Each cell represents two builds in separate fresh destinations with identical inputs. Every file repeated exactly within its packager. A second fresh run with a separate Go cache reproduced both complete manifests. The linked manifests give filenames, sizes and hashes. The custom one-member list also matched #6's recorded digest, `0f4e7fc9a8ccc580f76a93fa141e974f711ddcca90a40d27c686b947d7f98b45`.

- [Independent inspection](verify.py) computed expected names from membership and checked Linux/Darwin tar.gz and Windows ZIP for amd64/arm64. Each command was the correct main package and module, with the expected target, CGO off, no sibling dependencies, version bytes and mode 0755. License and notice bytes matched Git, mode 0644. The list covered exactly the compressed archives.
- Extracted Linux amd64 commands passed `--help` and `--version`. Real `waitfor-fs` returned 0 for a literal `-ready` after `--`, 1 for an unavailable path and 2 for invalid timeout. The other five targets were cross-compiled and inspected only. A version string in a foreign executable cannot establish its runtime output.
- Archive bytes differed. Both used the 1980 entry time. In the bravo sample OSS placed documents first, recorded root/root in tar and zero gzip time. CLI.1 placed the executable first, used empty tar owner names and the 1980 gzip time. Both ZIPs used deflate. Exact CLI.1 header tests would need revision for OSS.
- The [onboarding diff](evidence/onboarding.txt) shows the second addition. Each synthetic module reuses the real, tested filesystem probe under its own import path, command and notice. Add its source and tests, command and tests, go.mod, go.sum, README, LICENSE and notice. Edit only the root README and `versions.yaml` outside it. The fixture commits `bravo/NOTICES.out` explicitly despite the ignore rule. `make check` passed. At v1.23.5 only alpha documentation and the set version changed. Unchanged bravo still shipped all six targets and printed `waitfor-bravo v1.23.5`.

### Tag selection is independent of building multiple modules

[Tagged runs](tags.sh) used `goreleaser release -f <config> -p 1 --skip=publish,announce,sign,changelog` with validation enabled. Every commit also carried all matching module tags. [Full selection trace](evidence/tags.txt).

| Batch spelling | First current tag | Next current / previous | Result |
| --- | --- | --- | --- |
| `contrib-v…`, automatic | `fs/v1.0.0` | `fs/v1.0.1` / `fs/v1.0.0` | Rejected slash before packaging |
| Same, force `GORELEASER_CURRENT_TAG` | `contrib-v1.0.0` | `contrib-v1.0.1` / `fs/v1.0.0` | Rejected both as invalid SemVer |
| Plain, one module | `v1.0.0` | `v1.0.1` / `v1.0.0` | Versions 1.0.0 and 1.0.1 |
| Plain, three modules | `v1.23.4` | `v1.23.5` / `v1.23.4` | Versions 1.23.4 and 1.23.5 |

All first runs had no previous tag. OSS [sorts candidate refs][gitpipe] and [parses the selected tag][semver]. A future module sorting ahead of `v` could change selection. For native releases, explicitly select and verify the actual signed current and previous batch refs against the approved set instead of relying on sort order.

For pre-tag preparation [snapshot mode][snapshots] used `v0.0.0` as the missing-tag fallback and the validated version as `snapshot.version_template`. [Snapshot skips validation][snapshotcode]. For both first versions the selected bytes matched the successful plain-tag runs. This supports a hybrid pre-tag build. It leaves tag checks with Waitfor.

## What withstands failure

**Custom and hybrid.** [The handoff](hybrid.sh) ran the unmodified #6 targets on the same fixture commit that produced the OSS archives. Raw `dist` failed on an extra build directory. Copying just the named archives and generated `checksums.txt` into a fresh directory passed without rewriting a byte. OSS already [sorts its list by filename][grsum]. [The plan][plan] checks the full approved SHA against HEAD, derived inventory, exact regular files and canonical checksums. It makes no claim about which source produced a binary.

[The recorded sequence](evidence/hybrid.txt) used the list digest in an SSH-signed batch tag. Multimod signed all module tags. One atomic push to a local bare remote carried all four refs. [Tag verification][sign] checked local signatures, embedded names, direct targets, exact annotation, remote object IDs and peeled commits. [The publisher][publish] then verified notes, identity and assets on the recording transport. The maintainer reviews the one draft and downloads, then invokes publication separately with its numeric ID. ID 43 failed for draft 42.

| Case | Observation and smallest mitigation |
| --- | --- |
| Ignored inputs | Both excluded `fs/NOTICE.out` and retained tracked `bravo/NOTICES.out`. [CLI.1 reads Git blobs][attribution]. The generator lists names at the commit, then OSS reads checkout bytes. A Git-ignored Go file changed **both** Linux commands to `waitfor-fs ignored-input` despite identical clean previews. Use a fresh checkout of the approved SHA, keep caches outside and reject ignored inputs before building. Cost is one checkout and a local check. |
| One target fails | A Linux arm64 compilation error left no CLI.1 output. OSS retained five binaries and metadata in private staging, with no checksum list. Promote only after a successful complete-set check. Fresh retries reproduced both original batches. [Failure trace](evidence/failures.txt). |
| Missing or replaced archive | #6 rejected a missing file and a stale list. Substituting arm64 for amd64 and regenerating the list passed the offline plan. The previously signed digest stopped the altered batch before a service call. Before signing, trust the isolated build and inspect the actual executables. Recovery must compare with the retained signed digest. |
| Accepted upload, reply lost | #6 stopped, re-read state and resumed only absent files. [Existing tests][tests] cover conflicting sizes, digests, duplicate names, incomplete `starter` records, missing files, duplicate releases and download fallback when a digest is absent. Conflicts block writes. A missing file on an otherwise matching draft is resumable. |
| Accepted publication, reply lost | #6 read the same ID back and verified all assets. A repeated publish made no write. Across the hybrid retries the fake recorded one create, 19 identical uploads and one publish. A published mismatch requires maintainer review. Never replace published tags or files. |

The runner also exercised #6's `TestAttributionAtCommit`, `TestArtifactFailures`, `TestArtifactRelease` and `TestRelease`, including the original [ignored-notice regression][regression], signed consumer installation, a lost create response and an atomic push conflict.

**[Native OSS publication][scm].** [The loopback recorder](recorder.py) used the [GitHub endpoint settings][ghurls], an actual tagged release with `draft: true` and replacement disabled. [Recorded requests](evidence/recorder.txt) show SDK behavior against modeled responses. Upload order can vary.

- Fresh draft received all seven files byte-identically. For a mutable published match, OSS sent an edit that replaced the title, retained the notes and then hit seven duplicate errors. [The client][grcreate] updates existing records. It explicitly rejects immutable ones.
- After the server accepted an upload and closed the connection, OSS retried it, received 422 and finished with failure despite seven stored files. With `use_existing_draft`, [lookup by title][grfind] led to a draft edit and seven duplicate requests. In the mixed case it added the missing list while a wrong archive remained. [Replacement][grupload] would permit deletion on 422. Leave it off.
- A credible native procedure needs one writer, a paginated absence check before the first run, separate draft review and manual recovery thereafter. Tagged publication rebuilds, so compare every draft download to pre-reviewed hashes before approval. The OSS [release command][snapshotcode] lacks a publish-later step for retained files. A plain signed batch tag works with that sequence.

These observations do not establish live GitHub behavior, permissions, server-side immutability, target/notes normalization, visibility delays or concurrent-writer safety. No hosted API or other OS runtime was tested. The native draft path leaves the final publish to a human. Its lost-publish recovery below is a proposed procedure, tested programmatically only through #6.

## Responsibilities and maintainer decisions

| Responsibility | Single authority in the recommendation | What changes with GoReleaser |
| --- | --- | --- |
| Discovery and version | [Repository validation][validation] reconciles discovered directories with the sole inventory, `versions.yaml` stable-v1. Multimod verifies it. | Generate from that preview. Require the selected tag/version to agree for native releases. |
| Build matrix and executable | [CLI.1 targets and build][builder] own six targets, names and command identity. Each module owns native arguments and version reporting. | Generate per-module build IDs from the same policy. Retain independent executable checks. No aggregate command, core or general CLI changes. |
| Attribution and packaging | Reviewed module tree supplies LICENSE and notices. CLI.1 writes containers. | OSS writes archives. Keep committed-name discovery, isolated bytes and post-build inspection. Unusual glob/template characters in notice names require literal staging or escaping beyond this prototype. |
| Checksums and signing | CLI.1 produces one list. Maintainer verifies, signs and atomically pushes explicit refs. | OSS can produce the same list format. Maintainer still owns signed Multimod refs and remote verification in every option. |
| Upload and recovery | #6 owns the state comparison against retained bytes. GitHub holds the observed draft state. | Hybrid keeps #6. Native OSS/Pro require an external conflict check and recovery procedure unless demonstrated otherwise. |
| Approval | One maintainer approves the reviewed ID. | Native draft can instead be reviewed and published in the UI. Recheck identity and bytes manually. |

Keep these policy choices separate from the required outcomes. **No policy is changed here.**

| Choice | Recommendation and trade-off |
| --- | --- |
| Build before tags | Keep it. A target failure costs no public version. Tags first can simplify native OSS, but an unrecoverable build after push can require a new version. |
| Extra `contrib-v…` tag | Keep one recognizable batch URL independent of any integration. Plain `v…` costs the same extra ref and simplifies native OSS. Either spelling must stay outside Multimod. Using one module's tag ties discovery to its lifetime. |
| Sign the list digest | Keep the one-line annotation. It binds reviewed compressed bytes to the commit and prevents silent substitution on resume. It requires retention or exact rebuilding. A plain signed commit tag loses this binding. |
| Exact headers | Keep current output while using CLI.1. For a future switch, accept repeatable packaging with equivalent names, contents, modes and attribution after review. Enforcing identical gzip bytes would retain custom writers. |
| Numeric ID | Keep the explicit second approval. One copied value protects against a different draft with the same tag. UI approval transfers the final identity and completeness check to the maintainer. |
| Automatic reconciliation | Keep it. It adds API maintenance and reads, but verifies all pages before filling gaps, including fallback hashing. Manual recovery is reasonable for rare releases with a disciplined single operator. |

### Manual alternative

Keep CLI.1, the signed plan and tag verification. Expose a read-only check after the atomic push. One maintainer lists every release page including drafts, matches the tag, ID, approved SHA, title and notes, and creates a draft only after confirming absence. Record its ID. Compare every asset's state, size and digest, downloading when needed. Upload only absent names to a unique matching draft. Re-read everything before publishing via the UI. On a lost reply repeat the reads, including the same ID after publication. A matching public release ends the procedure. Stop on uncertainty, duplicates, partial uploads, conflicting data or a published mismatch. Never use overwrite or a blind rerun.

This removes automatic writes or even the entire GitHub adapter depending on how much verification is manual. It replaces two Make invocations with at least six operator actions (inventory, create, upload, download/compare, approve, confirm) and up to 6N+1 asset checks per pass. The same procedure can recover a native OSS draft. #6 already implements and tests the repetitive part.

## Cost of equivalent releases

Physical lines include comments and blanks (`wc -l` at each pinned tree). Scope is the four handoff files. Ranges below allocate whole blocks including adjacent whitespace and imports. Only baseline, prototype and test counts are measured. Production rewrites and effort are estimates for one engineer familiar with the project.

| File | Main | #6 | Disposition |
| --- | ---: | ---: | --- |
| `archive.go` | 108 | 108 | Keep. Only lines 59–108 are the container writers and timestamp policy. OSS replaces the file if the generator takes over attribution. |
| `artifacts.go` | 184 | 236 | Keep. #6 adds 52 net for shared outside-path and canonical inspection. A hybrid can replace #6 lines 98–114, 133–167 and 230–236 (59), retaining 177 around naming, staging and inspection. Move executable checks into the adapter. |
| `batch.go` | 0 | 175 | Keep `plan`, `message`, `publishBatch`, `notes` and `verifyTags` for reviewed bytes, notes, approval and refs. |
| `github.go` | 0 | 253 | Keep `gh`, `list`, `find`, `missing`, `upload`, `complete` and `reconcile` for state-aware writes. |
| **Total** | **292** | **772** | **480 new net in #6.** Outside the table, dispatch adds four net lines in `main.go` and six in Makefile. |

From main alone, the comparable gross replacement is 108 plus `artifacts.go` lines 91–107 and 126–184 (76), leaving 108. That 184-line upper bound includes identity and integrity checks which must return elsewhere. Do not add it to #6 savings.

| Candidate | Retained and added production work | Initial change and ongoing work |
| --- | --- | --- |
| Custom + #6 | 772, no new generator. No production changes in this research. | 0.5–1 day to review and rehearse. Maintain Go writers, `gh` and API tests. |
| Custom, manual | Avoid up to 253 proposed lines. Keep ~519 and allow 15–35 for read-only entry points and dispatch changes. | 1–2 days to narrow, document and rehearse. Operator owns comparisons. A smaller reduction keeps remote reads and drops `upload` and `reconcile` (81 gross lines). |
| Hybrid + #6 | 605 retained + 90 generator + ~60–110 for isolation, invocation, selection and binary validation = **755–805**. All publication code remains. | 2–4 days to integrate and port tests. Two toolchains, version pins, generated YAML, independent policy checks and #6's operator steps. |
| Native OSS + manual | Keep 177 plus ~110 for plan and refs (`batch.go` 1–53, 119–175). Avoid 253 and replace 65 of #6's batch lines. Add 90 and ~95–185 for the hybrid checks plus tag selection and preflight = **472–562**. | 3–5 days. Require a plain batch tag, native rebuild, manual recovery and a full draft comparison. Requiring automated recovery brings back much of the adapter. |
| Pro | Budget the same generator, verification and signing floor as OSS. Preparation may remove rebuild coordination. No measured code savings for conflict handling. | At least the OSS integration plus license administration and testing. Recurring cost below. |

The manual paths preserve the required outcomes only with the extra operator checks. The recommended path has the fewest moving parts for the tested guarantees. All retain Git, Go, Make, SSH signing and Multimod. Native OSS adds a pinned binary and authenticated API access. The hybrid needs that binary and #6's GitHub CLI.

**Separate counts.** The 90-line [Go helper](generate.go) includes the handwritten YAML templates. No extra checked-in configuration or third-party Go library. It emits 31 / 75 lines for one / three members, including loopback settings. The research-only bootstrap and driver total 148 lines, the three scenario scripts 172 and the two Python checks 205. These 525 lines include fixtures, verification and fake transport, outside production estimates. The existing archive, artifact and release test files total 544 lines on main. With #6's fake and publisher tests they total 915 (+371). Preserve behavioral tests across any migration, adapting header expectations and adding configuration and isolation regressions. Manual publication transfers fake-write coverage to operator rehearsals.

### Pro and future OCI work

**Documentation only, checked 2026-12-16.** [Monorepo prefixes][mono] select current and previous tags for a subproject. OSS already handles multi-directory builds. [Pro][pro] documents `release --prepare` followed by `publish` and `announce` or `continue`. That could separate preparation from upload. Pre-tag preparation with this exact tag arrangement and safe remote reconciliation remain unverified. The pinned OSS binary rejected both `monorepo` and `--prepare`.

Pro is a separate commercial binary. [The EULA][eula] requires a valid key. The pricing page mentions sponsor discounts. Neither source establishes automatic free eligibility for this public repository. Confirm organization eligibility and any concession with the vendor before budgeting. Published prices are in USD.

| Tier | Listed scope | Monthly | Annual |
| --- | --- | ---: | ---: |
| Personal | Personal projects | $15 | $165 |
| Startup | Up to 20 people and 5 repositories | $22 | $247 |
| Business | Up to 100 people and 20 repositories | $86 | $948 |
| Enterprise | Unlimited users and repositories | $300 | $3,300 |

Access expires at the end of the paid term after cancellation. No purchase, trial or Pro execution.

OCI could reuse validated membership, target binaries and the approval record. Registry digests, manifests and retry state would be separate from GitHub assets. A future requirement to build and promote the same binaries across both destinations would justify a new comparison with real image fixtures. A planned second destination alone does not remove any tested GitHub responsibility.

## Smallest next task

1. Maintainer reviews #6's one extra signed tag, checksum binding, single-writer rule and numeric approval. Merge #6 as written if accepted. No packaging migration.
2. Before a public release, rehearse the approved merge SHA from a fresh isolated checkout. In a separate follow-up, reject ignored files in release inputs immediately before the build. Use a second pristine checkout if the checks leave local files behind. Require a regression that rejects the ignored Go input while retaining tracked notices.
3. Accept when the seven-file real batch repeats, native smoke tests pass, independent inspection matches the approved inventory, and disposable 19-file retries still produce one create and one publish. Stop **before pushing any public tag** if a check fails. Discard local drafts and refs, keep CLI.1, and defer or revert the publisher through review. Once refs are public, follow [the recovery guide][recovery] and never move them.

[main]: https://github.com/go-waitfor/contrib/tree/8c374830a7714a04a1c0b7d0eb175ddf3774fcf9
[pr]: https://github.com/go-waitfor/contrib/tree/610e004281ea87ea304e87ef3d79a922e7f5a97a
[gr]: https://github.com/goreleaser/goreleaser/tree/2d96a9c89438b9655b82562b95d986f40caee54c
[install]: https://github.com/go-waitfor/contrib/blob/8c374830a7714a04a1c0b7d0eb175ddf3774fcf9/tools/install.sh
[validation]: https://github.com/go-waitfor/contrib/blob/8c374830a7714a04a1c0b7d0eb175ddf3774fcf9/tools/main.go#L95-L280
[builder]: https://github.com/go-waitfor/contrib/blob/8c374830a7714a04a1c0b7d0eb175ddf3774fcf9/tools/artifacts.go#L16-L160
[attribution]: https://github.com/go-waitfor/contrib/blob/8c374830a7714a04a1c0b7d0eb175ddf3774fcf9/tools/archive.go#L22-L57
[plan]: https://github.com/go-waitfor/contrib/blob/610e004281ea87ea304e87ef3d79a922e7f5a97a/tools/batch.go#L24-L83
[sign]: https://github.com/go-waitfor/contrib/blob/610e004281ea87ea304e87ef3d79a922e7f5a97a/tools/batch.go#L129-L175
[publish]: https://github.com/go-waitfor/contrib/blob/610e004281ea87ea304e87ef3d79a922e7f5a97a/tools/github.go#L74-L253
[tests]: https://github.com/go-waitfor/contrib/blob/610e004281ea87ea304e87ef3d79a922e7f5a97a/tools/publish_test.go
[recovery]: https://github.com/go-waitfor/contrib/blob/610e004281ea87ea304e87ef3d79a922e7f5a97a/RELEASING.md#recovery
[gitpipe]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/internal/pipe/git/git.go#L281-L346
[semver]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/internal/pipe/semver/semver.go#L23-L44
[snapshotcode]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/cmd/release.go#L131-L165
[grsum]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/internal/pipe/checksums/checksums.go#L132-L211
[grcreate]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/internal/client/github.go#L529-L707
[grfind]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/internal/client/github.go#L944-L965
[grupload]: https://github.com/goreleaser/goreleaser/blob/2d96a9c89438b9655b82562b95d986f40caee54c/internal/client/github.go#L803-L876
[regression]: https://github.com/go-waitfor/contrib/commit/d10e5b59a036f1d59fd39918e857d79e9dc46303
[builds]: https://goreleaser.com/customization/builds/builders/go/
[archives]: https://goreleaser.com/customization/package/archives/
[sums]: https://goreleaser.com/customization/package/checksum/
[snapshots]: https://goreleaser.com/customization/publish/snapshots/
[scm]: https://goreleaser.com/customization/publish/scm/
[ghurls]: https://goreleaser.com/customization/publish/scm/github/
[mono]: https://goreleaser.com/customization/monorepo/
[pro]: https://goreleaser.com/pro/
[eula]: https://goreleaser.com/resources/eula/
