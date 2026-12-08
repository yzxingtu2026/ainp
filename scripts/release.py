#!/usr/bin/env python3
"""Create and push one immutable AINP release tag after fail-closed checks."""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from scripts.deployment import project
from scripts.deployment.gitea import Client as GiteaClient

PROJECT = project.load()
REPOSITORY = PROJECT["repository"]
REQUIRED_CHECKS = set(PROJECT["required_checks"])
DEFAULT_BRANCH = PROJECT["default_branch"]
VERSION_PATTERN = re.compile(r"^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
ReleaseError = project.ProjectError


def run(*args: str, check: bool = True) -> str:
    result = subprocess.run(args, check=False, text=True, encoding="utf-8", errors="replace", capture_output=True)
    if check and result.returncode != 0:
        detail = result.stderr.strip() or result.stdout.strip() or f"exit {result.returncode}"
        raise ReleaseError(f"{' '.join(args)}: {detail}")
    return result.stdout.strip()


def validate_version(value: str) -> str:
    if not VERSION_PATTERN.fullmatch(value):
        raise ReleaseError("version must match vMAJOR.MINOR.PATCH")
    return value


def platform_tag(version: str) -> str:
    validate_version(version)
    return f"platform/{version}"


def validate_remote(value: str) -> None:
    project.validate_repository(PROJECT, value, os.environ.get("GITHUB_REPOSITORY"))


def successful_checks(payload: dict) -> set[str]:
    return {
        item.get("name", "")
        for item in payload.get("check_runs", [])
        if item.get("conclusion") == "success" and item.get("name") in REQUIRED_CHECKS
    }


def merged_pull_request_head_sha(merge_sha: str) -> str:
    """Resolve the merged PR head whose result produced ``merge_sha``.

    Full CI runs on pull requests only. A squash merge creates a new ``main``
    commit, so the merge commit itself has no duplicate PR check runs. Release
    validation must follow that merge commit back to the exact PR head and
    inspect the checks that authorized the merge.
    """

    if PROJECT.get("forge", {}).get("type", "github") == "gitea":
        return GiteaClient(PROJECT["forge"]["server"]).merged_pr_head_sha(REPOSITORY, merge_sha, DEFAULT_BRANCH)
    payload = json.loads(
        run(
            "gh",
            "api",
            f"repos/{REPOSITORY}/commits/{merge_sha}/pulls?per_page=100",
        )
    )
    candidates = [
        item
        for item in payload
        if item.get("base", {}).get("ref") == DEFAULT_BRANCH
        and item.get("merged_at")
        and item.get("merge_commit_sha") == merge_sha
        and item.get("head", {}).get("sha")
    ]
    if len(candidates) != 1:
        raise ReleaseError(
            f"could not resolve exactly one merged {DEFAULT_BRANCH} PR for {merge_sha}"
        )
    return candidates[0]["head"]["sha"]


def preflight(version: str) -> tuple[str, str]:
    validate_version(version)
    root = run("git", "rev-parse", "--show-toplevel")
    if Path.cwd().resolve() != Path(root).resolve():
        raise ReleaseError("run the release command from the repository root")
    if run("git", "branch", "--show-current") != DEFAULT_BRANCH:
        raise ReleaseError(f"release must run from {DEFAULT_BRANCH}")
    if run("git", "status", "--porcelain=v1", "--untracked-files=all"):
        raise ReleaseError("working tree, index, or untracked files are not clean")
    remote = run("git", "config", "--get", "remote.origin.url")
    validate_remote(remote)
    gitea = PROJECT.get("forge", {}).get("type", "github") == "gitea"
    if not gitea:
        run("gh", "auth", "status", "--hostname", "github.com")
    run("git", "fetch", "origin", DEFAULT_BRANCH, "--tags", "--prune")
    head = run("git", "rev-parse", "HEAD")
    if head != run("git", "rev-parse", f"origin/{DEFAULT_BRANCH}"):
        raise ReleaseError(f"HEAD must exactly match origin/{DEFAULT_BRANCH}")
    for tag in project.tags(PROJECT, version):
        if run("git", "tag", "--list", tag):
            raise ReleaseError(f"local tag already exists: {tag}")
        if run("git", "ls-remote", "--tags", "origin", f"refs/tags/{tag}"):
            raise ReleaseError(f"remote tag already exists: {tag}")
    ci_head = merged_pull_request_head_sha(head)
    if not REQUIRED_CHECKS:
        missing = set()
    elif gitea:
        missing = REQUIRED_CHECKS - GiteaClient(PROJECT["forge"]["server"]).successful_checks(REPOSITORY, ci_head, REQUIRED_CHECKS)
    else:
        payload = json.loads(run("gh", "api", f"repos/{REPOSITORY}/commits/{ci_head}/check-runs?per_page=100"))
        missing = REQUIRED_CHECKS - successful_checks(payload)
    if missing:
        raise ReleaseError(f"PR CI is not successful for {ci_head}: missing {', '.join(sorted(missing))}")
    oss_bucket = os.environ.get("OSS_BUCKET", "") if gitea else run("gh", "variable", "get", "OSS_BUCKET", "--env", "release", check=False)
    if not oss_bucket:
        raise ReleaseError("release environment variable OSS_BUCKET is not configured")
    return head, oss_bucket


def dispatch_preflight(version: str) -> str:
    """Validate the existing remote tag pair for a manual workflow dispatch.

    Tags are immutable, so a failed or interrupted release run is retried by
    dispatching the workflow against the already-pushed tags instead of
    pushing them again. The workflow itself re-validates CI and skips
    already-published releases.
    """

    validate_version(version)
    if PROJECT.get("forge", {}).get("type", "github") == "gitea":
        raise ReleaseError(
            "--dispatch supports GitHub Actions only; trigger the Gitea workflow from its UI "
            "(existing tags rebuild, new versions are tagged at the default branch HEAD)"
        )
    remote = run("git", "config", "--get", "remote.origin.url")
    validate_remote(remote)
    run("gh", "auth", "status", "--hostname", "github.com")
    commits = set()
    for tag in project.tags(PROJECT, version):
        output = run("git", "ls-remote", "--tags", "origin", f"refs/tags/{tag}", f"refs/tags/{tag}^{{}}")
        entries = {}
        for line in output.splitlines():
            sha, _, ref = line.partition("\t")
            if sha and ref:
                entries[ref] = sha
        commit = entries.get(f"refs/tags/{tag}^{{}}") or entries.get(f"refs/tags/{tag}")
        if not commit:
            raise ReleaseError(f"remote tag does not exist: {tag}")
        commits.add(commit)
    if len(commits) != 1:
        raise ReleaseError(f"release tags for {version} point to different commits")
    return commits.pop()


RELEASE_TAGGER_NAME = "ainp-release"
RELEASE_TAGGER_EMAIL = "ainp-release@yzxingtu.cn"


def resolve_dispatch_target(version: str) -> tuple[str, str]:
    """Resolve a manual workflow dispatch to ``(mode, sha)``.

    Existing paired tags rebuild at their immutable commit. A version without
    tags is created at the default branch HEAD; the workflow re-validates the
    merged PR CI before creating anything. Incomplete or drifted tag pairs fail
    closed: tags are never moved or completed.
    """
    validate_version(version)
    tags = project.tags(PROJECT, version)
    shas = {tag: run("git", "rev-list", "-n", "1", f"refs/tags/{tag}", check=False) for tag in tags}
    if any(shas.values()):
        if not all(shas.values()) or len(set(shas.values())) != 1:
            raise ReleaseError(f"release tags for {version} are incomplete or point to different commits")
        return "rebuild", shas[tags[0]]
    run("git", "fetch", "origin", DEFAULT_BRANCH)
    return "create", run("git", "rev-list", "-n", "1", f"refs/remotes/origin/{DEFAULT_BRANCH}")


def create_release_tags(version: str, sha: str) -> None:
    """Create the annotated tag pair at ``sha`` and push it atomically."""
    validate_version(version)
    run("git", "config", "user.name", RELEASE_TAGGER_NAME)
    run("git", "config", "user.email", RELEASE_TAGGER_EMAIL)
    tags = project.tags(PROJECT, version)
    for tag in tags:
        run("git", "tag", "--annotate", tag, sha, "--message", f"Release {version}")
    run("git", "push", "--atomic", "origin", *(f"refs/tags/{tag}" for tag in tags))


def sync_mirror(version: str, sha: str, mirror: str, token: str, main_sha: str) -> None:
    """Push the default branch and immutable tag pair to the public GitHub mirror.

    The Go module path stays ``github.com/...``; the mirror is the distribution
    endpoint for downstream consumers. Refs are only fast-forwarded or added,
    never moved: a diverged mirror ref fails the push instead of being
    overwritten. Push errors are scrubbed of the token before surfacing.
    """
    validate_version(version)
    if not token:
        raise ReleaseError("mirror token is not configured")
    tags = project.tags(PROJECT, version)
    push_url = f"https://x-access-token:{token}@github.com/{mirror}.git"
    try:
        run("git", "push", "--atomic", push_url,
            f"refs/remotes/origin/{DEFAULT_BRANCH}:refs/heads/{DEFAULT_BRANCH}",
            *(f"refs/tags/{tag}" for tag in tags))
    except ReleaseError as error:
        raise ReleaseError(str(error).replace(token, "***")) from None
    public_url = f"https://github.com/{mirror}.git"
    head = run("git", "ls-remote", "--heads", public_url, DEFAULT_BRANCH)
    if head.partition("\t")[0] != main_sha:
        raise ReleaseError(f"mirror {DEFAULT_BRANCH} does not match {main_sha}")
    for tag in tags:
        entries = {}
        output = run("git", "ls-remote", "--tags", public_url, f"refs/tags/{tag}", f"refs/tags/{tag}^{{}}")
        for line in output.splitlines():
            remote_sha, _, ref = line.partition("\t")
            if remote_sha and ref:
                entries[ref] = remote_sha
        peeled = entries.get(f"refs/tags/{tag}^{{}}") or entries.get(f"refs/tags/{tag}")
        if peeled != sha:
            raise ReleaseError(f"mirror tag {tag} does not peel to {sha}")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("version", type=validate_version)
    parser.add_argument("--yes", action="store_true", help="skip interactive confirmation")
    parser.add_argument("--dispatch", action="store_true", help="manually trigger the release workflow for existing remote tags instead of pushing new tags")
    args = parser.parse_args()
    try:
        if args.dispatch:
            commit = dispatch_preflight(args.version)
            print(f"Version: {args.version}\nCommit: {commit}\nRepository: {REPOSITORY}\nMode: manual workflow dispatch")
            if not args.yes and input("Dispatch release workflow? [y/N] ").strip().lower() not in {"y", "yes"}:
                raise ReleaseError("release cancelled")
            run("gh", "workflow", "run", "release-binaries.yml", "--repo", REPOSITORY, "--ref", DEFAULT_BRANCH, "--field", f"version={args.version}")
        else:
            commit, oss_bucket = preflight(args.version)
            print(f"Version: {args.version}\nCommit: {commit}\nRepository: {REPOSITORY}\nArtifact bucket: {oss_bucket}")
            if not args.yes and input("Push immutable annotated tag? [y/N] ").strip().lower() not in {"y", "yes"}:
                raise ReleaseError("release cancelled")
            release_tags = project.tags(PROJECT, args.version)
            for tag in release_tags:
                run("git", "tag", "--annotate", tag, "--message", f"Release {args.version}")
            run("git", "push", "--atomic", "origin", *(f"refs/tags/{tag}" for tag in release_tags))
        forge = PROJECT.get("forge", {"type": "github"})
        server = forge.get("server", "https://github.com").rstrip("/")
        print(f"Actions: {server}/{REPOSITORY}/actions/workflows/release-binaries.yml")
        print(f"Release: {server}/{REPOSITORY}/releases/tag/{args.version}")
        print("Production deployment is a separate explicit operation.")
        return 0
    except (ReleaseError, json.JSONDecodeError) as error:
        print(f"release aborted: {error}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
