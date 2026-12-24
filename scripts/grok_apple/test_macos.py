import io
import os
import plistlib
import struct
import subprocess
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import macos
import run

VERSION = "1.2.3"


def binary(arch, kind=2):
    return struct.pack("<8I", 0xFEEDFACF, macos.CPUS[arch], 0, kind, 0, 0, 0, 0)


def archive(path, data, name="tamigo-mcp"):
    with tarfile.open(path, "w:gz") as t:
        entry = tarfile.TarInfo(name)
        entry.mode = 0o755
        entry.size = len(data)
        t.addfile(entry, io.BytesIO(data))


def universal():
    header = struct.pack(">2I", 0xCAFEBABE, 2)
    for i, cpu in enumerate(macos.CPUS.values()):
        header += struct.pack(">5I", cpu, 0, 48 + 32 * i, 32, 0)
    return header + binary("arm64") + binary("amd64")


class MacOS(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.out = self.folder / "staged"

    def stage(self, release):
        for name in macos.packages(VERSION, release):
            path = self.folder / name
            if name.endswith(".dmg"):
                path.write_bytes(b"dmg")
            elif release:
                archive(path, universal())
            else:
                archive(path, binary("arm64" if "arm64" in name else "amd64"))
        with patch.object(macos, "verify_dmg") as verify:
            macos.stage(self.folder, self.out, VERSION, release)
            self.assertEqual(verify.call_count, 2)
        return {str(p.relative_to(self.out)) for p in self.out.glob("*/*")}

    def test_ci(self):
        self.assertEqual(
            self.stage(False),
            {
                "arm64/tamigo-1.2.3-arm64.dmg",
                "x64/tamigo-1.2.3-amd64.dmg",
                "arm64/tamigo-mcp",
                "x64/tamigo-mcp",
            },
        )
        self.assertEqual((self.out / "x64/tamigo-mcp").read_bytes(), binary("amd64"))

    def test_release(self):
        self.assertEqual(
            self.stage(True),
            {
                "arm64/tamigo-1.2.3-macos-arm64.dmg",
                "x64/tamigo-1.2.3-macos-x64.dmg",
                "arm64/tamigo-mcp-1.2.3-darwin-universal.tar.gz",
            },
        )

    def test_wrong_relay(self):
        path = self.folder / "test.tar.gz"
        archive(path, binary("arm64"))
        for arch in ("amd64", None):
            with self.assertRaises(ValueError):
                macos.relay(path, arch)
        archive(path, universal(), "../tamigo-mcp")
        with self.assertRaises(ValueError):
            macos.relay(path)

    def test_wrong_dmg(self):
        info = plistlib.dumps(
            dict(
                CFBundleIdentifier="sb.moe.tamigo",
                CFBundleShortVersionString=VERSION,
                CFBundleExecutable="Tamigo",
            )
        )
        for version, app, dylib in [
            ("1.0.0", "arm64", "arm64"),
            (VERSION, "amd64", "arm64"),
            (VERSION, "arm64", "amd64"),
        ]:
            with (
                patch.object(
                    macos, "read_dmg", side_effect=[info, binary(app), binary(dylib, 6)]
                ),
                self.assertRaises(ValueError),
            ):
                macos.verify_dmg("dmg", version, "arm64")

    def test_ref_token_stays_on_github(self):
        with (
            patch.dict(os.environ, GH_REF_TOKEN="ref-only"),
            patch.object(run, "request", return_value=b"[]") as get,
        ):
            run.check_remote(
                {"repoUrl": "github.com/" + run.REPO, "branch": "cursor/test"}
            )
            url, _, headers = get.call_args.args
            self.assertTrue(url.startswith("https://api.github.com/"))
            self.assertEqual(headers["Authorization"], "Bearer ref-only")
            self.assertNotIn(
                "ref-only", run.build_prompt("a" * 40, VERSION, "b" * 64, "", "macos")
            )

    def test_slow_mac(self):
        agent = "bc-" + "a" * 36
        receipt = "b" * 64 + "  build.txt"
        job = {"id": "run-" + "a" * 36, "agentId": agent}
        with (
            patch.object(run.time, "monotonic", side_effect=[0, 1, 26 * 60]),
            patch.object(run.time, "sleep"),
            patch.object(
                run,
                "api",
                side_effect=[
                    dict(job, status="RUNNING"),
                    dict(job, status="FINISHED", result=receipt),
                ],
            ),
        ):
            self.assertEqual(run.wait(agent, job["id"], minutes=45), receipt)

    def test_finished_without_receipt(self):
        agent = "bc-" + "a" * 36
        job = {
            "id": "run-" + "a" * 36,
            "agentId": agent,
            "status": "FINISHED",
            "result": "build failed",
        }
        with (
            patch.object(run, "api", return_value=job),
            self.assertRaisesRegex(ValueError, "no build receipt"),
        ):
            run.wait(agent, job["id"])

    def test_scripts(self):
        for platform in ("ios", "macos"):
            for release in ("", VERSION):
                prompt = run.build_prompt(
                    "a" * 40, VERSION, "b" * 64, release, platform
                )
                script = prompt.split("```bash")[1].split("```")[0]
                self.assertNotIn("# INSERT_", script)
                self.assertEqual("darwin/$arch" in script, platform == "macos")
                self.assertEqual("build-opendal-ios.sh" in script, platform == "ios")
                subprocess.run(["/bin/bash", "-n"], input=script, text=True, check=True)
