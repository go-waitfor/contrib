package main

import (
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Read the same two kinds of IDs from the checkout and from origin. A
// lightweight tag has no peeled entry and must never count as an absence.
func tagIDs(remote string) (map[string]string, error) {
	data, err := git("ls-remote", "--tags", remote)
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	for line := range strings.SplitSeq(data, "\n") {
		if line == "" {
			continue
		}
		oid, ref, ok := strings.Cut(line, "\t")
		if !ok || oid == "" || ids[ref] != "" {
			return nil, fmt.Errorf("ambiguous tag listing from %s: %q", remote, line)
		}
		ids[ref] = oid
	}
	return ids, nil
}

func readTags() (local, remote map[string]string, err error) {
	local, err = tagIDs(".")
	if err != nil {
		return nil, nil, err
	}
	remote, err = tagIDs("origin")
	return local, remote, err
}

// Inspect the raw object by ID. A peeled commit alone would accept a chain
// of tags, and Git's subject formatter folds lines in the annotation.
func annotation(ref, sha string, local, remote map[string]string) (string, error) {
	oid := local[ref]
	if oid == "" || local[ref+"^{}"] != sha {
		return "", fmt.Errorf("%s must be an annotated tag of %s", ref, sha)
	}
	if remote[ref] != oid || remote[ref+"^{}"] != sha {
		return "", fmt.Errorf("remote %s differs from local object %s or commit %s", ref, oid, sha)
	}
	raw, err := exec.Command("git", "cat-file", "tag", oid).Output()
	if err != nil {
		return "", fmt.Errorf("read annotated tag %s: %w", ref, err)
	}
	header, message, ok := strings.Cut(string(raw), "\n\n")
	want := "object " + sha + "\ntype commit\ntag " + strings.TrimPrefix(ref, "refs/tags/") + "\ntagger "
	if !ok || !strings.HasPrefix(header, want) {
		return "", fmt.Errorf("%s must name itself and point directly to commit %s", ref, sha)
	}
	return message, nil
}

func (b batch) tagMessage(ref string) string {
	if ref == "refs/tags/"+b.tag {
		return b.message()
	}
	return "Module set stable-v1, Version " + b.version
}

func (b batch) checkTags(local, remote map[string]string) error {
	for _, ref := range b.refs {
		message, err := annotation(ref, b.sha, local, remote)
		if err != nil {
			return err
		}
		if message != b.tagMessage(ref)+"\n" {
			return fmt.Errorf("%s annotation mismatch, expected exactly %q", ref, b.tagMessage(ref))
		}
	}
	return nil
}

func (b batch) verifyTags() error {
	local, remote, err := readTags()
	if err != nil {
		return err
	}
	return b.checkTags(local, remote)
}

// An interrupted run must see either no tags or the complete original set.
// In particular, never fill a partial push or recreate matching tag objects.
func (b batch) pushTags() error {
	local, remote, err := readTags()
	if err != nil {
		return err
	}
	for _, ref := range b.refs {
		if local[ref] != "" || remote[ref] != "" {
			return b.checkTags(local, remote)
		}
	}
	r, err := b.find(0)
	if err != nil {
		return err
	}
	if r.ID != 0 {
		return fmt.Errorf("release %d exists without the planned tags", r.ID)
	}
	for _, ref := range b.refs {
		if _, err := git("tag", "-a", "--no-sign", "-m", b.tagMessage(ref), strings.TrimPrefix(ref, "refs/tags/"), b.sha); err != nil {
			return err
		}
	}
	local, err = tagIDs(".")
	if err != nil {
		return err
	}
	if err := b.checkTags(local, local); err != nil {
		return err
	}
	if err := b.verifyInputs(); err != nil {
		return err
	}
	_, pushErr := git(append([]string{"push", "--atomic", "--no-follow-tags", "origin"}, b.refs...)...)
	// A lost reply can follow a successful atomic push. Reconcile against
	// the exact IDs checked before the write, never a second push.
	remote, err = tagIDs("origin")
	if err == nil {
		err = b.checkTags(local, remote)
	}
	if err != nil {
		return errors.Join(pushErr, err)
	}
	return nil
}
