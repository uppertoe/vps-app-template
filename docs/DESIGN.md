# Design

The app's look is bold type, a highlighter and shapes cut from a five-colour
palette. The stylesheet (`internal/web/static/app.css`) provides every
element below, so a new page is built from these classes rather than new
styles. Run `make run` and open `/elements` to see each one in the current
palette, in light and dark.

## An organisation's pack

An app that belongs to an organisation with a shared brand pack names it
under `pack:` in `brand/brand.yaml`: the pack's `name`, the Go `module` that
holds it, and the release to copy as `version`. An organisation keeps its
pack in a repository of its own, and its static sites name the same pack.
`make pack` copies that release into `brand/pack/` and checks it against
the brand pack contract, and `make generate` then writes the stylesheet
from the copy. The pack sets the five colours, the heading font and the
masthead, which becomes the pack's header band with its one motif and the
line beneath it, so that the app looks like the organisation's sites. The
generator copies the heading font into `brand/fonts/pack/`, whether the
pack ships it or vps-site-brands serves it, and the app serves it from its
own address under the CSP's `font-src 'self'`. Body text stays Atkinson
Hyperlegible Next. `brand.yaml`'s own palette and `lead` are then not used.

The app's builds read only the copy, so they need no access to a private
pack repository. The tests fail, and the app stops at start, when the copy
does not match `brand.yaml` or has been edited by hand. Renovate proposes
each new release of the pack; run `make pack` and `make generate` on that
branch before merging it.

Leave `pack.name` empty for an app with its own look; everything below then
applies as written. `neutral`, from `github.com/uppertoe/vps-site-brands`,
is the plain pack, with system headings.

## The palette

The palette lives in `brand/brand.yaml`. Paste a link from
[Coolors](https://coolors.co), or give five hex values in quotes, on one line
or as a list, then run `make generate`:

```yaml
palette: https://coolors.co/2a9d8f-e9c46a-f4a261-e76f51-264653
palette: "#2a9d8f #e9c46a #f4a261 #e76f51 #264653"
palette: ["#2a9d8f", "#e9c46a", "#f4a261", "#e76f51", "#264653"]
```

The quotes matter, because YAML reads an unquoted `#` as the start of a
comment. The generator writes `brand/brand.css` and prints any colour
it changed. A colour that carries text is darkened in light mode (and
lightened in dark mode) until its text reaches 4.5:1, and the stylesheet's
opening comment lists the same changes. CI fails if `brand.css` does not
match `brand.yaml`.

Each colour has a role. The lead colour (set by `lead`, 1 by default) is the
main colour: the strip along the top of the masthead, the primary button and
the footer. The next colour is the highlight: the marked word in a heading,
the current page in the menu and the focus ring. The other three are accents
for numbered items, stickers and the illustrations. Apps that share a
palette can each lead with a different colour, so that people can tell them
apart at a glance.

Text is the palette's darkest colour when that is dark enough for body text,
and a near-black otherwise. Green, amber and red are fixed for states
(approved, waiting, declined, errors), so a red palette never reads as an
error. Set `dark_mode: false` to keep the app light on every device.

The logo and icons in `brand/` are separate files with fixed colours.
Replace them with the organisation's own, or redraw the default mark in the
new palette.

## Type

Headings use Unbounded (or the pack's heading font), and body text uses Atkinson Hyperlegible Next, which
was designed for readers with low vision. Both are self-hosted in
`brand/fonts/` under the SIL Open Font License. Each page has one `h1`; wrap
one word of it in `<span class="hl">` to give it the highlighter.

## Elements

| Element | Markup | Use it for |
|---|---|---|
| Primary button | `button button--primary` | The one main action on a screen. It alone carries the shadow. |
| Button | `button` | Other actions, such as Clear or Back. |
| Quiet button | `button button--quiet` | Cancel, and actions that leave the page as it was. |
| Delete button | `button button--danger`; `button--danger-solid` inside a dialog | Anything that removes data. Always red. |
| Badge | `badge`, `badge--strong`, `badge--success`, `--warning`, `--danger` | Roles, and the state of a record. |
| Sticker | `<p class="sticker"><span class="sticker-number">2</span>new</p>` | Genuine news only, such as a count of new items. |
| Field | `field`, with `label` and an input; `aria-invalid="true"` and `field-error` for an error | Every form input. An error says what is wrong and what to do. |
| Segmented choice | `segmented` around labelled radio buttons | One of two to four options. |
| Checkbox and switch | `check`; `switch` with `<span class="switch-track">` | A yes or no in a form; a setting that takes effect at once. |
| Message | `message`, `message--success`, `message--danger` | The result of an action. Say what has and has not happened. |
| Tabs | `<ul class="tabs">` of links, the current one with `aria-current="page"` | Views of one list, each at its own address. |
| Panel and card | `panel` (tinted); `card` (bordered) | A panel holds the page's main form; a card holds a summary. |
| List | `<ol class="notes">` | Records, numbered and coloured in turn. |
| Table | `table-wrap` around a `table`; `num` for figures | Records with several facts each, in fixed columns. |
| Week grid | `week-wrap` around `week`; `week-day`, `week-time` and `week-item` placed with `at-col-N`, `at-row-N` and `span-N` | A week of bookings or shifts. "A week grid" below shows the markup. |
| Bar | `bar-track` around `bar bar-N`, N from 0 to 100 in steps of 5, with the figure written beside it | A share, such as how much of a room's week is booked. |
| Empty state | `empty` with `{{template "shapes" ""}}` | A list with nothing in it yet. |
| Loading | `placeholder` | Content that htmx is still fetching. |
| Dialog | `<dialog class="dialog" x-ref="dialog">` inside `x-data="confirm"` | Asking before something that cannot be undone. |
| Illustrations | `{{template "shapes" ""}}`, `{{template "shapes-wide" ""}}`, plus `shapes--large` or `shapes--tumbled` | Empty pages, error pages and the home page. |
| Icons | `{{template "icon-arrow"}}`, `icon-check`, `icon-alert`, `icon-info`, `icon-menu` | Inside buttons and messages; they take the text colour. |

## A week grid

The CSP refuses every `style` attribute, so an item on the grid is placed by
its classes, which the handler works out from the item's times. The first
column holds the times, and the days are columns 2 to 8. The first row holds
the days' names, and each row after it is one slot, such as half an hour,
counted from the grid's first hour. `span-N` makes an item N slots tall, up
to 48:

```html
<div class="week-wrap">
  <div class="week">
    <div class="week-day at-col-2 at-row-1">Mon 7</div>
    <div class="week-time at-col-1 at-row-2">09:00</div>
    <a class="week-item at-col-2 at-row-2 span-3" href="/bookings/12"><span class="visually-hidden">Monday 7 December, </span>09:00 to 10:30, Room 4</a>
  </div>
</div>
```

Place an item by its times on the wall clock in the app's zone, so that it
sits where people expect, and write its times in its text, with the day in a
`visually-hidden` span for people who hear the page rather than see it. On the day the
clocks change, an item may then look an hour longer or shorter than it is,
so show its length in real hours wherever the length matters (see "Dates,
times and time zones" in `docs/RECIPES.md`). The grid scrolls sideways
inside `week-wrap` on a phone, and the page itself does not.

A small bar is placed the same way: `bar-N` sets its width to N per cent, in
steps of five, so round the share to the nearest five and write the exact
figure beside the bar.

## Motion

The primary button lifts on hover and presses into its shadow when clicked,
and the sticker tilts on hover. Loading placeholders pulse. People who ask
their device for reduced motion get none of this.

## Moving around a page

`static/js/ux.js` gives every page the same help as the organisation's
static sites:

- Each `h2` or `h3` with an `id` gets a button beside it, labelled "Copy a
  link to this section", that copies a link to that heading and shows "Link
  copied". Give a heading an `id` when people will want to send a link to
  it.
- A Top button appears after two screens of scrolling.
- The masthead stays at the top of the screen and tightens once the page
  scrolls.
- The `/` key puts the cursor in the page's search box, if the page has an
  `input type="search"`.
- Moving between pages cross-fades where the browser supports it.

Movement is opacity and position only, between 150 and 200 ms, and none at
all for people who ask their device for reduced motion.

## Phones

Every control is at least 44 pixels high. The menu folds into a Menu
button, the main form's buttons run the full width, and decorative shapes
beside a heading are hidden. The browser check (`e2e/browser_check.py`)
opens every page at 390 pixels wide and fails if any page scrolls sideways.
