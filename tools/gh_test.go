package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Run the test executable as gh. Only the transport is substituted.
// Its entire state, including the bytes received on stdin, is disposable.
type service struct {
	Record        githubRelease
	Assets        []githubAsset
	Calls, Writes []string
	Duplicate     bool
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "gh" {
		log.SetFlags(0)
		if slices.Equal(os.Args[1:], []string{"auth", "setup-git", "--hostname", "github.com"}) {
			return // The disposable origin accepts only local file transport.
		}
		path := os.Getenv("FAKE_GH")
		var s service
		must := func(err error) {
			if err != nil {
				log.Fatal(err)
			}
		}
		state, err := os.ReadFile(path)
		must(err)
		must(json.Unmarshal(state, &s))
		input, err := io.ReadAll(os.Stdin)
		must(err)
		before := len(s.Writes)
		if os.Getenv("INTERRUPT_AFTER_PUBLISH") != "" && before > 0 && s.Writes[before-1] == "publish" {
			log.Fatal("interrupted after publication")
		}
		s.call(path, os.Args[1:], input)
		data, err := json.Marshal(s)
		must(err)
		must(os.WriteFile(path, data, 0600))
		if len(s.Writes) > before && os.Getenv("LOSE_RESPONSE") == s.Writes[before] {
			log.Fatal("simulated lost response")
		}
		return
	}
	os.Exit(m.Run())
}

func (s *service) call(path string, args []string, data []byte) {
	const root = "repos/go-waitfor/contrib/releases"
	const record = root + "/42"
	const upload = "https://uploads.github.com/" + record + "/assets?name="
	respond := func(v any) {
		if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
			log.Fatal(err)
		}
	}
	request := strings.Join(args, " ")
	s.Calls = append(s.Calls, request)
	writeCall := func(op string) {
		s.Writes = append(s.Writes, op)
	}
	switch {
	case args[0] == "release":
		version := os.Getenv("RELEASE_VERSION")
		if !slices.Equal(args, []string{"release", "create", "contrib-" + version, "--repo", "github.com/go-waitfor/contrib", "--draft", "--verify-tag", "--target", os.Getenv("GITHUB_SHA"), "--title", "Waitfor Contrib " + version, "--notes-file", "-"}) || s.Record.ID != 0 {
			log.Fatal(request)
		}
		writeCall("create")
		s.Record = githubRelease{ID: 42, Tag: args[2], Name: args[10], Target: args[8], Body: string(data), Draft: true, URL: "https://github.com/go-waitfor/contrib/releases/42"}
		s.Assets = []githubAsset{}
	case request == "api "+root+" --paginate":
		respond([]githubRelease{{ID: 7, Tag: "other"}})
		if s.Record.ID != 0 {
			respond([]githubRelease{s.Record})
		}
		if s.Duplicate {
			respond([]githubRelease{s.Record})
		}
	case request == "api "+record:
		respond(s.Record)
	case request == "api "+record+"/assets --paginate":
		mid := len(s.Assets) / 2
		respond(s.Assets[:mid])
		respond(s.Assets[mid:])
	case strings.HasPrefix(request, "api "+upload):
		name, err := url.QueryUnescape(strings.TrimPrefix(args[1], upload))
		if err != nil || filepath.Base(name) != name || !s.Record.Draft || !slices.Equal(args[2:], []string{"-X", "POST", "--input", "-", "-H", "Content-Type: application/octet-stream", "-H", fmt.Sprintf("Content-Length: %d", len(data))}) {
			log.Fatal(request)
		}
		writeCall(name)
		file := filepath.Join(path+".assets", name)
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			log.Fatal("duplicate upload: ", name)
		}
		if err := os.WriteFile(file, data, 0600); err != nil {
			log.Fatal(err)
		}
		s.Assets = append(s.Assets, githubAsset{ID: int64(len(s.Assets) + 1), Name: name, State: "uploaded", Size: int64(len(data)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data))})
	case strings.HasPrefix(request, "api "+root+"/assets/"):
		for _, a := range s.Assets {
			if request == fmt.Sprintf("api %s/assets/%d -H Accept: application/octet-stream", root, a.ID) {
				if filepath.Base(a.Name) != a.Name {
					log.Fatal(request)
				}
				data, err := os.ReadFile(filepath.Join(path+".assets", a.Name))
				if err != nil {
					log.Fatal(err)
				}
				if _, err := os.Stdout.Write(data); err != nil {
					log.Fatal(err)
				}
				return
			}
		}
		log.Fatal(request)
	case request == "api "+record+" -X PATCH -F draft=false":
		if !s.Record.Draft {
			log.Fatal("duplicate publication")
		}
		writeCall("publish")
		s.Record.Draft = false
	default:
		log.Fatal("unexpected gh ", request)
	}
}

func fakeGitHub(t *testing.T, base string) string {
	t.Helper()
	path := filepath.Join(base, "service")
	write(t, path, "{}")
	if err := os.MkdirAll(path+".assets", 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// HOME may contain a go/ directory that Make can mistake for the compiler.
	bin := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bin, "gh")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("FAKE_GH", path)
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "LOSE_RESPONSE", "INTERRUPT_AFTER_PUBLISH", "DRAFT_ID"} {
		t.Setenv(key, "")
	}
	t.Setenv("GH_CONFIG_DIR", base)
	return path
}

func loadService(t *testing.T, path string) service {
	t.Helper()
	var s service
	if err := json.Unmarshal([]byte(read(t, path)), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s service) save(t *testing.T, path string) {
	t.Helper()
	data, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, string(data))
}
