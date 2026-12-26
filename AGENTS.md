# AGENTS.md
The internal/continuousrepl directory is reserved for the isolated Go replication package and its tests (#909). The layout guard accepts only Go files directly in that package. Keep it disconnected from application jobs, services and Pause until the integration and reliability gates in docs/CONTINUOUS_REPLICATION_HANDOFF.md pass. Exercise storage with synthetic temporary files only.

Read this file and `DEVELOPMENT_HANDOFF.md` before making changes, then [`docs/REPOSITORY_STANDARDS.md`](docs/REPOSITORY_STANDARDS.md). Claude, ChatGPT/Codex and every other tool use this one file (`CLAUDE.md` imports it).

## Where the full rules are

This file is the short version, kept small enough for every agent to load whole. The full text of every numbered rule (1 to 483) lives in [`docs/agents/`](docs/agents/README.md), word for word and under the same numbers, so "rule N" in commits, code comments, pull requests and notes still means that rule.

- **Find rule N:** [the rule index](docs/agents/README.md) lists every rule with its title and link. The rules sit ten to a file in `docs/agents/rules/` (rule 57 is in `051-060.md`, anchor `#rule-57`). A few numbers were used twice; the second is `#rule-N-2`.
- **Before you change a feature, read its rules.** Search `docs/agents/rules/` for the feature, file or function you are touching (for example `grep -rn "repl_job.go" docs/agents/rules`) and read every rule it names. Those rules hold the owner's decisions, field incidents and required tests.
- Build, release, layout and topic notes in full: [working notes](docs/agents/working-notes.md). Old release preparation paragraphs: [release preparation history](docs/agents/release-preparation-history.md).
- **Adding a rule:** give it the next free number (484 next), put its full text in the matching file in `docs/agents/rules/`, and add one line to the index. Add to this file only a rule every contributor must know before any change, and keep this file under 16,000 characters (`scripts/check_layout.py` fails CI above that; docs/REPOSITORY_STANDARDS.md section 5).

## Standing release rules

Follow the [shared release standard](https://github.com/TechSavageWorks/.github/blob/main/docs/CROSS_AGENT_HANDOFF.md#standing-release-rules) for every release. Build, validate, sign, publish and verify the Windows release first; the README, user guide, tour, screenshots and demo follow in a separate pull request (rule 81). Required release notes, version metadata, signing and updater checks stay in the release path.

Reduce runner wait, reuse only matching verified results, cache pinned dependencies and compiler outputs where safe, and run independent work in parallel. Aim for 5–8 minutes from release start to verified publication where feasible, without skipping required tests, signing, or platform checks.

## Primary application baseline

- Maintain the Windows portable executable, Server-Inventory-Configuration-Manager.exe. Target Windows x64 with Go 1.20.14, which keeps Windows Server 2012 and later working; the app must stay fully functional on Server 2012, including its page (Chrome/Edge 109 features only, rule 19).
- The user-confirmed functional and visual baseline is Server Inventory & Configuration Exporter GUI v3.0.10; see `docs/verification/baseline-verification.json`. The v3.1.0 PS1 application was a mistaken direction and is historical only.
- Public source, releases and update feed: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager (`releases/latest/download/update-manifest.json`).
- The visible name is **Server Inventory and Migration Manager** (`displayName`). `appName` stays "Server Inventory Configuration Manager": the LocalAppData folder, the Windows ProductName every published updater checks, the EXE, repository and asset names. Never change it (rule 23).

## Rules that apply to every change

Each line is a summary; the rule numbered at its end has the full text.

**Protected bytes and identity**
- Preserve the original collectors, reporting, report viewer, scope controls and icon. Run `python scripts/verify_baseline.py`; never change the original hashes in `docs/verification/`. Approved collector changes are pinned regions, never a relabelled baseline (rules 1, 16, 21).
- Update `appVersion`, `collectorVersion` and the collector's `$scriptVersion` together (rule 2). Link icon and version metadata at build time with `scripts/build_resources.py`; never patch a built EXE (rule 3).
- Keep the portable filename and existing shortcuts; settings, logs, update files and browser profiles live under per-user LocalAppData (rules 4, 5, 11, 12, 14).
- Keep credentials, tokens, private signing keys and customer data out of source, logs and artifacts. Use fictional data in screenshots, demos and tests (rule 13).

**Updater and windows**
- Never download, install or restart automatically. Validate everything a download claims before running it, keep one rollback copy, and record every install outcome so a failure is shown, never looped (rules 6–9). The update bar, update window, Settings, Updates page and install progress window work like Network Toolkit's and look like NoCap's (rules 332, 393).
- The interface opens only in an app-owned guest browser profile, or the built-in WebView2 window as fallback; never a personal profile, never a policy change, never killing browsers by name (rules 10, 195).

**Signing and endpoint protection**
- Every release is signed with Azure Artifact Signing over OIDC; never add a client secret, PFX or password (rule 26).
- Nothing the app ships may trip EDR: no hidden PowerShell or WMI command lines from the agent, no shadow-copy deletion, no `cmd.exe`/`cscript.exe`, no temp-folder compiles, no NTLM-only remote paths (rules 35, 185).
- No third-party tools for anything the app does; use built-in Windows mechanisms. Every tool must also work when the app runs on a workgroup (non-domain) computer.

**How the app looks and behaves** (owner standards; full detail in the rules)
- One design language: every wizard uses the shared step bar, choice cards and footer (rule 124); a clean, calm look (rule 205); every dialog matches the main window (REPOSITORY_STANDARDS §2). A fold the user opens slides in as a right-side drawer, never a dropdown (rule 330). New and changed screens follow the Stage Design standards and tokens in `docs/design/` (rule 323).
- Lists are one line per row with a pinned details pane, sortable columns, progress and status shown in the row itself, and actions in one predictable place (rules 105, 137, 152, 206, 207, 245).
- Every warning and error says what happened and what to do in plain words, with a fix button where the page can fix it and raw text under Details; every wait has **Check now** (rule 136).
- Confirmations are tick boxes by default, never typed names; every confirmation goes through the shared helpers, checked by a test (rules 55, 366). Drawers, windows, menus and tabs animate only through the shared `ui-motion` mechanism, opening only, off on slower computers (rule 357). Local 12-hour times by default (rule 148). Full dotted subnet masks (rule 80).
- The workspace must stay usable at 1024x768 and 800x600 (rule 19).
- Every migration or replication is one guided flow with no detours to other tools (rules 197, 204). Every feature checks its own results and shows Pass, Review or Fail with evidence (rule 207). Copies resume from their saved position after any interruption (rule 213). Act on a Hyper-V VM where it runs now, never where it was recorded (rule 160).
- Anything picked automatically must work every time with a fallback; invasive methods are never automatic.

## Branches, CI and releases

- Publish verified SIMM fixes as stable updates when ready, without a second request to ship them. Keep all release checks and require user action to install (rule 467).
- Fixes go through `release/next`: branch from it, open the pull request into it, squash-merge on green checks (no approval needed); one "Next release batch" pull request takes the batch to `main` with a merge commit. Never rebase or force-push `release/next` (rule 57).
- CI tests the same source on Windows once: files no Windows test reads are left out of the fingerprint (`scripts/ci_fingerprint.sh`), so documentation-only changes skip the Windows jobs (rule 85). Windows jobs run on the owner's Server2025 runners through `scripts/ci_pick_runner.sh`; never hard-code a runner (rule 179).
- Releases run the quick set on the signed build (build, signing, native install, preview); the full suite runs in CI on every pull request, and the published-upgrade check runs nightly (rule 183). Never re-run checks that already passed on the same tree.
- Stable only: no test builds or pull requests into `test` until the owner says otherwise (rule 90).
- Use a new tag and version only; never replace a published release, asset or tag. Change `release/VERSION` in a separate publication commit after source CI passes.
- The first three `- ` bullets of `docs/release-notes/<version>.md` appear as plain text in the update banner: no Markdown in them (`scripts/check_release_notes.py`).
- After each release, update the user guide, README, screenshots, tour and demo in a follow-up pull request (rules 71, 81). The README is a short front page; detail goes in `docs/USER_GUIDE.md`.
- Record tag, commit, asset hash, CI results and testing limits in `DEVELOPMENT_HANDOFF.md` and `docs/VALIDATION.md`. Never call a headless probe, helper-only test or cross-compile a successful interactive Windows upgrade.

## Build and validate

Use Go 1.20.14, Python 3 and Windows PowerShell. The usual order: icon checks (`node scripts/build_icons.cjs --check`), `python scripts/embed_report_renderer.py --check`, `python scripts/verify_baseline.py`, `scripts/Test-Report.ps1`, `python scripts/build_resources.py --version <version>`, `scripts/Test-Source.ps1`, then build:

```powershell
go build -trimpath -ldflags "-s -w -H=windowsgui" -o build/Server-Inventory-Configuration-Manager.exe ./src/app
```

Then `scripts/Test-Binary.ps1`, `go test ./...` and `go vet ./...` (build the EXE first), `scripts/Test-UpdateInstall.ps1`, the browser checks (`scripts/test_workspace.cjs` and the report scripts) and `scripts/Build-ReleaseManifest.ps1`. The full step list with every required negative control is in the [working notes](docs/agents/working-notes.md#build-and-validate). While you work, run the tests for what you changed; CI runs the rest.

## Layout

Keep the root to README, AGENTS, DEVELOPMENT_HANDOFF, CLAUDE, go.mod, go.sum and repository configuration (`python scripts/check_layout.py` enforces it). Production Go and its embedded inputs live in `src/app/`, with package tests beside them. Build output stays in ignored `build/` or `dist/`.

## Migration work and handoffs

For migration and replication work, read [the live plan](docs/MIGRATION_PLAN.md) after `DEVELOPMENT_HANDOFF.md`, check the active pull request and its CI before resuming, and keep the plan, handoff and issue #847 in step. For Claude Code and Codex Cloud, follow the [shared handoff standard](https://github.com/TechSavageWorks/.github/blob/main/docs/CROSS_AGENT_HANDOFF.md): one writer per task branch, small pushed checkpoints, real test results and the next step.

Where this file's project rules differ from the shared standard, this file and the rules in `docs/agents/` win; an enforced check script wins over both.
