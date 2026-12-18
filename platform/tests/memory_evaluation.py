"""Run each Go test once and keep missing/skip/failure distinct in a safe report."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys

PLATFORM = Path(__file__).resolve().parents[1]
LIFECYCLE = "TestMemoryExtractionMigrationPostgres"
QUALITY = ["TestMemoryEvaluationScoring", "TestMemoryEvaluationPostgres", "TestMemoryEvaluationLive"]
RECALL = "TestMemoryHybridRecallHardFiltersAndDegrades"
DREAM = "TestMemoryDreamPostgres"
GROUPS = {
    "明确记忆": [*QUALITY, LIFECYCLE, "TestMemoryManagementActionsAreSelfServiceContracts"],
    "隐式偏好": [LIFECYCLE, "TestMemoryControlCutoffAndSensitiveSources"],
    "跨会话": [LIFECYCLE + "/LiveCrossSession", "TestMemoryReadBudgetAndRunDedup",
               "TestMemoryEvaluationStreamsLive", "TestMemoryEvaluationEmbeddingLive"],
    "时间历史": ["TestMemoryReadRelativeCalendar", RECALL, LIFECYCLE + "/HistoryControls"],
    "纠正冲突": [*QUALITY, LIFECYCLE, RECALL],
    "项目隔离": ["TestMemoryDreamProjectPostgres", LIFECYCLE + "/ClearAuthorizedProject"],
    "经验学习": [DREAM, "TestMemoryDreamDayProfilePostgres"],
    "Dream": [DREAM, "TestMemoryDreamJobPostgres", "TestMemoryDreamSchedule",
              "TestMemoryDreamAdapter", "TestMemoryDreamLive"],
    "遗忘防复活": [LIFECYCLE + "/ForgetCommittedUserCommand", RECALL, "TestMemoryRetirementPostgres"],
    "临时与关闭": [LIFECYCLE, "TestMemoryLegacyPolicyPreservesOptOut", LIFECYCLE + "/HistoryControls"],
    "多租户权限": [RECALL, "TestNativeMemoryPostgresFactsIsolationAndCoordination",
                  "TestToolPermissionsAcrossProcessesPostgres", "TestMemoryReadSevenSlotContracts", "TestMemoryDirectSlotsWithoutRuntimeIDBranch"],
    "故障性能成本": ["TestMemoryFlushIsolationPostgres", "TestMemoryEvaluationLatencyPostgres", "TestEinoMemoryRecallBeforeModel",
                   "TestMemoryEvaluationLive", "TestAgentRunSubscribeTailsEventsWrittenByAnotherProcess",
                   "TestAgentRunCancelPersistsTerminalCategoryPostgres", "TestAgentRunConfirmationDecisionResumesModelPostgres",
                   "TestValidatedStreamRejectsEventAfterTerminal", "TestEinoTurnLoopStopsOnCancellation"],
}


def verdict(names, outcomes):
    states = {outcomes.get(n, "missing") for n in names}
    # Include all descendants, even if Go reports PASS for a skipped child's parent.
    for name in names:
        states.update(s for test, s in outcomes.items() if test.startswith(name + "/"))
        if "/" in name:
            states.add(outcomes.get(name.split("/")[0], "missing"))
    if "fail" in states:
        return "fail"
    if states != {"pass"}:
        return "incomplete"
    return "pass"


def run(live):
    env = os.environ.copy()
    if not live:
        for key in list(env):
            if key.startswith(("AINP_TEST_LLM_", "AINP_TEST_EMBEDDING_", "AINP_TEST_MEMORY_QUALITY")):
                del env[key]
    names = sorted({n.split("/")[0] for tests in GROUPS.values() for n in tests})
    cmd = ["go", "test", "./tests", "-json", "-count=1", "-timeout=4h", "-run", "^(" + "|".join(names) + ")$"]
    files = [*sorted(PLATFORM.glob("prompts/ai/*memory*.md")), *sorted(PLATFORM.glob("tests/ai_memory*test.go")),
             PLATFORM / "tests/testdata/memory/dream.json", PLATFORM / "go.mod", Path(__file__).resolve()]
    report = {
        "scope": "Go only", "command": cmd, "live_enabled": live,
        "versions": {str(f.relative_to(PLATFORM)): hashlib.sha256(f.read_bytes()).hexdigest() for f in files},
        "models": {k: env.get(k) for k in ("AINP_TEST_LLM_MODEL", "AINP_TEST_LLM_RESPONSES_MODEL",
                                          "AINP_TEST_LLM_OPENAI_RESPONSES_MODEL", "AINP_TEST_EMBEDDING_MODEL")},
        "tests": {}, "measurements": [], "groups": {},
    }
    print(json.dumps({"plan": report}, ensure_ascii=False), flush=True)
    proc = subprocess.Popen(cmd, cwd=PLATFORM, env=env, text=True, stdout=subprocess.PIPE)
    for line in proc.stdout:
        event = json.loads(line)
        test = event.get("Test")
        if not test:
            continue
        action = event["Action"]
        if action in ("pass", "skip", "fail"):
            report["tests"][test] = action
        # Do not forward arbitrary logs, raw request failures or database output.
        match = re.match(r"^\s*ai_memory_evaluation(?:_runtime)?_test.go:\d+: ((?:METRIC|USAGE|SAMPLE|PLAN) .*)$",
                         event.get("Output", ""))
        if match:
            report["measurements"].append([test, match[1]])
    report["exit_code"] = proc.wait()
    for group, tests in GROUPS.items():
        report["groups"][group] = verdict(tests, report["tests"])
    print(json.dumps(report, ensure_ascii=False))
    if report["exit_code"] or "fail" in report["groups"].values():
        return 1
    return 2 if "incomplete" in report["groups"].values() else 0


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--live", action="store_true", help="use only configured test providers")
    sys.exit(run(parser.parse_args().live))
