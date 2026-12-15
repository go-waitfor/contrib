package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

type entry struct {
	name string
	mode os.FileMode
	data []byte
}

// Ignored files can exist in a clean checkout. Read both the names and
// contents of the module's attribution files from the reviewed commit.
func attribution(sha, dir string) ([]entry, error) {
	tree, err := exec.Command("git", "ls-tree", "-z", sha+":"+dir).Output()
	if err != nil {
		return nil, fmt.Errorf("%s: git ls-tree: %w", dir, err)
	}
	var docs []entry
	for record := range strings.SplitSeq(string(tree), "\x00") {
		if record == "" {
			continue
		}
		header, name, ok := strings.Cut(record, "\t")
		fields := strings.Fields(header) // mode, type, object ID
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("%s: invalid git ls-tree output", dir)
		}
		base, _, _ := strings.Cut(name, ".")
		if name != "LICENSE" && base != "NOTICE" && base != "NOTICES" {
			continue
		}
		if fields[1] != "blob" || (fields[0] != "100644" && fields[0] != "100755") {
			return nil, fmt.Errorf("%s/%s must be a regular file", dir, name)
		}
		data, err := exec.Command("git", "cat-file", "blob", fields[2]).Output()
		if err != nil {
			return nil, fmt.Errorf("%s/%s: git cat-file: %w", dir, name, err)
		}
		docs = append(docs, entry{name, 0644, data})
	}
	// Git lists regular files in byte order, so LICENSE precedes all notices.
	if len(docs) == 0 || docs[0].name != "LICENSE" {
		return nil, fmt.Errorf("%s/LICENSE must be committed", dir)
	}
	return docs, nil
}

// The executable comes first, followed by LICENSE and sorted notices.
// Use the DOS epoch for all containers, independent of source metadata.
var epoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

func writeArchive(path string, files []entry) (err error) {
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if strings.HasSuffix(path, ".zip") {
		return writeZip(out, files)
	}
	return writeTarGz(out, files)
}

func writeZip(out io.Writer, files []entry) (err error) {
	z := zip.NewWriter(out)
	defer func() { err = errors.Join(err, z.Close()) }()
	for _, file := range files {
		h := zip.FileHeader{Name: file.name, Method: zip.Deflate, Modified: epoch}
		h.SetMode(file.mode)
		w, err := z.CreateHeader(&h)
		if err != nil {
			return err
		}
		if _, err := w.Write(file.data); err != nil {
			return err
		}
	}
	return nil
}

func writeTarGz(out io.Writer, files []entry) (err error) {
	gz := gzip.NewWriter(out)
	gz.ModTime = epoch
	defer func() { err = errors.Join(err, gz.Close()) }()
	tw := tar.NewWriter(gz)
	defer func() { err = errors.Join(err, tw.Close()) }()
	for _, file := range files {
		h := tar.Header{Name: file.name, Mode: int64(file.mode), Size: int64(len(file.data)), ModTime: epoch, Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(&h); err != nil {
			return err
		}
		if _, err := tw.Write(file.data); err != nil {
			return err
		}
	}
	return nil
}
