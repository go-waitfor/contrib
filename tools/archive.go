package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type entry struct {
	name string
	mode os.FileMode
	data []byte
}

func attribution(dir string) ([]entry, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := []string{"LICENSE"}
	for _, f := range files {
		base, _, _ := strings.Cut(f.Name(), ".")
		if base == "NOTICE" || base == "NOTICES" {
			names = append(names, f.Name())
		}
	}
	var docs []entry
	for _, name := range names {
		path := filepath.Join(dir, name)
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New(path + " must be a regular file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		docs = append(docs, entry{name, 0644, data})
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
