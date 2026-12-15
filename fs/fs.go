// Modified from go-waitfor/waitfor-fs v2.0.0 to resolve local file URLs
// using the decoded path and preserve Windows drive letters.

package fs

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-waitfor/waitfor/v2"
)

const Scheme = "file"

type File struct {
	path string
}

func Use() waitfor.ResourceConfig {
	return waitfor.ResourceConfig{
		Scheme:  []string{Scheme},
		Factory: New,
	}
}

func New(u *url.URL) (waitfor.Resource, error) {
	if u == nil {
		return nil, fmt.Errorf("%q: %w", "url", waitfor.ErrInvalidArgument)
	}

	return &File{path: filePath(u)}, nil
}

func filePath(u *url.URL) string {
	// Keep the original lookup for anything outside file://./ and file:///.
	if u.Scheme != Scheme || u.Opaque != "" || u.OmitHost || u.User != nil ||
		(u.Host != "" && u.Host != ".") || !strings.HasPrefix(u.Path, "/") ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return strings.TrimPrefix(u.String(), "file://")
	}

	// Path is already decoded. Leave separators and dot segments for Stat.
	if u.Host == "." {
		return "." + u.Path
	}
	// On Windows, file:///C:/dir has a leading slash before the drive.
	if path := u.Path[1:]; len(filepath.VolumeName(path)) == 2 && filepath.IsAbs(path) {
		return path
	}
	return u.Path
}

func (f *File) Test(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	_, err := os.Stat(f.path)

	return err
}
