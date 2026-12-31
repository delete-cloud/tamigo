"""Build a pinned Tamigo revision on a Grok Build cloud VM."""

import argparse
import hashlib
import io
import json
import os
import re
import shutil
import sys
import tarfile
import tempfile
import time
import uuid
import zipfile
from pathlib import Path

import linux
import macos
from api import api, fetch, request
from verify import check, sha256, verify

REPO = "delete-cloud/tamigo"
ACTIVE = {"CREATING", "RUNNING", "WAITING_FOR_BACKGROUND_WORK"}


def source(commit, release):
    check(re.fullmatch("[0-9a-f]{40}", commit), "full SHA required")
    url = f"https://codeload.github.com/{REPO}/legacy.tar.gz/{commit}"
    data = request(url, "source", cap=64 * 1024**2)
    version = release
    if not version:
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as t:
            (conf,) = [
                m for m in t if m.name.endswith("/mygo.json") and m.name.count("/") == 1
            ]
            check(conf.isfile() and conf.size < 100000, "invalid manifest")
            version = json.load(t.extractfile(conf))["version"]
    check(
        re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:[-.][0-9a-zA-Z.+-]+)?", version),
        "invalid app version",
    )
    return version, hashlib.sha256(data).hexdigest()


def build_prompt(commit, version, digest, release, platform="ios"):
    root = Path(__file__).parent
    body = (root / f"cloud-{platform}.sh").read_text()
    if platform == "macos":
        body = body.replace("# INSERT_MACOS_BUILD", (root / "macos.sh").read_text())
    script = (
        (root / "cloud-build.sh").read_text().replace("# INSERT_PLATFORM_BUILD", body)
    )
    host = "Linux x86_64" if platform == "linux" else "Mac"
    return f"""Build Tamigo on the hosted {host} only. Do not modify the checkout, commit,
push, create PRs, sign with credentials, use secrets or upload elsewhere.
Run this exact script with /bin/bash, wait for completion, attach the native
artifacts in the response. If it fails report the failure and stop. On success
end with the actual shasum output for build.txt on its own line.
```bash
export PLATFORM={platform} COMMIT={commit} VERSION={version} SOURCE_SHA={digest} RELEASE={int(bool(release))}
{script}
```"""


def create(commit, version, digest, release, platform):
    prompt = build_prompt(commit, version, digest, release, platform)
    agent = "bc-" + str(uuid.uuid4())
    print("Submitting", agent, commit, flush=True)
    # An empty repository list selects a disposable Linux VM. Attaching
    # Tamigo would select its configured macOS environment instead.
    repos = []
    if platform != "linux":
        checkout = commit
        if platform == "macos":
            checkout = os.environ.get("GROK_CHECKOUT_SHA") or commit
            check(re.fullmatch("[0-9a-f]{40}", checkout), "invalid checkout SHA")
        repos = [{"url": "https://github.com/" + REPO, "startingRef": checkout}]
    result = api(
        "",
        {
            "agentId": agent,
            "model": {"id": "grok-4.7"},
            "prompt": {"text": prompt},
            "autoCreatePR": False,
            "repos": repos,
        },
    )
    check(
        result["agent"]["id"] == agent and result["run"]["agentId"] == agent,
        "wrong agent",
    )
    return agent, result["run"]["id"]


def check_remote(ref):
    check(ref.get("repoUrl") == "github.com/" + REPO, "unexpected repository")
    check(not ref.get("prUrl"), "unexpected PR")
    branch = ref.get("branch")
    if not branch:
        return
    # REST-created agents can have a planned branch before any push.
    check(
        re.fullmatch(r"cursor/[A-Za-z0-9_-][A-Za-z0-9_.-]{0,200}", branch),
        "unexpected branch name",
    )
    url = f"https://api.github.com/repos/{REPO}/git/matching-refs/heads/{branch}"
    headers = {"Cache-Control": "no-cache"}
    if token := os.environ.get("GH_REF_TOKEN"):
        headers["Authorization"] = "Bearer " + token
    refs = json.loads(request(url, "GitHub ref check", headers))
    check(
        isinstance(refs, list)
        and all(item["ref"] != "refs/heads/" + branch for item in refs),
        "unexpected remote branch",
    )
    print("No matching remote branch", branch, flush=True)


def wait(agent, run, minutes=25):
    check(
        re.fullmatch(r"bc-[a-f0-9-]{36}", agent)
        and re.fullmatch(r"run-[a-f0-9-]{36}", run),
        "bad run IDs",
    )
    route = f"/{agent}/runs/{run}"
    deadline = time.monotonic() + minutes * 60
    last = None
    while time.monotonic() < deadline:
        job = api(route)
        check(job["id"] == run and job["agentId"] == agent, "wrong run")
        status = job["status"]
        if last != status:
            print(agent, run, status, flush=True)
            last = status
        if status == "FINISHED":
            # FINISHED describes the agent, not the compiler's exit status.
            reply = job.get("result") or ""
            receipt = re.search(r"[0-9a-f]{64}\s+build\.txt\b", reply)
            if not receipt:
                print(
                    "Missing build receipt. Inspect https://cursor.com/agents/" + agent,
                    flush=True,
                )
            # A clean build can return a repo-only entry, with neither optional field.
            for ref in (job.get("git") or {}).get("branches", []):
                check_remote(ref)
            check(receipt, "no build receipt")
            return reply
        check(status in ACTIVE, "run failed or cancelled")
        time.sleep(15)
    raise RuntimeError("run timed out")


def collect(folder, agent, version, commit, digest, reply, release, platform="ios"):
    ipa = f"tamigo-{version}.ipa"
    sim = "Tamigo-simulator.zip"
    host = "Darwin arm64"
    if platform == "macos":
        packages = list(macos.packages(version, release))
    elif platform == "linux":
        host = "Linux x86_64"
        packages = [linux.BUNDLE]
    else:
        packages = [ipa] if release else [ipa, sim]
    fetch(agent, [*packages, "build.txt"], folder)
    manifest = folder / "build.txt"
    check(
        re.search(sha256(manifest) + r"\s+build\.txt\b", reply), "unconfirmed build log"
    )
    lines = manifest.read_text().splitlines()
    check(lines[:2] == [commit + " " + digest, host], "source or OS mismatch")
    for name in packages:
        check(sha256(folder / name) + "  " + name in lines, "checksum mismatch")
        if platform == "ios":
            verify(folder / name, name == sim, version)


def stage(folder, out, version, release):
    ipa = folder / f"tamigo-{version}.ipa"
    if release:
        out.mkdir()
        shutil.copyfile(ipa, out / f"tamigo-{version}-ios-unsigned.ipa")
        return
    (out / "ios-arm64").mkdir(parents=True)
    shutil.copyfile(ipa, out / "ios-arm64" / ipa.name)
    # Preserve the existing CI artifact layout without following archive links.
    with zipfile.ZipFile(folder / "Tamigo-simulator.zip") as z:
        for entry in z.infolist():
            if entry.filename.startswith("__MACOSX/"):
                continue
            parts = entry.filename.split("/")
            check(
                parts[0] == "Tamigo.app"
                and ".." not in parts
                and "\\" not in entry.filename,
                "invalid simulator path",
            )
            if not entry.is_dir():
                z.extract(entry, out / "ios-simulator")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--platform", choices=("ios", "macos", "linux"), default="ios")
    parser.add_argument("--sha", required=True)
    parser.add_argument("--release-version", default="")
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()
    check(not args.out.exists(), "output directory already exists")
    release = args.release_version
    version, digest = source(args.sha, release)
    agent, run = create(args.sha, version, digest, release, args.platform)
    # Two serial Rust and MyGo builds can exceed 25 minutes on a cold Mac.
    reply = wait(agent, run, minutes=45 if args.platform == "macos" else 25)
    with tempfile.TemporaryDirectory() as temp:
        folder = Path(temp)
        collect(folder, agent, version, args.sha, digest, reply, release, args.platform)
        if args.platform == "macos":
            macos.stage(folder, args.out, version, release)
        elif args.platform == "linux":
            linux.stage(folder, args.out, version, release)
        else:
            stage(folder, args.out, version, release)


if __name__ == "__main__":
    try:
        main()
    except (ValueError, RuntimeError) as exc:
        sys.exit(str(exc))
    except Exception as exc:
        sys.exit("Unexpected response or file error: " + type(exc).__name__)
