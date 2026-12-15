# Working in contrib

Follow [the development checklist and commands](CONTRIBUTING.md). Keep
changes scoped to the requested integration or repository tooling. Preserve
attribution, licensing and unrelated work.

Every integration must ship `cmd/waitfor-<directory>` in its own module.
Follow the [standalone command contract](CLI.md), including the private
[`releaseVersion` convention](CLI.md#version-reporting). Test through the
executable and include native argument examples in the module README.
Keep the module's LICENSE and applicable notices in its archive.
Keep core and the general-purpose CLI in their own repositories.
No root Go module, aggregate imports, runtime registry, init registration,
plugins or separate integration manifests. Discover integration directories
from go.mod and keep release membership in versions.yaml. Never align
dependencies during checks.

Exercise workflow changes in disposable fixtures. Follow the
[release guide](RELEASING.md) for previews. Publishing tags, creating releases
and merging are maintainer actions.
