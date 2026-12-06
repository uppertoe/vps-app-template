"""Open every page in a real browser and fail on anything the CSP blocks.

Unit tests cannot show that htmx and Alpine work under the app's Content
Security Policy; a browser can. This script signs in through the dev
stand-in, opens each page at desktop and phone width, and fails on any CSP
violation, console error or failed request. While the starter's notes are
still in the app, it then adds a note through the htmx form and checks the
Alpine counter; once the notes have been removed, it skips those steps.
It also prints warnings, which never fail the check, for the habits that
docs/DESIGN.md asks pages to avoid. Add each new page to PAGES.

    make run            # in one terminal
    python3 e2e/browser_check.py http://localhost:8080

Needs: pip install playwright && playwright install chromium
"""

import sys

from playwright.sync_api import Error as PlaywrightError
from playwright.sync_api import TimeoutError as PlaywrightTimeout
from playwright.sync_api import sync_playwright

BASE = (sys.argv[1] if len(sys.argv) > 1 else "http://localhost:8080").rstrip("/")
PAGES = [
    ("/", None),
    ("/privacy", None),
    ("/notes", "staff@example.org|user"),
    ("/admin", "staff@example.org|user,admin"),
    ("/elements", None),
]
# Pages that must refuse, and show the app's error page while doing so.
REFUSED = {("/admin", "staff@example.org|user"): 403}
PAGES += list(REFUSED)
WIDTHS = [1280, 390]


def sign_in(page, identity):
    email, roles = identity.split("|")
    page.goto(BASE + "/dev/identity")
    page.fill("input[name=email]", email)
    page.fill("input[name=roles]", roles)
    page.click("form button")


def has_notes(browser):
    """Whether the starter's notes page is still in the app."""
    ctx = browser.new_context()
    page = ctx.new_page()
    sign_in(page, "staff@example.org|user")
    page.wait_for_load_state("networkidle")
    resp = page.goto(BASE + "/notes")
    ctx.close()
    return resp is not None and resp.status != 404


# Habits docs/DESIGN.md asks pages to avoid. Each is reported as a warning
# and never fails the check: the author may have a reason for the page.
DESIGN_JS = """(width) => {
  const out = [];
  const shown = el => { const r = el.getBoundingClientRect(); return r.width > 0 && r.height > 0; };
  for (const a of document.querySelectorAll('.menu a')) {
    if (!shown(a)) continue;
    const s = getComputedStyle(a), lh = parseFloat(s.lineHeight) || parseFloat(s.fontSize) * 1.3;
    if (a.getBoundingClientRect().height - parseFloat(s.paddingTop) - parseFloat(s.paddingBottom) - parseFloat(s.borderBottomWidth) > lh * 1.5)
      out.push('the menu link "' + a.textContent.trim() + '" breaks across two lines');
  }
  const badges = [...document.querySelectorAll('main .badge')].filter(shown).length;
  if (badges > 12) out.push(badges + ' badges on one page; a column of states reads better as .status');
  const h1 = document.querySelectorAll('main h1').length;
  if (h1 !== 1) out.push(h1 + ' h1 headings; a page has exactly one');
  for (const t of document.querySelectorAll('main table'))
    if (!t.closest('.table-wrap')) out.push('a table outside .table-wrap, which cannot scroll on a phone');
  if (width >= 1024) {
    let widest = 0;
    for (const p of document.querySelectorAll('main p, main li, main dd')) {
      const text = p.textContent.trim();
      if (text.length < 160 || !shown(p)) continue;
      const lh = parseFloat(getComputedStyle(p).lineHeight) || 26;
      const lines = Math.max(1, Math.round(p.getBoundingClientRect().height / lh));
      if (lines > 1) widest = Math.max(widest, Math.round(text.length / lines));
    }
    if (widest > 85) out.push('a paragraph about ' + widest + ' characters wide; keep lines within the measure');
  }
  return out;
}"""


def main():
    problems = []
    warnings = []
    with sync_playwright() as p:
        browser = p.chromium.launch()
        notes = has_notes(browser)
        pages = PAGES if notes else [pg for pg in PAGES if pg[0] != "/notes"]
        for width in WIDTHS:
            for path, identity in pages:
                ctx = browser.new_context(viewport={"width": width, "height": 900})
                page = ctx.new_page()
                if identity:
                    sign_in(page, identity)
                    page.wait_for_load_state("networkidle")
                seen = []
                page.on("console", lambda m: seen.append(f"console {m.type}: {m.text}") if m.type in ("error", "warning") else None)
                page.on("pageerror", lambda e: seen.append(f"page error: {e}"))
                page.on("requestfailed", lambda r: seen.append(f"request failed: {r.url} ({r.failure})"))
                resp = page.goto(BASE + path)
                page.wait_for_load_state("networkidle")
                want = REFUSED.get((path, identity), 200)
                if resp is None or resp.status != want:
                    seen.append(f"status {resp.status if resp else 'none'}")
                overflow = page.evaluate("document.documentElement.scrollWidth > window.innerWidth")
                if overflow:
                    seen.append("the page scrolls sideways")
                if want != 200:
                    # The browser logs the page's own refusal; that is the point.
                    seen = [s for s in seen if f"status of {want}" not in s]
                    if not page.locator("main h1").count():
                        seen.append("the refusal is not the app's error page")
                problems += [f"{path} at {width}px: {s}" for s in seen]
                if want == 200:
                    warnings += [f"{path} at {width}px: {w}" for w in page.evaluate(DESIGN_JS, width)]
                ctx.close()

        problems += check_wide_table(browser)
        if notes:
            problems += check_notes_form(browser)
        browser.close()

    for line in warnings:
        print("WARN", line)
    for line in problems:
        print("FAIL", line)
    if problems:
        sys.exit(1)
    extra = ", the htmx form, a refused note, the counter and the menu" if notes else "; the starter's notes are gone, so the form steps were skipped"
    print(f"ok: {len(pages) * len(WIDTHS)} page views{extra}")


def check_wide_table(browser):
    """A table wider than a phone scrolls inside its .table-wrap, and never
    makes the page scroll sideways, even with a visually hidden label in a
    header cell. Such a label is positioned absolutely, and without a
    positioned wrapper it escapes the wrapper's scrolling and widens the
    page (clean-room round 4)."""
    ctx = browser.new_context(viewport={"width": 390, "height": 900})
    page = ctx.new_page()
    page.goto(BASE + "/elements")
    page.wait_for_load_state("networkidle")
    widened = page.evaluate(
        """() => {
            const table = document.querySelector('.table-wrap table');
            if (!table) return false;
            table.style.minWidth = '60rem';
            const label = document.createElement('span');
            label.className = 'visually-hidden';
            label.textContent = 'Actions';
            const th = document.createElement('th');
            th.scope = 'col';
            th.appendChild(label);
            table.querySelector('thead tr').appendChild(th);
            return true;
        }"""
    )
    problems = []
    if not widened:
        problems.append("/elements has no table inside .table-wrap to check")
    elif page.evaluate("document.documentElement.scrollWidth > window.innerWidth"):
        problems.append("/elements at 390px: a wide table with a visually hidden header label makes the page scroll sideways")
    ctx.close()
    return problems


def check_notes_form(browser):
    """The starter's htmx form and Alpine counter, at phone width."""
    problems = []
    ctx = browser.new_context(viewport={"width": 390, "height": 900})
    page = ctx.new_page()
    errors = []
    page.on("console", lambda m: errors.append(m.text) if m.type == "error" else None)
    sign_in(page, "staff@example.org|user")
    page.wait_for_load_state("networkidle")
    page.goto(BASE + "/notes")
    page.fill("#note-body", "Hello")
    counter = page.inner_text(".hint")
    if counter != "1995 characters left":
        problems.append(f"Alpine counter reads {counter!r}")
    page.click("form button[type=submit]")
    page.wait_for_selector("#note-list li:has-text('Hello')")
    # The form clears on htmx's after-request event, which follows the
    # swap; wait for it, or the next fill races the clearing.
    try:
        page.wait_for_function("document.querySelector('#note-body').value === ''", timeout=5000)
    except Exception:
        problems.append("the form was not cleared after saving")
    if page.url != BASE + "/notes":
        problems.append(f"htmx did not handle the form; the page moved to {page.url}")
    # A refused note keeps its text and shows why. Spaces pass the
    # browser's required check, and the server refuses them.
    before = len(errors)
    page.fill("#note-body", "   ")
    page.click("form button[type=submit]")
    page.wait_for_selector("#note-list .error")
    # The refusal is a 422 by design; the browser and htmx both log it.
    # Any other console error during this step still fails the check.
    errors[before:] = [e for e in errors[before:] if "422" not in e]
    if page.input_value("#note-body") != "   ":
        problems.append("a refused note cleared the text box")
    if "between 1 and 2,000 characters" not in page.inner_text("#note-list .error"):
        problems.append("a refused note did not say why")
    # An emoji counts as one character, as the server counts it.
    page.fill("#note-body", "\U0001F600")
    if page.inner_text(".hint") != "1999 characters left":
        problems.append(f"an emoji counted as {page.inner_text('.hint')!r}")
    page.click(".menu-button")
    if not page.is_visible(".menu a"):
        problems.append("the phone menu does not open")
    problems += [f"/notes form: console error: {e}" for e in errors]
    ctx.close()
    return problems


if __name__ == "__main__":
    try:
        main()
    except PlaywrightTimeout as e:
        first = str(e).splitlines()[0]
        sys.exit(f"FAIL the browser waited too long: {first}\n"
                 f"Check that the app is running at {BASE} (make run), and that every page in PAGES "
                 "and every element the checks wait for still exists.")
    except PlaywrightError as e:
        first = str(e).splitlines()[0]
        sys.exit(f"FAIL the browser could not finish: {first}\nCheck that the app is running at {BASE} (make run).")
