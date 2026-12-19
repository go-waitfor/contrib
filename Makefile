export GOTOOLCHAIN := local
export GOWORK := off
export MODULE FULL OUT IMAGES APPROVED RELEASE_VERSION DRAFT_ID

repo = go -C tools run -mod=readonly .

# Both source checks rely on Git's default wildcards matching across directories.
ifneq ($(filter release-%,$(MAKECMDGOALS)),)
unexport GIT_LITERAL_PATHSPECS GIT_NOGLOB_PATHSPECS GIT_GLOB_PATHSPECS
endif

writers = release-prepare release-publish release-publish-images
ifneq ($(filter $(writers),$(MAKECMDGOALS)),)
ifneq ($(words $(MAKECMDGOALS)),1)
$(error invoke each release operation separately)
endif
endif

.PHONY: modules workspace check test-foundation release-check release-review release-artifacts release-plan release-images release-resolve $(writers) install-tools

modules workspace release-check release-review release-resolve release-publish release-publish-images:
	@$(repo) $@

release-artifacts release-plan release-images release-prepare:
	@GOENV=off GOFLAGS= GOEXPERIMENT= GOOS= GOARCH= GOAMD64=v1 GOARM64=v8.0 CGO_ENABLED=0 $(repo) $@

# Check the tooling before go run can compile an extra source, even an ignored one.
.PHONY: release-tools
release-check release-review release-artifacts release-plan release-images release-resolve $(writers): release-tools
release-tools:
	@set -eu; extra=$$(git ls-files --others -- 'tools/*.go'); \
	if [ -n "$$extra" ]; then \
		printf 'Unexpected Go source, use a fresh checkout:\n%s\n' "$$extra" >&2; exit 1; \
	fi

check:
	@set -eu; dirs=$$($(repo) check); \
	for dir in tools $$dirs; do ( \
		echo "==> $$dir"; cd "$$dir"; \
		files=$$(find . -name vendor -prune -o -name '*.go' -type f -exec gofmt -l {} +); \
		if [ -n "$$files" ]; then echo "Run gofmt on $$files" >&2; exit 1; fi; \
		go mod tidy -diff; \
		go vet -mod=readonly ./...; \
		go build -mod=readonly -o /dev/null ./...; \
		flags=; if [ "$$dir" = tools ]; then flags=-short; fi; \
		go test -mod=readonly $$flags ./...; \
		if [ "$(FULL)" = 1 ]; then \
			go test -mod=readonly -race $$flags ./...; \
			golangci-lint run --no-config --modules-download-mode=readonly ./...; \
		fi \
	); done

test-foundation:
	multimod verify
	go -C tools test -mod=readonly -count=1 -timeout=30m -v ./...

install-tools:
	sh tools/install.sh
