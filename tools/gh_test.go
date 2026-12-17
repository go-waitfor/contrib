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
		s.call(path, os.Args[1:], input)
		data, err := json.Marshal(s)
		must(err)
		must(os.WriteFile(path, data, 0600))
		if len(s.Writes) > before && os.Getenv("LOSE_RESPONSE") == s.Writes[before] {
			log.Fatal("simulated lost response")
		}
		return
	}
	if filepath.Base(os.Args[0]) == "docker-credential-waitfor-fixture" {
		credentialHelper()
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
		if !slices.Equal(args, []string{"release", "create", "contrib-v1.23.4", "--repo", "github.com/go-waitfor/contrib", "--draft", "--verify-tag", "--target", os.Getenv("APPROVED"), "--title", "Waitfor Contrib v1.23.4", "--notes-file", "-"}) || s.Record.ID != 0 {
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
		if err := os.WriteFile(path+"."+name, data, 0600); err != nil {
			log.Fatal(err)
		}
		s.Assets = append(s.Assets, githubAsset{ID: int64(len(s.Assets) + 1), Name: name, State: "uploaded", Size: int64(len(data)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(data))})
	case request == "api "+root+"/assets/1 -H Accept: application/octet-stream":
		data, err := os.ReadFile(path + ".checksums.txt")
		if err != nil {
			log.Fatal(err)
		}
		if _, err := os.Stdout.Write(data); err != nil {
			log.Fatal(err)
		}
	case request == "api "+record+" -X PATCH -F draft=false":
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
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN", "LOSE_RESPONSE", "DRAFT_ID"} {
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
