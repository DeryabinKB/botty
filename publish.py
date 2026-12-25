"""Build the current committed Windows release and publish its signed private Git tag."""
from hashlib import sha256
from pathlib import Path
import os
import re
import subprocess
import tempfile

from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey, Ed25519PublicKey


def git(*args, data=None):
    return subprocess.check_output(["git", *args], input=data).decode().strip()


def main():
    root = Path(__file__).resolve().parent
    os.chdir(root)
    if git("status", "--porcelain", "--", "."):
        raise SystemExit("Commit changes to botti before publishing.")
    version = re.search(r'const appVersion = "(\d+\.\d+(?:\.\d+)?)"', Path("main.go").read_text())[1]
    if f"Железяка {version}<" not in Path("index.html").read_text():
        raise SystemExit("Update the interface version first.")
    tag = "refs/tags/zhelezyaka-v" + version
    if git("ls-remote", "--refs", "origin", tag):
        raise SystemExit("This release already exists. Bump the version first.")
    key = Ed25519PrivateKey.from_private_bytes(
        (Path.home() / ".config/zhelezyaka/release.ed25519").read_bytes()
    )
    source = git("rev-parse", "HEAD")
    with tempfile.TemporaryDirectory() as work:
        exe = Path(work) / "Zhelezyaka.exe"
        subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-ldflags=-H=windowsgui -s -w",
                        "-o", str(exe), "."], check=True,
                       env=dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0"))
        binary = exe.read_bytes()
    if git("status", "--porcelain", "--", ".") or git("rev-parse", "HEAD:./") != git("rev-parse", source+":./"):
        raise SystemExit("Source changed during the build. Retry after committing.")
    digest = sha256(binary).hexdigest()
    message = f"Zhelezyaka windows amd64 {version} {digest}".encode()
    signature = key.sign(message)
    Ed25519PublicKey.from_public_bytes(Path("release.pub").read_bytes()).verify(signature, message)

    # Keep release binaries outside main. Fetching one tag retrieves just this build.
    entries = []
    for name, data in [("Zhelezyaka.exe", binary), ("release.sig", signature)]:
        blob = git("hash-object", "-w", "--stdin", data=data)
        entries.append(f"100644 blob {blob}\t{name}\n")
    tree = git("mktree", data="".join(entries).encode())
    release = git("commit-tree", tree, "-m", f"Zhelezyaka {version} from {source}")
    git("push", "--quiet", "origin", f"{release}:{tag}")
    if git("ls-remote", "--refs", "origin", tag).split()[0] != release:
        raise SystemExit("Remote tag verification failed.")
    Path(f"Железяка-{version}.exe").write_bytes(binary)
    print(f"Published {version}, SHA256 {digest}")


if __name__ == "__main__":
    main()
