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
        (self.rootfs / "bin/sh").write_text("#!/bin/sh\n")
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


if __name__ == "__main__":
    unittest.main()
