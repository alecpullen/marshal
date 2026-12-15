#!/usr/bin/env python3
"""Compare two release builds of Studio served by webbridge in Chromium."""

import argparse
import json
import re
from urllib.parse import urlsplit

from playwright.sync_api import TimeoutError as PlaywrightTimeoutError
from playwright.sync_api import sync_playwright


def measure(page, url, renderer, reload):
    errors = []

    def on_error(error):
        errors.append(error)

    page.on("pageerror", on_error)
    try:
        if reload:
            page.reload(wait_until="domcontentloaded")
        else:
            page.goto(url, wait_until="domcontentloaded")
        page.wait_for_function("Number.isFinite(window.firstFlutterFrame)")
        page.locator("flt-semantics-placeholder").evaluate("(node) => node.click()")
        # The Queue tab exists only on the Factory floor, so it is both the
        # floor's readiness marker and the control this benchmark presses. The
        # floor's own sections do not resolve by accessible name: they are
        # unlabelled wrapper groups whose names come from their text content.
        queue = page.get_by_role("button", name=re.compile(r"^Queue \d+$"))
        queue.wait_for()

        startup = page.evaluate("""() => ({
            first_contentful_paint_ms: performance.getEntriesByName(
                'first-contentful-paint', 'paint')[0]?.startTime ?? null,
            first_frame_ms: window.firstFlutterFrame,
            startup_visible: !!document.getElementById('startup'),
            cross_origin_isolated: window.crossOriginIsolated,
            resources: [...performance.getEntriesByType('navigation'),
                        ...performance.getEntriesByType('resource')].map(entry => ({
                path: new URL(entry.name).pathname,
                query: new URL(entry.name).search,
                end_ms: entry.responseEnd,
                status: entry.responseStatus,
                transfer_bytes: entry.transferSize,
                encoded_bytes: entry.encodedBodySize,
                decoded_bytes: entry.decodedBodySize,
                same_origin: new URL(entry.name).origin === location.origin,
            })),
        })""")
        if startup["startup_visible"]:
            raise RuntimeError("Startup view still present after the first frame")
        paths = {entry["path"] for entry in startup["resources"]}
        if renderer == "js":
            entrypoint = r"/main\.dart(?:\.[0-9a-f]{8})?\.js"
            engine = any(path.endswith("/canvaskit.wasm") for path in paths)
        else:
            entrypoint = r"/main\.dart(?:\.[0-9a-f]{8})?\.wasm"
            engine = any(re.search(r"/skwasm[^/]*\.wasm$", path) for path in paths)
        if not any(re.fullmatch(entrypoint, path) for path in paths) or not engine:
            raise RuntimeError(f"Unexpected app or engine for {renderer}: {sorted(paths)}")

        # Use the page clock for input and the Queue tab's semantic selection.
        queue.evaluate("""(tab) => {
            window.addEventListener('pointerdown', () => {
                window.queuePress = performance.now();
            }, {capture: true, once: true});
            const observer = new MutationObserver(() => {
                if (tab.getAttribute('aria-current') === 'true') {
                    window.queueInteraction = performance.now() - window.queuePress;
                    observer.disconnect();
                }
            });
            observer.observe(tab, {attributeFilter: ['aria-current']});
        }""")
        queue.click()
        page.wait_for_function("Number.isFinite(window.queueInteraction)")
        startup["queue_interaction_ms"] = page.evaluate("window.queueInteraction")
        if errors:
            raise RuntimeError(f"Uncaught page errors: {errors}")
        return startup
    except PlaywrightTimeoutError as error:
        message = f"{renderer} at {url} timed out (reload={reload}); page errors: {errors}"
        raise RuntimeError(message) from error
    finally:
        page.remove_listener("pageerror", on_error)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--js-url", required=True)
    parser.add_argument("--wasm-url", required=True)
    parser.add_argument("--chromium", help="Path to a system Chromium executable")
    parser.add_argument("--runs", type=int, default=5, help="Cold/reload pairs per build")
    parser.add_argument("--latency-ms", type=int, default=0)
    args = parser.parse_args()
    if args.runs < 1 or args.latency_ms < 0:
        parser.error("--runs must be positive and --latency-ms must be nonnegative")
    urls = {"js": args.js_url, "wasm": args.wasm_url}
    if any(urlsplit(url).path not in ("", "/") for url in urls.values()):
        parser.error("Serve each build at the root of its own origin")

    with sync_playwright() as playwright:
        browser = playwright.chromium.launch(executable_path=args.chromium)
        for run in range(args.runs):
            # Alternate build order to distribute drift between the two variants.
            order = ("js", "wasm") if run % 2 == 0 else ("wasm", "js")
            for renderer in order:
                context = browser.new_context(viewport={"width": 1360, "height": 850})
                try:
                    page = context.new_page()
                    page.set_default_timeout(90000)
                    if args.latency_ms:
                        cdp = context.new_cdp_session(page)
                        cdp.send("Network.enable")
                        cdp.send("Network.emulateNetworkConditions", {
                            "offline": False,
                            "latency": args.latency_ms,
                            "downloadThroughput": -1,
                            "uploadThroughput": -1,
                        })
                    page.add_init_script("""window.firstFlutterFrame = null;
                    window.addEventListener('flutter-first-frame', () => {
                        window.firstFlutterFrame = performance.now();
                    }, {once: true});""")
                    for reload in (False, True):
                        result = measure(page, urls[renderer], renderer, reload)
                        print(json.dumps({
                            "chromium": browser.version,
                            "run": run + 1,
                            "mode": "reload" if reload else "cold",
                            "renderer": renderer,
                            "latency_ms": args.latency_ms,
                            **result,
                        }), flush=True)
                finally:
                    context.close()
        browser.close()


if __name__ == "__main__":
    main()
