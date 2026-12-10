import hashlib
import unittest
from unittest import mock

from scripts.deployment import github_mirror


def assets():
    return {name: f"content of {name}".encode() for name in sorted(github_mirror.MANAGED_RELEASE_ASSETS)}


def published_release(tag, contents, draft=False):
    return {
        "id": 7,
        "tag_name": tag,
        "draft": draft,
        "prerelease": False,
        "published_at": "" if draft else "2026-12-08T00:00:00Z",
        "assets": [
            {"id": i + 1, "name": name, "size": len(content), "digest": "sha256:" + hashlib.sha256(content).hexdigest()}
            for i, (name, content) in enumerate(sorted(contents.items()))
        ],
    }


class MirrorReleaseTest(unittest.TestCase):
    def destination(self, release_side_effect):
        client = github_mirror.Client.__new__(github_mirror.Client)
        client.release = mock.Mock(side_effect=release_side_effect)
        client.create_draft_release = mock.Mock(return_value=published_release("v1.2.3", {}, draft=True))
        client.update_draft_notes = mock.Mock()
        client.replace_managed_assets = mock.Mock()
        client.publish_release = mock.Mock()
        client.highest_published_version = mock.Mock(return_value=(1, 2, 2))
        return mock.Mock(wraps=client), client

    def test_skips_complete_published_mirror_release(self):
        contents = assets()
        destination, client = self.destination([published_release("v1.2.3", contents)])
        self.assertEqual(github_mirror.mirror_release(destination, "owner/repo", "v1.2.3", "notes", contents), "skipped")
        client.create_draft_release.assert_not_called()
        client.replace_managed_assets.assert_not_called()
        client.publish_release.assert_called_once_with("owner/repo", 7, "v1.2.3", True)

    def test_publishes_missing_mirror_release_from_source_metadata(self):
        contents = assets()
        destination, client = self.destination([github_mirror.NotFound("404"), published_release("v1.2.3", contents)])
        self.assertEqual(github_mirror.mirror_release(destination, "owner/repo", "v1.2.3", "notes", contents), "published")
        client.create_draft_release.assert_called_once_with("owner/repo", "v1.2.3", "notes")
        client.replace_managed_assets.assert_called_once()
        client.publish_release.assert_called_once_with("owner/repo", 7, "v1.2.3", True)

    def test_old_release_does_not_replace_latest(self):
        contents = assets()
        destination, client = self.destination([github_mirror.NotFound("404"), published_release("v1.2.3", contents)])
        client.highest_published_version.return_value = (2, 0, 0)
        self.assertEqual(github_mirror.mirror_release(destination, "owner/repo", "v1.2.3", "notes", contents), "published")
        client.publish_release.assert_called_once_with("owner/repo", 7, "v1.2.3", False)

    def test_legacy_metadata_only_release_is_accepted(self):
        contents = {name: value for name, value in assets().items() if name not in github_mirror.RUNNER_RELEASE_ASSETS}
        destination, client = self.destination([published_release("v1.2.3", contents)])
        self.assertEqual(github_mirror.mirror_release(destination, "owner/repo", "v1.2.3", "notes", contents), "skipped")
        client.publish_release.assert_called_once_with("owner/repo", 7, "v1.2.3", True)

    def test_rejects_incomplete_asset_set(self):
        destination, _ = self.destination([])
        partial = assets()
        del partial["deployment-baseline.json"]
        with self.assertRaisesRegex(github_mirror.MirrorError, "metadata and either all or none"):
            github_mirror.mirror_release(destination, "owner/repo", "v1.2.3", "notes", partial)

    def test_fails_closed_on_published_size_mismatch(self):
        contents = assets()
        broken = published_release("v1.2.3", contents)
        broken["assets"][0]["size"] += 1
        destination, _ = self.destination([broken])
        with self.assertRaisesRegex(github_mirror.MirrorError, "size mismatch"):
            github_mirror.mirror_release(destination, "owner/repo", "v1.2.3", "notes", contents)


class ClientContractTest(unittest.TestCase):
    def test_highest_published_version_uses_semver_not_release_order(self):
        client = github_mirror.Client.__new__(github_mirror.Client)
        client.json = mock.Mock(return_value=[
            {"tag_name": "v1.8.0", "draft": False, "prerelease": False},
            {"tag_name": "v2.0.0", "draft": True, "prerelease": False},
            {"tag_name": "v1.10.0", "draft": False, "prerelease": False},
        ])
        self.assertEqual(client.highest_published_version("owner/repo"), (1, 10, 0))

    def test_replace_managed_assets_deletes_then_uploads_to_upload_host(self):
        client = github_mirror.Client.__new__(github_mirror.Client)
        client.server, client.upload_server = "https://api.github.com", "https://uploads.github.com"
        contents = assets()
        draft = published_release("v1.2.3", contents, draft=True)
        with mock.patch.object(client, "_request", return_value=b"{}") as request:
            client.replace_managed_assets("owner/repo", draft, contents)
        deletes = [c for c in request.call_args_list if c.args[0] == "DELETE"]
        uploads = [c for c in request.call_args_list if c.args[0] == "POST"]
        self.assertEqual(len(deletes), len(contents))
        self.assertEqual(len(uploads), len(contents))
        for call in uploads:
            self.assertTrue(call.args[1].startswith("https://uploads.github.com/repos/owner/repo/releases/7/assets?name="))
            self.assertEqual(call.kwargs["content_type"], "application/octet-stream")

    def test_publish_marks_latest_and_forces_tag(self):
        client = github_mirror.Client.__new__(github_mirror.Client)
        client.server, client.upload_server = "https://api.github.com", "https://uploads.github.com"
        with mock.patch.object(client, "_request", return_value=b'{"id": 7}') as request:
            client.publish_release("owner/repo", 7, "v1.2.3", True)
        import json
        self.assertEqual(json.loads(request.call_args.kwargs["body"]),
                         {"tag_name": "v1.2.3", "draft": False, "prerelease": False, "make_latest": "true"})

    def test_create_draft_fails_closed_on_untagged_response(self):
        client = github_mirror.Client.__new__(github_mirror.Client)
        client.server, client.upload_server = "https://api.github.com", "https://uploads.github.com"
        with mock.patch.object(client, "_request", return_value=b'{"id": 7, "tag_name": "untagged-abc", "draft": true}'):
            with self.assertRaisesRegex(github_mirror.MirrorError, "did not associate tag v1.2.3"):
                client.create_draft_release("owner/repo", "v1.2.3", "notes")

    def test_not_found_is_typed(self):
        client = github_mirror.Client.__new__(github_mirror.Client)
        client.token = "secret"
        client.server, client.upload_server = "https://api.github.com", "https://uploads.github.com"
        error = github_mirror.urllib.error.HTTPError("https://api.github.com/x", 404, "not found", {}, None)
        with mock.patch.object(github_mirror.urllib.request, "urlopen", side_effect=error):
            with self.assertRaises(github_mirror.NotFound):
                client.release("owner/repo", "v1.2.3")


if __name__ == "__main__":
    unittest.main()
