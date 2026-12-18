---
name: "Stage Design — Server Inventory and Migration Manager"
description: "High-density, offline-ready Windows desktop design system for the unified Migrations workspace in Server Inventory and Migration Manager."
---

## Overview

The **Stage Design** system powers the unified **Migrations** workspace of **Server Inventory and Migration Manager**, an offline Windows WebView2 desktop administration console running on Edge/Chrome 109. Designed for MSP engineers orchestrating dozens of concurrent server and VM migrations (VMware, Hyper-V, physical Windows/Linux to Hyper-V, Scale HyperCore, Nutanix, or Proxmox), the interface prioritizes **instant scannability, zero-chrome efficiency, and calm operational clarity** over decorative flair.

The aesthetic is **Corporate / Modern Utility**: crisp 1px hairlines, tonal surface separation, restrained cobalt-blue primary actions, and strict tabular alignment across high-density tables and live progress strips.

## Colors

The palette uses a cool slate-tinted canvas (`#F3F5F9` in Light, `#0F172A` in Dark) paired with crisp white or deep slate surfaces, and a focused cobalt blue (`#2563EB`) reserved strictly for primary calls to action and active stage selection. Status colors (`success`, `warning`, `danger`) use high-contrast ink on soft tinted containers—never solid fills on status badges.

- **Primary (`#2563EB`):** Reserved exclusively for primary CTA buttons (`Next step`, `Re-check all`) and active selection borders.
- **Surface Hierarchy:** Three neutral surface tiers (`surface`, `surface-2`, `surface-3`) separate the main table, the Stage Strip, and the bottom details/tasks pane without heavy shadows.
- **Semantic Status:** Green (`success`) marks completed stages and healthy syncs; amber (`warning`) marks `Needs you` blockers (muted when count is `0`); red (`danger`) marks critical failures.

```yaml
colors:
  light:
    bg: "#F3F5F9"
    surface: "#FFFFFF"
    on-surface: "#101828"
    surface-2: "#F8F9FB"
    on-surface-2: "#101828"
    surface-3: "#F1F4F9"
    on-surface-3: "#101828"
    ink: "#101828"
    ink-2: "#475467"
    line: "#E4E8EF"
    line-strong: "#D0D7E2"
    primary: "#2563EB"
    primary-hover: "#1D4ED8"
    on-primary: "#FFFFFF"
    primary-soft: "#E3EBFB"
    on-primary-soft: "#1E2229"
    row-selected: "#E8F0FE"
    success: "#1C8751"
    success-soft: "#DCFCE7"
    on-success-soft: "#14532D"
    warning: "#A26B10"
    warning-soft: "#FFF9EA"
    on-warning-soft: "#78350F"
    danger: "#DC2626"
    danger-soft: "#FEE2E2"
    on-danger-soft: "#991B1B"
  dark:
    bg: "#0F172A"
    surface: "#111827"
    on-surface: "#F1F5F9"
    surface-2: "#1E293B"
    on-surface-2: "#F1F5F9"
    surface-3: "#283247"
    on-surface-3: "#F1F5F9"
    ink: "#F1F5F9"
    ink-2: "#CBD5E1"
    line: "#283247"
    line-strong: "#3B4963"
    primary: "#2563EB"
    primary-hover: "#3B82F6"
    on-primary: "#FFFFFF"
    primary-soft: "#1E3A8A"
    on-primary-soft: "#EFF6FF"
    row-selected: "#1E293B"
    success: "#22C55E"
    success-soft: "#052E16"
    on-success-soft: "#86EFAC"
    warning: "#F59E0B"
    warning-soft: "#451A03"
    on-warning-soft: "#FEF3C7"
    danger: "#EF4444"
    danger-soft: "#450A0A"
    on-danger-soft: "#FECACA"
```

## Typography

Because the production Windows console runs **100% offline in Edge/Chrome 109**, the compiled app uses native Windows system fonts (`Segoe UI` and `Consolas`) with zero external font requests, and inline `<svg>` icons (`14px` or `16px`, `1.75px` stroke). For design-system token validation and Component Kit browser previews, **Inter** substitutes for `Segoe UI` and **JetBrains Mono** substitutes for `Consolas`.

- **UI Font:** `Inter` (preview) / `Segoe UI` (offline WebView2 production) for crisp legibility at `12px`–`20px`.
- **Monospace Font:** `JetBrains Mono` (preview) / `Consolas` (offline WebView2 production) for IP addresses, dotted subnet masks, volume paths, and throughput metrics.
- **Tabular Numerals:** `font-variant-numeric: tabular-nums` is mandatory on all stage counts, percentages, disk capacities, and timestamps.

```yaml
typography:
  display-count:
    fontFamily: "Inter"
    fontSize: 20px
    fontWeight: 700
    lineHeight: 22px
    letterSpacing: -0.2px
  headline-sm:
    fontFamily: "Inter"
    fontSize: 15px
    fontWeight: 600
    lineHeight: 20px
  title-sm:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 600
    lineHeight: 18px
  body-lg:
    fontFamily: "Inter"
    fontSize: 14px
    fontWeight: 400
    lineHeight: 20px
  body-md:
    fontFamily: "Inter"
    fontSize: 13px
    fontWeight: 400
    lineHeight: 18px
  body-sm:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 400
    lineHeight: 16px
  label-lg:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 600
    lineHeight: 16px
  label-sm:
    fontFamily: "Inter"
    fontSize: 12px
    fontWeight: 600
    lineHeight: 16px
    letterSpacing: 0.3px
  mono-sm:
    fontFamily: "JetBrains Mono"
    fontSize: 12px
    fontWeight: 400
    lineHeight: 16px
```

## Layout & Spacing

The workspace uses a locked `100vh` desktop application shell (`overflow: hidden` on the document body) with internal scrolling only inside the server table and the bottom details pane. A `4px` base step governs all micro-spacing and panel gutters.

- **One List, Stages on Top:** A single 7-tile Stage Strip (`grid-template-columns: repeat(7, minmax(0, 1fr))`) sits above a one-line toolbar and one-line-per-server table.
- **Pinned Bottom Details + Right-Docked Tasks:** The selected server's tabbed details (`Overview`, `Drives`, `Network`, `Cut over`, `Activity`) sit beside a fixed-width right-docked `Tasks` column (`280px` at `1440px`, `250px` at `1024px`, `220px` at `800px`).
- **Responsive Breakpoints:**
  - `1440×900`: Standard desktop (`40px` top bar, `270px` details pane, full stage tile captions).
  - `1024×768`: Compact desktop (`38px` top bar, `220px` details pane, tightened `8px` strip gap).
  - `800×600`: Minimum console (`34px` top bar, `190px` details pane, stage tile captions hidden below `960px` while keeping all 7 tiles on one row).

```yaml
spacing:
  gutter-xs: 4px
  gutter-sm: 8px
  gutter-md: 12px
  gutter-lg: 16px
  gutter-xl: 24px
  pane-padding: 12px
  row-height: 40px
```

## Elevation & Depth

Depth is communicated through **Low-Contrast Hairline Outlines (`1px solid var(--line)`)** and **Tonal Surface Tiers**, never heavy drop shadows. Only the `Fixes` overlay drawer (`position: fixed`, `410px` wide) uses a subtle backdrop scrim (`rgba(15, 23, 42, 0.35)`) and a crisp left border to float above the workspace without reflowing the table.

## Shapes

Sharp, disciplined corner radii reinforce the technical desktop console feel without looking severe.

```yaml
rounded:
  xs: 2px
  sm: 4px
  DEFAULT: 6px
  md: 8px
  lg: 10px
  full: 9999px
```

## Motion & Micro-interaction

Motion is crisp, fast, and strictly functional. Hover and selection transitions complete within `120ms` so keyboard/mouse triage feels immediate. Overlay drawers slide in over `180ms` with deceleration easing. No decorative or looping animations exist; only active syncs or scans display a subtle progress indicator.

```yaml
motion:
  state-change:
    duration: 120ms
    delay: 0ms
    timingFunction: ease
  drawer-enter:
    duration: 180ms
    delay: 0ms
    timingFunction: cubic-bezier(0.16, 1, 0.3, 1)
```

## Voice & Content Strategy

- **Tone:** Direct, calm, and operational. State facts and exact next actions without enterprise fluff.
- **Product Naming:** Always write **Server Inventory and Migration Manager** in full; never use the acronym `"SIMM"` in the UI.
- **Stage & Action Labels:** Sentence case everywhere (`Cut over`, `Needs you`, `Start replication`, `Run pre-flight check`, `Re-check all`).
- **Time & Network Formats:** Use 12-hour local time (`2:14 PM`, `Today 9:40 AM`), full dotted-decimal subnet masks (`255.255.255.0`), and fictional private/documentation IP ranges (`10.x.x.x` or `192.0.2.x`).

## Components

Component implementations live as individual HTML sticker sheet files in
`components/`. Each file contains the canonical, styled HTML components with
`<!-- COMPONENT: name -->` comment markers. Read each file before use.

- **Button** → `@components/button.html` — `button-primary`, `button-icon`, `button-with-icon`
- **Card** → `@components/card.html` — `card-elevated`, `card-action`, `card-interactive`, `card-interactive-2`
- **Drawer** → `@components/drawer.html` — `drawer-left`
- **Table** → `@components/table.html` — `table-standard`, `table-interactive`, `table-selectable`
- **Tabs** → `@components/tabs.html` — `tabs-horizontal`, `tabs-with-icon`
