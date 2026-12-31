"""Grok Build v1 client. Never print API responses, credentials or signed URLs."""

import base64
import json
import os
import re
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

from verify import check, sha256

BASE = "https://api.cursor.com/v1/agents"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def request(url, label, headers=None, body=None, cap=4 * 1024**2):
    ctx = ssl.create_default_context()
    if not ctx.get_ca_certs() and Path("/etc/ssl/cert.pem").is_file():
        ctx.load_verify_locations(cafile="/etc/ssl/cert.pem")
    opener = urllib.request.build_opener(
        NoRedirect, urllib.request.HTTPSHandler(context=ctx)
    )
    req = urllib.request.Request(url, headers=headers or {}, data=body)
    for attempt in range(4):
        try:
            with opener.open(req, timeout=45) as response:
                data = response.read(cap + 1)
                check(len(data) <= cap, "oversized " + label)
                return data
        except urllib.error.HTTPError as exc:
            error = f"{label} HTTP {exc.code}"
            if exc.code not in (408, 429, 500, 502, 503, 504):
                raise RuntimeError(error) from None
        except OSError:
            error = label + " network failure"
        # A timed-out POST may already have created a billable run.
        if body is not None or attempt == 3:
            raise RuntimeError(error)
        time.sleep(2**attempt)


def api(route, body=None):
    key = os.environ.get("GROK_BUILD_API_KEY", "").strip()
    check(key and not re.search(r"\s", key), "Missing or invalid GROK_BUILD_API_KEY")
    auth = base64.b64encode((key + ":").encode()).decode()
    headers = {"Authorization": "Basic " + auth, "Content-Type": "application/json"}
    return json.loads(
        request(
            BASE + route,
            route.split("?")[0] or "create",
            headers,
            None if body is None else json.dumps(body).encode(),
        )
    )


def get_file(agent, item, dest):
    size = item["sizeBytes"]
    cap = 1024**2 if dest.name.endswith((".txt", ".json")) else 160 * 1024**2
    check(isinstance(size, int) and 0 < size <= cap, "invalid artifact size")
    route = f"/{agent}/artifacts/download?" + urllib.parse.urlencode(
        {"path": item["path"]}
    )
    signed = api(route)["url"]
    u = urllib.parse.urlsplit(signed)
    check(
        u.scheme == "https"
        and u.netloc
        in {
            "agent-stores.s3.us-east-1.amazonaws.com",
            "cloud-agent-artifacts.s3.us-east-1.amazonaws.com",
            "cloud-agent-artifacts.s3.amazonaws.com",
        },
        "unexpected artifact storage host",
    )
    data = request(signed, dest.name, cap=size)
    check(len(data) == size, "incomplete artifact")
    dest.write_bytes(data)
    print("GET", dest.name, size, sha256(dest), flush=True)


def fetch(agent, names, folder, retries=12):
    for attempt in range(retries):
        items = api(f"/{agent}/artifacts")["items"]
        chosen = {}
        for item in items:
            name = item["path"].removeprefix("artifacts/")
            if name in names:
                check(name not in chosen, "duplicate artifact")
                chosen[name] = item
        if len(chosen) == len(names):
            break
        missing = sorted(set(names) - set(chosen))
        if attempt == retries - 1:
            raise RuntimeError(f"{len(items)} items, missing {missing}")
        time.sleep(5)
    for name in names:
        get_file(agent, chosen[name], folder / name)
