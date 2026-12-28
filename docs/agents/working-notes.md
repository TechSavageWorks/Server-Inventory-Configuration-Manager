# Working notes from AGENTS.md

Everything in `AGENTS.md` that was not a numbered rule or release preparation history, moved word for word on 2026-12-15 under its original section heading. These notes still apply; `AGENTS.md` keeps a short summary of the build, release and layout parts.

## Standing release rules

Follow the [shared release standard](https://github.com/TechSavageWorks/.github/blob/main/docs/CROSS_AGENT_HANDOFF.md#standing-release-rules) for every release. Where this app ships on Windows, build, validate, sign as required, publish, and verify its Windows release before starting the related README, tour, screenshots, or demo. Required release metadata stays in the release path. For apps without a Windows deliverable, ship the primary deliverable first.

Reduce runner wait, reuse only matching verified results, cache pinned dependencies and compiler outputs where safe, and run independent work in parallel. Aim for 5–8 minutes from release start to verified publication where feasible, without skipping required tests, signing, or platform checks.

Read this file and DEVELOPMENT_HANDOFF.md before making changes.

## Primary application baseline

- Maintain the Windows portable executable, Server-Inventory-Configuration-Manager.exe.

- The user-confirmed functional and visual baseline is Server Inventory & Configuration Exporter GUI v3.0.10.

- The original source ZIP's bundled EXE is byte-identical to the uploaded baseline. See docs/verification/baseline-verification.json.

- The v3.1.0 PS1 application was a mistaken product direction. It is historical only. Never use its UI, collector extraction, or build workflow as the executable baseline.

- v3.2.0 introduced executable updates. v3.2.1 restored direct original-source build inputs and hardened the updater. Maintain v3.2.10 or newer, including locked-target cleanup, guest browser isolation and profile-scoped shutdown.

- Public source and releases: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager

- Public executable feed: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/latest/download/update-manifest.json

- Target Windows x64; Go 1.20.14 retains the broad Windows Server 2012+ target. Older Windows versions still require field validation.

## Release priority: Windows first

- Build, validate, sign, publish, and verify the Windows executable before starting the application tour or README updates for that release. Treat the tour, README, screenshots, and browser demo as a separate follow-up after publication; they must not delay a ready Windows release. Keep required release notes, signing, updater checks, and all existing release gates intact. See rule 81.

## Build and validate

Use Go 1.20.14, Python 3, and Windows PowerShell for build validation. The updater itself has no PowerShell/runtime dependency. The original inventory engine still uses built-in Windows PowerShell with the baseline process-scoped collector invocation.

1. Run npm ci --prefix scripts/icon-tools and node scripts/build_icons.cjs --check. Run python tests/test_icon_source.py. After an approved edit to the Illustrator master, update the source-identity fixture and run node scripts/build_icons.cjs to regenerate PNG/ICO/hash metadata, then review. Do not embed a raster image inside the SVG. The renderer is build-time only.

2. Run python scripts/embed_report_renderer.py --check and python scripts/verify_baseline.py. After editing reporting sources, run python scripts/embed_report_renderer.py before validation. Do not remove or relabel the original renderer/hash.

3. Run scripts/Test-Report.ps1 to generate synthetic HTML/Word and the exact old-renderer negative control without executing inventory commands. Run scripts/test_report.cjs with Playwright/Edge against the production CSP and actual app HTML. Check data parity, summary priority, collapsed search, print-all/state restoration, escaping, no external requests, offline/no-script/mobile behavior and old/new viewer compatibility. Fixtures must exist before Go endpoint tests.

4. Run python scripts/build_resources.py --version <source-version>.

5. Run scripts/Test-Source.ps1.

6. Build the stable GUI EXE with go build -trimpath and Windows GUI subsystem flags.

7. Run scripts/Test-Binary.ps1, go test -v ./..., and go vet ./.... Build the EXE before Go tests; malicious-download tests use those actual bytes.

8. Run scripts/Test-UpdateInstall.ps1. It launches the real GUI and requires real health confirmation.

9. Run scripts/test_ui_shutdown.cjs with Playwright and Edge. Its actual v3.2.3 HTML fixture must reproduce the prior status-0 popup, while the fixed page must have zero unexpected dialogs and no requests after accepted shutdown. Native Go tests must close a real modal app window without the launcher PID and preserve a separate profile. The published-upgrade test must assert the old profile processes are gone, inspect the actual new browser guest/extension/sync flags, and never blanket-accept dialogs.

10. Run scripts/Build-ReleaseManifest.ps1. Write UTF-8 JSON without a BOM so older executable updaters can parse it.

## Release and handoff

- Source changes reach `main` in one batch from `release/next` (rule 57). Validate source CI first, then change release/VERSION in a separate publication commit. Open its pull request only after the batch is in `main`: opened earlier, it seems to hold the whole batch, and every long check runs again (45 minutes for a Windows move in a VM, 3.6.72).

- Use a new tag/version only. Never replace assets, releases, or tags that have already been published.

- Repository move (2026-12-05, owner: the repository moves from the TechSavage1989 user account to the TechSavageWorks organization, same name). The updater accepts both owners and nobody else: `repositoryOwners` and `repositoryURLOwner` (`update_channel.go`, untagged) check a manifest's release and asset URLs exactly as before, under either owner, and both under the same one; the Test channel's release listing may follow GitHub's API redirect to `/repositories/<id>/releases` (`isReleasesAPIURL`, allowed in `newUpdateHTTPClient` only when the first request was that listing), while manifests and downloads stay on the release host allowlist. `repositoryURL`, `updateFeedURL`, `testReleasesURL`, `scripts/Build-ReleaseManifest.ps1` and the release scripts name TechSavageWorks since 3.5.12 (3.5.11 was the first release that accepts both owners), but the manifest's `release_url` and `asset.url` keep TechSavage1989 (`$manifestOwner`), because 3.5.10 and older accept only that owner in a manifest (3.5.12's TechSavageWorks manifest left them without an update; its published-upgrade check from 3.5.8 failed) and GitHub redirects those addresses; installs of 3.5.10 and older read the old feed address, which GitHub redirects, so keep accepting both owners. Tests: `TestRepositoryURLsAcceptBothOwnersOnly`, `TestReleasesAPIURLAllowsOnlyTheListingUnderEitherOwner`, `TestValidateManifest`, `TestUpdateRedirectsAfterTheRepositoryMove`, `TestUpdatesKeepWorkingAfterTheRepositoryMove`. The release environment's Azure federated credential matches `repo:<owner>/<repo>:environment:release`, so it needs the new owner's subject after the move before signing works.

- Ship both the byte-preserved Illustrator master and safe runtime SVG, each with its SHA-256, alongside the EXE. Keep the deterministic ten-size CSS-to-inline visual parity and hostile-input converter tests required in CI. Use the production applicationPageCSP in browser rendering tests. Permit same-origin application images while keeping remote images blocked; do not broaden the separate report policy. scripts/test_icon_render.cjs must reproduce the old data-only policy failure and prove the header SVG decodes. Native tests must match every compiled icon frame against the SVG-derived ICO and exercise Windows shell extraction. The published test verifies the SVG/PNG/favicon responses and loaded header image.

- The workflow uploads all assets to a draft, publishes it, and verifies public downloads/feed. Include Report-Preview.png and its checksum, generated by the real report renderer using synthetic data. Never publish collected customer inventory. New report styling applies to newly generated HTML; existing files remain readable through the legacy-compatible viewer.

- Its separate Windows job runs the published previous executable (currently v3.5.11) through Download and Install and restart into the new release, then verifies native health, settings, shortcuts, scheduling, cleanup, and rollback.

- Record exact tag/commit, asset hash, CI links/results, and testing limitations in DEVELOPMENT_HANDOFF.md and docs/VALIDATION.md.

- Do not call headless probes, helper-only tests, or cross-compilation a successful interactive Windows upgrade.

## Durable repository layout

Keep root limited to README, AGENTS, DEVELOPMENT_HANDOFF, go.mod, go.sum and repository configuration plus the established directories. go.sum joined the root on 2026-11-11 with the first module dependency (the WebView2 built-in window); Go requires it beside go.mod. Do not add root-level source, assets, reports or release notes. Production Go files and their embedded input names live together in `src/app/`; package tests remain there. Build with `go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/Server-Inventory-Configuration-Manager.exe ./src/app`. Generate resources into that package. Keep build outputs in ignored `build/` or `dist/`. Run `python scripts/check_layout.py` and existing validation before commits. New root exceptions require an explicit layout decision and corresponding guard update. Preserve logical filenames/hashes in provenance JSON; active icon paths are resolved relative to `src/app`, original archived paths relative to repository root.

## Repository standards (all contributors and AI tools)

This repository follows the shared TechSavage1989 standard in [`docs/REPOSITORY_STANDARDS.md`](../REPOSITORY_STANDARDS.md), the same file in every app repository. Read it before changing anything. In short:

- **README:** centered header (real icon, one `<h1>`, tagline, quick links Download · Get started · Features · Screenshots · Updates · Development, hero image), then the standard section order. Update it in the same pull request as any user-visible change. Since 2026-12-06 the README is a short front page and the full detail (the whole feature table, every screenshot, each tool's walkthrough, every setting, and the icon, renderer and layout notes) lives in `docs/USER_GUIDE.md`, which uses `images/...` paths and links back with `../`. Rule 81's README updates go to the guide, and the README only when a front-page fact changes; keep the README's links to guide anchors (for example `#migration-and-replication-1`, the second heading of that name) working when you rename a heading. `docs/USER_GUIDE.md` is in `scripts/ci_fingerprint.sh`'s list of files no Windows test reads.

- **Screenshots:** real captures with fictional data in `docs/images/` (`hero.png` + kebab-case names). Recapture any screenshot a UI change makes stale, in the same pull request.

- **Layout:** compact root; respect the root allowlist and checks above. Never commit build output, binaries, archives, logs, caches or secrets.

- **Branches:** short-lived `feat/` `fix/` `docs/` `chore/` `release/` branches, one focused change per pull request, merge only on green checks, delete the branch after merging.

- **Instructions:** this file is the single source of project rules for every tool; `CLAUDE.md` imports it. Add new rules and gotchas here.

The update feed and in-app update banner show the first three `- ` bullets of `docs/release-notes/<version>.md` as plain text, so keep those three bullets free of Markdown emphasis, links or code formatting (3.4.7's **bold** showed its asterisks). `python scripts/check_release_notes.py` (CI `quick`) fails on Markdown in them from 3.4.8 on, `Build-ReleaseManifest.ps1` strips bold, links and backticks when it writes the feed, and the application strips them again when it reads one (`updatePlainNotes`, `update_notes.go`).

README application screenshots in `docs/images/` are captured from the real `src/app/index.html` with the production CSP and synthetic `/api/state` responses at 1440 px wide (1000 px tall unless the existing image is shorter). The interface switches to its compact layout (no update notes, no status bar note) at 720 px of height or less, so use at least 760 px when those should show. `report-executive-summary.png` is the published release's `Report-Preview.png` (real renderer, synthetic data); refresh it after each release that changes the report.

Where this file's project-specific rules differ from the shared standard, this file wins; an enforced check script wins over both.

## File drive health

The NTFS journal success summary in volincrement_windows.go can also appear in saved plans. Keep driveNoteNeedsReview in src/app/index.html and the successful NTFS journal browser case in scripts/test_workspace.cjs in sync with that format. Only a complete success summary is informational. Other drive flags and appended warnings still count.

## Windows file copy capacity

For a system drive copied as files (rules 215 and 226), use `vsSystemFacts.space` in place of the original volume-growth credit. Read the source volume's allocated VSS storage before choosing the method. Deduct it only from raw volume usage. A prior file listing already excludes shadow storage. The target measures the existing job's staging directory on selection or drive read, outside the plan lock. Never credit an entire volume, another job, a redirected directory or a second hard link. Credit only the payload and keep the growth and swap reserves. Use the receiver's decision for Job checks. Preserve the existing mapping when a refresh finds a capacity shortage. An older detached copy needs comparison before quick journal copies resume. Keep the low-space and final-copy checks in force.

## Slow disk inventory and paused Windows files

Use `DiskLayout` for the replication job editor only. Keep full source volume and shadow readings for capacity checks and drive reports. Progress polling needs only the plan. Ask for destination inventory when editing, retain the last choices for that target while polling, and block stale disk saves after a failed read. The `reconnect-system` action requires the original paused file-only job. Reconfirm it on the source before and after measuring the existing target folder. Preserve the other mappings, pause, growth and recovery safeguards, and compare the files before using any journal shortcut.

## Migration roadmap handoff

For migration and replication work, read [the live plan](../MIGRATION_PLAN.md) and the linked baseline after DEVELOPMENT_HANDOFF.md. Check the active PR, its exact head and CI before resuming. Keep the plan, handoff and issue #847 synchronized at implementation, test, merge and verified release boundaries. Record limitations and the next action. Keep the original assessment as a dated snapshot.

## Cloud agent handoffs

For Claude Code and Codex Cloud, follow the [shared handoff standard](https://github.com/TechSavageWorks/.github/blob/main/docs/CROSS_AGENT_HANDOFF.md). Record approved project scope in the issue or draft PR before editing. Push small, reviewed checkpoints during the work and before long builds; include actual test results, blockers, and the next step. Have one writer per task branch, and preserve this repository’s existing release rules. The GitHub checkpoint captures pushed work only.

## Cutover service recovery

Use the paired source's service inventory for display and recheck its active dependents on the source before stopping anything. Keep choices per agent. Persist the stop order and start only the affected services in reverse order. A failed live Windows final file pass must use the attempt-scoped recovery action. Never substitute an unconditional operator rollback, including on older agents, unconfirmed attempts or after shutdown. Keep service tests synthetic. The native Service Control Manager fixture runs only on disposable GitHub-hosted Windows runners.

Application recovery tests under rule 283 record historical evidence. Keep the signed-in console as the only provider reader and use status only. Never change a reservation, authorize a takeover or upgrade readiness from a test result. Check the same job, pair, versions, mapping, provider identity and reported queues. Store owner references and comparison results separately from readiness. Keep transaction IDs, message tags and credentials out of history. Client closeout shows only counts. Use synthetic data for the Go, browser and provider tests. Live qualification remains separate.

Guided return (#1025, #847). Keep the Windows disk route under **Protect in reverse** (rule 224). Preserve the verified shared point, owner’s separate rollback copy, hold, frozen write boundary, exact approvals and single restart intent. An unknown reply requires ownership reconciliation. Retain the failback media until a client check and a matching new forward point. Keep SIMM focused on server inventory, migration, replication and recovery. Evaluate feature coverage outside the product. Do not add competing product comparisons to the application, sample data, tests or source comments. Follow [the validation procedure](../VALIDATION.md#guided-windows-returns).
