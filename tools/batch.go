package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

func (r release) batch(out string) batch {
	b := batch{release: r, out: out, tag: "contrib-" + r.version, title: "Waitfor Contrib " + r.version}
	for _, dir := range r.dirs {
		b.refs = append(b.refs, "refs/tags/"+dir+"/"+r.version)
	}
	b.refs = append(b.refs, "refs/tags/"+b.tag)
	return b
}

func (r release) archives() []string {
	var names []string
	for _, dir := range r.dirs {
		for _, target := range targets {
			name, _ := target.names(dir, r.version)
			names = append(names, name)
		}
	}
	return names
}

func (b *batch) inspectAssets() error {
	info, err := os.Lstat(b.out)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("OUT must be an existing directory, not a symlink: %s", b.out)
	}
	b.assets, _, err = inspect(b.out, b.archives(), true)
	return err
}

// Local previews take an existing directory. The workflows always construct
// their own private batch, either from source or from the reviewed release.
func (r release) plan() (batch, error) {
	if os.Getenv("APPROVED") != r.sha {
		return batch{}, fmt.Errorf("APPROVED must equal the full HEAD commit %s", r.sha)
	}
	out, err := outsideCheckout("OUT", os.Getenv("OUT"))
	if err != nil {
		return batch{}, err
	}
	b := r.batch(out)
	err = b.inspectAssets()
	return b, err
}

// checksums.txt sorts before every waitfor-* archive.
func (b batch) message() string { return "checksums.txt SHA256 " + b.assets[0].digest }

func (r release) previewBatch(action string) error {
	b, err := r.plan()
	if err != nil {
		return err
	}
	if action == "release-images" {
		return b.images(os.Getenv("IMAGES"))
	}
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

func (b *batch) notes() error {
	path := "docs/releases/" + b.version + ".md"
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("expected reviewed release notes at %s", path)
	}
	data, err := exec.Command("git", "cat-file", "blob", b.sha+":"+path).Output()
	if err != nil {
		return fmt.Errorf("read %s at %s: %w", path, b.sha, err)
	}
	if !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 {
		return errors.New("release notes must contain UTF-8 Markdown")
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
