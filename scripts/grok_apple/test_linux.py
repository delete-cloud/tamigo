"""Offline tests for Linux VM selection, verified downloads and packaging."""

import io
import os
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import api
import linux
import run
from verify import sha256

VERSION = "1.2.3"
SHA = "a" * 40
DIGEST = "c" * 64
ELF = b"\x7fELF\x02\x01" + bytes(12) + b"\x3e\x00" + bytes(44)


def add(archive, name, data):
    entry = tarfile.TarInfo(name)
    entry.size = len(data)
    entry.mode = 0o755
    archive.addfile(entry, io.BytesIO(data))


class LinuxTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.folder = Path(tmp.name)
        self.bundle = self.folder / linux.BUNDLE

    def test_vm_and_source(self):
        base = "d" * 40

        def submit(route, body):
            agent = body["agentId"]
            return {"agent": {"id": agent}, "run": {"agentId": agent, "id": "run"}}

        with (
            patch.dict(os.environ, GROK_CHECKOUT_SHA=base),
            patch.object(run, "api", side_effect=submit) as create,
        ):
            for platform, ref in [("linux", None), ("macos", base), ("ios", base)]:
                run.create(SHA, VERSION, DIGEST, "", platform)
                body = create.call_args.args[1]
                self.assertEqual(
                    [r["startingRef"] for r in body["repos"]], [ref] if ref else []
                )
                self.assertFalse(body["autoCreatePR"])
                text = body["prompt"]["text"]
                self.assertIn("COMMIT=" + SHA, text)
                self.assertIn("SOURCE_SHA=" + DIGEST, text)
                if platform == "linux":
                    script = text.split("```bash")[1].split("```")[0]
                    self.assertIn("go tool mygo build -platform linux/amd64", script)
                    self.assertNotIn("# INSERT_", script)
                    subprocess.run(["bash", "-n"], input=script, text=True, check=True)

    def test_native_receipt(self):
        url = "https://agent-stores.s3.us-east-1.amazonaws.com/test"
        with (
            patch.object(api, "api", return_value={"url": url}),
            patch.object(api, "request", return_value=b"test"),
        ):
            api.get_file("agent", {"sizeBytes": 4, "path": linux.BUNDLE}, self.bundle)
        log = self.folder / "build.txt"
        for host, digest, ok in [
            ("Linux x86_64", sha256(self.bundle), True),
            ("Darwin arm64", sha256(self.bundle), False),
            ("Linux x86_64", DIGEST, False),
        ]:
            log.write_text(f"{SHA} {DIGEST}\n{host}\n{digest}  {linux.BUNDLE}\n")

            def collect():
                run.collect(
                    self.folder,
                    "agent",
                    VERSION,
                    SHA,
                    DIGEST,
                    sha256(log) + "  build.txt",
                    "",
                    "linux",
                )

            with patch.object(run, "fetch") as fetch:
                if ok:
                    collect()
                    fetch.assert_called_once_with(
                        "agent", [linux.BUNDLE, "build.txt"], self.folder
                    )
                else:
                    self.assertRaises(ValueError, collect)

    def test_reject_unexpected_members(self):
        for index, name in enumerate(["../file", "tamigo", "link"]):
            with tarfile.open(self.bundle, "w:gz") as tar:
                add(tar, "tamigo", ELF)
                if name == "link":
                    link = tarfile.TarInfo("tamigo-mcp")
                    link.type = tarfile.SYMTYPE
                    link.linkname = "tamigo"
                    tar.addfile(link)
                else:
                    add(tar, name, ELF)
            with self.assertRaisesRegex(ValueError, "invalid Linux bundle member"):
                linux.unpack(self.bundle, self.folder / str(index), VERSION)

    def test_prerelease(self):
        self.assertEqual(
            linux.packages("1.2.3-rc-1+7"),
            (
                "tamigo-1.2.3-rc-1+7-linux-amd64.tar.gz",
                "tamigo_1.2.3~rc.1~7_amd64.deb",
                "tamigo-1.2.3~rc_1+7-1.x86_64.rpm",
            ),
        )

    def test_packages(self):
        app, deb, rpm = linux.packages(VERSION)
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz") as tar:
            for name in ("tamigo", linux.LIB, "libghostty-vt.so"):
                add(tar, name, ELF)
        with tarfile.open(self.bundle, "w:gz") as tar:
            for name in linux.contents(VERSION):
                add(
                    tar,
                    name,
                    {app: buf.getvalue(), rpm: b"\xed\xab\xee\xdb"}.get(name, ELF),
                )
        fields = {
            "-W": "GLIBC_2.28",
            "Package": "tamigo",
            "Architecture": "amd64",
            "Version": VERSION,
            "Depends": "libc6",
        }
        with patch.object(
            subprocess,
            "check_output",
            side_effect=lambda args, **kw: fields[
                args[2] if args[0] == "readelf" else args[-1]
            ],
        ):
            ci = self.folder / "ci"
            linux.stage(self.folder, ci, VERSION, "")
            self.assertEqual(set(os.listdir(ci)), linux.contents(VERSION))
            release = self.folder / "release"
            linux.stage_verified(ci, release, VERSION, VERSION)
            relay = f"tamigo-mcp-{VERSION}-linux-amd64.tar.gz"
            self.assertEqual(set(os.listdir(release)), {app, deb, rpm, relay})
            with tarfile.open(release / relay) as tar:
                self.assertTrue(tar.getmember("tamigo-mcp").mode & 0o111)
            for key, val, msg in [
                ("-W", "GLIBC_2.29", "glibc"),
                ("Depends", "libwebkitgtk", "WebKitGTK"),
                ("Architecture", "arm64", "Debian"),
            ]:
                with (
                    patch.dict(fields, {key: val}),
                    self.assertRaisesRegex(ValueError, msg),
                ):
                    linux.verify(ci, VERSION)
