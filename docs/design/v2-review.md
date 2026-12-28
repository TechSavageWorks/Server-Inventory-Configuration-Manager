# V2 design review (2026-12-17)

Review of the proposed "SIMM V2" spec and its 12 Stitch concept screens against SIMM 3.6.9.
Full page with screenshots: https://claude.ai/artifact/CVpoyViAQPySUDiBSLWN3N (private to the owner).
Nothing here is decided or built; the owner chooses the next step.

## Verdict

Adopt V2's visual polish and its best screens inside the current shell, one pull request at a time.
Do not rebuild the app as five top-level stage pages.

## Adopt

- Overview home screen: stage strip (each tile filters Plans), active plans with progress, Needs attention, target capacity.
- One app-wide Fixes drawer with a status-bar count; each item has its fix button, Re-test and Open in Plans.
- Drive inspector: waiting in-use files grouped by the service or process holding them, in the job's pinned details pane.
- Muted zero-count tiles; dark text on tinted pills (4.5:1); nowrap buttons; 120 ms hovers, 180 ms drawers.
- Discover readiness counts beside the source filter.
- Cutover review step: checklist beside the test-failover boot log.

## Adapt

- Stage names (Discover, Plan, Replicate, Cut over, Verify) as Plans filters, not pages.
- Per-server target mapping in the plan row's details pane.
- Source vs target parity report in every report format.
- Post-boot checks beside every console type.
- Settings grouped into five categories.

## Already in 3.6.9

Ctrl+K command palette, light/dark toggle, inline fix buttons (rule 136), Test failover / Cut over / Roll back,
the "Manual & specialized tools" fold, tabular numbers, reduced motion, and a Needs attention filter in Plans.

## Do not adopt

- Five stage pages: conflicts with "every job has one home, its Plans row".
- Top stage bar: loses Cut Over and Audit at 1024x768 (rule 19).
- Wrapping rows and row-click drawers in place of one-line rows, the pinned details pane and Tasks (rules 105, 137, 152, 245).
- Server pill switcher on Replicate (no All view; does not scale past a few servers).
- Centred fixed-width layout (wasted width).
- Wave wizard with its own step layout and a "Back to" detour (rule 124).
- "Admin" role chip and "1-click rollback guarantee, 72 hours, under 60 seconds" wording (not backed by the app).
- Dropping tools the spec does not mention: live-target moves, agent/receiver push from the admin PC, non-Hyper-V targets,
  Hyper-V/Linux/KVM sources, continuous replication and failback, Collection and Report Viewer (rule 1 baseline), Restore,
  Alerts, Backups and identity, Recorded hosts, CLI/REST/SNMP.

## Technical notes

- The concept HTML loads Tailwind's CDN script, Google Fonts and Material Symbols at run time. The app must work offline.
- Tailwind 3 compiled to plain CSS works on Chrome/Edge 109 (Server 2012). Tailwind 4 needs Chrome 111+ and must not be used.
- The spec's data types are view models only; the real plan, job, agent and receiver records stay as they are.

## Suggested order

1. Overview home screen.
2. Fixes drawer and status-bar pill.
3. Drive inspector in the job details pane.
4. Visual tokens pass with a pill-contrast workspace check.
5. Stage filters on Plans, parity report, cutover review layout.

## A better version of the stage idea

The stage pipeline itself is sound. The problem is one page per stage and a 3.5.50 base. Keep the stages as a strip
and filter over one Migrations list: one row per server with a six-segment stage bar (Discover, Plan, Replicate,
Cut over, Verify, Protect), progress and status in the row, and a pinned pane with a tab per stage plus Tasks.
Clickable mockup: `v2-pipeline-mockup.html` (fits 1024x768 and 800x600). It maps onto the current Plans list: step chips
become the stage bar, the Overview counts become the tiles.
