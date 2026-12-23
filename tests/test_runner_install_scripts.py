"""Safety regressions for the one-click installer and rootfs builder."""
import os
import hashlib
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]


class InstallScriptTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.installer = self.root / "install-sandbox-runner.sh"
        shutil.copy2(ROOT / "scripts/deployment/install-sandbox-runner.sh", self.installer)
        binary = self.root / "ainp-sandbox-runner"
        binary.write_text("#!/bin/sh\nexit 0\n")
        binary.chmod(0o755)
        self.rootfs = self.root / "rootfs"
        (self.rootfs / "bin").mkdir(parents=True)
        for name in ("sh", "python3", "pip", "node", "npm", "pnpm", "git", "curl"):
            entry = self.rootfs / "bin" / name
            entry.write_text("#!/bin/sh\n")
            entry.chmod(0o755)
        builder = (ROOT / "scripts/deployment/build-sandbox-rootfs.sh").read_text()
        # Execute the release builder's actual helper installation without mirror downloads.
        install = builder[builder.index("install_ainp_io() {"):builder.index("# pip 入口")]
        subprocess.run(["sh", "-ec", install], env={**os.environ, "target": str(self.rootfs)}, check=True)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("AINP_SANDBOX_")}
        self.env.update(AINP_SANDBOX_BIN_DIR=str(self.root / "bin"),
                        AINP_SANDBOX_STATE_DIR=str(self.root / "state"),
                        AINP_SANDBOX_ROOTFS_DIR=str(self.rootfs),
                        AINP_SANDBOX_RUNNER_TOKEN="sr_" + "A" * 43)

    def run_installer(self, *args):
        return subprocess.run(["sh", str(self.installer), *args], env=self.env,
                              capture_output=True, text=True, timeout=10)

    def test_rejects_lookalike_loopback_hosts(self):
        for host in ("http://localhost.evil", "http://127.0.0.1.attacker.example", "http://localhost:80@evil.example"):
            with self.subTest(host=host):
                self.env["AINP_SANDBOX_API_BASE"] = host
                self.assertIn("平台地址须为 HTTPS", self.run_installer().stderr)
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        self.env.pop("AINP_SANDBOX_ROOTFS_DIR")
        self.env["AINP_SANDBOX_ROOTFS_URL"] = "http://localhost.evil/rootfs.tar.gz"
        self.env["AINP_SANDBOX_ROOTFS_SHA256"] = "a" * 64
        self.assertIn("rootfs 地址须为 HTTPS", self.run_installer().stderr)

    def test_rejects_invalid_explicit_digest_before_install(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        result = self.run_installer("--bin-sha256", "short")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("二进制 SHA256 须为", result.stderr)
        self.assertFalse((self.root / "bin").exists())

    def test_explicit_download_overrides_adjacent_binary(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        downloaded = self.root / "remote-binary"
        downloaded.write_bytes(b"remote runner")
        fake_bin = self.root / "fake-bin"
        fake_bin.mkdir()
        curl = fake_bin / "curl"
        curl.write_text('#!/bin/sh\nwhile [ "$#" -gt 0 ]; do\n  if [ "$1" = -o ]; then shift; cp "$FAKE_BIN" "$1"; exit; fi\n  shift\ndone\nexit 1\n')
        curl.chmod(0o755)
        self.env["PATH"] = str(fake_bin) + os.pathsep + self.env["PATH"]
        self.env["FAKE_BIN"] = str(downloaded)
        digest = hashlib.sha256(downloaded.read_bytes()).hexdigest()
        result = self.run_installer("--bin-url", "https://example.com/runner", "--bin-sha256", digest)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.root / "bin/ainp-sandbox-runner").read_bytes(), downloaded.read_bytes())

    def test_rejects_invalid_env_token(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        self.env["AINP_SANDBOX_RUNNER_TOKEN"] = "sr_short"
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("46 字符", result.stderr)

    def test_options_require_values(self):
        for option in ("--bin-url", "--bin-sha256"):
            with self.subTest(option=option):
                result = self.run_installer(option)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("缺少值", result.stderr)
                self.assertFalse((self.root / "bin").exists())

    def test_explicit_rootfs_dir_overrides_saved_url(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        state = self.root / "state"
        state.mkdir()
        (state / "node.env").write_text("AINP_SANDBOX_ROOTFS_URL=https://example.com/old.tar.gz\n")
        result = self.run_installer()
        self.assertEqual(result.returncode, 0, result.stderr)
        config = (state / "node.env").read_text()
        self.assertIn(f"AINP_SANDBOX_ROOTFS_DIR={self.rootfs}", config)
        self.assertIn("AINP_SANDBOX_ROOTFS_URL=\n", config)

    def test_script_io(self):
        modules = str(self.rootfs / "lib/ainp")
        commands = [
            ["python3", "-c", "from ainp_io import arguments, input, emit; assert input is arguments; emit(arguments)"],
            ["node", "-e", "const {arguments: args, input, emit} = require('ainp_io'); if(input !== args) throw Error(); emit(args)"],
        ]
        payload = '{"name":"示例","list":[true,null,12],"nested":{"a":4}}'
        for cmd in commands:
            for value in (payload, "bad-private-value", "null", "[]", ""):
                with self.subTest(runtime=cmd[0], valid=value == payload):
                    env = {**self.env, "NODE_PATH": modules, "PYTHONPATH": modules, "AINP_INPUT_JSON": value}
                    result = subprocess.run(cmd, env=env, capture_output=True, text=True, cwd=self.root, timeout=10)
                    if value == payload:
                        self.assertEqual(result.returncode, 0, result.stderr)
                        self.assertEqual(result.stdout, payload + "\n")
                    else:
                        self.assertNotEqual(result.returncode, 0)
                        self.assertIn("AINP_INPUT_JSON", result.stderr)
                        self.assertNotIn("bad-private-value", result.stderr)
                        self.assertEqual(result.stdout, "")

    def test_missing_helper_fails_before_persisting_rootfs(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        (self.rootfs / "lib/ainp/ainp_io.js").unlink()
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("ainp_io.js", result.stderr)
        self.assertFalse((self.root / "state/node.env").exists())

    def test_invalid_explicit_rootfs_dir_fails(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        (self.rootfs / "bin/npm").unlink()
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("bin/npm", result.stderr)
        self.assertFalse((self.root / "state/node.env").exists())

    def test_accepts_ipv6_loopback_and_rejects_userinfo(self):
        for base, succeeds in (("http://[::1]", True), ("http://localhost", False),
                               ("https://user:pass@example.com", False)):
            with self.subTest(base=base):
                self.env["AINP_SANDBOX_API_BASE"] = base
                result = self.run_installer()
                self.assertEqual(result.returncode == 0, succeeds, result.stderr)

    def test_piped_installer_does_not_run_cwd_builder(self):
        self.env["AINP_SANDBOX_API_BASE"] = "https://example.com"
        self.env.pop("AINP_SANDBOX_ROOTFS_DIR")
        marker = self.root / "executed"
        (self.root / "build-sandbox-rootfs.sh").write_text(f"#!/bin/sh\ntouch '{marker}'\n")
        fake_bin = self.root / "fake-bin"
        fake_bin.mkdir()
        curl = fake_bin / "curl"
        curl.write_text('#!/bin/sh\nwhile [ "$#" -gt 0 ]; do\n'
                        '  if [ "$1" = -o ]; then shift; cp "$FAKE_BIN" "$1"; exit; fi\n'
                        '  shift\ndone\nexit 1\n')
        curl.chmod(0o755)
        self.env["PATH"] = str(fake_bin) + os.pathsep + self.env["PATH"]
        self.env["FAKE_BIN"] = str(self.root / "ainp-sandbox-runner")
        digest = hashlib.sha256((self.root / "ainp-sandbox-runner").read_bytes()).hexdigest()
        result = subprocess.run(["sh", "-s", "--", "--bin-url", "https://example.com/runner",
                                 "--bin-sha256", digest], input=self.installer.read_text(),
                                cwd=self.root, env=self.env, capture_output=True, text=True, timeout=10)
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(marker.exists())

    def test_builder_rejects_system_and_nonempty_targets(self):
        builder = ROOT / "scripts/deployment/build-sandbox-rootfs.sh"
        for target in (Path("/"), self.root):
            result = subprocess.run(["sh", str(builder), str(target)], capture_output=True,
                                    text=True, timeout=10)
            self.assertNotEqual(result.returncode, 0)
            if target == self.root:
                self.assertIn("target", result.stderr)
            else:
                self.assertIn("系统目录", result.stderr)

    def test_builder_scopes_target_node_path_to_pnpm_install(self):
        builder = (ROOT / "scripts/deployment/build-sandbox-rootfs.sh").read_text()
        self.assertRegex(
            builder,
            r'PATH="\$target/bin:\$PATH"\s*\\\s*\n\s*npm_config_registry="\$registry"\s*\\\s*\n'
            r'\s*"\$target/bin/node" "\$target/lib/node_modules/npm/bin/npm-cli.js"\s*\\\s*\n'
            r'\s*install -g pnpm --prefix "\$target"',
        )


if __name__ == "__main__":
    unittest.main()
