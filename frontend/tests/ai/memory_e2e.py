"""Opt-in Playwright smoke test against an isolated, running platform."""
import os
from pathlib import Path
import re
import sys
import time
from urllib.parse import urlsplit

BASE = os.getenv("AINP_TEST_UI_URL", "").rstrip("/")
STATES = [os.getenv("AINP_TEST_UI_STATE_" + device) for device in ("DESKTOP", "MOBILE")]
OUTPUT = Path(os.getenv("AINP_TEST_UI_OUTPUT", "/tmp/ainp-memory-evidence"))
TAG = "青松七号"


def button(page, pattern):
    return page.get_by_role("button", name=re.compile(pattern)).first


def turn(page, text, temporary=False):
    workspace = page.locator(".ai-workspace__main")
    button(workspace, "^(临时对话|Temporary chat)$" if temporary else "^(新会话|New conversation)$").click()
    composer = workspace.locator(".workspace-composer__capsule textarea")
    composer.fill(text)
    start = time.monotonic()
    with (
        page.expect_response(lambda r: urlsplit(r.url).path.endswith("/conversations/create-for-slot")
                             and r.request.method == "POST") as result,
        page.expect_response(lambda r: urlsplit(r.url).path.endswith("/agent-runs/start")
                             and r.request.method == "POST") as started,
    ):
        workspace.locator(".workspace-composer__primary--ready").click()
    data = result.value.json().get("data") or {}
    if not data.get("id") or bool(data.get("temporary")) != temporary:
        raise RuntimeError("conversation mode")
    run = started.value.json().get("data") or {}
    if run.get("conversation_id") != data["id"] or not re.fullmatch(r"[a-zA-Z0-9_-]+", run.get("id", "")):
        raise RuntimeError("run binding")
    answer = workspace.locator(f'.message--assistant[data-run-id="{run["id"]}"] '
                               '.assistant-panel:not(.assistant-panel--live) .assistant-panel__body').last
    answer.wait_for(state="visible", timeout=120000)
    print(f"mode={'temporary' if temporary else 'regular'} turn_ms={round(1000*(time.monotonic()-start))}")
    return answer.inner_text()


def workbench(page, device):
    button(page.locator(".ai-workspace__main"), "^(我的记忆|My memory)$").click()
    page.wait_for_url("**/profile/memory*")
    for label in ("^(自动记忆|Automatic memory)$", "^(历史会话参考|Reference past chats)$"):
        page.get_by_label(re.compile(label)).first.wait_for(state="visible")
    heading = page.locator("header").filter(has=page.locator("h1", has_text=re.compile("^(记忆管理|Memory management)$")))
    # Capture only public controls, never navigation, chats, profiles or tokens.
    heading.last.screenshot(path=str(OUTPUT / f"{device}-controls.png"))
    page.get_by_text(re.compile("^(全部记忆|All memories)$")).first.click()
    search = page.get_by_placeholder(re.compile("^(搜索记忆|Search memories)$")).first
    search.fill(TAG)
    with page.expect_response(lambda r: urlsplit(r.url).path.endswith("/memories/list")
                              and r.request.method == "POST" and r.request.post_data_json.get("keyword") == TAG) as result:
        search.press("Enter")
    items = result.value.json()["data"]["items"]
    if not any(row["status"] == "active" and TAG in row["content"] for row in items):
        raise RuntimeError("cross-device lookup")
    page.locator(".n-list-item", has_text=TAG).first.wait_for()
    if page.get_by_text(re.compile("待审核记忆|Pending memory approval", re.I)).count():
        raise RuntimeError("obsolete review")


def run():
    if not BASE or not all(STATES):
        print("SKIP isolated UI and both authenticated storage states required")
        return 2
    from playwright.sync_api import sync_playwright
    OUTPUT.mkdir(parents=True, exist_ok=True, mode=0o700)
    with sync_playwright() as pw:
        browser = pw.chromium.launch()
        desktop, mobile = [browser.new_context(storage_state=state, viewport=size).new_page()
                           for state, size in zip(STATES, [{"width": 1440, "height": 900}, {"width": 390, "height": 844}])]
        desktop.goto(BASE + "/ai/agent-builder")
        policy = desktop.get_by_text(re.compile("^(记忆策略|Memory policy)$")).first
        policy.wait_for()
        inherit = desktop.get_by_text(re.compile("^(继承租户默认策略|Inherit tenant defaults)$")).first
        if not inherit.is_visible():
            policy.click()
        inherit.wait_for()
        policy.screenshot(path=str(OUTPUT / "builder-policy.png"))
        desktop.goto(BASE + "/ai/workspace")
        turn(desktop, "请记住，以后请称呼我为" + TAG)
        workbench(desktop, "desktop")
        mobile.goto(BASE + "/ai/workspace")
        workbench(mobile, "mobile")
        mobile.goto(BASE + "/ai/workspace")
        question = "我的称呼是什么？只回答称呼，不知道就说未知。"
        recalled = turn(mobile, question)
        temporary = turn(mobile, question, temporary=True)
        if TAG not in recalled or TAG in temporary or "未知" not in temporary:
            raise RuntimeError("recall isolation")
        browser.close()
    print("PASS Builder, Workspace, memory management, two sessions and temporary chat")
    return 0


if __name__ == "__main__":
    try:
        sys.exit(run())
    except Exception as exc:
        # Playwright exception messages can contain response bodies.
        print(f"FAIL {type(exc).__name__} line={exc.__traceback__.tb_next.tb_lineno}")
        sys.exit(1)
