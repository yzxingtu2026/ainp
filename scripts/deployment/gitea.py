"""Small authenticated Gitea API client used by the release toolchain."""
from __future__ import annotations

import base64
import json
import os
import re
import subprocess
import urllib.error
import urllib.parse
import urllib.request
import uuid

try:
    from .common import DeployError, require
except ImportError:
    from common import DeployError, require

MAX_RESPONSE = 2 * 1024 * 1024
MANAGED_RELEASE_ASSETS = frozenset(("reference.json", "release.json", "SHA256SUMS", "deployment-baseline.json"))


class GiteaNotFound(DeployError):
    """The requested Gitea resource does not exist."""


def _credential(server: str) -> tuple[str, str] | None:
    token = os.getenv("GITEA_TOKEN") or os.getenv("GITHUB_TOKEN")
    if token:
        return "token", token
    try:
        result = subprocess.run(
            ["git", "credential", "fill"], input=f"protocol={urllib.parse.urlsplit(server).scheme}\nhost={urllib.parse.urlsplit(server).netloc}\n\n",
            text=True, capture_output=True, timeout=10, check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return None
    values = dict(line.split("=", 1) for line in result.stdout.splitlines() if "=" in line)
    if values.get("username") and values.get("password"):
        return values["username"], values["password"]
    return None


class Client:
    def __init__(self, server: str):
        parsed = urllib.parse.urlsplit(server.rstrip("/"))
        require(parsed.scheme in ("http", "https") and parsed.netloc and not parsed.query and not parsed.fragment,
                "Gitea server must be an absolute HTTP(S) URL")
        self.server = server.rstrip("/")
        self.auth = _credential(self.server)

    def _request(self, method: str, path: str, *, body: bytes | None = None, accept: str = "application/json", content_type: str | None = None):
        require(path.startswith("/") and ".." not in path.split("/"), "unsafe Gitea API path")
        headers = {"Accept": accept, "User-Agent": "ainp-release-tool"}
        if content_type:
            headers["Content-Type"] = content_type
        if self.auth:
            headers["Authorization"] = "Basic " + base64.b64encode(f"{self.auth[0]}:{self.auth[1]}".encode()).decode()
        request = urllib.request.Request(self.server + path, data=body, method=method, headers=headers)
        try:
            with urllib.request.urlopen(request, timeout=60) as response:
                raw = response.read(MAX_RESPONSE + 1)
        except urllib.error.HTTPError as error:
            if error.code == 404:
                raise GiteaNotFound("Gitea resource not found") from error
            raise DeployError(f"Gitea API request failed with HTTP {error.code}; check credentials and server status") from error
        except (OSError, urllib.error.URLError, TimeoutError) as error:
            raise DeployError("Gitea API request failed; check server, credentials and repository access") from error
        require(len(raw) <= MAX_RESPONSE, "Gitea API response exceeds limit")
        return raw

    def json(self, path: str):
        try:
            return json.loads(self._request("GET", path))
        except (ValueError, UnicodeError) as error:
            raise DeployError("invalid Gitea API response") from error

    def repo_path(self, repository: str, suffix: str = "") -> str:
        parts = repository.split("/", 1)
        require(len(parts) == 2 and all(parts) and all(".." not in part for part in parts), "invalid Gitea repository")
        return "/api/v1/repos/" + "/".join(urllib.parse.quote(part, safe="") for part in parts) + suffix

    def release(self, repository: str, tag: str):
        return self.json(self.repo_path(repository, "/releases/tags/" + urllib.parse.quote(tag, safe="")))

    def asset(self, asset: dict) -> bytes:
        url = asset.get("browser_download_url")
        require(isinstance(url, str), "Gitea release asset has no download URL")
        expected, parsed = urllib.parse.urlsplit(self.server), urllib.parse.urlsplit(url)
        require(parsed.scheme == expected.scheme and parsed.netloc == expected.netloc and parsed.hostname == expected.hostname
                and parsed.port == expected.port and not parsed.username
                and not parsed.password and not parsed.fragment, "untrusted Gitea release asset download URL")
        path = urllib.parse.urlunsplit(("", "", parsed.path, parsed.query, ""))
        return self._request("GET", path, accept="application/octet-stream")

    def tag_commit(self, repository: str, tag: str) -> str:
        value = self.json(self.repo_path(repository, "/git/refs/tags/" + urllib.parse.quote(tag, safe="")))
        if isinstance(value, list):
            require(len(value) == 1, "Gitea tag reference is ambiguous")
            value = value[0]
        target = value.get("object") or value
        for _ in range(10):
            sha, kind = str(target.get("sha") or ""), target.get("type")
            require(re.fullmatch(r"[0-9a-f]{40}", sha) is not None, "invalid Gitea tag target")
            if kind in (None, "commit"):
                return sha
            require(kind == "tag", "Gitea tag does not resolve to a commit")
            annotated = self.json(self.repo_path(repository, "/git/tags/" + sha))
            target = annotated.get("object") or {}
        raise DeployError("Gitea annotated tag chain exceeds limit")

    def merged_pr_head_sha(self, repository: str, merge_sha: str, base: str) -> str:
        prs = self.json(self.repo_path(repository, f"/pulls?state=closed&base={urllib.parse.quote(base, safe='')}&limit=100"))
        candidates = [p for p in prs if p.get("merged_at") and p.get("merge_commit_sha") == merge_sha and p.get("head", {}).get("sha")]
        require(len(candidates) == 1, f"could not resolve exactly one merged {base} PR for {merge_sha}")
        return candidates[0]["head"]["sha"]

    def successful_checks(self, repository: str, commit: str, required: set[str]) -> set[str]:
        payload = self.json(self.repo_path(repository, f"/commits/{urllib.parse.quote(commit, safe='')}/status"))
        return {item.get("context", "") for item in payload.get("statuses", []) if item.get("state") == "success" and item.get("context") in required}

    def ensure_draft_release(self, repository: str, tag: str, title: str, notes: str) -> dict:
        path = self.repo_path(repository, "/releases/tags/" + urllib.parse.quote(tag, safe=""))
        try:
            release = self.json(path)
        except GiteaNotFound:
            payload = json.dumps({"tag_name": tag, "name": title, "body": notes, "draft": True, "prerelease": False}).encode()
            release = json.loads(self._request("POST", self.repo_path(repository, "/releases"), body=payload, content_type="application/json"))
        require(type(release.get("id")) is int and release["id"] > 0, "invalid Gitea release identity")
        if release.get("draft") is not True:
            raise DeployError("Gitea release already published; refusing to overwrite immutable metadata")
        payload = json.dumps({"name": title, "body": notes, "draft": True}).encode()
        return json.loads(self._request("PATCH", self.repo_path(repository, f"/releases/{release['id']}"), body=payload, content_type="application/json"))

    def upload_release_asset(self, repository: str, release_id: int, path: str, content: bytes) -> dict:
        boundary = "ainp-" + uuid.uuid4().hex
        filename = urllib.parse.quote(path.rsplit("/", 1)[-1], safe="")
        body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"attachment\"; filename=\"{filename}\"\r\n"
                "Content-Type: application/octet-stream\r\n\r\n").encode() + content + f"\r\n--{boundary}--\r\n".encode()
        return json.loads(self._request("POST", self.repo_path(repository, f"/releases/{release_id}/assets?name={filename}"), body=body, content_type=f"multipart/form-data; boundary={boundary}"))

    def replace_managed_assets(self, repository: str, release: dict, assets: dict[str, bytes]) -> None:
        require(set(assets) <= MANAGED_RELEASE_ASSETS and {"reference.json", "release.json", "SHA256SUMS"} <= set(assets),
                "invalid managed Gitea release assets")
        release_id = release.get("id")
        require(type(release_id) is int and release_id > 0 and release.get("draft") is True, "managed assets require a draft Gitea release")
        existing = release.get("assets", [])
        require(isinstance(existing, list), "invalid Gitea release assets")
        for asset in existing:
            if asset.get("name") in MANAGED_RELEASE_ASSETS:
                asset_id = asset.get("id")
                require(type(asset_id) is int and asset_id > 0, "invalid Gitea release asset identity")
                self._request("DELETE", self.repo_path(repository, f"/releases/{release_id}/assets/{asset_id}"))
        for name, content in assets.items():
            self.upload_release_asset(repository, release_id, name, content)
        refreshed = self.release(repository, release.get("tag_name", ""))
        names = [asset.get("name") for asset in refreshed.get("assets", [])]
        require(all(names.count(name) == 1 for name in assets), "managed Gitea release assets are missing or ambiguous")

    def publish_release(self, repository: str, release_id: int) -> dict:
        payload = json.dumps({"draft": False}).encode()
        return json.loads(self._request("PATCH", self.repo_path(repository, f"/releases/{release_id}"), body=payload, content_type="application/json"))
