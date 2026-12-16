// Feed make -s release-check to stdin in a clean, disposable checkout.
// The preview is the validated stable set. Never infer membership from tags.
package main

import (
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
)

func main() {
	var version, commit string
	if n, err := fmt.Scanf("version %s\ncommit %s\n", &version, &commit); err != nil || n != 2 {
		log.Fatal("missing preview")
	}
	var builds, archives strings.Builder
	var key, tag string
	for {
		if _, err := fmt.Scan(&key, &tag); err != nil {
			if err == io.EOF {
				break
			}
			log.Fatal(err)
		}
		dir, ok := strings.CutSuffix(tag, "/"+version)
		if key != "tag" || !ok || strings.Contains(dir, "/") {
			log.Fatal(tag)
		}
		fmt.Fprintf(&builds, `  - id: %[1]q
    dir: %[1]q
    main: "./cmd/waitfor-%[1]s"
    binary: "waitfor-%[1]s"
    env: [CGO_ENABLED=0]
    goos: [linux, darwin, windows]
    goarch: [amd64, arm64]
    flags: [-mod=readonly, -trimpath, -buildvcs=false]
    ldflags: ["-s -w -X main.releaseVersion=%[2]s"]
`, dir, version)
		fmt.Fprintf(&archives, `  - id: %[1]q
    ids: [%[1]q]
    formats: [tar.gz]
    format_overrides: [{goos: windows, formats: [zip]}]
    name_template: "waitfor-%[1]s_{{ .Version }}_{{ .Os }}_{{ .Arch }}"
    builds_info: {owner: root, group: root, mtime: "1980-01-01T00:00:00Z"}
    files:
`, dir)
		tree, err := exec.Command("git", "ls-tree", "-z", commit+":"+dir).Output()
		if err != nil {
			log.Fatal(err)
		}
		license := false
		for row := range strings.SplitSeq(string(tree), "\x00") {
			info, name, _ := strings.Cut(row, "\t")
			base, _, _ := strings.Cut(name, ".")
			if name != "LICENSE" && base != "NOTICE" && base != "NOTICES" {
				continue
			}
			if !strings.HasPrefix(info, "100") || strings.ContainsAny(name, "*?[]{}\\") {
				log.Fatalf("unsupported attribution file %q", name)
			}
			license = license || name == "LICENSE"
			fmt.Fprintf(&archives, `      - src: %q
        strip_parent: true
        info: {mode: 0644, owner: root, group: root, mtime: "1980-01-01T00:00:00Z"}
`, dir+"/"+name)
		}
		if !license {
			log.Fatal("missing license in ", dir)
		}
	}
	if builds.Len() == 0 {
		log.Fatal("empty set")
	}
	fmt.Printf(`version: 2
project_name: contrib
github_urls: {api: "http://127.0.0.1:1/", upload: "http://127.0.0.1:1/"}
dist: %q
snapshot: {version_template: %q}
checksum: {name_template: checksums.txt, algorithm: sha256}
release:
  github: {owner: fixture, name: example}
  draft: true
  target_commitish: "{{ .Commit }}"
builds:
%sarchives:
%s`, os.Args[1], strings.TrimPrefix(version, "v"), builds.String(), archives.String())
}
