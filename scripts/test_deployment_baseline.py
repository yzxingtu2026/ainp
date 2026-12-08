"""Real filesystem upgrades and fail-closed metadata/ownership/recovery contracts."""
import copy
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).parent / "deployment"))
import baseline as b
from common import DeployError

ROOT = Path(__file__).resolve().parents[1]


class MuPDFDownloadTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.log = self.root / "curl.log"
        self.prefix = self.root / "prefix"
        self._command("curl", r'''#!/bin/sh
url=""
output=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        -o) output="$2"; shift 2 ;;
        http*) url="$1"; shift ;;
        *) shift ;;
    esac
done
printf '%s\n' "$url" >>"$CURL_LOG"
case "$url" in
    *primary.invalid*) [ "${FAIL_PRIMARY:-0}" = 1 ] && exit 22 ;;
    *fallback.invalid*) [ "${FAIL_FALLBACK:-0}" = 1 ] && exit 22 ;;
esac
printf archive >"$output"
''')
        self._command("sha256sum", '''#!/bin/sh
printf '%s  %s\n' "${TEST_SHA256}" "$1"
''')
        self._command("tar", '''#!/bin/sh
while [ "$#" -gt 0 ]; do
    if [ "$1" = -C ]; then mkdir -p "$2/mupdf-${MUPDF_VERSION}-source"; exit 0; fi
    shift
done
exit 2
''')
        self._command("make", '''#!/bin/sh
prefix=""
install=0
for arg in "$@"; do
    case "$arg" in prefix=*) prefix="${arg#prefix=}" ;; install) install=1 ;; esac
done
if [ "$install" = 1 ]; then
    mkdir -p "$prefix/include/mupdf/fitz" "$prefix/lib"
    printf '#define FZ_VERSION "%s"\n' "$MUPDF_VERSION" >"$prefix/include/mupdf/fitz/version.h"
    : >"$prefix/lib/libmupdf.a"
    : >"$prefix/lib/libmupdf-third.a"
fi
''')

    def _command(self, name, body):
        path = self.bin / name
        path.write_text(body)
        path.chmod(0o755)

    def run_script(self, **values):
        env = os.environ.copy()
        env.update({
            "PATH": str(self.bin) + os.pathsep + env["PATH"],
            "TMPDIR": str(self.root),
            "CURL_LOG": str(self.log),
            "TEST_SHA256": "test-digest",
            "MUPDF_SHA256": "test-digest",
            "MUPDF_VERSION": "1.28.2",
            "MUPDF_URL": "https://primary.invalid/mupdf.tar.gz",
            "MUPDF_FALLBACK_URL": "https://fallback.invalid/mupdf.tar.gz",
        })
        env.update(values)
        return subprocess.run(
            ["sh", str(ROOT / "docker/build-mupdf-cjk.sh"), str(self.prefix)],
            env=env, text=True, capture_output=True,
        )

    def urls(self):
        return self.log.read_text().splitlines() if self.log.exists() else []

    def test_primary_source_success_does_not_use_fallback(self):
        result = self.run_script()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.urls(), ["https://primary.invalid/mupdf.tar.gz"])

    def test_primary_failure_uses_fallback(self):
        result = self.run_script(FAIL_PRIMARY="1")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.urls(), [
            "https://primary.invalid/mupdf.tar.gz",
            "https://fallback.invalid/mupdf.tar.gz",
        ])
        self.assertIn("trying fallback source", result.stderr)

    def test_both_sources_failure_is_clear_and_nonzero(self):
        result = self.run_script(FAIL_PRIMARY="1", FAIL_FALLBACK="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("failed from both primary and fallback", result.stderr)

    def test_empty_fallback_disables_retry(self):
        result = self.run_script(FAIL_PRIMARY="1", MUPDF_FALLBACK_URL="")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.urls(), ["https://primary.invalid/mupdf.tar.gz"])
        self.assertIn("fallback is disabled", result.stderr)

    def test_checksum_failure_does_not_bypass_integrity_with_fallback(self):
        result = self.run_script(TEST_SHA256="wrong-digest")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.urls(), ["https://primary.invalid/mupdf.tar.gz"])
        self.assertIn("checksum mismatch", result.stderr)


class BaselineTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name) / "downstream"
        self.root.mkdir()
        self.source = ROOT
        self.manifest = b.manifest_for(ROOT, "v1.0.0", "a" * 40)

    def install(self):
        b.apply(self.root, self.source, self.manifest)

    def snapshot(self):
        return {p.relative_to(self.root).as_posix(): (p.read_bytes(), p.stat().st_mode) for p in self.root.rglob("*") if p.is_file()}

    def test_complete_closure_and_missing_dependencies(self):
        for dependency in ("scripts/deployment/cloud.py", "docker/build-mupdf-cjk.sh", "scripts/test_deployment.py", ".github/workflows/native-build.yml", "deploy/baseline/examples/build-web-apps.json", "deploy/baseline/examples/private-aguo-websocket.json", ".agents/rules/binary-deployment.md", ".agents/rules/release-versioning.md"):
            manifest = copy.deepcopy(self.manifest)
            del manifest["files"][dependency]
            with self.subTest(dependency=dependency):
                if dependency in b.REQUIRED:
                    with self.assertRaises(DeployError):
                        b.validate_manifest(manifest)
                else:
                    self.assertNotEqual(manifest, b.manifest_for(ROOT, "v1.0.0", "a" * 40))

    def test_plan_readonly_repeat_apply_and_project_preservation(self):
        for name in ("deploy/linux/project.json", "deploy/linux/build.json", ".deploy-state/app.json", "backend/composition.go", "deploy/linux/production.local.json"):
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text("private content\n")
        shutil.copy2(ROOT / "deploy/baseline/examples/project.json", self.root / "deploy/linux/project.json")
        private = self.snapshot()
        self.assertTrue(b.plan(self.root, self.manifest))
        self.assertEqual(self.snapshot(), private)
        self.install()
        for name, state in private.items():
            self.assertEqual(self.snapshot()[name], state)
        installed = self.snapshot()
        self.assertEqual(b.plan(self.root, self.manifest), [])
        self.assertEqual(self.snapshot(), installed)
        self.install()
        self.assertEqual(self.snapshot(), installed)

    def test_two_versions_add_modify_delete_and_keep_private_files(self):
        with tempfile.TemporaryDirectory() as temp:
            source = Path(temp)
            shutil.copytree(ROOT / "scripts", source / "scripts", ignore=shutil.ignore_patterns("__pycache__"))
            for entry in self.manifest["files"].values():
                dest = source / entry["source"]
                dest.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(ROOT / entry["source"], dest)
            old_path = source / "scripts/deployment/old_helper.py"
            old_path.write_text("old = 1\n")
            old = b.manifest_for(source, "v1.0.0", "a" * 40)
            b.apply(self.root, source, old)
            (source / "scripts/deployment/cloud.py").write_text("changed = True\n")
            old_path.unlink()
            (source / "scripts/deployment/new_helper.py").write_text("new = 1\n")
            new = b.manifest_for(source, "v1.1.0", "b" * 40)
            actions = b.plan(self.root, new)
            self.assertEqual({a["action"] for a in actions}, {"add", "update", "delete"})
            b.apply(self.root, source, new)
            self.assertFalse((self.root / "scripts/deployment/old_helper.py").exists())
            self.assertEqual((self.root / "scripts/deployment/cloud.py").read_text(), "changed = True\n")
            self.assertEqual(b.plan(self.root, new), [])

    def test_retired_managed_workflow_allows_missing_or_plans_delete(self):
        workflow = ".github/workflows/deployment-baseline.yml"
        source = Path(self.temp.name) / "source"
        for entry in self.manifest["files"].values():
            path = source / entry["source"]
            path.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(ROOT / entry["source"], path)
        path = source / workflow
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text("name: retired deployment baseline\n")
        old = copy.deepcopy(self.manifest)
        old.update(version="v0.6.1", commit="9" * 40)
        old["files"][workflow] = {"source": workflow, "owner": "integration", "sha256": b.sha256(path), "mode": "0644"}
        b.apply(self.root, source, old)
        new = copy.deepcopy(self.manifest)
        new.update(version="v1.1.0", commit="b" * 40)
        actions = b.plan(self.root, new)
        self.assertIn(("delete", workflow), {(action["action"], action["path"]) for action in actions})
        (self.root / workflow).unlink()
        self.assertNotIn(workflow, {action["path"] for action in b.plan(self.root, new)})
        b.apply(self.root, self.source, new)
        self.assertNotIn(workflow, b.read_lock(self.root)["manifest"]["files"])

    def test_unmanaged_files_need_explicit_identical_adoption(self):
        path = self.root / "scripts/deployment/cloud.py"
        path.parent.mkdir(parents=True)
        shutil.copy2(ROOT / "scripts/deployment/cloud.py", path)
        with self.assertRaisesRegex(DeployError, "unmanaged collision"):
            b.plan(self.root, self.manifest)
        self.assertTrue(b.plan(self.root, self.manifest, ["scripts/deployment/cloud.py"]))
        path.write_text("local content")
        with self.assertRaisesRegex(DeployError, "unmanaged collision"):
            b.plan(self.root, self.manifest, ["scripts/deployment/cloud.py"])

    def test_local_bytes_modes_missing_files_block_all_writes(self):
        self.install()
        path = self.root / "scripts/deployment/cloud.py"
        original = path.read_bytes()
        for mutation in (lambda: path.write_bytes(original + b"\n"), lambda: path.chmod(0o755), lambda: path.unlink()):
            path.write_bytes(original)
            path.chmod(0o644)
            mutation()
            before = self.snapshot()
            with self.assertRaisesRegex(DeployError, "local drift"):
                b.apply(self.root, self.source, self.manifest)
            self.assertEqual(self.snapshot(), before)

    def test_unsafe_and_symlink_paths_and_project_takeover(self):
        for name in ("../escape", "/tmp/escape", "scripts//bad", "scripts/deployment/../../bad", ".deploy-state/ledger.json", "scripts/deployment/.env", "deploy/baseline/examples/prod.local.json", "scripts/deployment/credentials/token.py"):
            manifest = copy.deepcopy(self.manifest)
            manifest["files"][name] = next(iter(manifest["files"].values())).copy()
            with self.subTest(name=name), self.assertRaises((DeployError, ValueError)):
                b.plan(self.root, manifest)
        (self.root / "scripts").symlink_to(ROOT / "scripts", target_is_directory=True)
        with self.assertRaisesRegex(DeployError, "symlink"):
            b.plan(self.root, self.manifest)
        manifest = copy.deepcopy(self.manifest)
        manifest["files"]["deploy/linux/project.json"]["owner"] = "upstream"
        with self.assertRaisesRegex(DeployError, "configuration cannot"):
            b.validate_manifest(manifest)

    def test_failure_leaves_recoverable_journal_and_never_success_lock(self):
        original = b.write_bytes
        count = 0
        def fail(path, data, mode):
            nonlocal count
            count += 1
            if count == 3:
                raise OSError("simulated disk failure")
            original(path, data, mode)
        with mock.patch.object(b, "write_bytes", side_effect=fail), self.assertRaises(OSError):
            self.install()
        self.assertFalse((self.root / b.LOCK).exists())
        self.assertTrue((self.root / b.TRANSACTION).exists())
        with self.assertRaisesRegex(DeployError, "recover"):
            b.plan(self.root, self.manifest)
        b.recover(self.root)
        self.assertFalse((self.root / b.TRANSACTION).exists())
        self.assertFalse((self.root / b.LOCK).exists())
        self.assertFalse(any(p.is_file() for p in (self.root / "scripts").rglob("*")))
        self.install()

    def test_symlink_journal_temp_cannot_overwrite_private_file(self):
        private = self.root / "secret.txt"
        private.write_text("private")
        (self.root / (b.TRANSACTION + ".tmp")).symlink_to(private)
        with self.assertRaisesRegex(DeployError, "symlink"):
            self.install()
        self.assertEqual(private.read_text(), "private")
        self.assertFalse((self.root / b.LOCK).exists())

    def test_failed_upgrade_recovery_preserves_old_lock(self):
        self.install()
        old_lock = (self.root / b.LOCK).read_bytes()
        new = copy.deepcopy(self.manifest)
        new.update(version="v1.1.0", commit="b" * 40)
        original = b.write_bytes
        def fail_lock(path, content, mode):
            if path == self.root / b.LOCK:
                raise OSError("lock write failed")
            original(path, content, mode)
        with mock.patch.object(b, "write_bytes", side_effect=fail_lock), self.assertRaises(OSError):
            b.apply(self.root, self.source, new)
        self.assertEqual((self.root / b.LOCK).read_bytes(), old_lock)
        b.recover(self.root)
        self.assertEqual((self.root / b.LOCK).read_bytes(), old_lock)

    def test_upgrade_from_lock_predating_newly_required_file(self):
        # Regression: a downstream locked at a prior version whose manifest predates a file that a
        # later tool version added to REQUIRED must still upgrade through plan/apply. read_lock used
        # to re-validate the historical lock against the grown REQUIRED set and abort with
        # "missing deployment dependencies", which made the sanctioned upgrade path impossible.
        self.install()
        newcomer = "scripts/deployment/fetch_runtime_assets.py"
        self.assertIn(newcomer, b.REQUIRED)
        old_manifest = copy.deepcopy(self.manifest)
        old_manifest["version"] = "v0.9.0"
        del old_manifest["files"][newcomer]
        old_lock = {"schema": 1, "manifest": old_manifest, "manifest_sha256": b.manifest_hash(old_manifest)}
        (self.root / b.LOCK).write_text(json.dumps(old_lock, sort_keys=True, indent=2) + "\n")
        (self.root / newcomer).unlink()  # the prior version never shipped this file
        # The historical lock is accepted structurally without enforcing the current REQUIRED closure.
        self.assertEqual(b.read_lock(self.root)["manifest"]["version"], "v0.9.0")
        actions = b.plan(self.root, self.manifest)
        added = [a for a in actions if a["path"] == newcomer]
        self.assertEqual([a["action"] for a in added], ["add"])
        b.apply(self.root, self.source, self.manifest)
        self.assertTrue((self.root / newcomer).is_file())
        self.assertEqual(b.plan(self.root, self.manifest), [])

    def test_upgrade_from_lock_with_retired_managed_paths(self):
        # Regression (aguo #946): v0.6.2-era locks list release-notes prompt files
        # retired by the commit-record migration; read_lock must accept them as
        # the before state and plan/apply must migrate them out.
        self.install()
        retired = ".github/prompts/release-notes.schema.json"
        self.assertIn(retired, b.RETIRED_MANAGED_TARGETS)
        old_manifest = copy.deepcopy(self.manifest)
        old_manifest["version"] = "v0.9.0"
        content = b"retired release notes schema\n"
        target = self.root / retired
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(content)
        old_manifest["files"][retired] = {
            "source": retired, "owner": "upstream",
            "sha256": hashlib.sha256(content).hexdigest(), "mode": "0644",
        }
        old_lock = {"schema": 1, "manifest": old_manifest, "manifest_sha256": b.manifest_hash(old_manifest)}
        (self.root / b.LOCK).write_text(json.dumps(old_lock, sort_keys=True, indent=2) + "\n")
        self.assertEqual(b.read_lock(self.root)["manifest"]["version"], "v0.9.0")
        actions = b.plan(self.root, self.manifest)
        self.assertEqual([a["action"] for a in actions if a["path"] == retired], ["delete"])
        b.apply(self.root, self.source, self.manifest)
        self.assertFalse(target.exists())
        self.assertEqual(b.plan(self.root, self.manifest), [])
        with self.assertRaisesRegex(Exception, "forbidden target"):
            b.validate_manifest(old_manifest)

    def legacy_agent_install(self):
        self.install()
        old = copy.deepcopy(self.manifest)
        old.update(version="v0.5.4", commit="0" * 40)
        for name in ("binary-deployment.md", "release-versioning.md"):
            current = f".agents/rules/{name}"
            legacy = f".agent/rules/{name}"
            entry = old["files"].pop(current)
            entry["source"] = legacy
            old["files"][legacy] = entry
            target = self.root / legacy
            target.parent.mkdir(parents=True, exist_ok=True)
            (self.root / current).replace(target)
        lock = {"schema": 1, "manifest": old, "manifest_sha256": b.manifest_hash(old)}
        (self.root / b.LOCK).write_text(json.dumps(lock, sort_keys=True, indent=2) + "\n")
        return old

    def test_upgrade_legacy_agent_rules_to_agents_plan_apply_and_verify(self):
        self.legacy_agent_install()
        actions = {(action["action"], action["path"]) for action in b.plan(self.root, self.manifest)}
        for name in ("binary-deployment.md", "release-versioning.md"):
            self.assertIn(("delete", f".agent/rules/{name}"), actions)
            self.assertIn(("add", f".agents/rules/{name}"), actions)
        b.apply(self.root, self.source, self.manifest)
        self.assertFalse((self.root / ".agent/rules/binary-deployment.md").exists())
        self.assertFalse((self.root / ".agent/rules/release-versioning.md").exists())
        self.assertNotIn(".agent/rules/binary-deployment.md", b.read_lock(self.root)["manifest"]["files"])
        self.configure_downstream()
        with mock.patch.object(b.subprocess, "check_output", return_value="https://github.com/example/application.git"), mock.patch.dict(b.os.environ, {}, clear=True):
            b.verify(self.root)

    def test_failed_legacy_agent_upgrade_recovers_rules_and_lock(self):
        old = self.legacy_agent_install()
        original = b.write_bytes
        def fail_new_rule(path, content, mode):
            if path == self.root / ".agents/rules/release-versioning.md":
                raise OSError("simulated rule write failure")
            original(path, content, mode)
        with mock.patch.object(b, "write_bytes", side_effect=fail_new_rule), self.assertRaises(OSError):
            b.apply(self.root, self.source, self.manifest)
        b.recover(self.root)
        self.assertEqual(b.read_lock(self.root)["manifest"], old)
        self.assertTrue((self.root / ".agent/rules/binary-deployment.md").is_file())
        self.assertTrue((self.root / ".agent/rules/release-versioning.md").is_file())
        self.assertFalse((self.root / ".agents/rules/binary-deployment.md").exists())

    def test_changed_published_version_rejected(self):
        self.install()
        new = copy.deepcopy(self.manifest)
        new["commit"] = "b" * 40
        with self.assertRaisesRegex(DeployError, "changed"):
            b.plan(self.root, new)

    def configure_downstream(self):
        config = json.loads((ROOT / "deploy/baseline/examples/project.json").read_text())
        config["platform_version"] = "v1.0.0"
        (self.root / "deploy/linux/project.json").write_text(json.dumps(config))
        shutil.copy2(ROOT / "deploy/baseline/examples/build.json", self.root / "deploy/linux/build.json")
        for command in ("api", "worker", "migrate"):
            (self.root / "backend/cmd" / command).mkdir(parents=True)
        (self.root / "backend/go.mod").write_text("module example/application\nrequire github.com/yzxingtu2026/ainp/platform v1.0.0\n")
        (self.root / "backend/go.sum").write_text("fixture\n")
        (self.root / "admin").mkdir()
        (self.root / "admin/admin-baseline.json").write_text(json.dumps({"commit": "a" * 40}))
        (self.root / ".gitignore").write_text((ROOT / "deploy/baseline/templates/gitignore.txt").read_text())
        (self.root / ".agents/rules/main.md").write_text("binary-deployment\n")

    def configured_install(self):
        self.install()
        self.configure_downstream()

    def test_verify_multi_web_build_from_published_baseline(self):
        self.configured_install()
        fixture = "deploy/baseline/examples/build-web-apps.json"
        self.assertIn(fixture, self.manifest["files"])
        self.assertIn("scripts/test_project.py", self.manifest["files"])
        self.assertIn("docs/development/binary-deployment.md", self.manifest["files"])
        shutil.copy2(self.root / fixture, self.root / "deploy/linux/build.json")
        (self.root / "apps/bigscreen").mkdir(parents=True)
        with mock.patch.object(b.subprocess, "check_output", return_value="https://github.com/example/application.git"), mock.patch.dict(b.os.environ, {}, clear=True):
            before = self.snapshot()
            b.verify(self.root)
            self.assertEqual(before, self.snapshot())

    def test_verify_is_readonly_and_detects_go_admin_actual_files_and_integrations(self):
        self.configured_install()
        with mock.patch.object(b.subprocess, "check_output", return_value="https://github.com/example/application.git"), mock.patch.dict(b.os.environ, {}, clear=True):
            before = self.snapshot()
            b.verify(self.root)
            self.assertEqual(before, self.snapshot())
            for name, content in (
                ("backend/go.mod", "require github.com/yzxingtu2026/ainp/platform v1.1.0\n"),
                ("admin/admin-baseline.json", '{"commit":"other"}'),
                ("scripts/deployment/cloud.py", "local drift"),
                (".gitignore", ""),
                (".agents/rules/main.md", ""),
                (".agents/rules/binary-deployment.md", "local drift"),
                (".agents/rules/release-versioning.md", "local drift"),
            ):
                path = self.root / name
                original = path.read_bytes()
                path.write_text(content)
                changed = self.snapshot()
                with self.subTest(name=name), self.assertRaises((DeployError, ValueError)):
                    b.verify(self.root)
                self.assertEqual(changed, self.snapshot())
                path.write_bytes(original)

            main = self.root / ".agents/rules/main.md"
            main.unlink()
            with self.assertRaisesRegex(DeployError, "rule index missing"):
                b.verify(self.root)

    def test_verify_detects_missing_managed_agent_rules_without_adapters(self):
        self.configured_install()
        self.assertFalse((self.root / ".agents/adapters").exists())
        with mock.patch.object(b.subprocess, "check_output", return_value="https://github.com/example/application.git"), mock.patch.dict(b.os.environ, {}, clear=True):
            for name in ("binary-deployment.md", "release-versioning.md"):
                path = self.root / ".agents/rules" / name
                body = path.read_bytes()
                path.unlink()
                with self.subTest(name=name), self.assertRaisesRegex(DeployError, "local drift"):
                    b.verify(self.root)
                path.write_bytes(body)

    def test_existing_admin_metadata_format_is_configurable(self):
        self.configured_install()
        cfg_path = self.root / "deploy/linux/project.json"
        cfg = json.loads(cfg_path.read_text())
        cfg["admin_baseline"] = {"path": "admin/custom-baseline.json", "commit_field": "source.commit"}
        cfg_path.write_text(json.dumps(cfg))
        (self.root / "admin/custom-baseline.json").write_text(json.dumps({"source": {"commit": "a" * 40}}))
        with mock.patch.object(b.subprocess, "check_output", return_value="https://github.com/example/application.git"), mock.patch.dict(b.os.environ, {}, clear=True):
            b.verify(self.root)
            (self.root / "admin/custom-baseline.json").write_text('{"source":{}}')
            with self.assertRaisesRegex(DeployError, "commit field missing"):
                b.verify(self.root)

    def test_legacy_image_publisher_blocks_apply_before_any_write(self):
        workflow = self.root / ".github/workflows/images.yml"
        workflow.parent.mkdir(parents=True)
        workflow.write_text("uses: docker/build-push-action@v6\nwith:\n  push: true\n")
        before = self.snapshot()
        with self.assertRaisesRegex(DeployError, "legacy image"):
            b.plan(self.root, self.manifest)
        self.assertEqual(before, self.snapshot())

    def test_recovery_refuses_to_overwrite_edits_after_failure(self):
        original = b.write_bytes
        calls = 0
        written = []
        def fail(path, content, mode):
            nonlocal calls
            calls += 1
            if calls == 2:
                raise OSError("failed")
            original(path, content, mode)
            written.append(path)
        with mock.patch.object(b, "write_bytes", side_effect=fail), self.assertRaises(OSError):
            self.install()
        written[0].write_text("new user edit")
        before = self.snapshot()
        with self.assertRaisesRegex(DeployError, "recovery conflict"):
            b.recover(self.root)
        self.assertEqual(before, self.snapshot())

    def remote(self, *, patch_release=None, tag=None, asset_raw=None):
        raw = asset_raw or json.dumps(self.manifest).encode()
        release = dict(tag_name="v1.0.0", draft=False, prerelease=False, published_at="now", assets=[dict(name=b.ASSET, id=1, state="uploaded", size=len(raw), digest="sha256:" + hashlib.sha256(raw).hexdigest())])
        if patch_release:
            patch_release(release)
        def github(endpoint, **kwargs):
            if "/releases/tags/" in endpoint:
                return json.dumps(release).encode()
            if "/commits/refs/tags/" in endpoint:
                return (tag or "a" * 40).encode()
            if "/releases/assets/" in endpoint:
                return raw
            return json.dumps(dict(truncated=False, tree=[{"path": entry["source"]} for entry in self.manifest["files"].values()])).encode()
        def download(argv, stdout, **kwargs):
            with tarfile.open(fileobj=stdout, mode="w:gz") as tar:
                for entry in self.manifest["files"].values():
                    path = ROOT / entry["source"]
                    tar.add(path, arcname="source/" + entry["source"])
            return mock.Mock(returncode=0)
        with tempfile.TemporaryDirectory() as temp, mock.patch.object(b, "github", side_effect=github), mock.patch.object(b.subprocess, "run", side_effect=download):
            return b.fetch_source("v1.0.0", "a" * 40, Path(temp))[1]

    def test_published_source_hash_tag_and_dependency_validation(self):
        self.assertEqual(self.remote(), self.manifest)
        for patch in (lambda r: r.update(draft=True), lambda r: r.update(prerelease=True), lambda r: r.update(assets=[]), lambda r: r["assets"][0].pop("digest"), lambda r: r["assets"][0].update(digest="sha256:" + "0" * 64)):
            with self.assertRaises(DeployError):
                self.remote(patch_release=patch)
        with self.assertRaisesRegex(DeployError, "Tag/commit"):
            self.remote(tag="b" * 40)
        broken = copy.deepcopy(self.manifest)
        broken["files"]["scripts/deployment/cloud.py"]["sha256"] = "0" * 64
        with self.assertRaisesRegex(DeployError, "hashes"):
            self.remote(asset_raw=json.dumps(broken).encode())
        with mock.patch.object(b, "github", side_effect=DeployError("source unavailable")), self.assertRaisesRegex(DeployError, "unavailable"):
            b.fetch_source("v1.0.0", "a" * 40, self.root)


if __name__ == "__main__":
    unittest.main()
