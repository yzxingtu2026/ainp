#!/usr/bin/env python3
"""Generate commit-record release notes from bounded first-parent Git facts."""

from __future__ import annotations

import argparse
import json
import os
import re
import subprocess
from pathlib import Path
from typing import Any

SEMVER = re.compile(r"^v(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$")
MAX_COMMITS = 100


def run(*args: str) -> str:
    return subprocess.run(args, check=True, text=True, capture_output=True).stdout.strip()


def previous_tag(current: str) -> str:
    tags = []
    for value in run("git", "tag", "--merged", "HEAD").splitlines():
        match = SEMVER.fullmatch(value)
        if match and value != current:
            tags.append((tuple(int(part) for part in match.groups()), value))
    return max(tags, default=((0, 0, 0), ""))[1]


def collect_facts(tag: str) -> tuple[dict[str, Any], str]:
    previous = previous_tag(tag)
    revision = f"{previous}..HEAD" if previous else "HEAD"
    raw = run("git", "log", "--first-parent", f"--max-count={MAX_COMMITS}", "--format=%H%x1f%s%x1f%an", revision)
    commits = []
    for line in raw.splitlines():
        parts = line.split("\x1f", 2)
        if len(parts) == 3:
            commits.append({"sha": parts[0], "title": parts[1][:300], "author": parts[2][:100]})
    return {"previous_tag": previous, "current_tag": tag, "commits": commits}, previous


def render(tag: str, commit: str, build_time: str, repository: str, previous: str, digests: list[str], commits: list[dict[str, Any]]) -> str:
    server = os.getenv("AINP_FORGE_SERVER", "https://github.com").rstrip("/")
    compare = f"{server}/{repository}/compare/{previous}...{tag}" if previous else f"{server}/{repository}/commit/{commit}"
    items = [f"- {item['title']} ({item['sha'][:12]})" for item in commits]
    lines = [f"# {tag}", "", "## 提交记录", ""] + (items or ["- 无提交记录。"])
    lines.extend(["", "## 发布产物", ""] + [f"- `{item}`" for item in digests])
    lines.extend(["", "## 构建信息", "", f"- Commit: `{commit}`", f"- Build time: `{build_time}`", f"- Compare: {compare}", ""])
    return "\n".join(lines)


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--repository", required=True)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--build-time", required=True)
    sources = parser.add_mutually_exclusive_group(required=True)
    sources.add_argument("--digests-dir", type=Path, help="legacy image metadata")
    sources.add_argument("--artifact-reference", type=Path)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--summary-output", type=Path, required=True)
    args = parser.parse_args()
    facts, previous = collect_facts(args.tag)
    if args.artifact_reference:
        ref = json.loads(args.artifact_reference.read_text())
        if ref["version"] != args.tag or ref["commit"] != args.commit:
            raise ValueError("release artifact identity mismatch")
        digests = [f"{ref['project']} / {ref['platform']}", f"SHA256: {ref['sha256']}", "Private OSS; reference.json is the immutable deployment input. Production is not auto-deployed."]
    else:
        digests = [path.read_text().strip().split(" ", 1)[-1] for path in sorted(args.digests_dir.glob("*.digest"))]
    args.output.write_text(render(args.tag, args.commit, args.build_time, args.repository, previous, digests, facts["commits"]))
    args.summary_output.write_text(f"release_notes_style=commit-record\nrelease_notes_mode=commit-record\ncommits={len(facts['commits'])}\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())