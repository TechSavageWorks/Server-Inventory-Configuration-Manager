# Native Windows interface (development branch)

Owner decision (James, 2026-12-21): the app moves from the Edge / WebView2 window to a native Windows window. It must look and work **identically** to the current interface and lose no feature. It must run on Windows Server 2012 through 2025, on domain and workgroup computers, ship in the same signed EXE and trip nothing in endpoint protection.

This work lives on its own long-lived branch. It is never merged into `release/next` or `main`, and no release is cut from it, until James says so. The web interface stays the shipped interface meanwhile. Plan: https://claude.ai/artifact/4aazJpFB69WDzVKkyySX8B

## Approach (James chose it on 2026-12-21)

Network Toolkit made the same move on 2026-12-05 to 12-08. Its pure-Go toolkit draws every control from the web page's CSS tokens, using only Windows' own drawing DLLs. This app reuses that toolkit.

- `src/app/nativeui`: platform-neutral controls drawn on a `Canvas` (buttons, inputs, selects, menus, tabs, virtualized tables, dialogs, scrolling, split panes, tooltips), flex `Box` layout, the Stage design theme (`theme.go`) and the page's own icon tables (`icons.go`). Tests run on Linux with a recording canvas.
- `src/app/nativeui/win32`: the Windows host. Shapes with GDI+, text with GDI ClearType, into a back buffer; DPI; clipboard; timers; drag and drop. Only System32 DLLs (user32, gdi32, gdiplus, kernel32, dwmapi, ole32, shell32, and shcore where present).
- `src/app/nativeui/engine`: sends the page's own `/api/` requests to the app's local server with the app token (`X-App-Token`), so every check the backend makes applies unchanged. Never add a native-only route that skips a check.

Copied from TechSavageWorks/network-toolkit `internal/nativeui` at commit `91886bfbd3eafba973aca70dea87e9b2349af912`, then changed for this app:

- **Go 1.20.14.** Network Toolkit builds with Go 1.26 (Windows 10 / Server 2016 and later). Here `go120_compat.go` supplies `min` and `max`, and no package may import `slices`, `maps`, `cmp` or `iter`.
- **Server 2012 and 2012 R2 DPI.** `EnableDPIAwareness` falls back from per-monitor v2 to shcore per-monitor (2012 R2) to `SetProcessDPIAware` (2012). `Window.dpi` falls back from `GetDpiForWindow` to `GetDpiForMonitor` to the screen DC's `LOGPIXELSX`.
- **Theme** is the Stage design token set (rule 323); `TestThemeMatchesTheCSSTokens` fails when `index.html` changes a token.
- **Icons** come from the page's `uiIconPaths` and `vmIconPaths` (16-unit view box, 1.4 stroke). `vmIconPaths` entries are stored as `vm:<kind>`.
- **Token header** is `X-App-Token`, as the page's XHR wrapper sends it.

## Rules for native screens

- Match the web page pixel for pixel at 100% (sizes, padding, colors, fonts, states, keyboard, right-click menus). Read the page's CSS and JavaScript for the screen first, and follow every owner rule in `docs/agents/` for it.
- Drawers, opening windows and tabs animate gently, as the web interface does (rule 356, PR 1197), and skip the animation on slow systems, over Remote Desktop and when Windows' "Show animations" setting is off (James, 2026-12-21). `nativeui/motion.go` has the same kinds and times (drawer 180 ms slide 24 px, window 160 ms settle 6 px, menu 120 ms, tab fade 140 ms, `cubic-bezier(0.16, 1, 0.3, 1)`), opening only, the same Automatic / On / Off policy and the same stutter rule (three of the last six openings with a frame gap over 70 ms). Set an overlay's `Motion`; wrap switched content in `ui.Enter`. Until PR 1197 reaches main, the native window works out the host reason itself (`nativeMotionHostReason`); afterwards it reads `motionHost` and the `motion` setting from the backend.
- UI code runs on the window thread only. Backend calls run in goroutines and come back through `Window.Post`.
- Never hold all rows or all text in widgets: tables and text views are virtualized.
- The parity check (stage 4) fails while any `/api/` route the page calls has no native caller.

## Stages

1. Foundation: toolkit on Go 1.20 (done), native main window shell (top bar, left bar, status bar, light and dark) behind a hidden switch, web window still the default.
2. Shared patterns: one-line list with pinned headers, details pane, right drawers, wizard step bar and footer, tick-box confirmations, warnings with fix button, Check now.
3. Areas in parallel: Discovery and Hosts; Build & Move; Build; Reports; Settings, updater, consoles, logs and remaining dialogs.
4. Parity gate: route coverage and screenshot comparison against the web page at 1024x768, 1366x768 and 1920x1080 in both themes.
5. Signed builds on Server 2012 R2, 2016, 2019, 2022 and 2025 lab VMs, domain and workgroup, and on a SentinelOne machine.
6. Switch-over only when James says so.

## Measuring the page

- Reference values come from Playwright on `docs/demo/index.html` at 1366x768, read with `getComputedStyle` and `getBoundingClientRect`.
- For dark references, switch with the status bar's theme toggle (`#statusTheme`). That runs `themeBuild`, which writes the dark twin of every light color in the page's first stylesheet; setting `data-theme` by hand skips it and gives wrong colors. `DarkTwin` in `src/app/nativeui/darktwin.go` is the same mapping, checked against the page's function.
- Many sizes scale with the window through `--fz` and `--sp` (both 0.82 and 0.7 up to about 1920x1080). `Ctx.Fz` and `Ctx.Sp` give the same values.

## Where the native window differs from the page on purpose

These are page layout faults at 1366x768; the native window does not copy them.

- **Network now** (`.sd-status-bw`): the page's pill is 26.6 px high in a 24 px status bar and its panel opens below the pill, off the bottom of the window; the status bar's end also runs past the right edge, hiding Keyboard shortcuts. The native pill keeps inside the bar, and its panel (`NetNow`, `.bw-body` look) opens above the pill when there is no room below.

## Results so far

- 2026-12-21, Server2025 (Windows Server 2025 24H2, build 26100), commit a0b136c, Go 1.20.14: `go vet` and every `nativeui` test pass; the real GDI renderer drew the three frame previews; the native window opened with `SIMM_NATIVE_WINDOW=1`, switched areas, opened the left bar, switched to dark (title bar included) and exited in 0.17 s on close. Not yet checked: first window took 8.3 s to appear (first start of a new EXE, not yet profiled), real mouse hover and smoothness (no one was signed in to the desktop), scaling above 100%, Server 2012 R2.
- The top bar's search icon is the page's own `cmdPalette` icon, slash included, so it stays.
- 2026-12-21, Server2025, commit 8770d85: the native window appears 0.96 to 1.33 s after launch, against 2.24 to 4.69 s for the normal Edge window (three runs each). The 8.3 s did not recur and its cause is unproven (new EXEs took 1.27 to 1.57 s on first launch). About 0.75 s of every start was the app waiting for a hidden PowerShell to report its version, which the page only displays; it is now read in the background. Not yet seen: the opening animations on a watched screen.

### Server 2025, 2026-12-21 (commit d37284b)

- go vet clean, all nativeui tests pass, GDI previews drawn, EXE builds.
- Native start: 0.21, 0.19 and 0.22 s to the window (was 0.96-1.33 s; the PowerShell version is now read in the background). Each close exited within 0.04 s.
- Animations, forced on in a test window over a 200-row list: drawer and tab fade ran about 8 frames 28 ms apart (worst 40 ms), half the intended rate. The 16 ms timer fired on every second 15.6 ms tick; the frame timer is now 10 ms (next tick, about 64 a second). Not yet re-measured.
- Over Remote Desktop, Automatic keeps animations off on purpose.
- The gray (#212121) wizard and drawer fill in dark is the page's own (its themeMap turns #fff into #212121); the web page shows the same.
- Fixed after this run: list rows and lines reach the right edge when nothing scrolls; the details pane's task column shows a scroll thumb when its tasks do not fit.
- Still open: uneven small-text spacing in GDI, 1 px text height differences, the dark About "i" and Details link contrast (compare with the page).

## Screens built

- **Build & Move > Jobs** (`src/app/nativeui/screens/jobs_*.go`): reads `GET /api/servers` every 4 s while it shows, as the page does (asLoad). Ported: the stage tiles and their counts (AS_STAGES, asStageOf, asNeedsYou, buckets), the State and Moved by filters, the text filter, the columns Server (with role badges), How it moves, Stage (six-step bar), Now, Last copy and Wave / plan, the stage path, and the details pane's facts. Sync now, Pause, Resume and Cancel scheduled cutover post `{action, keys}` to `/api/servers`. Cut over… opens the page's Cut over form as a right-side drawer (when, gap between waves, the wave preview, a tick-box confirmation) and posts the same body as asRun; the first wave's time is typed as 2026-12-22 6:00 PM until the native date picker exists. Set wave, Test failover and End test have their drawers too (the test network comes from /api/plans switches). Install agent posts `/api/repl/push` (servers prefilled from the rows' hosts, password cleared once sent). Create replication jobs posts `{action: "createjob", keys, template}` with the page's template: this computer (Browse through `/api/repl/local`, rule 199's automatic folder) or another host's receiver (Find receivers through `/api/receivers/find`, Use this receiver fills address and thumbprint), interval, alert, services to stop per source with No services need to stop, bandwidth and business hours, compression and the cutover options. The Now column follows asRowState: a running round stacked as its step, a thin bar and the percentage, speed and time left (mpLivePhase for live rounds), a status chip for rows without a step strip, and the row's few words (asRowHint, then the job's shared cutover readiness); Last copy shows the page's check or "!" for how the last round read the disks. The Jobs | Servers switch shows the Servers view (sdServersRender): one row per server name with its role, connection dot, jobs, newest copy and what it needs; clicking one shows its first row in the details pane. A replication job's details show the page's meta strip (rounds, recovery point, sent, readiness, cutover), its disk cards (driveDiskMetrics as the Stage design pane draws them) and the Network speed, Hard errors and in-use files boxes; other rows show the page's facts (wave, moved by, last copy, next sync, cutover, details). Still to port: drives copied as files by a live target move (drivePairMetrics, from /api/repl/volsync), the Drive Inspector drawer a card opens, the row fix buttons that need windows not ported yet (sign in again, clean up leftovers, network map, read again, placement), a plan VM's other running work (rowWork, from /api/plans), the Select services… picker and the agent version check (mcBulk) in Create replication jobs, the Install agent sign-in helper, Plan settings' New plan, Change settings, Cutover actions, Boot order and Replica checks windows and its wave checks drawer, the Discovery SQL and DC findings in the wave checks, and History's Export report… (shown disabled with a tooltip). History (the toolbar button) opens as the page's pane drawer over the list and reads `GET /api/history/migrations`: the five total tiles, the text, Kind, State and Errors only filters (mhMatchesFilters), the migrations list (name with its state badge and route, kind, syncs, total time with drive time, last sync, errors, cutover estimate; every column sorts) and, for the picked migration, `?key=` details: the six tiles, the cutover estimate, time per drive, recorded errors (mhCollectAllErrors, first 80) and sync runs. Plan settings (the toolbar button) opens the same way and reads `GET /api/plans`: the plan picker with each plan's state and cut-over count, the settings line, the advice, the eight counts (each shows that plan's VMs in that state in the Jobs list with the page's filter bar and Show all, rule 356; a 0 count is gray and does nothing), Sync all now (with mpSyncText's answer), Pause or Resume the whole plan (a tick-box confirmation when cutovers are scheduled), Delete plan (tick box) and Ready to cut over? with each wave's Go, Check first or Not yet (mpGoChecks). A failed row explains its error with the page's own catalog (errorCatalog, read from index.html at start like the icons, so the wording never drifts) and shows its fix button in the row after the hint and in the details pane: Copy this VM again now for a plan VM whose failure a new copy fixes, and Resume and cut over now (tick-box confirmation) for an overdue cutover. Columns… opens the page's Columns of Jobs dialog (How it moves, Stage, Last copy, Wave / plan, and the Next sync and Cutover columns that are off by default); the choice goes to the page's own remembered places (ui-place.json through /api/ui-place, read first so every other remembered place is kept), so both windows show the same columns. The Jobs or Servers view is remembered there too (pick.migView). Write reports… opens the page's five-step dialog (srOpen) and posts the same bodies to `/api/servers/report`: Reports (nothing ticked; Select all, Select none and Pick last time's; grouped Migration, Environment, Operations and audit, with For and Needs lines), Options (environment, dates, detail, grouping, sort, charts, title, prepared for and by, theme, Color, the logo with Browse… through `/api/pick`, notes), Formats, Preview (one tab per report; the cover, facts, tiles, the first 12 sections and 25 rows per table in the report's own colors, with the preview row filter) and Written (Open and Save as… per file through `/api/open` and `/api/report/savecopy`, Open folder). Formats, reports and options are kept in the page's remembered places (place.reports, dates left out), so both windows remember the same choices. The preview's section jump list and Expand or Collapse all are left out because every section shows open (no folds, owner rule 2026-12-18). Ticking several rows shows "N servers selected" with every bulk action and how many rows each applies to (asActs); the ones without a form run at once.
- Opening the native window: set `SIMM_NATIVE_WINDOW=1`; pick Build & Move, then Jobs in the left bar.

### Server 2025, 2026-12-21 (commit 269988c)

- Drawer animation 11 frames per opening, 18 ms typical and 32 ms worst gap (was 8 frames, 27/39 ms); full repaint 8 ms for the page alone and 17 ms with a drawer (was 15 and 26 ms) after rectangle fills stopped using GDI+ antialiasing. Tab fade 16/24 ms.
- The live Jobs screen opened and drew correctly with an empty data folder (that server has no jobs); the made-up jobs drawn by the Windows code looked right. Fixed after the run: a disabled primary task is gray, and an action's refusal stays at the top of the details pane.
- Not yet seen with real jobs or live copies.
