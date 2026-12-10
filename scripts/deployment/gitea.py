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
    from .common import DeployError, RUNNER_RELEASE_ASSETS, require
except ImportError:
    from common import DeployError, RUNNER_RELEASE_ASSETS, require

MAX_RESPONSE = 2 * 1024 * 1024
MAX_ASSET_RESPONSE = 128 * 1024 * 1024
MANAGED_RELEASE_ASSETS = frozenset(("reference.json", "release.json", "SHA256SUMS", "deployment-baseline.json")) | set(RUNNER_RELEASE_ASSETS)


class GiteaNotFound(DeployError):
    """The requested Gitea resource does not exist."""


def _origin(url: str) -> tuple[str, str, int | None]:
    parsed = urllib.parse.urlsplit(url)
    scheme = parsed.scheme.lower()
    port = parsed.port if parsed.port is not None else {"http": 80, "https": 443}.get(scheme)
    return scheme, (parsed.hostname or "").lower(), port


class _SameOriginRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if _origin(req.full_url) != _origin(newurl):
            raise DeployError("Gitea API refused a cross-origin redirect")
        return super().redirect_request(req, fp, 307 if code == 308 else code, msg, headers, newurl)

    # Python 3.10 does not register HTTP 308 as a redirect status.
    def http_error_308(self, req, fp, code, msg, headers):
        return self.http_error_302(req, fp, code, msg, headers)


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
        require(parsed.scheme in ("http", "https") and parsed.netloc and parsed.path in ("", "/")
                and not parsed.query and not parsed.fragment,
                "Gitea server must be an HTTP(S) origin without a path")
        self.server = server.rstrip("/")
        self.auth = _credential(self.server)

    def _request(self, method: str, path: str, *, body: bytes | None = None, accept: str = "application/json", content_type: str | None = None, limit: int = MAX_RESPONSE, timeout: int = 60):
        require(path.startswith("/") and ".." not in path.split("/"), "unsafe Gitea API path")
        headers = {"Accept": accept, "User-Agent": "ainp-release-tool"}
        if content_type:
            headers["Content-Type"] = content_type
        if self.auth:
            headers["Authorization"] = "Basic " + base64.b64encode(f"{self.auth[0]}:{self.auth[1]}".encode()).decode()
        request = urllib.request.Request(self.server + path, data=body, method=method, headers=headers)
        try:
            opener = urllib.request.build_opener(_SameOriginRedirectHandler())
            with opener.open(request, timeout=timeout) as response:
                raw = response.read(limit + 1)
        except urllib.error.HTTPError as error:
            if error.code == 404:
                raise GiteaNotFound("Gitea resource not found") from error
            raise DeployError(f"Gitea API request failed with HTTP {error.code}; check credentials and server status") from error
        except (OSError, urllib.error.URLError, TimeoutError) as error:
            raise DeployError("Gitea API request failed; check server, credentials and repository access") from error
        require(len(raw) <= limit, "Gitea API response exceeds limit")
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
        return self._request("GET", path, accept="application/octet-stream", limit=MAX_ASSET_RESPONSE, timeout=300)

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
        # Gitea commit status entries carry "status"; GitHub-style "state" is
        # only a fallback. Reading the wrong field silently empties the set.
        return {item.get("context", "") for item in payload.get("statuses", []) if (item.get("status") or item.get("state")) == "success" and item.get("context") in required}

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
        payload = json.dumps({"name": title, "body": notes, "draft": True, "prerelease": False}).encode()
        updated = json.loads(self._request("PATCH", self.repo_path(repository, f"/releases/{release['id']}"), body=payload, content_type="application/json"))
        require(updated.get("id") == release["id"] and updated.get("tag_name") == tag
                and updated.get("draft") is True and updated.get("prerelease") is False,
                "Gitea draft Release update did not preserve stable Release identity")
        return updated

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
            uploaded = self.upload_release_asset(repository, release_id, name, content)
            require(uploaded.get("name") in (None, name) and uploaded.get("size") in (None, len(content)),
                    f"Gitea release asset upload mismatch: {name}")
        refreshed = self.release(repository, release.get("tag_name", ""))
        require(refreshed.get("id") == release_id and refreshed.get("tag_name") == release.get("tag_name")
                and refreshed.get("draft") is True and refreshed.get("prerelease") is False,
                "Gitea draft Release identity or state changed during upload")
        managed = [asset for asset in refreshed.get("assets", []) if asset.get("name") in MANAGED_RELEASE_ASSETS]
        require({asset.get("name") for asset in managed} == set(assets)
                and len(managed) == len(assets),
                "managed Gitea release asset set is incomplete or ambiguous")
        require(all(type(asset.get("id")) is int and asset["id"] > 0
                    and asset.get("size") == len(assets[asset["name"]]) for asset in managed),
                "managed Gitea release asset identity or size mismatch")

    def validate_published_release(self, release: dict, tag: str, expected_assets: set[str]) -> None:
        require(expected_assets <= MANAGED_RELEASE_ASSETS and {"reference.json", "release.json", "SHA256SUMS"} <= expected_assets,
                "invalid expected managed Gitea release assets")
        require(type(release.get("id")) is int and release["id"] > 0 and release.get("tag_name") == tag
                and release.get("draft") is False and release.get("prerelease") is False
                and isinstance(release.get("published_at"), str) and release["published_at"],
                "existing Gitea Release is not a valid published stable Release; repair or delete it, then rerun")
        assets = release.get("assets")
        require(isinstance(assets, list), "invalid Gitea Release assets")
        managed = [asset for asset in assets if asset.get("name") in MANAGED_RELEASE_ASSETS]
        require({asset.get("name") for asset in managed} == expected_assets and len(managed) == len(expected_assets)
                and all(type(asset.get("id")) is int and asset["id"] > 0
                        and type(asset.get("size")) is int and asset["size"] > 0 for asset in managed),
                "published Gitea Release has missing, duplicate, or unexpected managed assets; repair or delete it, then rerun")

    def publish_release(self, repository: str, release_id: int) -> dict:
        payload = json.dumps({"draft": False, "prerelease": False}).encode()
        return json.loads(self._request("PATCH", self.repo_path(repository, f"/releases/{release_id}"), body=payload, content_type="application/json"))
