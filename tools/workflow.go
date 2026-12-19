package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func reviewedID() (int64, error) {
	value := os.Getenv("DRAFT_ID")
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 || strconv.FormatInt(id, 10) != value {
		return 0, errors.New("set DRAFT_ID to the reviewed numeric release ID")
	}
	return id, nil
}

// Only trust commits that could have been selected by a dispatch on main.
// A rerun keeps the original dispatch SHA even when main has advanced.
func dispatchHistory() ([]string, error) {
	if os.Getenv("GITHUB_EVENT_NAME") != "workflow_dispatch" || os.Getenv("GITHUB_REPOSITORY") != repository ||
		os.Getenv("GITHUB_REF") != "refs/heads/main" || os.Getenv("MODULE") != "" {
		return nil, fmt.Errorf("release requires a manual dispatch of the entire set on %s main", repository)
	}
	origin, err := git("config", "--get-all", "remote.origin.url")
	if err != nil || strings.TrimSuffix(origin, ".git") != "https://github.com/"+repository {
		return nil, fmt.Errorf("expected origin to be https://github.com/%s", repository)
	}
	fetch, err := git("remote", "get-url", "--all", "origin")
	if err != nil {
		return nil, err
	}
	push, err := git("remote", "get-url", "--push", "--all", "origin")
	if err != nil || fetch != push {
		return nil, errors.New("origin must have the same fetch and push URL")
	}
	if _, err := git("fetch", "--quiet", "--no-tags", "origin", "refs/heads/main"); err != nil {
		return nil, err
	}
	history, err := git("rev-list", "--first-parent", "FETCH_HEAD")
	if err != nil {
		return nil, err
	}
	main := strings.Fields(history)
	at := slices.Index(main, os.Getenv("GITHUB_SHA"))
	if at < 0 {
		return nil, errors.New("expected dispatch SHA on main")
	}
	return main[at:], nil
}

// Run on the dispatch revision before checking out any older code. Only
// the verified commit ID goes to stdout, never a ref supplied by GitHub.
func resolveRelease() error {
	id, err := reviewedID()
	if err != nil {
		return err
	}
	head, err := cleanCommit()
	if err != nil {
		return err
	}
	if head != os.Getenv("GITHUB_SHA") {
		return errors.New("expected checkout at the dispatch SHA")
	}
	history, err := dispatchHistory()
	if err != nil {
		return err
	}
	r, err := getRelease(id)
	if err != nil {
		return err
	}
	version, ok := strings.CutPrefix(r.Tag, "contrib-")
	if !ok || !stableVersion(version) {
		return fmt.Errorf("release %d has invalid batch tag %q", id, r.Tag)
	}
	if !slices.Contains(history, r.Target) {
		return fmt.Errorf("expected release commit %s on main at dispatch", r.Target)
	}
	local, remote, err := readTags()
	if err != nil {
		return err
	}
	if _, err := annotation("refs/tags/"+r.Tag, r.Target, local, remote); err != nil {
		return err
	}
	fmt.Println(r.Target)
	return nil
}

func (b batch) verifyInputs() error {
	if err := b.checkSources("tools"); err != nil {
		return err
	}
	return b.revalidate()
}

func (r release) workflow(action string) (err error) {
	if err := r.checkSources("tools"); err != nil {
		return err
	}
	history, err := dispatchHistory()
	if err != nil {
		return err
	}
	if !slices.Contains(history, r.sha) {
		return fmt.Errorf("expected release commit %s on main at dispatch", r.sha)
	}
	if action == "release-prepare" && (r.sha != history[0] || os.Getenv("RELEASE_VERSION") != r.version) {
		return fmt.Errorf("expected the dispatch SHA and stable-v1 version %s", r.version)
	}
	if action == "release-prepare" {
		remote, err := tagIDs("origin")
		if err != nil {
			return err
		}
		if err := checkSequence(r.version, releasedVersions(remote)); err != nil {
			return err
		}
	}
	// A valid Go module path can still be an invalid GHCR repository.
	// Detect that before publishing any part of the batch.
	for _, dir := range r.dirs {
		if _, err := imageReference(dir, r.version); err != nil {
			return err
		}
	}
	work, err := os.MkdirTemp("", "waitfor-release-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(work)) }()
	b := r.batch(filepath.Join(work, "dist"))
	if err := b.notes(); err != nil {
		return err
	}
	if action == "release-prepare" {
		if err := b.artifacts(b.out); err != nil {
			return err
		}
		if err := b.inspectAssets(); err != nil {
			return err
		}
		if err := b.verifyBuild(); err != nil {
			return err
		}
		if err := b.pushTags(); err != nil {
			return err
		}
		if err := b.consumers(work); err != nil {
			return err
		}
		if err := b.verifyTags(); err != nil {
			return err
		}
		if err := b.verifyInputs(); err != nil {
			return err
		}
		return b.prepareDraft()
	}
	id, err := reviewedID()
	if err != nil {
		return err
	}
	if err := b.recoverAssets(id); err != nil {
		return err
	}
	if err := b.verifyTags(); err != nil {
		return err
	}
	if action == "release-publish-images" {
		return b.publishImages(id)
	}
	return b.publish(id)
}
