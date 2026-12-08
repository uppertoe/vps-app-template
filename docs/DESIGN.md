# Design

The app's look is bold type, a highlighter and shapes cut from a five-colour
palette. The stylesheet (`internal/web/static/app.css`) provides every
element below, so a new page is built from these classes rather than new
styles. Run `make run` and open `/elements` to see each one in the current
palette.

An app on its own palette or on a version 1 pack is light only, exactly as
before: the generator writes no dark colours for it, sets
`color-scheme: light`, and ignores the dark block of an organisation's pack.

## A version 2 pack: dark mode and the native structure

A version 2 pack (`contract: 2` in its `brand.yaml`, such as the kit's
`sailcloth`, `chartroom`, `datasheet` and `harbour-glass`) is an option an
app chooses by naming it under `pack:`. It brings three things, and none of
them reaches an app that does not choose it.

- **Dark mode, done properly.** Every colour in light and in dark is derived
  from the pack's seeds in OKLCH, so dark surfaces step up in lightness,
  brand colours become softer tones of the same hue, and muted text reaches
  6:1. The app follows the device into dark mode unless `brand.yaml` sets
  `dark_mode: false` or the pack sets `dark: false`. brand.css's opening
  comment names the lowest pair of each kind.
- **The pack's type, corners, density and motion**, as `--brand-…` tokens
  that `native.css` maps onto the scale below.
- **The native structure** (`internal/web/static/native.css` and
  `js/native.js`, loaded only when `Site.Native` is true): a bar whose small
  title appears once the page's large title has scrolled away, a tab bar of
  sections with a symbol and a word on phones, an account sheet that opens
  without script (`popover`), plain rows on a layer or ruled rows by the
  pack's material, real corners and no pills, states marked by shape in an
  operator pack, the edge strip (`.outside`) for a row that is outside
  normal, and the pack's durations for view transitions. The bar is plain,
  in the pack's material, unless the pack sets `masthead: band`; then the
  bar keeps the pack's header band, its motif and the line beneath, as the
  organisation's sites draw them.

Two patterns come with it. **Undo rather than confirm:** after an action
that can be reversed without harm to anyone else, show a `.message.undo`
that says what has happened, with an Undo button; keep the confirming
dialog for what cannot be reversed. **Format checks on leaving a field:**
mark a field `data-check`, and write its message beside it as
`<p class="field-error" id="…" hidden>` linked by `aria-describedby`;
`native.js` shows the message when the browser's own rules (type, pattern,
min, max) fail as the reader leaves the field. The server still checks
everything when the form is sent.

Symbols in the native shell are Lucide 0.460.0 (ISC), served as
`/static/icons.svg` with only the symbols the app uses. Add a symbol there
before using it, with one meaning for each symbol across all apps. A share
is written with `{{pct 61}}`, which gives "61%", or "61 %" in a pack with
`units: si`.

The template's sprite holds these symbols, each with one meaning:

| Meaning | Symbol |
|---|---|
| Home | `house` |
| Notes | `list` |
| Administration | `settings` |
| Account; a person | `user` |
| Sign out | `log-out` |
| Done, approved, ready, passing | `circle-check` |
| Needs attention, late | `circle-alert` |
| Declined, failed, cancelled | `circle-x` |
| Not in use, withdrawn | `circle-minus` |
| Information | `info` |
| Undo | `undo-2` |
| Close | `x` |
| Opens a record | `chevron-right` |
| Add, create | `plus` |
| Requested, scheduled | `clock` |
| Waiting on someone else | `hourglass` |

## An organisation's pack

An app that belongs to an organisation with a shared brand pack names it
under `pack:` in `brand/brand.yaml`: the pack's `name`, the Go `module` that
holds it, and the release to copy as `version`. An organisation keeps its
pack in a repository of its own, and its static sites name the same pack.
`make pack` copies that release into `brand/pack/` and checks it against
the brand pack contract, and `make generate` then writes the stylesheet
from the copy. `make pack` needs Go and the network. A pack in a private
repository also needs Go to know the module is private and Git to sign in
to GitHub: run `go env -w GOPRIVATE=github.com/your-org` and `gh auth
setup-git` first. The app's builds read only the copy, so they need neither.
`make generate` also runs `cmd/cssbundle`, which joins `app.css` and
`native.css` into `internal/web/static/native.min.css` with comments and
spare whitespace removed. An app on a version 2 pack loads that one file in
place of `app.css`, which keeps its pages inside the weight budget; an app
on its own palette or a version 1 pack still loads `app.css`. CI fails when
the committed file is stale. The pack sets the five colours, the heading font and the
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
it changed. A colour that carries text is darkened until its text reaches
4.5:1, and the stylesheet's opening comment lists the same changes. CI fails if `brand.css` does not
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
error.

The logo and icons in `brand/` are separate files with fixed colours.
Replace them with the organisation's own, or redraw the default mark in the
new palette.

## Type

Headings use Unbounded (or the pack's heading font), and body text uses Atkinson Hyperlegible Next, which
was designed for readers with low vision. Both are self-hosted in
`brand/fonts/` under the SIL Open Font License. Each page has one `h1`; wrap
one word of it in `<span class="hl">` to give it the highlighter. The home
page and the error page set the `h1` at display size with
`page-head--display`; every other page keeps the working size, so that a
list or a table starts near the top of the screen.

## The scale

`app.css` opens with the scale, as custom properties. Every margin, padding
and gap is a spacing step, every font size a type step, and every corner one
of three radii. A new rule takes its values from the scale and never a
number of its own, apart from border widths. The organisation's static
sites use the same names and steps.

| Steps | Values | Used for |
|---|---|---|
| `--space-1` to `--space-8` | 4, 8, 12, 16, 24, 32, 48 and 64 px | Every margin, padding and gap. `--gutter` is the page's side margin. |
| `--text-xs`, `--text-sm` | 13 and 15 px | Hints, dates and table notes. Small text is never a whole sentence of instruction. |
| `--text-body` | 17 px (16 px on a phone) | Body text. |
| `--text-lg`, `--text-xl` | 20 and 24 px | The lede and `h3`; `h2`. |
| `--text-2xl`, `--text-display` | 30 to 40 px; 40 to 72 px | The `h1` on most pages; the `h1` on the home and error pages. |
| `--radius-s`, `--radius-m`, `--radius-l` | 6, 12 and 18 px | Badges; buttons and fields; panels, cards, messages and dialogs. |
| `--measure` | 68 characters | The longest line of a paragraph. Paragraphs, list items and definitions inside the page keep to it. |

Sections in a `stack` are 48 px apart. A heading sits closer to what
follows it than to what precedes it, so that each heading belongs visibly
to its own section.

## Hierarchy by page type

| Page | What leads | Density |
|---|---|---|
| Home or landing | The display `h1`, one lede and the one primary button, with the shapes beside them | Open: one idea to a screen |
| List | The working `h1`, then the search or tabs, then the rows | Rows divided by rules; no box around each row |
| Table | The working `h1` and a one-line lede, then the table | Tight: 12 px cell padding, figures right-aligned with `num` |
| Record | The record's name as the `h1`, its state as one badge, then its `facts` | The facts grid first, then the history |
| Form | The `h1`, then one `panel` holding the form | One primary button, at the end of the form |

## Keeping clear of the generated look

Pages put together quickly tend to share a few habits that make them look
machine-made. The elements below are built to avoid them, and these rules
keep a new page clear of them too.

- Not every group of items is a card. A list of records is rows divided by
  rules. Use a card only for a summary that stands apart from the page, and
  never put a card inside a card.
- Status is text first. In a table or a list, a column of states uses
  `status`, which is the word with a small dot. A badge is for a role, or
  for the one state at the head of a record. A page with a badge on every
  row needs `status` instead.
- Use one accent at a time. The highlighter marks one word of the `h1`, the
  lead colour marks the one primary button, and colour otherwise means a
  state. Do not give each item in a list its own colour or a coloured rule
  along its top.
- Number items only when they are a sequence, such as steps to follow in
  order. `notes--numbered` is for that case alone.
- Show facts in the `facts` grid, with the same cells in the same order on
  every record and a missing fact shown in its cell as missing. Do not
  restate the facts in a sentence beside the grid.
- Give each control one shape. A badge is square-cornered, so that it is
  never mistaken for a button.
- Keep line lengths within the measure. Text in a wide grid or table cell
  wraps at the measure rather than running the width of the screen.

## Elements

| Element | Markup | Use it for |
|---|---|---|
| Primary button | `button button--primary` | The one main action on a screen. It alone carries the shadow. |
| Button | `button` | Other actions, such as Clear or Back. |
| Quiet button | `button button--quiet` | Cancel, and actions that leave the page as it was. |
| Delete button | `button button--danger`; `button--danger-solid` inside a dialog | Anything that removes data. Always red. |
| Status | `status`, `status--success`, `--warning`, `--danger` | A state in a column or a list: the word with a small dot. |
| Badge | `badge`, `badge--strong`, `badge--success`, `--warning`, `--danger` | A role, or the one state at the head of a record. |
| Sticker | `<p class="sticker"><span class="sticker-number">2</span>new</p>` | Genuine news only, such as a count of new items. |
| Field | `field`, with `label` and an input; `aria-invalid="true"` and `field-error` for an error | Every form input. An error says what is wrong and what to do. |
| Segmented choice | `segmented` around labelled radio buttons | One of two to four options. |
| Checkbox and switch | `check`; `switch` with `<span class="switch-track">` | A yes or no in a form; a setting that takes effect at once. |
| Message | `message`, `message--success`, `message--danger` | The result of an action. Say what has and has not happened. |
| Tabs | `<ul class="tabs">` of links, the current one with `aria-current="page"` | Views of one list, each at its own address. |
| Panel and card | `panel` (tinted); `card` (bordered) | A panel holds the page's main form; a card holds a summary that stands apart. Never a card inside a card. |
| Facts | `<dl class="facts">` of `<div><dt>…</dt><dd>…</dd></div>`; `facts-missing` on a missing value | The facts about one record, in fixed cells. |
| List | `<ol class="notes">`; `notes--numbered` for a sequence | Records, one to a row, divided by rules. Numbered only when the order matters. |
| Table | `table-wrap` around a `table`; `num` for figures; `th scope="row"` for each row's name; `table--striped` for long, wide tables | Records with several facts each, in fixed columns. Figures use tabular numerals throughout. |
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
beside a heading are hidden. On a wider screen, the menu wraps onto a second
line before any one link breaks across two. The browser check
(`e2e/browser_check.py`) opens every page at 390 pixels wide and fails if
any page scrolls sideways.

The browser check also prints a warning, without failing, when a page shows
one of the habits above: a menu link broken across two lines, more than
twelve badges on one page, a paragraph wider than about 85 characters, a
page without exactly one `h1`, or a table outside a `table-wrap`. A warning
is advice for the author, who may have a good reason for the page as it is.
