# Working in contrib

Follow [the development checklist and commands](CONTRIBUTING.md). Keep
changes scoped to the requested integration or repository tooling. Preserve
attribution, licensing and unrelated work.

Keep core and CLI changes in their own repositories. No root Go module,
aggregate imports, runtime registry, init registration, plugins or separate
integration manifests. Discover integration directories from go.mod and keep
release membership in versions.yaml. Never align dependencies during checks.

Exercise workflow changes in disposable fixtures. Follow the
[release guide](RELEASING.md) for previews. Publishing tags, creating releases
and merging are maintainer actions.
