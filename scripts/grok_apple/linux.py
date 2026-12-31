"""Verify Linux desktop artifacts on the runner without executing cloud output."""

import hashlib
import re
import shutil
import subprocess
import tarfile

from verify import check, sha256

BUNDLE = "linux-amd64.tar.gz"
LIB = "libtamio_opendal.so"
BINARIES = ("tamigo", "tamigo-mcp", LIB, "libghostty-vt.so")


# Match the filename and metadata conventions in MyGo's deb.go and rpm.go.
def deb_version(version):
    base, sep, pre = version.partition("-")
    return (base + ("~" if sep else "") + pre.replace("-", ".")).replace("+", "~")


def packages(version):
    base, _, build = version.partition("+")
    base, _, pre = base.partition("-")
    rpm = base + ("~" + pre if pre else "") + ("+" + build if build else "")
    rpm = re.sub("-+", "_", rpm)
    return (
        f"tamigo-{version}-linux-amd64.tar.gz",
        f"tamigo_{deb_version(version)}_amd64.deb",
        f"tamigo-{rpm}-1.x86_64.rpm",
    )


def contents(version):
    check(
        re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:[-.][0-9a-zA-Z.+-]+)?", version),
        "invalid app version",
    )
    return {
        *BINARIES,
        *packages(version),
        "install.sh",
        "PKGBUILD",
        "icon.png",
        "tamigo.png",
        "tamigo.desktop",
        "tamigo-256x256.png",
        "tamigo-512x512.png",
    }


def unpack(bundle, dest, version):
    # Never extract links, subdirectories or arbitrary filenames from the VM.
    allowed = contents(version)
    dest.mkdir()
    remaining = 256 * 1024**2
    with tarfile.open(bundle, "r|gz") as archive:
        for entry in archive:
            check(
                entry.isfile()
                and entry.name in allowed
                and 0 < entry.size <= remaining,
                "invalid Linux bundle member",
            )
            allowed.remove(entry.name)
            remaining -= entry.size
            path = dest / entry.name
            with path.open("xb") as f:
                shutil.copyfileobj(archive.extractfile(entry), f)
            if entry.mode & 0o111:
                path.chmod(0o755)
    check(not allowed, f"incomplete Linux bundle: {sorted(allowed)}")


def verify(folder, version):
    for name in BINARIES:
        if name in ("tamigo", "tamigo-mcp"):
            check((folder / name).stat().st_mode & 0o111, "missing execute permission")
        with (folder / name).open("rb") as f:
            data = f.read(64)
        check(
            len(data) == 64
            and data[:6] == b"\x7fELF\x02\x01"
            and data[18:20] == b"\x3e\x00",
            f"expected x86-64 ELF: {name}",
        )
    info = subprocess.check_output(
        ["readelf", "--version-info", "-W", folder / LIB], text=True
    )
    glibc = re.findall(r"GLIBC_(\d+)\.(\d+)", info)
    check(
        glibc and max((int(a), int(b)) for a, b in glibc) <= (2, 28),
        "expected glibc <= 2.28",
    )
    app, deb, rpm = packages(version)

    def field(key):
        return subprocess.check_output(
            ["dpkg-deb", "-f", folder / deb, key], text=True
        ).strip()

    check(
        field("Package") == "tamigo"
        and field("Architecture") == "amd64"
        and field("Version") == deb_version(version),
        "wrong Debian package",
    )
    check(
        "webkitgtk" not in field("Depends").lower(), "unexpected WebKitGTK dependency"
    )
    with (folder / rpm).open("rb") as f:
        check(f.read(4) == b"\xed\xab\xee\xdb", "invalid RPM")
    with tarfile.open(folder / app, "r|gz") as archive:
        required = {"tamigo", LIB, "libghostty-vt.so"}
        allowed = required | {"icon.png", "tamigo.desktop", "tamigo.png", ".mygo-files"}
        remaining = 128 * 1024**2
        for member in archive:
            check(
                member.isfile()
                and member.name in allowed
                and 0 < member.size <= remaining
                and (member.name != "tamigo" or member.mode & 0o111),
                "invalid app archive",
            )
            allowed.remove(member.name)
            remaining -= member.size
            if member.name in required:
                check(
                    member.size == (folder / member.name).stat().st_size
                    and hashlib.sha256(archive.extractfile(member).read()).hexdigest()
                    == sha256(folder / member.name),
                    "mismatched app archive",
                )
                required.remove(member.name)
        check(not required, "missing Linux binaries")


def stage(folder, out, version, release):
    src = folder / "linux"
    unpack(folder / BUNDLE, src, version)
    stage_verified(src, out, version, release)


def stage_verified(src, out, version, release):
    names = contents(version)
    check(
        all((src / n).is_file() and not (src / n).is_symlink() for n in names),
        "incomplete Linux build",
    )
    verify(src, version)
    out.mkdir()
    if not release:
        for name in names:
            shutil.copy(src / name, out / name)
        return
    for name in packages(version):
        shutil.copyfile(src / name, out / name)
    with tarfile.open(
        out / f"tamigo-mcp-{version}-linux-amd64.tar.gz", "w:gz"
    ) as relay:
        relay.add(src / "tamigo-mcp", "tamigo-mcp")


if __name__ == "__main__":
    import json
    import os
    import sys
    from pathlib import Path

    release = os.environ.get("VERSION", "")
    version = release or json.loads(Path("mygo.json").read_text())["version"]
    stage_verified(Path(sys.argv[1]), Path(sys.argv[2]), version, release)
