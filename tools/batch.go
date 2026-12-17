package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

const repository = "go-waitfor/contrib"

type batch struct {
	release
	out, tag, title, body string
	refs                  []string
	assets                []asset
}

func (r release) plan() (batch, error) {
	b := batch{release: r, tag: "contrib-" + r.version, title: "Waitfor Contrib " + r.version}
	if os.Getenv("APPROVED") != r.sha {
		return b, fmt.Errorf("APPROVED must equal the full HEAD commit %s", r.sha)
	}
	var names []string
	for _, dir := range r.dirs {
		b.refs = append(b.refs, "refs/tags/"+dir+"/"+r.version)
		for _, target := range targets {
			name, _ := target.names(dir, r.version)
			names = append(names, name)
		}
	}
	b.refs = append(b.refs, "refs/tags/"+b.tag)
	out, err := outsideCheckout("OUT", os.Getenv("OUT"))
	if err != nil {
		return b, err
	}
	info, err := os.Lstat(out)
	if err != nil || !info.IsDir() {
		return b, fmt.Errorf("OUT must be an existing directory, not a symlink: %s", out)
	}
	b.out = out
	b.assets, _, err = inspect(out, names, true)
	return b, err
}

// checksums.txt sorts before every waitfor-* archive.
func (b batch) message() string { return "checksums.txt SHA256 " + b.assets[0].digest }

func (r release) publishBatch(action string) error {
	b, err := r.plan()
	if err != nil {
		return err
	}
	if action == "release-images" {
		return b.images(os.Getenv("IMAGES"))
	}
	if action == "release-plan" {
		if err := b.verifyBuild(); err != nil {
			return fmt.Errorf("cannot verify release plan: %w", err)
		}
		fmt.Printf("version %s\ncommit %s\nbatch %s\ntitle %s\n%s\n", b.version, b.sha, b.tag, b.title, b.message())
		for _, ref := range b.refs {
			fmt.Println("ref", ref)
		}
		for _, a := range b.assets {
			fmt.Println("asset", a.name)
		}
		return nil
	}
	var id int64
	if action == "release-publish" || action == "release-publish-images" {
		id, err = strconv.ParseInt(os.Getenv("DRAFT_ID"), 10, 64)
		if err != nil || id <= 0 {
			return errors.New("set DRAFT_ID to the reviewed numeric release ID")
		}
	}
	var images string
	if action == "release-publish-images" {
		if images, err = imageSource(b.out, os.Getenv("IMAGES")); err != nil {
			return err
		}
	}
	if err := b.notes(os.Getenv("NOTES")); err != nil {
		return err
	}
	if err := b.verifyTags(); err != nil {
		return err
	}
	if action == "release-publish-images" {
		return b.publishImages(id, images)
	}
	return b.reconcile(id)
}

func (b *batch) notes(path string) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("NOTES must name the reviewed Markdown file: %w", err)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(b.out, path)
	if err != nil || filepath.IsLocal(rel) {
		return errors.New("NOTES must be outside OUT")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("NOTES must be a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 {
		return errors.New("NOTES must contain UTF-8 Markdown")
	}
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n## Standalone commands %s\n\nCommit %s\n\n", strings.TrimRight(string(data), "\r\n"), b.version, b.sha)
	for _, dir := range b.dirs {
		fmt.Fprintf(&body, "- `%s`\n", filepath.Base(commandPath(dir)))
	}
	body.WriteString("\nDownload your platform archive and `checksums.txt`. Compare the archive's SHA-256 with its exact filename entry before extracting, then run the command with `--version`.")
	b.body = body.String()
	return nil
}

func git(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(data)), nil
}

func (b batch) verifyTags() error {
	origin, err := git("config", "--get-all", "remote.origin.url")
	if err != nil {
		return err
	}
	switch strings.TrimSuffix(origin, ".git") {
	case "https://github.com/" + repository, "git@github.com:" + repository, "ssh://git@github.com/" + repository:
	default:
		return fmt.Errorf("expected origin to be github.com/%s, check the release clone", repository)
	}
	remote, err := git("ls-remote", "--tags", "origin")
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for line := range strings.SplitSeq(remote, "\n") {
		oid, ref, ok := strings.Cut(line, "\t")
		if ok {
			ids[ref] = oid
		}
	}
	for _, ref := range b.refs {
		// Read the identity, embedded name, direct target and message from
		// the very object whose signature Git verifies.
		data, err := git("verify-tag", "--format=%(objectname)%0a%(tag)%0a%(*objectname)%0a%(contents)%00%(contents:signature)", ref)
		if err != nil {
			return err
		}
		fields := strings.SplitN(data, "\n", 4)
		if len(fields) != 4 || "refs/tags/"+fields[1] != ref || fields[2] != b.sha {
			return fmt.Errorf("%s must be a signed tag of %s with that exact name", ref, b.sha)
		}
		if fields[1] == b.tag {
			// Git's subject formatter folds lines. Compare the actual signed text.
			contents, signature, ok := strings.Cut(fields[3], "\x00")
			if !ok || strings.TrimRight(contents, "\n") != b.message()+"\n"+signature {
				return fmt.Errorf("%s signed checksum mismatch, inspect the tag and restore the reviewed batch (local %s)", ref, b.message())
			}
		}
		for name, want := range map[string]string{ref: fields[0], ref + "^{}": b.sha} {
			if ids[name] != want {
				return fmt.Errorf("remote %s is %q, expected %s, inspect the atomic push before continuing", name, ids[name], want)
			}
		}
	}
	return nil
}
