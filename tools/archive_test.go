package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func contents(t *testing.T, r io.Reader) []byte {
	t.Helper()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func unpack(t *testing.T, path string) []entry {
	t.Helper()
	closeReader := func(r io.Closer) {
		t.Helper()
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	}
	var files []entry
	const stamp = 315532800 // 1980-01-01 UTC
	if strings.HasSuffix(path, ".zip") {
		z, err := zip.OpenReader(path)
		if err != nil {
			t.Fatal(err)
		}
		defer closeReader(z)
		for _, f := range z.File {
			if f.Modified.Unix() != stamp || f.Method != zip.Deflate {
				t.Fatalf("%s: unexpected ZIP metadata for %s", path, f.Name)
			}
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, entry{f.Name, f.Mode(), contents(t, r)})
			closeReader(r)
		}
		return files
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeReader(f)
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer closeReader(gz)
	if gz.Name != "" || gz.ModTime.Unix() != stamp || gz.OS != 255 {
		t.Fatalf("%s: unexpected gzip metadata %+v", path, gz.Header)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg || h.ModTime.Unix() != stamp || h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
			t.Fatalf("%s: unexpected tar header %+v", path, h)
		}
		files = append(files, entry{h.Name, h.FileInfo().Mode(), contents(t, tr)})
	}
	contents(t, gz) // read through the gzip checksum
	return files
}

func TestArchive(t *testing.T) {
	dir := t.TempDir()
	for _, tc := range []struct{ os, arch, name, exe string }{
		{"linux", "amd64", "waitfor-demo_1.2.3_linux_amd64.tar.gz", "waitfor-demo"},
		{"windows", "arm64", "waitfor-demo_1.2.3_windows_arm64.zip", "waitfor-demo.exe"},
	} {
		name, exe := (target{tc.os, tc.arch}).names("demo", "v1.2.3")
		equal(t, name, tc.name)
		equal(t, exe, tc.exe)
		path := filepath.Join(dir, name)
		files := []entry{{exe, 0755, []byte("binary")}, {"LICENSE", 0644, []byte("license")}}
		if err := writeArchive(path, files); err != nil {
			t.Fatal(err)
		}
		if err := writeArchive(path, files); err == nil {
			t.Fatal("overwrote duplicate archive")
		}
		got := unpack(t, path)
		if !slices.EqualFunc(got, files, func(a, b entry) bool {
			return a.name == b.name && a.mode == b.mode && bytes.Equal(a.data, b.data)
		}) {
			t.Fatalf("unexpected contents: %v", got)
		}
	}
}

func TestChecksums(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a"), "first")
	write(t, filepath.Join(dir, "z"), "last")
	for _, bad := range [][]string{{"a"}, {"a", "a"}, {"a", "b", "z"}} {
		if err := checksums(dir, bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if err := checksums(dir, []string{"z", "a"}); err != nil {
		t.Fatal(err)
	}
	equal(t, read(t, filepath.Join(dir, "checksums.txt")),
		fmt.Sprintf("%x  a\n%x  z\n", sha256.Sum256([]byte("first")), sha256.Sum256([]byte("last"))))
}

func inspectArchive(t *testing.T, path, dir, goos, arch string, docs []string) {
	t.Helper()
	files := unpack(t, path)
	exe := "waitfor-" + dir
	if goos == "windows" {
		exe += ".exe"
	}
	if len(files) != len(docs)+1 || files[0].name != exe || files[0].mode != 0755 {
		t.Fatalf("%s: unexpected entries or executable mode", path)
	}
	for i, name := range docs {
		doc := files[i+1]
		if doc.name != name || doc.mode != 0644 || string(doc.data) != read(t, filepath.Join(dir, name)) {
			t.Fatalf("%s: incorrect %s", path, name)
		}
	}

	info, err := buildinfo.Read(bytes.NewReader(files[0].data))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	equal(t, info.Main.Path, prefix+dir)
	equal(t, info.Path, prefix+dir+"/cmd/waitfor-"+dir)
	settings := make(map[string]string)
	for _, s := range info.Settings {
		settings[s.Key] = s.Value
	}
	for k, want := range map[string]string{
		"GOOS": goos, "GOARCH": arch, "CGO_ENABLED": "0", "-trimpath": "true",
		"vcs.revision": "", "GO" + strings.ToUpper(arch): map[string]string{"amd64": "v1", "arm64": "v8.0"}[arch],
	} {
		if settings[k] != want {
			t.Errorf("%s: %s=%q, want %q", path, k, settings[k], want)
		}
	}
}
