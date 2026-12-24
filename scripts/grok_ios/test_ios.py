import hashlib
import io
import json
import plistlib
import struct
import tempfile
import unittest
import zipfile
from pathlib import Path
from unittest.mock import patch

import api
import run
from verify import sha256, verify

COMMIT = "1" * 40
AGENT = "bc-00000000-0000-0000-0000-000000000001"
RUN = "run-00000000-0000-0000-0000-000000000001"


def bundle(sim=False, platform=None):
    # Minimal thin arm64 headers with LC_BUILD_VERSION, never executed.
    root = "Tamigo.app/" if sim else "Payload/Tamigo.app/"
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr(
            root + "Info.plist",
            plistlib.dumps(
                {
                    "CFBundleIdentifier": "sb.moe.tamigo",
                    "CFBundleShortVersionString": "1.2.3",
                    "CFBundleExecutable": "Tamigo",
                    "NSLocalNetworkUsageDescription": "network",
                    "NSFaceIDUsageDescription": "unlock",
                }
            ),
        )
        for name, kind in [
            ("Tamigo", 2),
            ("Frameworks/Mobilebridge.framework/Mobilebridge", 6),
        ]:
            z.writestr(
                root + name,
                struct.pack(
                    "<14I",
                    0xFEEDFACF,
                    0x100000C,
                    0,
                    kind,
                    1,
                    24,
                    0,
                    0,
                    0x32,
                    24,
                    platform or (7 if sim else 2),
                    0,
                    0,
                    0,
                ),
            )
    return buf.getvalue()


class Build(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.out = self.folder / "stage"

    def collect(self, release="", sha=COMMIT, corrupt=False):
        files = {"tamigo-1.2.3.ipa": bundle()}
        if not release:
            files["Tamigo-simulator.zip"] = bundle(True)
        lines = [sha + " digest", "Darwin arm64"]
        for name, data in files.items():
            lines.append(hashlib.sha256(data).hexdigest() + "  " + name)
            (self.folder / name).write_bytes(data)
        log = self.folder / "build.txt"
        log.write_text("\n".join(lines))
        if corrupt:
            (self.folder / "tamigo-1.2.3.ipa").write_bytes(b"partial")
        with patch.object(run, "fetch") as fetch:
            run.collect(
                self.folder,
                AGENT,
                "1.2.3",
                COMMIT,
                "digest",
                sha256(log) + "  build.txt",
                release,
            )
            fetch.assert_called_once_with(AGENT, [*files, "build.txt"], self.folder)
        run.stage(self.folder, self.out, "1.2.3", release)

    def test_ci_layout(self):
        self.collect()
        self.assertTrue((self.out / "ios-arm64/tamigo-1.2.3.ipa").is_file())
        self.assertTrue((self.out / "ios-simulator/Tamigo.app/Tamigo").is_file())

    def test_release_only_stages_versioned_ipa(self):
        self.collect("1.2.3")
        self.assertEqual(
            list(self.out.iterdir()), [self.out / "tamigo-1.2.3-ios-unsigned.ipa"]
        )

    def test_bad_sha_or_corrupt_download(self):
        for args in [dict(sha="0" * 40), dict(corrupt=True)]:
            with self.subTest(args), self.assertRaises(ValueError):
                self.collect(**args)
            self.assertFalse(self.out.exists())

    def test_wrong_platform(self):
        package = self.folder / "sim.zip"
        package.write_bytes(bundle(True, 2))
        with self.assertRaisesRegex(ValueError, "platform"):
            verify(package, True, "1.2.3")

    def test_release_version_override(self):
        with patch.object(run, "request", return_value=b"tarball"):
            self.assertEqual(run.source(COMMIT, "1.2.3-rc.1")[0], "1.2.3-rc.1")
            with self.assertRaises(ValueError):
                run.source(COMMIT, "1.2.3; echo bad")

    def test_reject_other_download_host(self):
        with (
            patch.object(api, "api", return_value={"url": "https://example.com/file"}),
            patch.object(api, "request") as download,
        ):
            with self.assertRaises(ValueError):
                api.get_file(
                    AGENT,
                    {"path": "artifacts/build.txt", "sizeBytes": 123},
                    self.folder / "build.txt",
                )
            download.assert_not_called()

    def test_planned_vs_pushed_branch(self):
        ref = {"repoUrl": "github.com/delete-cloud/tamigo"}
        run.check_remote(ref)
        ref["branch"] = "cursor/tamigo-ios"
        with patch.object(run, "request", return_value=b"[]"):
            run.check_remote(ref)
        for refs in [[{"ref": "refs/heads/cursor/tamigo-ios"}], {}]:
            with (
                patch.object(run, "request", return_value=json.dumps(refs)),
                self.assertRaises(ValueError),
            ):
                run.check_remote(ref)
        with self.assertRaises(ValueError):
            run.check_remote(dict(ref, prUrl="https://example.com/1"))

    def test_failed_run(self):
        with (
            patch.object(
                run,
                "api",
                return_value={"id": RUN, "agentId": AGENT, "status": "ERROR"},
            ),
            self.assertRaises(ValueError),
        ):
            run.wait(AGENT, RUN)
