package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func runCmd(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	if err != nil {
		t.Fatalf("%q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func reject(t *testing.T, reason string, args ...string) {
	t.Helper()
	out, err := exec.Command(args[0], args[1:]...).CombinedOutput()
	if err == nil || !strings.Contains(string(out), reason) {
		t.Fatalf("expected %q to fail with %q, got %v\n%s", args, reason, err, out)
	}
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func equal(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestDiscovery(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, d := range []string{"zulu", "alpha", "tools", "vendor", "testdata", "fixtures", ".local", "nested/mod"} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		write(t, d+"/go.mod", "module example.org/x\n")
	}
	dirs, err := discover()
	if err != nil || !slices.Equal(dirs, []string{"alpha", "zulu"}) {
		t.Fatalf("discovered %v: %v", dirs, err)
	}
	if err := checkModule("alpha"); err == nil {
		t.Fatal("accepted mismatched module path")
	}
}

func TestRequirements(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("alpha", 0700); err != nil {
		t.Fatal(err)
	}
	const core = "github.com/go-waitfor/waitfor/v2"
	const valid = "require " + core + " v2.0.0\n"
	for _, tc := range []struct {
		name, directives, wantErr string
	}{
		{"valid", valid, ""},
		{"missing", "", "require published Waitfor v2"},
		{"v1", "require github.com/go-waitfor/waitfor v1.0.0", "require published Waitfor v2"},
		{"local", valid + "replace example.org/dep => ../dep", "replace for example.org/dep"},
		{"version", valid + "replace " + core + " v2.0.0 => " + core + " v2.1.0", "replace for " + core},
		{"fork", valid + "replace " + core + " => example.org/fork/v2 v2.1.0", "replace for " + core},
	} {
		t.Run(tc.name, func(t *testing.T) {
			write(t, "alpha/go.mod", "module "+prefix+"alpha\n"+tc.directives+"\n")
			err := checkModule("alpha")
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected %q, got %v", tc.wantErr, err)
			}
		})
	}
}

// Copy the build inputs, never the caller's .git directory or real integrations.
func fixture(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("run make test-foundation for the disposable repository")
	}
	base := t.TempDir()
	root := filepath.Join(base, "repo")
	for _, key := range []string{"GOCACHE", "GOMODCACHE"} {
		t.Setenv(key, runCmd(t, "go", "env", key))
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("HOME", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("LC_ALL", "C")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(base, ".gitconfig"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	t.Setenv("GOWORK", "off")
	t.Setenv("MAKEFLAGS", "")
	t.Setenv("MAKELEVEL", "0")
	t.Setenv("MODULE", "")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"tools", ".github"} {
		if err := os.CopyFS(filepath.Join(root, dir), os.DirFS("../"+dir)); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{"Makefile", ".gitignore"} {
		write(t, filepath.Join(root, path), read(t, "../"+path))
	}
	t.Chdir(root)
	runCmd(t, "git", "init", "-q", "-b", "main")
	// Even pre-commit tests of invalid metadata need tracked release tooling.
	runCmd(t, "git", "add", "tools")
	runCmd(t, "git", "config", "user.name", "Fixture")
	runCmd(t, "git", "config", "user.email", "fixture@example.org")
	return base
}

func metadata(t *testing.T, version string, names ...string) {
	data := "module-sets:\n  stable-v1:\n    version: " + version + "\n    modules:"
	if len(names) == 0 {
		data += " []"
	}
	for _, name := range names {
		data += "\n      - " + prefix + name
	}
	write(t, "versions.yaml", data+"\nexcluded-modules:\n  - "+prefix+"tools\n")
}

func addModule(t *testing.T, name, uuid string) {
	t.Helper()
	if err := os.Mkdir(name, 0700); err != nil {
		t.Fatal(err)
	}
	mod := "module " + prefix + name + "\n\ngo 1.26.0\n\nrequire github.com/go-waitfor/waitfor/v2 v2.0.0\n"
	source := "package " + name + "\n\nimport \"github.com/go-waitfor/waitfor/v2\"\n"
	if uuid != "" {
		mod += "require github.com/google/uuid " + uuid + "\n"
		source += "import \"github.com/google/uuid\"\n\nvar ID uuid.UUID\n"
	}
	write(t, name+"/go.mod", mod)
	write(t, name+"/sample.go", source+"\nfunc Count(r *waitfor.Runner) int { return len(r.Resources().List()) }\n")
	write(t, name+"/sample_test.go", fmt.Sprintf(`package %s

import (
	"testing"

	"github.com/go-waitfor/waitfor/v2"
)

func TestCount(t *testing.T) {
	r, err := waitfor.New()
	if err != nil || Count(r) != 0 {
		t.Fatal("expected an empty runner")
	}
}
`, name))
	dir := filepath.Join(name, "cmd", "waitfor-"+name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "main.go"), "package main\n\nfunc main() { panic(\"do not execute during validation\") }\n")
	runCmd(t, "go", "-C", name, "mod", "tidy")
}

func TestCommands(t *testing.T) {
	fixture(t)
	addModule(t, "alpha", "")
	addModule(t, "bravo", "")
	metadata(t, "v1.0.0", "alpha", "bravo")
	t.Setenv("FULL", "")
	runCmd(t, "make", "check")

	const path = "bravo/cmd/waitfor-bravo"
	if err := os.Rename(path, "bravo/cmd/waitfor-other"); err != nil {
		t.Fatal(err)
	}
	commit(t, "misnamed command")
	reject(t, path, "make", "check", "MODULE=alpha")
	reject(t, path, "make", "release-check")
	if err := os.Remove("bravo/cmd/waitfor-other/main.go"); err != nil {
		t.Fatal(err)
	}
	commit(t, "missing command")
	reject(t, path, "make", "check")
	reject(t, path, "make", "release-check")
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")

	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, path+"/main.go", "package library\n")
	runCmd(t, "make", "check", "MODULE=alpha")
	reject(t, "expected package main at "+path, "make", "check", "MODULE=bravo")
	write(t, path+"/main.go", "package main\n")
	reject(t, "function main is undeclared", "make", "check", "MODULE=bravo")
	write(t, path+"/main.go", "package main\n\nfunc main() {}\n")
	write(t, path+"/go.mod", "module "+prefix+path+"\n\ngo 1.26.0\n")
	reject(t, "cannot load "+path, "make", "check", "MODULE=bravo")
}

var members = []string{"alpha", "bravo", "charlie", "delta"}

func populate(t *testing.T) {
	addModule(t, "charlie", "v1.6.0")
	addModule(t, "alpha", "")
	addModule(t, "bravo", "v1.5.0")
	metadata(t, "v1.0.0", members[:3]...)
	equal(t, runCmd(t, "make", "modules"), "alpha\nbravo\ncharlie")
	runCmd(t, "make", "workspace")
	addModule(t, "delta", "")
	metadata(t, "v1.0.0", members...)
}

func TestVersionedReplacement(t *testing.T) {
	fixture(t)
	populate(t)
	commit(t, "valid integrations")

	// Both UUID versions are already used by the fixture.
	t.Setenv("GOPROXY", "off")
	runCmd(t, "go", "-C", "bravo", "mod", "edit", "-replace=github.com/google/uuid@v1.5.0=github.com/google/uuid@v1.6.0")
	runCmd(t, "go", "-C", "bravo", "mod", "tidy")
	commit(t, "replace the declared UUID version")
	for _, target := range []string{"check", "release-check"} {
		t.Run(target, func(t *testing.T) {
			equal(t, runCmd(t, "git", "status", "--porcelain"), "")
			reject(t, "bravo/go.mod: replace for github.com/google/uuid is not allowed", "make", target)
		})
	}

	runCmd(t, "git", "restore", "--source=HEAD^", "bravo/go.mod", "bravo/go.sum")
	commit(t, "restore declared dependencies")
	runCmd(t, "make", "check", "FULL=")
	runCmd(t, "make", "release-check")
}

func TestWorkspaceInspectionError(t *testing.T) {
	fixture(t)
	if err := os.Symlink("loop", "loop"); err != nil {
		t.Fatal(err)
	}
	const work = "go 1.26.0\n\nuse ./removed\nuse ./loop\n"
	write(t, "go.work", work)
	reject(t, "loop/go.mod", "make", "workspace")
	equal(t, read(t, "go.work"), work)
}

func TestFoundation(t *testing.T) {
	base := fixture(t)
	metadata(t, "v1.0.0")
	equal(t, runCmd(t, "make", "modules"), "0 integrations")
	runCmd(t, "make", "check", "FULL=")
	reject(t, "empty release", "make", "release-check")
	reject(t, "unknown integration", "make", "check", "MODULE=unknown")
	populate(t)
	equal(t, runCmd(t, "make", "modules"), strings.Join(members, "\n"))
	runCmd(t, "go", "-C", base, "mod", "init", "example.org/external")
	core := filepath.Join(base, "core")
	if err := os.Mkdir(core, 0700); err != nil {
		t.Fatal(err)
	}
	const coreMod = "module example.org/local-core\n\ngo 1.26.0\n"
	write(t, filepath.Join(core, "go.mod"), coreMod)
	if err := os.Symlink(core, "local-core"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWORK", filepath.Join(base, "repo", "go.work"))
	write(t, "go.work", read(t, "go.work")+"\nuse ../\nuse ./local-core\nuse ./tools\nreplace example.org/x => ../x\n")
	checkCore := func() {
		t.Helper()
		modules := runCmd(t, "go", "list", "-m")
		if !slices.Contains(strings.Fields(modules), "example.org/local-core") {
			t.Fatalf("local-core missing from workspace modules:\n%s", modules)
		}
	}
	checkCore()
	// Go cannot load a workspace containing a missing use until refresh.
	write(t, "go.work", read(t, "go.work")+"use ./removed\n")
	runCmd(t, "make", "workspace")
	checkCore()
	work := read(t, "go.work")
	for _, path := range []string{"../\n", "./delta", "./local-core", "./tools", "replace example.org/x => ../x"} {
		if !strings.Contains(work, path) || strings.Contains(work, "removed") {
			t.Fatalf("bad workspace:\n%s", work)
		}
	}
	runCmd(t, "make", "workspace")
	equal(t, read(t, "go.work"), work)
	link, err := os.Readlink("local-core")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, link, core)
	equal(t, read(t, filepath.Join(core, "go.mod")), coreMod)
	equal(t, runCmd(t, "make", "modules"), strings.Join(members, "\n"))
	sha := commit(t, "three modules plus one")
	_, tags, _ := strings.Cut(runCmd(t, "make", "release-check"), "commit "+sha+"\n")
	equal(t, tags, "tag alpha/v1.0.0\ntag bravo/v1.0.0\ntag charlie/v1.0.0\ntag delta/v1.0.0")
	refs := runCmd(t, "git", "show-ref")
	reject(t, "unknown integration", "make", "check", "MODULE=unknown")
	runCmd(t, "make", "check", "MODULE=alpha", "FULL=")
	for range 2 {
		out := runCmd(t, "make", "check")
		t.Setenv("FULL", "") // Run race and lint on the first complete pass only.
		for _, m := range members {
			if !strings.Contains(out, "==> "+m) {
				t.Fatalf("missing check for %s:\n%s", m, out)
			}
		}
	}
	equal(t, runCmd(t, "git", "status", "--porcelain"), "")
	equal(t, read(t, "go.work"), work)
	equal(t, runCmd(t, "git", "show-ref"), refs)
	t.Log("checked one and all four integrations, workspace and refs unchanged")
	test := read(t, "bravo/sample_test.go")
	write(t, "bravo/sample_test.go", strings.Replace(test, "Count(r) != 0", "Count(r) == 0", 1))
	runCmd(t, "make", "check", "MODULE=alpha")
	reject(t, "expected an empty runner", "make", "check", "MODULE=bravo")
	reject(t, "expected an empty runner", "make", "check")
	write(t, "bravo/sample_test.go", test)
	write(t, "alpha/masked.go", "package alpha\n\nimport _ \""+prefix+"delta\"\n")
	runCmd(t, "go", "-C", "alpha", "test", "./...")
	t.Setenv("GOPROXY", "off")
	reject(t, prefix+"delta", "make", "check", "MODULE=alpha")
	t.Log("rejected unknown selection, failing test and workspace-only dependency")
}

func TestMembership(t *testing.T) {
	fixture(t)
	populate(t)
	for _, names := range [][]string{
		members[:3],
		{"alpha", "bravo", "charlie", "delta", "alpha"},
		{"alpha", "bravo", "charlie", "missing"},
	} {
		metadata(t, "v1.0.0", names...)
		reject(t, "versions.yaml", "make", "check")
		reject(t, "verify failed", "multimod", "verify")
	}
	metadata(t, "v1.0.0", members...)
	data := strings.Replace(read(t, "versions.yaml"), "      - "+prefix+"delta", "  second:\n    version: v1.1.0\n    modules:\n      - "+prefix+"delta", 1)
	write(t, "versions.yaml", data)
	reject(t, "stable-v1", "make", "check")
	reject(t, "verifyVersions failed", "multimod", "verify")
}
