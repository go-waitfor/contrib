package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
)

// releasedVersions lists the stable batch versions tagged on a remote.
func releasedVersions(tags map[string]string) []string {
	var versions []string
	for ref := range tags {
		version, ok := strings.CutPrefix(ref, "refs/tags/contrib-")
		if ok && stableVersion(version) {
			versions = append(versions, version)
		}
	}
	slices.SortFunc(versions, semver.Compare)
	return versions
}

// checkSequence accepts the next patch or minor after the highest earlier
// release. Any version may start the sequence. Retrying a tagged version
// compares only with the others, so an interrupted release can resume.
func checkSequence(version string, released []string) error {
	var prev string
	for _, v := range released {
		switch c := semver.Compare(v, version); {
		case c > 0:
			return fmt.Errorf("versions.yaml: %s is older than released %s", version, v)
		case c < 0:
			prev = v
		}
	}
	if prev == "" {
		return nil
	}
	parts := func(v string) [3]int {
		var n [3]int
		for i, s := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3) {
			n[i], _ = strconv.Atoi(s)
		}
		return n
	}
	p := parts(prev)
	patch := fmt.Sprintf("v%d.%d.%d", p[0], p[1], p[2]+1)
	minor := fmt.Sprintf("v%d.%d.0", p[0], p[1]+1)
	if version != patch && version != minor {
		return fmt.Errorf("versions.yaml: %s must follow released %s as %s or %s", version, prev, patch, minor)
	}
	return nil
}

// review reports the release state of the reviewed tree without writing
// anything. Only Git reads reach origin, so it needs no credentials.
func (r release) review() error {
	remote, err := tagIDs("origin")
	if err != nil {
		return err
	}
	if err := checkSequence(r.version, releasedVersions(remote)); err != nil {
		return err
	}
	b := r.batch("")
	var missing []string
	for _, ref := range b.refs {
		if remote[ref] == "" {
			missing = append(missing, strings.TrimPrefix(ref, "refs/tags/"))
		}
	}
	batchRef := "refs/tags/" + b.tag
	if remote[batchRef] != "" {
		fmt.Printf("## Release review: %s is released\n\n", b.title)
		fmt.Printf("`%s` tags commit `%s`. The next release needs a new version in versions.yaml and docs/releases/<version>.md.\n", b.tag, remote[batchRef+"^{}"])
		if len(missing) > 0 {
			fmt.Printf("\nNot yet released, waiting for the next version: `%s`.\n", strings.Join(missing, "`, `"))
		}
		return nil
	}
	if len(missing) != len(b.refs) {
		return fmt.Errorf("origin has part of the %s tags without %s, follow the Recovery section of RELEASING.md: missing %s",
			r.version, b.tag, strings.Join(missing, ", "))
	}
	if err := b.notes(); err != nil {
		return err
	}
	assets := append([]string{"checksums.txt"}, r.archives()...)
	fmt.Printf("## Release review: %s is pending\n\n", b.title)
	fmt.Println("After merge, Prepare release pushes these tags publicly before the draft exists. Review the notes now. Changing them after Prepare takes a new version.")
	fmt.Printf("\n### Tags (%d)\n\n", len(b.refs))
	for _, ref := range b.refs {
		fmt.Printf("- `%s`\n", strings.TrimPrefix(ref, "refs/tags/"))
	}
	fmt.Printf("\n### Assets (%d)\n\n<details><summary>File names</summary>\n\n", len(assets))
	for _, name := range assets {
		fmt.Printf("- `%s`\n", name)
	}
	fmt.Println("\n</details>")
	fmt.Println("\n### Release body")
	fmt.Println("\nThis preview shows commit `" + r.sha + "`. The release records the commit dispatched on main.")
	fmt.Printf("\n---\n\n%s\n", b.body)
	return nil
}
