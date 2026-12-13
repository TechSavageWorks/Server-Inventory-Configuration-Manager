# Handoff: real-time replication driver (simmcap.sys)

Brief for the next developer (ChatGPT/Codex or any other model) taking over the live capture driver for **Server Inventory and Migration Manager**. Written 2026-12-13 from draft PR 940. The scope is the driver and its path into Replicate servers only. Every other area (releases, live file replication, the migration review gaps in PR 942, the UI) stays with Claude; do not change those files.

Read first, in this order:
1. `AGENTS.md` (huge; read the top 60 lines, rules 57, 123, 183, 200, 208, 213, 267, 270 to 274, and the driver rule added by PR 940), `DEVELOPMENT_HANDOFF.md`, `docs/REPOSITORY_STANDARDS.md`.
2. `docs/LIVE_CAPTURE_DRIVER.md` on PR 940's branch: files, interface, safety rules, lab steps and results.
3. The owner-approved plan: https://claude.ai/artifact/JFdZuiefsmLkGthnnQTLZU (summary below, in case you cannot open it).
4. `docs/CONTINUOUS_REPLICATION_HANDOFF.md` on draft PR 911's branch (`feat/continuous-replication-foundation`): the ordered stream the driver feeds.

## What the owner decided (James, 2026-12-12 and 12-13)

- Continuous, Double-Take-style replication is the goal, and the write-capture driver is how it reaches a recovery point of seconds.
- "The driver should be an additional option, not a replacement for existing options." Snapshot rounds, file copies, quick journal copies and every other method stay. A job's copy method becomes Automatic (default), Snapshot rounds or Write capture. Write capture is never forced.
- "I cannot afford the signing at the moment." No EV certificate, no Partner Center, no HLK submission. **Do not raise signing with James again unless he does.** The driver is built now and signed later.
- Anything the app picks automatically must work every time, with seamless fallback. Invasive methods are never automatic.

## Hard rules (do not break)

- **Lab only until Microsoft-signed.** No release, installer, agent push, app setting or UI may carry, install or turn on the driver. Nothing shipped may need test-signing mode. The driver build stays in its own workflow and artifact (`simmcap-lab-only`, throwaway certificate, 7-day retention), never in `release.yml`, and is never signed with the release certificate (Azure Artifact Signing signs only the EXE and scripts).
- **Never brick a server.** A Volume class upper filter whose file is missing or whose signature is refused leaves Windows unable to boot (seen in the lab: 0xc0000017 in winload). Any installer must first prove Windows will accept the driver's signature on this boot, then add the file, then add `simmcap` to `UpperFilters`. Uninstall removes the `UpperFilters` entry before the file.
- **Never fail, delay or change a write.** `DriverEntry` and device add never fail for the driver's own reasons. Memory is taken at the first `VOLUME_START`, not at boot. The write path never blocks, allocates or touches pageable code. A full ring marks the bitmap and emits `OVERFLOW`; it never stalls I/O. `Parameters\Disabled = 1` makes every volume pass-through.
- **Never guess over a gap.** Any sequence gap or malformed record ends the epoch; PR 911's reconciliation starts a fresh one from a snapshot round.
- **EDR (SentinelOne) safe.** No process, thread, image-load or registry callbacks, no user-mode hooks, no network or files in the kernel, never delete shadow copies, no `sc create` over the admin share, no vssadmin/wmic/cmd tricks. 3.2.33 was flagged for shadow-copy deletion and remote service install; avoid both patterns.
- **Old Windows.** The app must keep working on Server 2012/2012 R2. Those stay on snapshot rounds; the driver targets Server 2016 and later (Win 8/2012 kernel APIs are fine in code).
- **Workgroup targets.** Nothing may need a domain or Kerberos.
- **Lab VMs only on Server2025.** Never install the lab package on a customer or production server.

## Current state

**Draft PR 940** (branch `claude/project-thread-8x6czu`, base `main`, head `051540b`):

| Path | What it is |
| --- | --- |
| `src/driver/simmcap/simmcap.c` | KMDF upper filter on the Volume class: journals completed writes in completion order into one shared ring, per-volume change bitmap, `WRITE`, `DIRTY`, `OVERFLOW`, `MARKER`, `RESET` records, acknowledged reads |
| `src/driver/simmcap/simmcap_ring.h` | The ring, plain C so Linux CI tests it |
| `src/driver/simmcap/simmcap_abi.h` | IOCTLs and record layouts shared with the agent |
| `src/driver/simmcap/simmcap.inf`, `.vcxproj` | Lab install (boot start, Volume class `{71A27CDD-812A-11D0-BEC7-08002BE2092F}`) and WDK project |
| `src/livecap/livecap.go` (+ test) | Agent mirror of the ABI (`TestLiveCaptureABIMatchesHeader`) and a strict record parser |
| `src/livecaplab/` | `livecaplab.exe`: writes a numbered pattern to a spare volume and proves order, replay and bitmap coverage; `-vss` also expects an application-consistent marker |
| `tests/driver/ring_test.c`, `tests/test_driver_ring.py` | Ring vs a model under ASan/UBSan (quick CI job); two mutants fail it |
| `scripts/Build-LiveCaptureDriver.ps1`, `.github/workflows/driver.yml` | WDK build from pinned NuGet SDK/WDK, test signature, artifact `simmcap-lab-only`; runs only when driver paths change |

**Lab result (2026-12-13, stage 1 on Server 2025):** VM `SIMMCAP-LAB`, Server 2025 Core on the owner's Server2025 Hyper-V host, private switch, checkpoints `clean` and `driver-installed`, Secure Boot off, testsigning on. Scripts and results are in `D:\simm-lab` on Server2025. Loaded as `UpperFilters = volsnap,simmcap`, clean restarts, four `livecaplab` runs passed (plain and `-vss`, with and without Driver Verifier standard flags), about 2,000 records each, no overflow, replay equal to the volume, one application marker per VSS run, no bug check. As of handoff, `SIMMCAP-LAB` is **still running on Server2025 with Driver Verifier on**; reuse it and the scripts in `D:\simm-lab` for the Server 2016/2022 runs and the 72-hour soak (record when the soak clock started).

**Draft PR 911** (Codex, branch `feat/continuous-replication-foundation`, `internal/continuousrepl/`): epochs, SHA-256 chained `source.crq`, `capture.crq` + `capture.head`, durable receipts, pacing, rollover, Pause, gap-forced new epochs. `BufferedSource.CaptureBatch` (`batch.go`) is the intake the driver feeds. It is deliberately disconnected from production. Its handoff asks for a qualified capture provider tested against an independent writer trace; the driver is that provider.

## Known issues to fix first

1. **Rule number collision.** PR 940 adds AGENTS rule **270** for the driver, but `main` now uses 270 to 273 for real-time file copies (and PR 942 adds more). When you bring PR 940 up to date with `main`, give the driver rule the next free number at that time and update every reference (`docs/LIVE_CAPTURE_DRIVER.md`, comments in `driver.yml`, `DEVELOPMENT_HANDOFF.md`).
2. PR 940 is behind `main` (3.5.88 publishing, 3.5.89 next). Merge `main` into the branch; don't rebase or force-push shared branches.

## Work to do, in order

**Stage 1 gate (finish first)**
- Load, start and stop on Server 2016 and 2022 lab VMs, same checks as 2025.
- Driver Verifier (standard flags plus low resources simulation) for 72 hours under load on a lab VM. No bug checks.
- Prove the flush-and-hold IOCTL value and that the filter sits above `volsnap` and `fvevol` on a real VSS snapshot (application-consistent marker lands at the freeze).
- Write-order proof: rebuild the copy from records at each marker and match it to an independent writer log (as PR 911's consistency test does), including overlapping, cached and memory-mapped writes and flushes.
- Static analysis: CodeQL for drivers and Static Driver Verifier, no must-fix findings (Microsoft will require CodeQL results at signing time).

**Stage 2: stream into Replicate servers (lab tag only)**
- Agent drains `\\.\SimmCapControl` (SYSTEM only, one handle) with overlapped `READ`, writes each record into PR 911's `capture.crq`, commits `capture.head`, then `ACK`s. A record counts as captured only after `capture.head` is durable.
- Crash-consistent `MARKER` every 5 s (default); VSS snapshot every 15 min and before cutover gives the application-consistent marker.
- Receiver applies writes to the VHDX only in whole marker groups through the existing `vmpoints` undo journal, so the copy is always a complete point.
- Transport is the existing paired TLS link (rules 123, 200). No new port, listener or pairing.
- Fallbacks: ring full or `OVERFLOW` → read the bitmap's ranges from a VSS snapshot, then resume streaming; link down → spool `capture.crq` to its limit, then bitmap; agent restart → drain ring from last receipt; clean reboot → saved bitmap; crash/power loss → bitmap not trusted, next snapshot round compares changed blocks (rule 267).
- Keep all of this behind a build tag or lab flag so production builds don't link it.

**Stage 3: install, fallback and EDR in the lab**
- Agent `--driver-install` / `--driver-uninstall` using Windows setup APIs from a signed INF, with the signature-acceptance check above. One restart to attach; the job runs rounds until then and never restarts a server on its own.
- Prove the registry kill switch and recovery-environment removal on a lab VM.
- Fault injection: pulled network, full ring, killed agent, reset VM, forced bug check all end in a correct copy or a check round.
- Overhead under SQL and file workloads under 3 percent added write latency at p95.
- Install, stream and uninstall with SentinelOne in protect mode on a lab VM; any alert blocks the stage.

**Stages 4 and 5 are on hold** (HLK runs, Partner Center submission, shipping the signed driver, UI switch and row states). Do not start them.

## How to work in this repo

- Branch from PR 940's branch (or keep committing there), open **draft** PRs, one focused change each. Don't commit to `main` or `release/next`. Don't touch `release/VERSION`, `release.yml` or anything that publishes. Claude's release threads batch merges through `release/next` (rule 57).
- CI runs on the owner's self-hosted `server2025` runners (`scripts/ci_pick_runner.sh`); don't move jobs to GitHub-hosted Windows runners. Only run the checks your change touches; never rerun tests that already passed on the same files.
- Commit no binaries, test certificates, `.sys`/`.cat` outputs, lab logs with machine secrets, or customer data. Extend `.gitignore` instead.
- Codex also pushes to PR 911's branch. Coordinate there before changing `internal/continuousrepl/`, and never rewrite its history.
- Write user-facing text in plain words (no acronyms like "SIMM", no internal field names).
- Update `docs/LIVE_CAPTURE_DRIVER.md` (lab results, gate status) and the driver section of `DEVELOPMENT_HANDOFF.md` with every meaningful change, and state real results only: don't claim a Windows or lab pass you didn't run.

## Handing back

When you stop, update `docs/LIVE_CAPTURE_DRIVER.md` with: the stage-gate checklist ticked with evidence (run links, lab result files), the PR numbers and branches you used, anything left half-done, and the lab VM state (which checkpoints, whether it is running).
