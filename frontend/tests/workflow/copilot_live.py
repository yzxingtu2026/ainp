"""Run against a dedicated Chinese-language deployment. See copilot-acceptance.md."""
import argparse
import base64
import hashlib
import json
import re
import time
from pathlib import Path
from urllib.parse import urlsplit


def fingerprint(value):
    return hashlib.sha256(str(value).encode()).hexdigest()[:12]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("url", help="Test tenant console URL")
    parser.add_argument("output", type=Path, help="New directory for redacted evidence")
    args = parser.parse_args()
    from playwright.sync_api import sync_playwright

    product = Path(__file__).resolve().parents[3] / "platform/tests/testdata/workflow/product/product.png"
    encoded = base64.b64encode(product.read_bytes()).decode()
    args.output.mkdir(parents=True, exist_ok=False)
    calls, results, graphs = {}, {}, {}
    conversation = None

    def observe(response):
        nonlocal conversation
        url = urlsplit(response.url)
        if url.netloc != urlsplit(args.url).netloc or response.status != 200:
            return
        if url.path.endswith("/ai/messages/create"):
            row = response.json().get("data") or {}
            conversation = row.get("conversation_id") or conversation
        if url.path.endswith("/workflows/get"):
            row = response.json().get("data") or {}
            if row.get("code") and row.get("version"):
                graphs[row["code"]] = row
        if not conversation or not url.path.endswith("/ai/messages/list"):
            return
        for row in (response.json().get("data") or {}).get("items", []):
            if row["conversation_id"] != conversation or row["status"] != "committed":
                continue
            for part in row["content"]:
                key = (row.get("run_id"), part.get("tool_call_id"))
                if row["role"] == "assistant" and part["type"] == "tool_call":
                    calls[key] = part.get("tool_name", "")
                if row["role"] == "tool" and part["type"] == "tool_result":
                    results[key] = part.get("result") or {}

    def completed(verb, since):
        return [r["data"] for key, r in results.items()
                if key not in since and calls.get(key) == "action__workflow_" + verb
                and r.get("status") == "completed" and isinstance(r.get("data"), dict)]

    def wait(page, predicate, message):
        deadline = time.monotonic() + 1800
        while time.monotonic() < deadline:
            if value := predicate():
                return value
            page.wait_for_timeout(500)
        raise RuntimeError(message)

    def evidence():
        trace = [{"run": fingerprint(k[0]), "call": fingerprint(k[1]), "tool": calls[k],
                  "status": r.get("status"), "revision": (r.get("data") or {}).get("revision")
                  if isinstance(r.get("data"), dict) else None}
                 for k, r in results.items() if calls.get(k, "").startswith("action__workflow_")]
        (args.output / "trace.json").write_text(json.dumps(trace, ensure_ascii=False, indent=2))

    with sync_playwright() as pw:
        browser = pw.chromium.launch(headless=False)
        page = browser.new_page(viewport={"width": 1600, "height": 1000})
        page.goto(args.url)
        input("请登录独立测试租户，确认测试费用上限并选择逐次授权模式，按回车开始：")
        page.locator(".ai-launcher-wrap--header button").click()
        panel = page.locator('[data-ainp-ai-assistant="true"]')
        panel.get_by_role("button", name="新会话", exact=True).click()
        page.on("response", observe)
        composer = panel.locator("textarea")
        composer.evaluate("""(el, bytes) => {
          const file = new File([Uint8Array.from(atob(bytes), ch => ch.charCodeAt(0))], 'product.png', {type: 'image/png'});
          const clipboardData = new DataTransfer();
          clipboardData.items.add(file);
          el.dispatchEvent(new ClipboardEvent('paste', {clipboardData, bubbles: true}));
        }""", encoded)
        panel.locator(".workspace-composer__attachment--image").wait_for()

        def send(text):
            composer.fill(text)
            panel.get_by_role("button", name="发送", exact=True).click()

        try:
            send("帮我搭建一个工作流，上传商品图片和创作要求，自动生成一条25秒左右的科技感商品宣传片。"
                 "你自己搭建、测试，有问题自己修复，完成后发布、启用并正式运行，给我查看结果。")
            created = wait(page, lambda: completed("create", set()), "未收到创建回执")[0]
            code = created["code"]
            path = created["edit_path"]
            if not re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}", code) or path != f"/ai/workflows/{code}/edit":
                raise RuntimeError("工作流创建回执缺少编辑入口")
            formal = wait(page, lambda: [r for r in completed("run_get", set()) if r.get("code") == code
                          and r.get("status") == "succeeded" and r.get("trigger_source") not in
                          (None, "", "draft_debug", "node_debug") and r.get("output_json")], "缺少正式运行成功及产物回执")[0]
            # Use the actual link rendered by the assistant, including collapsed tool groups.
            links = panel.locator("a").all()
            if not any(link.get_attribute("href", timeout=1000) == path for link in links):
                for button in panel.locator('.tool-activity__summary[aria-expanded="false"]').all():
                    button.click()
            panel.locator("a").filter(has_text="打开工作流").and_(panel.locator(f'a[href$="{path}"]')).first.click()
            first = wait(page, lambda: graphs.get(code) if graphs.get(code, {}).get("enabled")
                         and graphs[code].get("published_version_id") == formal.get("version_id") else None,
                         "编辑器版本和正式运行版本不一致")
            canvas = page.locator(".canvas")
            canvas.screenshot(path=str(args.output / "first-canvas.png"))
            before = set(results)
            send("再改成30秒，增加一个视频风格输入选项，其他不要动。请先保持线上版本，预检后展示草稿。")
            changes = wait(page, lambda: [r for r in completed("apply", before) if r.get("code") == code
                           and r.get("dry_run") is False and r["revision"] > first["revision"]], "未收到原工作流新修订")
            second = wait(page, lambda: graphs.get(code) if graphs.get(code, {}).get("revision", 0)
                          >= changes[-1]["revision"] else None, "画布未读取新修订")
            if second["published_version_id"] != first["published_version_id"]:
                raise RuntimeError("二次编辑提前改变发布版")
            canvas.screenshot(path=str(args.output / "second-canvas.png"))
            def nodes(detail):
                return {n["id"]: n for n in detail["version"]["graph_json"]["nodes"]}
            old, new = nodes(first), nodes(second)
            def input_fields(nodes):
                trigger = next(n for n in nodes.values() if n["type"] == "trigger.manual")
                return trigger["config"]["input_schema"]["properties"]
            added_inputs = input_fields(new).keys() - input_fields(old).keys()
            if len(added_inputs) != 1:
                raise RuntimeError("预期只新增一个风格输入")
            field = next(iter(added_inputs)).replace("~", "~0").replace("/", "~1")
            trigger_id = next(n["id"] for n in new.values() if n["type"] == "trigger.manual")
            reference = re.compile(r"\$(input|nodes/" + re.escape(trigger_id) + r")/" + re.escape(field) + r'(?=[}/"]|$)')
            if not any(reference.search(json.dumps(n["config"])) for n in new.values() if n["type"] != "trigger.manual"):
                raise RuntimeError("未在下游节点中找到新增输入的实际引用")
            comparison = {"workflow": fingerprint(code), "first_run": fingerprint(formal["run_id"]),
                          "published": fingerprint(first["published_version_id"]),
                          "revisions": [first["revision"], second["revision"]],
                          "changed_nodes": [fingerprint(k) for k in sorted(old.keys() | new.keys()) if old.get(k) != new.get(k)]}
            (args.output / "comparison.json").write_text(json.dumps(comparison, indent=2))
            input("请核对风格绑定、无关节点、视频实际时长与费用，记录实测结论后按回车结束：")
        finally:
            evidence()
            browser.close()


if __name__ == "__main__":
    main()
