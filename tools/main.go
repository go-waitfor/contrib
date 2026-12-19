// Command tools implements the repository checks shared by the Make targets.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
	"golang.org/x/mod/semver"
)

const prefix = "github.com/go-waitfor/contrib/"

func main() {
	log.SetFlags(0)
	if err := os.Chdir(".."); err != nil { // invoked with go -C tools
		log.Fatal(err)
	}
	if len(os.Args) != 2 {
		log.Fatal("use the repository Make targets")
	}
	if err := run(os.Args[1]); err != nil {
		log.Fatal(err)
	}
}

func run(action string) error {
	if action == "release-resolve" {
		// The dispatch checkout may already describe the next version.
		return resolveRelease()
	}
	dirs, err := discover()
	if err != nil {
		return err
	}
	if len(dirs) == 0 {
		fmt.Fprintln(os.Stderr, "0 integrations")
	}
	switch action {
	case "workspace":
		return workspace(dirs)
	case "check", "release-check", "release-review", "release-artifacts", "release-plan", "release-images", "release-prepare", "release-publish", "release-publish-images":
		if action != "check" && action != "release-check" && os.Getenv("MODULE") != "" {
			return fmt.Errorf("%s requires the entire set, unset MODULE", action)
		}
		version, err := validate(dirs)
		if err != nil {
			return err
		}
		if action != "check" {
			r, err := preflight(dirs, version)
			if err != nil {
				return err
			}
			switch action {
			case "release-check":
				r.preview()
				return nil
			case "release-review":
				return r.review()
			case "release-artifacts":
				return r.artifacts(os.Getenv("OUT"))
			case "release-plan", "release-images":
				return r.previewBatch(action)
			default:
				return r.workflow(action)
			}
		}
		if name := os.Getenv("MODULE"); name != "" {
			if !slices.Contains(dirs, name) {
				return fmt.Errorf("unknown integration %q", name)
			}
			dirs = []string{name}
		}
		for _, dir := range dirs {
			if err := checkCommand(dir); err != nil {
				return err
			}
		}
	case "modules":
	default:
		return fmt.Errorf("unknown command %q", action)
	}
	for _, dir := range dirs {
		fmt.Println(dir)
	}
	return nil
}

func integrationDir(name string) bool {
	switch name {
	case "tools", "vendor", "testdata", "fixtures", "internal":
		return false
	}
	return !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_")
}

func discover() ([]string, error) {
	entries, err := os.ReadDir(".") // sorted by name
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !integrationDir(name) {
			continue
		}
		info, err := os.Lstat(filepath.Join(name, "go.mod"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s/go.mod must be a regular file", name)
		}
		dirs = append(dirs, name)
	}
	return dirs, nil
}

func checkModule(dir string) error {
	path := filepath.Join(dir, "go.mod")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	mod, err := modfile.Parse(path, data, nil)
	if err != nil {
		return err
	}
	want := prefix + dir
	if err := module.CheckPath(want); err != nil {
		return err
	}
	if mod.Module == nil || mod.Module.Mod.Path != want {
		return fmt.Errorf("%s must declare module %s", path, want)
	}
	if len(mod.Replace) > 0 {
		return fmt.Errorf("%s: replace for %s is not allowed. Put local overrides in the ignored go.work", path, mod.Replace[0].Old.Path)
	}
	for _, r := range mod.Require {
		if r.Mod.Path == "github.com/go-waitfor/waitfor/v2" && !r.Indirect &&
			semver.Compare(r.Mod.Version, "v2.0.0") >= 0 {
			return nil
		}
	}
	return fmt.Errorf("%s: require published Waitfor v2 directly (minimum v2.0.0)", path)
}

func commandPath(dir string) string {
	return "cmd/waitfor-" + dir
}

// Check the layout for every release member without loading unselected packages.
func requireCommand(dir string) error {
	path := filepath.Join(dir, commandPath(dir))
	// go build ./... skips directory symlinks.
	for _, part := range []string{filepath.Dir(path), path} {
		info, err := os.Lstat(part)
		if err != nil || !info.IsDir() {
			return fmt.Errorf("%s: expected command at %s", dir, path)
		}
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || name[0] == '.' || name[0] == '_' {
			continue
		}
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			return nil
		}
	}
	return fmt.Errorf("%s: expected command source at %s", dir, path)
}

// Make builds ./... for selected modules, but a library would also build.
func checkCommand(dir string) error {
	path := commandPath(dir)
	const format = "{{.Name}} {{.ImportPath}} {{.Module.Path}} {{.Module.Main}}"
	cmd := exec.Command("go", "-C", dir, "list", "-mod=readonly", "-f", format, "./"+path)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("%s: cannot load %s/%s: %w", dir, dir, path, err)
	}
	mod := prefix + dir
	if strings.TrimSpace(string(out)) != "main "+mod+"/"+path+" "+mod+" true" {
		return fmt.Errorf("%s: expected package main at %s/%s in module %s", dir, dir, path, mod)
	}
	return nil
}

func validate(dirs []string) (string, error) {
	if _, err := os.Lstat("go.mod"); !errors.Is(err, os.ErrNotExist) {
		return "", errors.New("repository root must not contain go.mod")
	}
	var cfg struct {
		Sets map[string]struct {
			Version string
			Modules []string
		} `yaml:"module-sets"`
		Excluded []string `yaml:"excluded-modules"`
	}
	data, err := os.ReadFile("versions.yaml")
	if err != nil {
		return "", err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return "", fmt.Errorf("versions.yaml: %w", err)
	}
	set, ok := cfg.Sets["stable-v1"]
	if !ok || len(cfg.Sets) != 1 || !slices.Equal(cfg.Excluded, []string{prefix + "tools"}) {
		return "", errors.New("versions.yaml must contain only stable-v1 and exclude only tools")
	}
	v := set.Version
	if !stableVersion(v) {
		return "", fmt.Errorf("expected a stable v1.x.y version, got %q", v)
	}
	var want []string
	for _, dir := range dirs {
		if err := checkModule(dir); err != nil {
			return "", err
		}
		if err := requireCommand(dir); err != nil {
			return "", err
		}
		want = append(want, prefix+dir)
	}
	slices.Sort(set.Modules)
	if !slices.Equal(set.Modules, want) {
		return "", fmt.Errorf("versions.yaml: expected each integration once\nwant %v\n got %v", want, set.Modules)
	}
	return v, nil
}

func stableVersion(v string) bool {
	return semver.Major(v) == "v1" && semver.Canonical(v) == v && semver.Prerelease(v) == ""
}

type release struct {
	dirs         []string
	version, sha string
}

func cleanCommit() (string, error) {
	status, err := exec.Command("git", "--no-optional-locks", "status", "--porcelain").Output()
	if err != nil {
		return "", err
	}
	if len(status) != 0 {
		return "", errors.New("release requires a clean checkout of the reviewed commit")
	}
	sha, err := exec.Command("git", "rev-parse", "HEAD").Output()
	return strings.TrimSpace(string(sha)), err
}

func preflight(dirs []string, version string) (release, error) {
	if len(dirs) == 0 {
		return release{}, errors.New("refusing an empty release")
	}
	sha, err := cleanCommit()
	if err != nil {
		return release{}, err
	}
	if err := command("multimod", "verify"); err != nil {
		return release{}, err
	}
	return release{dirs, version, sha}, nil
}

func (r release) preview() {
	fmt.Printf("version %s\ncommit %s\n", r.version, r.sha)
	for _, dir := range r.dirs {
		fmt.Printf("tag %s/%s\n", dir, r.version)
	}
}

func command(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

// Only direct integration paths belong to us. Keep other uses and directives.
func workspace(dirs []string) error {
	path, err := filepath.Abs("go.work")
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return command("go", append([]string{"work", "init"}, dirs...)...)
	}
	if err != nil {
		return err
	}
	work, err := modfile.ParseWork(path, data, nil)
	if err != nil {
		return err
	}
	edit := []string{"work", "edit"}
	for _, u := range work.Use {
		dir := filepath.Clean(u.Path)
		if filepath.Dir(dir) != "." || !integrationDir(dir) || slices.Contains(dirs, dir) {
			continue
		}
		// Discovery skips directory symlinks. Follow them before deciding a use is stale.
		mod := filepath.Join(dir, "go.mod")
		info, err := os.Stat(mod)
		switch {
		case errors.Is(err, os.ErrNotExist):
			edit = append(edit, "-dropuse="+u.Path)
		case err != nil:
			return err
		case !info.Mode().IsRegular():
			return fmt.Errorf("%s must be a regular file", mod)
		}
	}
	if len(edit) > 2 {
		if err := command("go", append(edit, path)...); err != nil {
			return err
		}
	}
	if err := os.Setenv("GOWORK", path); err != nil {
		return err
	}
	return command("go", append([]string{"work", "use"}, dirs...)...)
}
