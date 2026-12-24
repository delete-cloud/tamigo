"""Inspect hosted macOS downloads on Linux without mounting or running them."""

import plistlib
import shutil
import struct
import subprocess
import tarfile

from verify import check

CPUS = {"arm64": 0x100000C, "amd64": 0x1000007}


def packages(version, release):
    for arch in CPUS:
        if release:
            label = "x64" if arch == "amd64" else arch
            yield f"tamigo-{version}-macos-{label}.dmg"
        else:
            yield f"tamigo-{version}-{arch}.dmg"
            yield f"tamigo-mcp-{arch}.tar.gz"
    if release:
        yield f"tamigo-mcp-{version}-darwin-universal.tar.gz"


def thin(data, cpu, kind=2):
    check(len(data) >= 32, "short Mach-O")
    magic, found, _, filetype = struct.unpack_from("<4I", data)
    check(
        (magic, found, filetype) == (0xFEEDFACF, cpu, kind), "wrong Mach-O type or CPU"
    )


def relay(path, arch=None):
    with tarfile.open(path, "r|gz") as archive:
        entry = archive.next()
        check(
            entry
            and entry.isfile()
            and entry.name == "tamigo-mcp"
            and entry.mode & 0o111
            and 32 <= entry.size <= 32 * 1024**2,
            "invalid relay entry",
        )
        data = archive.extractfile(entry).read()
        check(archive.next() is None, "unexpected relay archive member")
    if arch:
        thin(data, CPUS[arch])
    else:
        check(
            struct.unpack_from(">II", data) == (0xCAFEBABE, 2),
            "expected universal relay",
        )
        cpus = set()
        for pos in (8, 28):
            cpu, _, start, size, _ = struct.unpack_from(">5I", data, pos)
            check(start >= 48 and start + size <= len(data), "invalid universal slice")
            thin(data[start : start + size], cpu)
            cpus.add(cpu)
        check(cpus == set(CPUS.values()), "wrong universal CPUs")
    return data


def read_dmg(path, member, limit):
    tool = shutil.which("7zz") or shutil.which("7z")
    check(tool, "7-Zip required to read the DMG")
    with subprocess.Popen(
        [tool, "x", "-so", str(path), "Tamigo/Tamigo.app/Contents/" + member],
        stdout=subprocess.PIPE,
        env={"LC_ALL": "C"},
    ) as proc:
        data = proc.stdout.read(limit + 1)
        if len(data) > limit:
            proc.kill()
            raise ValueError("oversized DMG member")
        check(proc.wait() == 0 and data, "missing or corrupt DMG member")
    return data


def verify_dmg(path, version, arch):
    info = plistlib.loads(read_dmg(path, "Info.plist", 1024**2))
    check(
        info["CFBundleIdentifier"] == "sb.moe.tamigo"
        and info["CFBundleShortVersionString"] == version
        and info["CFBundleExecutable"] == "Tamigo",
        "wrong macOS bundle",
    )
    thin(read_dmg(path, "MacOS/Tamigo", 128 * 1024**2), CPUS[arch])
    thin(
        read_dmg(path, "Resources/libtamio_opendal.dylib", 64 * 1024**2), CPUS[arch], 6
    )


def stage(folder, out, version, release):
    for arch in CPUS:
        label = "x64" if arch == "amd64" else arch
        suffix = "macos-" + label if release else arch
        dmg = folder / f"tamigo-{version}-{suffix}.dmg"
        verify_dmg(dmg, version, arch)
        dest = out / label
        dest.mkdir(parents=True)
        shutil.copyfile(dmg, dest / dmg.name)
        if not release:
            binary = dest / "tamigo-mcp"
            binary.write_bytes(relay(folder / f"tamigo-mcp-{arch}.tar.gz", arch))
            binary.chmod(0o755)
        print("OK macOS", arch, dmg.name)
    if release:
        name = f"tamigo-mcp-{version}-darwin-universal.tar.gz"
        relay(folder / name)
        shutil.copyfile(folder / name, out / "arm64" / name)
