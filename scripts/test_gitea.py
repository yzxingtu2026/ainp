import json
import sys
import unittest
import urllib.error
from unittest import mock

from scripts.deployment import gitea


class GiteaTest(unittest.TestCase):
    def test_credential_uses_server_scheme(self):
        result = mock.Mock(stdout="username=ci\npassword=secret\n")
        with mock.patch.object(gitea.subprocess, "run", return_value=result) as run:
            self.assertEqual(gitea._credential("http://gitea.example"), ("ci", "secret"))
        self.assertIn("protocol=http", run.call_args.kwargs["input"])

    def test_release_write_methods_use_gitea_endpoints(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "http://gitea.example", None
        release = {"id": 7, "draft": True}
        responses = [json.dumps(release).encode(), json.dumps(release).encode(), json.dumps({"id": 8}).encode(), json.dumps({"id": 7, "draft": False}).encode()]
        with mock.patch.object(client, "_request", side_effect=responses) as request:
            self.assertEqual(client.ensure_draft_release("owner/repo", "v1.2.3", "v1.2.3", "notes")["id"], 7)
            client.upload_release_asset("owner/repo", 7, "reference.json", b"{}")
            client.publish_release("owner/repo", 7)
        self.assertEqual(request.call_args_list[0].args[:2], ("GET", "/api/v1/repos/owner/repo/releases/tags/v1.2.3"))
        self.assertEqual(request.call_args_list[1].args[0], "PATCH")
        self.assertEqual(request.call_args_list[2].args[0], "POST")
        self.assertEqual(request.call_args_list[3].args[0], "PATCH")

    def test_attachment_uses_same_origin_download_url(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        with mock.patch.object(client, "_request", return_value=b"content") as request:
            self.assertEqual(client.asset({"browser_download_url": "https://gitea.example/attachments/1"}), b"content")
        request.assert_called_once_with("GET", "/attachments/1", accept="application/octet-stream")
        for url in ("https://evil.example/attachments/1", "http://gitea.example/attachments/1",
                    "https://user@gitea.example/attachments/1"):
            with self.subTest(url=url), self.assertRaisesRegex(gitea.DeployError, "untrusted"):
                client.asset({"browser_download_url": url})

    def test_annotated_and_lightweight_tags_resolve_to_commit(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        commit, tag_object = "a" * 40, "b" * 40
        with mock.patch.object(client, "json", return_value={"object": {"type": "commit", "sha": commit}}) as get:
            self.assertEqual(client.tag_commit("owner/repo", "v1.2.3"), commit)
            self.assertEqual(get.call_count, 1)
        payloads = [{"object": {"type": "tag", "sha": tag_object}},
                    {"object": {"type": "commit", "sha": commit}}]
        with mock.patch.object(client, "json", side_effect=payloads) as get:
            self.assertEqual(client.tag_commit("owner/repo", "v1.2.3"), commit)
            self.assertIn(f"/git/tags/{tag_object}", get.call_args_list[1].args[0])

    def test_only_404_creates_release(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        for error in (gitea.DeployError("unauthorized"), gitea.GiteaNotFound("missing")):
            responses = [error, json.dumps({"id": 7, "draft": True}).encode(),
                         json.dumps({"id": 7, "draft": True, "assets": []}).encode()]
            with self.subTest(error=type(error).__name__), mock.patch.object(client, "_request", side_effect=responses) as request:
                if isinstance(error, gitea.GiteaNotFound):
                    self.assertEqual(client.ensure_draft_release("owner/repo", "v1.2.3", "title", "notes")["id"], 7)
                    self.assertEqual(request.call_args_list[1].args[0], "POST")
                else:
                    with self.assertRaisesRegex(gitea.DeployError, "unauthorized"):
                        client.ensure_draft_release("owner/repo", "v1.2.3", "title", "notes")
                    self.assertEqual(request.call_count, 1)

    def test_partial_upload_rerun_replaces_all_managed_assets(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        release = {"id": 7, "tag_name": "v1.2.3", "draft": True,
                   "assets": [{"id": 1, "name": "reference.json"}, {"id": 2, "name": "reference.json"},
                              {"id": 3, "name": "unmanaged.txt"}]}
        assets = {"reference.json": b"ref", "release.json": b"release", "SHA256SUMS": b"sums"}
        refreshed = {**release, "assets": [{"id": i + 10, "name": name} for i, name in enumerate(assets)]}
        with mock.patch.object(client, "_request", return_value=b"" ) as request, \
                mock.patch.object(client, "upload_release_asset") as upload, \
                mock.patch.object(client, "release", return_value=refreshed):
            client.replace_managed_assets("owner/repo", release, assets)
        deleted = [call.args[1] for call in request.call_args_list]
        self.assertEqual(deleted, ["/api/v1/repos/owner/repo/releases/7/assets/1",
                                   "/api/v1/repos/owner/repo/releases/7/assets/2"])
        self.assertEqual([call.args[2] for call in upload.call_args_list], list(assets))

    def test_http_errors_distinguish_not_found(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        for code, error_type in ((404, gitea.GiteaNotFound), (401, gitea.DeployError), (500, gitea.DeployError)):
            error = urllib.error.HTTPError("url", code, "error", {}, None)
            with self.subTest(code=code), mock.patch.object(gitea.urllib.request, "urlopen", side_effect=error), self.assertRaises(error_type):
                client._request("GET", "/api/v1/version")


if __name__ == "__main__":
    unittest.main()
