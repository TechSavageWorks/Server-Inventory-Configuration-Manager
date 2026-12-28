# Server Inventory and Migration Manager — Stage Design Standards & Style Sheet

Supplied by the owner on 2026-12-17 (designed in Stitch) as the authoritative UI/UX, CSS and implementation specification for the **Migrations** workspace and the stage design. Rule 314 in `docs/agents/rules/311-320.md` points here. The token values, type scale, spacing, radii and motion in [`stage-design-system.md`](stage-design-system.md) win where the two differ (for example light `success #1C8751` and `warning #A26B10`, which have better contrast). Production uses Segoe UI and Consolas, never Inter or JetBrains Mono.

Where this document conflicts with a standing owner rule, the conflict is listed at the end and is the owner's call; until he decides, the standing rule stays.

---

## 1. Runtime & technical constraints (non-negotiable)

- **Target engine:** Edge / Chrome **109** inside Windows WebView2, running **100% offline**.
- **Zero external assets:** no CDN scripts (no Tailwind CDN, no icon CDNs), no web fonts (`@import` or `<link>` to Google Fonts or remote `.woff2`), no external images or remote stylesheets.
- **Self-contained styling:** plain CSS with custom properties (`:root` for light, `[data-theme="dark"]` for dark). Grid and Flexbox as supported in Chrome 109; no `:has()` and no CSS nesting.
- **Icons:** inline `<svg>` only (`width="14"` or `"16"`, `stroke="currentColor"`, `fill="none"`, `stroke-width="1.75"`, round caps and joins).
- **No browser print/export:** never add `<a download>`, `Blob` export links or `window.print()` triggers inside the UI. (See the conflict list.)

## 2. Color tokens

Every color is a semantic custom property; component rules never hard-code hex values.

### Light (`:root`)

```css
:root {
  --bg: #F3F5F9; --surface: #FFFFFF; --surface-2: #F8F9FB; --surface-3: #F1F4F9;
  --ink: #101828; --ink-2: #475467;
  --line: #E4E8EF; --line-strong: #D0D7E2;
  --primary: #2563EB; --primary-hover: #1D4ED8; --on-primary: #FFFFFF;
  --primary-soft: #E3EBFB; --on-primary-soft: #1E2229;
  --row-selected: #E8F0FE;
  --success: #1C8751; --success-ink: #14532D; --success-soft: #DCFCE7;
  --warning: #A26B10; --warning-soft: #FFF9EA; --warning-ink: #78350F;
  --danger: #DC2626; --danger-soft: #FEE2E2; --danger-ink: #991B1B;
}
```

(The standards draft had `--success: #1D8A52` and `--warning: #D08A14`; the design system's values above are used.)

### Dark (`[data-theme="dark"]`)

```css
[data-theme="dark"] {
  --bg: #0F172A; --surface: #111827; --surface-2: #1E293B; --surface-3: #283247;
  --ink: #F1F5F9; --ink-2: #CBD5E1;
  --line: #283247; --line-strong: #3B4963;
  --primary: #2563EB; --primary-hover: #3B82F6; --on-primary: #FFFFFF;
  --primary-soft: #1E3A8A; --on-primary-soft: #EFF6FF;
  --row-selected: #1E293B;
  --success: #22C55E; --success-ink: #86EFAC; --success-soft: #052E16;
  --warning: #F59E0B; --warning-soft: #451A03; --warning-ink: #FEF3C7;
  --danger: #EF4444; --danger-soft: #450A0A; --danger-ink: #FECACA;
}
```

In this app the rest of the page is darkened automatically by `themeBuild`; these tokens are skipped by it (`SD_TOKEN`) and keep the values above.

### Contrast & surface rules

- **WCAG AA minimum (4.5:1)** for every text/background pair.
- **Tinted pills and badges:** dark ink on soft tints in light mode (`--on-primary-soft`, `--success-ink`, `--warning-ink`, `--danger-ink`), light ink in dark mode.
- **Solid primary fill** (`--primary` with `--on-primary`) only for primary call-to-action buttons (`Next step`, the main action of a dialog or drawer). Never for status pills or stage badges.

## 3. Typography & numbers

- **UI font:** `"Segoe UI", system-ui, -apple-system, sans-serif`
- **Monospace:** `Consolas, "Cascadia Mono", "Courier New", monospace` for IPs, host names where useful, subnet masks, volume paths and throughput.
- **Scale:** app title 13px/600; stage tile count 20px (17px at 800) /700, line-height 1.1; tile label 12px/600; tile caption 11px `--ink-2`; table header 11px/600 uppercase, letter-spacing .04em, `--ink-2`; table and details body 12.5–13px, line-height 1.4; status bar and micro metadata 11px.
- **Tabular numerals** (`font-variant-numeric: tabular-nums`) on counts, `td`, percentages, sizes and times.

## 4. Layout shell & breakpoints

**One list, stages on top. Never one page per stage.** A locked `100vh` shell; only the server table and the details pane scroll.

1. **Top bar:** 40px (38px at ≤1024, 34px at ≤800). App name in full (never "SIMM"), the nav row, theme toggle and global utilities.
2. **Stage strip:** one row of seven equal tiles, `grid-template-columns: repeat(7, minmax(0, 1fr)); gap: 8px; padding: 8px 12px`. Order: All · Discover · Plan · Replicate · Cut over · Verify · Needs you.
3. **Toolbar:** one line (38–42px): search, quick filters, bulk actions. Never wraps at 1024 or 1440.
4. **Server list:** `flex: 1 1 auto; min-height: 180px; overflow-y: auto`. One line per server (36–40px).
5. **Pinned details pane + right Tasks column:** 250–280px tall at 1440×900, 220px at 1024×768, 190px at 800×600. Main area: server header plus tabs `Overview · Drives · Network · Cut over · Activity`. Tasks column 280px at 1440, 250px at 1024, 220px at 800, `border-left: 1px solid var(--line)`: the primary `Next step` button, stage actions, then `This server` utilities.
6. **Status bar:** 24px, `border-top: 1px solid var(--line)`: connection and service health, active jobs, last refresh.

At 800×600 the strip stays one row of seven; captions hide below 960px and tile padding tightens to 6px.

## 5. Components

### A. Seven-tile stage strip
Count (tabular, top left), stage name, short caption (hidden below 960px). The `Needs you` tile is amber (`--warning` / `--warning-soft`) when its count is above 0, and muted (`opacity: .65`, `--surface-2`, no amber) at 0. Selected tile: `border: 1.5px solid var(--primary)`, `background: var(--primary-soft)`, `color: var(--on-primary-soft)`.

### B. Server table & six-segment stage bar
Cells `white-space: nowrap; overflow: hidden; text-overflow: ellipsis`. Selected row: `--row-selected` background and a 3px `--primary` left accent. Stage bar: six segments (Discover → Plan → Replicate → Cut over → Verify → Done), 12–14 × 5px, gap 2px, radius 2px; done `--success`, now `--primary`, needs you `--warning`, pending `--line-strong`.

### C. Details pane & tabs
Tabs `Overview · Drives · Network · Cut over · Activity`; active tab `--primary` text, 600 weight, 2px `--primary` bottom border. Drives: drive or mount, capacity, used, target volume, sync mode, per-drive progress and throughput. Cut over: pre-flight checklist, window and IP mapping summary, final sync and readiness.

### D. Right-docked Tasks column
Always beside the details pane. Top: one solid primary `Next step` button (for example Start replication, Run pre-flight check, Cut over now, Fix 2 blockers). Middle: secondary outlined buttons (`--surface`, `1px solid var(--line-strong)`). Bottom: `This server` utilities (Rescan, View logs, Remove from batch).

### E. Fixes overlay drawer
`position: fixed; top: 0; right: 0; bottom: 24px; width: 410px; z-index: 50`, backdrop `rgba(15, 23, 42, 0.35)`. Never pushes or reflows the table. Header with server name, blocker count and Close; scrollable blocker cards (plain cause, affected part, inline Fix / Retry / Skip); sticky footer with **Re-check all**.

## 6. Motion

Hover and selection: `transition: background-color 120ms ease, border-color 120ms ease, color 120ms ease`. Drawer: `transform 180ms cubic-bezier(0.16, 1, 0.3, 1)`. No decorative motion; only a subtle indeterminate bar or 1.2s spinner while a sync or scan runs.

## 7. Copy, naming & data

Always the full product name. Plain verbs (Discover, Plan, Replicate, Cut over, Verify, Needs you), sentence case. 12-hour local times. Full dotted subnet masks. Fictional data only (`10.x.x.x`, `192.0.2.x`, names like `SQL-PROD-01`).

---

## Conflicts with standing owner rules (owner's call)

1. **No export/print vs. reports in every format.** §1 forbids `<a download>`, Blob export and `window.print()`. The owner's standing rule (2026-12-02) asks for reports in HTML, Word, PDF, CSV and Excel, which the app saves through its own Save dialogs and downloads. Reports keep their exports until the owner decides.
2. **Six-segment stage bar vs. the row step chips.** The owner asked to keep the Copy / In sync / Tested / Cut over / Fixed up chips in every row. The stage bar is added in the Stage column and the chips stay in the State column.
3. **No left tool rail in the mock-up.** Every tool must stay one click away. On Migrations the rail becomes a 44px icon column with a button that shows the names again.
4. **Pane tabs vs. "no hidden actions".** Tabs are allowed because every action stays in the Tasks column; a tab only hides facts, never a button.
