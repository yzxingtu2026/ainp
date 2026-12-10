"""Public GitHub mirror Release metadata; same immutability contract as Gitea."""
import hashlib
import json
import urllib.error
import urllib.parse
import urllib.request

try:
    from .common import RUNNER_RELEASE_ASSETS
except ImportError:
    from common import RUNNER_RELEASE_ASSETS

MANAGED_RELEASE_ASSETS = {"reference.json", "release.json", "SHA256SUMS", "deployment-baseline.json"} | set(RUNNER_RELEASE_ASSETS)


class MirrorError(ValueError):
    pass


class NotFound(MirrorError):
    pass


def require(ok, message):
    if not ok:
        raise MirrorError(message)


class Client:
    def __init__(self, token, server="https://api.github.com", upload_server="https://uploads.github.com"):
        require(token, "mirror token required")
        self.token = token
        self.server = server.rstrip("/")
        self.upload_server = upload_server.rstrip("/")

    def _request(self, method, url, body=None, content_type=None, accept="application/vnd.github+json", timeout=60):
        headers = {"Authorization": f"Bearer {self.token}", "Accept": accept, "X-GitHub-Api-Version": "2022-11-28"}
        if content_type:
            headers["Content-Type"] = content_type
        request = urllib.request.Request(url, data=body, headers=headers, method=method)
        try:
            with urllib.request.urlopen(request, timeout=timeout) as response:
                return response.read()
        except urllib.error.HTTPError as error:
            if error.code == 404:
                raise NotFound(f"{method} {url}: 404") from None
            raise MirrorError(f"{method} {url}: HTTP {error.code}") from None

    def json(self, method, path, payload=None):
        body = json.dumps(payload).encode() if payload is not None else None
        return json.loads(self._request(method, self.server + path, body=body,
                                        content_type="application/json" if body is not None else None))

    def release(self, repository, tag):
        return self.json("GET", f"/repos/{repository}/releases/tags/{urllib.parse.quote(tag, safe='')}")

    def asset_bytes(self, repository, asset):
        asset_id = asset.get("id")
        require(type(asset_id) is int and asset_id > 0, "invalid GitHub release asset identity")
        return self._request("GET", f"{self.server}/repos/{repository}/releases/assets/{asset_id}",
                             accept="application/octet-stream")

    def create_draft_release(self, repository, tag, notes):
        release = self.json("POST", f"/repos/{repository}/releases",
                            {"tag_name": tag, "name": tag, "body": notes, "draft": True, "prerelease": False})
        # GitHub can answer a draft create with an "untagged-<hash>" tag_name;
        # publishing that would strand the Release away from its tag and break
        # by-tag consumers. Fail closed before any asset upload.
        require(release.get("tag_name") == tag,
                f"GitHub draft release did not associate tag {tag}; refusing to publish a mis-tagged Release")
        return release

    def update_draft_notes(self, repository, release_id, notes):
        return self.json("PATCH", f"/repos/{repository}/releases/{release_id}", {"body": notes})

    def replace_managed_assets(self, repository, release, assets):
        require(set(assets) <= MANAGED_RELEASE_ASSETS and {"reference.json", "release.json", "SHA256SUMS"} <= set(assets),
                "invalid managed GitHub release assets")
        release_id = release.get("id")
        require(type(release_id) is int and release_id > 0 and release.get("draft") is True,
                "managed assets require a draft GitHub release")
        for asset in release.get("assets", []):
            if asset.get("name") in MANAGED_RELEASE_ASSETS:
                asset_id = asset.get("id")
                require(type(asset_id) is int and asset_id > 0, "invalid GitHub release asset identity")
                self._request("DELETE", f"{self.server}/repos/{repository}/releases/assets/{asset_id}")
        for name, content in assets.items():
            url = f"{self.upload_server}/repos/{repository}/releases/{release_id}/assets?name={urllib.parse.quote(name, safe='')}"
            self._request("POST", url, body=content, content_type="application/octet-stream", timeout=600)

    def publish_release(self, repository, release_id, tag):
        return self.json("PATCH", f"/repos/{repository}/releases/{release_id}",
                         {"tag_name": tag, "draft": False, "prerelease": False, "make_latest": "true"})

    def validate_published_release(self, release, tag, expected_assets):
        require(type(release.get("id")) is int and release["id"] > 0 and release.get("tag_name") == tag
                and release.get("draft") is False and release.get("prerelease") is False
                and isinstance(release.get("published_at"), str) and release["published_at"],
                "existing GitHub Release is not a valid published stable Release; repair it, then rerun")
        managed = [asset for asset in release.get("assets", []) if asset.get("name") in MANAGED_RELEASE_ASSETS]
        require({asset.get("name") for asset in managed} == set(expected_assets) and len(managed) == len(expected_assets),
                "GitHub Release managed asset set mismatch")
        for asset in managed:
            content = expected_assets[asset["name"]]
            require(asset.get("size") == len(content), f"GitHub Release asset size mismatch: {asset['name']}")
            digest = asset.get("digest")
            if digest:
                require(digest == "sha256:" + hashlib.sha256(content).hexdigest(),
                        f"GitHub Release asset digest mismatch: {asset['name']}")


def mirror_release(destination, repository, tag, notes, assets):
    """Copy a published source Release's metadata to the mirror; skip when complete."""
    require(set(assets) == MANAGED_RELEASE_ASSETS, "mirror requires the complete managed asset set")
    try:
        existing = destination.release(repository, tag)
    except NotFound:
        existing = destination.create_draft_release(repository, tag, notes)
    if existing.get("draft") is False:
        destination.validate_published_release(existing, tag, assets)
        return "skipped"
    destination.update_draft_notes(repository, existing["id"], notes)
    destination.replace_managed_assets(repository, existing, assets)
    destination.publish_release(repository, existing["id"], tag)
    destination.validate_published_release(destination.release(repository, tag), tag, assets)
    return "published"