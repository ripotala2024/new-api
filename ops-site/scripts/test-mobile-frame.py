#!/usr/bin/env python3
"""运行：python3 ops-site/scripts/test-mobile-frame.py（需 Playwright 和 Chromium）。"""

import argparse
import json
from pathlib import Path
from urllib.parse import urlsplit

from playwright.sync_api import sync_playwright

OPS = Path(__file__).resolve().parents[1]
STATIC = OPS / "internal/shell/server/static"
ORIGIN = "http://127.0.0.1:38291"
NAV = [{"group": "夹具", "items": [
    {"id": "modeltest", "path": "/f/modeltest/", "title": "模型测试", "level": "write"},
    {"id": "datasource", "path": "/f/datasource/", "title": "数据源", "level": "write"},
]}]
API = {
    "/api/nav": NAV,
    "/f/datasource/api/linked/sites": {"sites": [{"id": 1, "name": "夹具系统"}]},
    "/f/modeltest/api/catalog": {"categories": []},
    "/f/modeltest/api/prompts": {"categories": []},
    "/f/modeltest/api/templates": {"templates": []},
}


def mount_fixture(page, app_dir):
    static_files = {
        "/app/": app_dir / "index.html",
        "/f/modeltest/": OPS / "internal/feature/modeltest/ui/index.html",
        "/static/shell.css": STATIC / "shell.css",
        "/static/shell-nav.js": STATIC / "shell-nav.js",
        "/static/tailwind.css": next((app_dir / "assets").glob("*.css")),
        **{f"/app/assets/{asset.name}": asset for asset in (app_dir / "assets").iterdir()},
    }

    def respond(route):
        request = route.request
        url = urlsplit(request.url)
        if request.method != "GET" or f"{url.scheme}://{url.netloc}" != ORIGIN:
            route.abort()
        elif url.path in static_files:
            route.fulfill(path=static_files[url.path])
        elif url.path in API:
            route.fulfill(json=API[url.path])
        elif url.path == "/f/datasource/":
            route.fulfill(content_type="text/html", body="""<!doctype html><html>
                <link rel="stylesheet" href="/static/shell.css">
                <body class="ops-embed"><main class="ops-main">
                <p style="height:1400px">数据源夹具</p></main></body></html>""")
        else:
            route.fulfill(status=404, body="未定义的夹具路径")

    page.context.route("**/*", respond)


def swipe_inside_frame(page):
    cdp = page.context.new_cdp_session(page)
    try:
        for y in range(550, 189, -40):
            cdp.send("Input.dispatchTouchEvent", {
                "type": "touchStart" if y == 550 else "touchMove",
                "touchPoints": [{"x": 185, "y": y}],
            })
        cdp.send("Input.dispatchTouchEvent", {"type": "touchEnd", "touchPoints": []})
    finally:
        cdp.detach()


def check_template_dialog(page, frame, width, scroll_y, artifacts):
    page.evaluate("y => scrollTo(0, y)", scroll_y)
    page.wait_for_function("y => scrollY === y", arg=scroll_y)
    # 用实际触点打开和关闭，避免自动滚动掩盖按钮落在屏幕外的问题。
    box = frame.get_by_role("button", name="新增模板").bounding_box()
    assert box is not None
    page.touchscreen.tap(box["x"] + box["width"] / 2, box["y"] + box["height"] / 2)
    cancel = frame.locator("#tplModal").get_by_role("button", name="取消")
    cancel.wait_for()
    if artifacts:
        page.screenshot(path=artifacts / f"modeltest-{width}-{scroll_y}.png")
    point = page.evaluate("""() => {
        const frame = document.querySelector('iframe');
        const doc = frame.contentDocument;
        const button = doc.querySelector('#tplModal .ops-modal-footer button');
        const box = frame.getBoundingClientRect();
        const rect = button.getBoundingClientRect();
        const x = rect.x + rect.width / 2;
        const y = rect.y + rect.height / 2;
        return {x: box.x + x, y: box.y + y,
            reachable: document.elementFromPoint(box.x + x, box.y + y) === frame
                && doc.elementFromPoint(x, y) === button};
    }""")
    assert point["reachable"], f"{width}px：表单取消按钮不可点，坐标 {point}"
    assert page.evaluate("scrollY") == scroll_y, f"{width}px：打开表单时页面位置变动"
    swipe_inside_frame(page)
    page.evaluate("() => new Promise(requestAnimationFrame)")
    assert page.evaluate("scrollY") == scroll_y, f"{width}px：表单打开时背景被滚动"
    page.touchscreen.tap(point["x"], point["y"])
    cancel.wait_for(state="hidden")


def check_mobile(page, width, artifacts):
    frame = page.frame_locator('iframe[src="/f/modeltest/"]')
    frame.get_by_role("button", name="新增模板").wait_for()
    writes = page.locator("iframe").evaluate("""async frame => {
        const waitFrames = async n => {
            for (let i = 0; i < n; ++i) await new Promise(requestAnimationFrame);
        };
        await waitFrames(8);
        let writes = 0;
        const observer = new MutationObserver(records => { writes += records.length; });
        observer.observe(frame, {attributes: true, attributeFilter: ['style']});
        await waitFrames(30);
        observer.disconnect();
        return writes;
    }""")
    assert writes == 0, f"{width}px：空闲 30 帧不应改写 iframe 样式，实际 {writes} 次"

    check_template_dialog(page, frame, width, 0, artifacts)
    check_template_dialog(page, frame, width, 180, artifacts)
    page.evaluate("scrollTo(0, 0)")
    page.wait_for_function("scrollY === 0")
    swipe_inside_frame(page)
    page.wait_for_function("document.querySelector('main > header').getBoundingClientRect().bottom <= 0")

    # 动态加载和收起内容都应改变真实可见高度，不能只增不减。
    frame_css = 'iframe[src="/f/modeltest/"]'
    height = page.locator(frame_css).evaluate("frame => frame.offsetHeight")
    frame.locator("main").evaluate("""main => {
        const extra = document.createElement('p');
        extra.id = 'fixture-extra';
        extra.style.height = '480px';
        extra.textContent = '动态内容';
        main.append(extra);
    }""")
    page.wait_for_function("h => document.querySelector('iframe').offsetHeight >= h + 480", arg=height)
    frame.locator("#fixture-extra").evaluate("extra => extra.remove()")
    page.wait_for_function("h => document.querySelector('iframe').offsetHeight === h", arg=height)

    page.get_by_role("button", name="数据源", exact=False).last.tap()
    datasource = page.frame_locator('iframe[src="/f/datasource/"]')
    datasource.get_by_text("数据源夹具").wait_for()
    assert datasource.locator("main").evaluate("() => document.documentElement.scrollHeight > innerHeight")
    print(f"PASS：{width}px 外层可滚、表单可关闭、空闲无高度写入、动态内容伸缩、数据源保留视口")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app-dir", type=Path, default=STATIC / "app")
    parser.add_argument("--chromium", help="本机 Chromium 可执行文件路径（可选）")
    parser.add_argument("--artifacts", type=Path, help="截图目录（可选）")
    args = parser.parse_args()
    if args.artifacts:
        args.artifacts.mkdir(parents=True, exist_ok=True)
    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=args.chromium)
        print(f"Chromium {browser.version}", flush=True)
        for width in (375, 390, 1024):
            mobile = width < 768
            context = browser.new_context(viewport={"width": width, "height": 844},
                                          is_mobile=mobile, has_touch=mobile, service_workers="block")
            page = context.new_page()
            page.set_default_timeout(4000)
            errors = []
            page.on("pageerror", lambda error: errors.append(str(error)))
            mount_fixture(page, args.app_dir)
            page.goto(f"{ORIGIN}/app/#/f/modeltest/")
            page.get_by_role("navigation", name="关联系统").get_by_role("button", name="夹具系统").wait_for()
            if mobile:
                check_mobile(page, width, args.artifacts)
            else:
                frame = page.frame_locator('iframe[src="/f/modeltest/"]')
                frame.get_by_role("button", name="新增模板").wait_for()
                assert not frame.locator("body").evaluate("body => body.classList.contains('ops-auto-size')")
                print("PASS：1024px 保留桌面视口")
            assert not errors, errors
            context.close()
        browser.close()


if __name__ == "__main__":
    main()
