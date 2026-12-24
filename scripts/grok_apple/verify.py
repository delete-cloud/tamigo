"""Read thin arm64 Mach-O headers and plist metadata without installing a bundle."""

import hashlib
import plistlib
import struct
import zipfile


def sha256(file):
    return hashlib.sha256(file.read_bytes()).hexdigest()


def check(ok, reason):
    if not ok:
        raise ValueError(reason)


def check_binary(data, simulator, main):
    # MH_MAGIC_64, CPU_TYPE_ARM64, MH_EXECUTE / MH_DYLIB
    magic, cpu, _, kind, n, size = struct.unpack_from("<6I", data)
    check(
        (magic, cpu, kind) == (0xFEEDFACF, 0x100000C, 2 if main else 6),
        "expected thin arm64 Mach-O",
    )
    pos, end = 32, 32 + size
    check(end <= len(data) and 0 < n <= size // 8, "bad Mach-O header")
    platforms = []
    for _ in range(n):
        cmd, length = struct.unpack_from("<II", data, pos)
        check(length >= 8 and pos + length <= end, "bad load command")
        if cmd == 0x32:  # LC_BUILD_VERSION
            check(length >= 24, "short build version")
            platforms.append(struct.unpack_from("<I", data, pos + 8)[0])
        if main and not simulator:
            check(cmd != 0x1D, "unexpected code signature on device executable")
        pos += length
    check(pos == end and platforms == [7 if simulator else 2], "wrong iOS platform")


def verify(file, simulator, version):
    root = "Tamigo.app/" if simulator else "Payload/Tamigo.app/"
    with zipfile.ZipFile(file) as z:
        names = z.namelist()
        check(
            len(names) == len(set(names))
            and sum(x.file_size for x in z.infolist()) <= 512 * 1024**2,
            "duplicate names or oversized ZIP",
        )
        check(z.testzip() is None, "ZIP CRC")
        info = plistlib.loads(z.read(root + "Info.plist"))
        for key, value in {
            "CFBundleIdentifier": "sb.moe.tamigo",
            "CFBundleShortVersionString": version,
            "CFBundleExecutable": "Tamigo",
        }.items():
            check(info.get(key) == value, "bad " + key)
        for key in ("NSLocalNetworkUsageDescription", "NSFaceIDUsageDescription"):
            check(
                isinstance(info.get(key), str) and info[key].strip(), "missing " + key
            )
        for binary in ("Tamigo", "Frameworks/Mobilebridge.framework/Mobilebridge"):
            check_binary(z.read(root + binary), simulator, binary == "Tamigo")
    print("OK", "IOSSIMULATOR" if simulator else "IOS", "arm64", file.name)
