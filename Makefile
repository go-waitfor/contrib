export GOTOOLCHAIN := local
export GOWORK := off
export MODULE FULL OUT APPROVED NOTES DRAFT_ID

repo = go -C tools run -mod=readonly .

ifneq ($(filter release-publish,$(MAKECMDGOALS)),)
ifneq ($(MAKECMDGOALS),release-publish)
$(error invoke release-publish separately after reviewing the draft ID)
endif
endif

.PHONY: modules workspace check test-foundation release-check release-artifacts release-plan release-draft release-publish install-tools

modules workspace release-check release-plan release-draft release-publish:
	@$(repo) $@

release-artifacts:
	@GOENV=off GOFLAGS= GOEXPERIMENT= GOOS= GOARCH= GOAMD64=v1 GOARM64=v8.0 CGO_ENABLED=0 $(repo) $@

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
	go -C tools test -mod=readonly -count=1 -v ./...

install-tools:
	sh tools/install.sh
