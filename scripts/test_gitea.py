import json
import http.server
import sys
import threading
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

    def test_successful_checks_reads_gitea_status_field(self):
        client = gitea.Client.__new__(gitea.Client)
        required = {"CI / backend (pull_request)", "CI / frontend (pull_request)"}
        pending = {"statuses": [
            {"context": "CI / backend (pull_request)", "status": "success"},
            {"context": "CI / frontend (pull_request)", "status": "pending"},
            {"context": "unrelated", "status": "success"},
        ]}
        with mock.patch.object(client, "json", return_value=pending):
            self.assertEqual(client.successful_checks("owner/repo", "abc", required), {"CI / backend (pull_request)"})
        green = {"statuses": [
            {"context": "CI / backend (pull_request)", "status": "success"},
            {"context": "CI / frontend (pull_request)", "status": "success"},
        ]}
        with mock.patch.object(client, "json", return_value=green):
            self.assertEqual(client.successful_checks("owner/repo", "abc", required), required)

    def test_release_write_methods_use_gitea_endpoints(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "http://gitea.example", None
        prerelease = {"id": 7, "tag_name": "v1.2.3", "draft": True, "prerelease": True}
        release = {**prerelease, "prerelease": False}
        responses = [json.dumps(prerelease).encode(), json.dumps(release).encode(), json.dumps({"id": 8}).encode(), json.dumps({"id": 7, "draft": False}).encode()]
        with mock.patch.object(client, "_request", side_effect=responses) as request:
            self.assertEqual(client.ensure_draft_release("owner/repo", "v1.2.3", "v1.2.3", "notes")["id"], 7)
            client.upload_release_asset("owner/repo", 7, "reference.json", b"{}")
            client.publish_release("owner/repo", 7)
        self.assertEqual(request.call_args_list[0].args[:2], ("GET", "/api/v1/repos/owner/repo/releases/tags/v1.2.3"))
        self.assertEqual(request.call_args_list[1].args[0], "PATCH")
        self.assertEqual(request.call_args_list[2].args[0], "POST")
        self.assertEqual(request.call_args_list[3].args[0], "PATCH")
        self.assertFalse(json.loads(request.call_args_list[1].kwargs["body"])["prerelease"])
        self.assertFalse(json.loads(request.call_args_list[3].kwargs["body"])["prerelease"])

    def test_attachment_uses_same_origin_download_url(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        with mock.patch.object(client, "_request", return_value=b"content") as request:
            self.assertEqual(client.asset({"browser_download_url": "https://gitea.example/attachments/1"}), b"content")
        request.assert_called_once_with("GET", "/attachments/1", accept="application/octet-stream",
                                        limit=gitea.MAX_ASSET_RESPONSE, timeout=300)
        for url in ("https://evil.example/attachments/1", "http://gitea.example/attachments/1",
                    "https://user@gitea.example/attachments/1"):
            with self.subTest(url=url), self.assertRaisesRegex(gitea.DeployError, "untrusted"):
                client.asset({"browser_download_url": url})

    def test_server_must_be_an_origin_without_a_path(self):
        with mock.patch.object(gitea, "_credential", return_value=None):
            self.assertEqual(gitea.Client("https://gitea.example/").server, "https://gitea.example")
            for server in ("https://gitea.example/gitea", "https://gitea.example/gitea/"):
                with self.subTest(server=server), self.assertRaisesRegex(gitea.DeployError, "without a path"):
                    gitea.Client(server)

    def test_cross_origin_redirect_never_forwards_authorization(self):
        received = []

        class Target(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                received.append(self.headers.get("Authorization"))
                self.send_response(200)
                self.end_headers()
                self.wfile.write(b"leaked")

            def log_message(self, *_args):
                pass

        target = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Target)

        class Redirect(http.server.BaseHTTPRequestHandler):
            status = 302

            def do_GET(self):
                self.send_response(self.status)
                self.send_header("Location", f"http://127.0.0.1:{target.server_port}/asset")
                self.end_headers()

            def log_message(self, *_args):
                pass

        origin = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Redirect)
        threads = [threading.Thread(target=server.serve_forever, daemon=True) for server in (target, origin)]
        for thread in threads:
            thread.start()
        try:
            client = gitea.Client.__new__(gitea.Client)
            client.server, client.auth = f"http://127.0.0.1:{origin.server_port}", ("ci", "secret")
            for status in (301, 302, 303, 307, 308):
                with self.subTest(status=status):
                    Redirect.status = status
                    with self.assertRaisesRegex(gitea.DeployError, "cross-origin"):
                        client.asset({"browser_download_url": client.server + "/asset"})
            self.assertEqual(received, [])
        finally:
            origin.shutdown()
            target.shutdown()
            origin.server_close()
            target.server_close()

    def test_same_origin_redirects_are_followed(self):
        class Redirect(http.server.BaseHTTPRequestHandler):
            status = 302

            def do_GET(self):
                if self.path == "/target":
                    self.send_response(200)
                    self.end_headers()
                    self.wfile.write(b"content")
                    return
                self.send_response(self.status)
                self.send_header("Location", "/target")
                self.end_headers()

            def log_message(self, *_args):
                pass

        origin = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Redirect)
        thread = threading.Thread(target=origin.serve_forever, daemon=True)
        thread.start()
        try:
            client = gitea.Client.__new__(gitea.Client)
            client.server, client.auth = f"http://127.0.0.1:{origin.server_port}", ("ci", "secret")
            for status in (301, 302, 303, 307, 308):
                with self.subTest(status=status):
                    Redirect.status = status
                    self.assertEqual(client.asset({"browser_download_url": client.server + "/asset"}), b"content")
        finally:
            origin.shutdown()
            origin.server_close()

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
            stable = {"id": 7, "tag_name": "v1.2.3", "draft": True, "prerelease": False, "assets": []}
            responses = [error, json.dumps(stable).encode(), json.dumps(stable).encode()]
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
        release = {"id": 7, "tag_name": "v1.2.3", "draft": True, "prerelease": False, "assets": []}
        assets = {"reference.json": b"ref", "release.json": b"release", "SHA256SUMS": b"sums"}
        state = {**release, "assets": []}
        next_id = iter(range(1, 20))

        def upload(_repository, _release_id, name, content):
            state["assets"].append({"id": next(next_id), "name": name, "size": len(content)})
            if name == "release.json" and first_run[0]:
                raise gitea.DeployError("injected upload failure")
            return state["assets"][-1]

        def request(method, path, **_kwargs):
            if method == "DELETE":
                asset_id = int(path.rsplit("/", 1)[-1])
                state["assets"] = [item for item in state["assets"] if item["id"] != asset_id]
            return b""

        first_run = [True]
        with mock.patch.object(client, "upload_release_asset", side_effect=upload), \
                mock.patch.object(client, "_request", side_effect=request), \
                mock.patch.object(client, "release", side_effect=lambda *_args: {**state, "assets": list(state["assets"])}):
            with self.assertRaisesRegex(gitea.DeployError, "injected"):
                client.replace_managed_assets("owner/repo", client.release("owner/repo", "v1.2.3"), assets)
            self.assertEqual([item["name"] for item in state["assets"]], ["reference.json", "release.json"])
            first_run[0] = False
            client.replace_managed_assets("owner/repo", client.release("owner/repo", "v1.2.3"), assets)
        self.assertEqual([item["name"] for item in state["assets"]], list(assets))

    def test_published_release_validation_is_fail_closed(self):
        client = gitea.Client.__new__(gitea.Client)
        expected = {"reference.json", "release.json", "SHA256SUMS"}
        release = {"id": 7, "tag_name": "v1.2.3", "draft": False, "prerelease": False,
                   "published_at": "2026-12-02T00:00:00Z",
                   "assets": [{"id": index, "name": name, "size": index}
                              for index, name in enumerate(sorted(expected), 1)]}
        client.validate_published_release(release, "v1.2.3", expected)
        broken = [
            {**release, "prerelease": True},
            {**release, "published_at": None},
            {**release, "assets": release["assets"][:-1]},
            {**release, "assets": release["assets"] + [dict(release["assets"][0])]},
            {**release, "assets": [{**asset, "size": 0} for asset in release["assets"]]},
        ]
        for value in broken:
            with self.subTest(value=value), self.assertRaisesRegex(gitea.DeployError, "repair or delete"):
                client.validate_published_release(value, "v1.2.3", expected)

    def test_http_errors_distinguish_not_found(self):
        client = gitea.Client.__new__(gitea.Client)
        client.server, client.auth = "https://gitea.example", None
        for code, error_type in ((404, gitea.GiteaNotFound), (401, gitea.DeployError), (500, gitea.DeployError)):
            error = urllib.error.HTTPError("url", code, "error", {}, None)
            opener = mock.Mock()
            opener.open.side_effect = error
            with self.subTest(code=code), mock.patch.object(gitea.urllib.request, "build_opener", return_value=opener), self.assertRaises(error_type):
                client._request("GET", "/api/v1/version")


if __name__ == "__main__":
    unittest.main()
