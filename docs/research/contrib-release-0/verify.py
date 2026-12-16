"""Check both packages without using either builder's manifest as the inventory."""
import hashlib
import itertools
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import zipfile


def digest(data):
    return hashlib.sha256(data).hexdigest()


def unpack(path):
    if path.suffix == ".zip":
        with zipfile.ZipFile(path) as z:
            return [(f.filename, f.external_attr >> 16 & 0o7777, z.read(f)) for f in z.infolist()]
    with tarfile.open(path) as t:
        members = t.getmembers()
        assert all(f.isreg() for f in members)
        return [(f.name, f.mode, t.extractfile(f).read()) for f in members]


def check_binary(folder, binary, data, module, system, arch, version):
    exe = folder / binary
    exe.write_bytes(data)
    exe.chmod(0o755)
    info = subprocess.check_output(["go", "version", "-m", exe], text=True)
    root = "github.com/go-waitfor/contrib/" + module
    assert f"path\t{root}/cmd/waitfor-{module}\n" in info and f"mod\t{root}\t" in info
    for setting in (f"GOOS={system}", f"GOARCH={arch}", "CGO_ENABLED=0", "-buildmode=exe"):
        assert f"build\t{setting}\n" in info, info
    assert "dep\tgithub.com/go-waitfor/contrib/" not in info and version.encode() in data
    if (system, arch) != ("linux", "amd64"):
        return
    def run(code, *args):
        p = subprocess.run([exe, *args], cwd=folder, capture_output=True, timeout=5)
        assert p.returncode == code and (bool(p.stderr) == bool(code)), p
        return p.stdout
    assert run(0, "--version") == f"{binary} {version}\n".encode()
    assert f"Usage: {binary}".encode() in run(0, "--help")
    if module == "fs":
        (folder / "-ready").touch()
        assert not run(0, "--attempts", "1", "--", "-ready")
        assert not run(1, "--attempts", "1", "missing")
        assert not run(2, "--timeout", "0s", "missing")


def verify(work, label, version):
    dirs = subprocess.check_output(["make", "-s", "modules"], text=True).splitlines()
    assert len(dirs) == {"one": 1, "three": 3}[label]
    print("file\tcustom_bytes\tcustom_sha256\toss_bytes\toss_sha256\texecutable_sha256")
    batches = [work / f"{label}-{tool}{n}" for tool in ("custom", "oss") for n in (1, 2)]
    expected = set()
    for module, system, arch in itertools.product(dirs, ["linux", "darwin", "windows"], ["amd64", "arm64"]):
        ext, suffix = ("zip", ".exe") if system == "windows" else ("tar.gz", "")
        name = f"waitfor-{module}_{version[1:]}_{system}_{arch}.{ext}"
        expected.add(name)
        binary = "waitfor-" + module + suffix
        docs = subprocess.check_output(["git", "ls-tree", "--name-only", "HEAD:" + module], text=True)
        notice = {n: subprocess.check_output(["git", "show", f"HEAD:{module}/{n}"])
                  for n in docs.splitlines() if n == "LICENSE" or n.split(".")[0] in {"NOTICE", "NOTICES"}}
        assert "LICENSE" in notice
        row, executables = [name], set()
        for first, again in (batches[:2], batches[2:]):
            data = (first / name).read_bytes()
            assert data == (again / name).read_bytes(), name
            row.extend([len(data), digest(data)])
            entries = unpack(first / name)
            assert sorted(e[0] for e in entries) == sorted([binary, *notice])
            for member, mode, content in entries:
                if member == binary:
                    assert mode == 0o755
                    executables.add(digest(content))
                    with tempfile.TemporaryDirectory() as tmp:
                        check_binary(Path(tmp), binary, content, module, system, arch, version)
                else:
                    assert mode == 0o644 and content == notice[member]
        assert len(executables) == 1, (name, executables)
        print(*row, executables.pop(), sep="\t")
    row = ["checksums.txt"]
    for i, folder in enumerate(batches):
        assert {f.name for f in folder.iterdir()} == expected | {"checksums.txt"}
        checks = (folder / "checksums.txt").read_bytes()
        assert checks == "".join(f"{digest((folder/name).read_bytes())}  {name}\n"
                                 for name in sorted(expected)).encode()
        if i % 2 == 0:
            row.extend([len(checks), digest(checks)])
    print(*row, "-", sep="\t")


if __name__ == "__main__":
    verify(Path(sys.argv[1]), *sys.argv[2:])
