# Handoff: next tasks (2026-12-09)

Read AGENTS.md (rules 57, 183, 198, 208, 209, 213, 215, 226) and DEVELOPMENT_HANDOFF.md first. Work in branches off `release/next`, PRs into `release/next`, batch to `main` per rule 57. Never trip SentinelOne: no PowerShell, vssadmin, wmic, cmd.exe, or shadow copy deletion in the agent. Everything must work on a workgroup (non-domain) target and Windows Server 2012+.

## State
- 3.5.46 is merged to `main` (PRs 765 and 766). Publish PR 767 sets release/VERSION to 3.5.46. **Done in 3.5.46:**
  - Pair again opens its own window (`#rpPairDialog`). It fills the drive copies' held domain account (`driveAccount` in `/api/repl/state`, `vsDriveAccount`). Its Remember tick sends `remember`. It pairs at once when a password is already held. It uses Mode Pair only.
  - D: drops the stale "agent key is wrong" reason. It copies its in-use files again as soon as the agent answers (`vsSnapRetryDue`, `SnapMissed`/`SnapMissDown` in `volsync.go`, scheduler in `volsync_windows.go`).
- Field case: physical PCRODBROCNEW → running Windows Server 2025 VM **PCRODBROCNEW-TA** on Scale HyperCore. The app runs ON the target.
  - C: is 396 GB used on a 2.2 TB disk. Its VHDX copy (`C:\Received\PCRODBROCNEW-disk0.vhdx`) is already 467 GB.
  - The target's C: is 511 GB in Windows and **cannot grow further**.
  - D: and E: copy as files and must keep running. Do not restart them.

## Task 1 (top priority): C: at about 1x of its used data
Root cause: the VHDX uses 32 MB blocks (`vhdxBlockSize = 32 << 20`, `src/app/vmcopy_vhdx.go`). Chunks are 4 MB, so scattered data allocates whole 32 MB blocks. Do one of these, ideally both, with the app picking the method by situation (rule 215):
- **A. Files method for the system drive** (rule 215: `vsChooseSystemMethod` in `volsync.go`, `systemfiles_windows.go`, `swap_system.go`). It is refused when this computer's robocopy cannot copy links (`vsRobocopyLinks`/`vsProbeRobocopyLinks` in `volsync_windows.go`, checked at `systemfiles_windows.go:120`). Make the app copy symbolic links and junctions itself: read them on the source through the agent's shadow copy (`repl_snapfiles.go` pattern) and recreate them on the stage. The method must then not depend on robocopy's link support.
- **B. 4 MB VHDX blocks for new copies.** Make block size a per-file value written in the VHDX metadata (MS-VHDX allows 1 MB to 256 MB). Default to the copy chunk size (4 MB) in `createVHDX` and the receiver. Keep reading files with 32 MB blocks. Keep `releaseIfZero` and the zero-chunk skipping.
- Acceptance:
  - A copy of 396 GB used on a 2.2 TB disk needs no more than used + 5%.
  - Tests: `vmcopy_vhdx*_test.go` for scattered 4 MB writes; `systemfiles_test.go` for a stage with links.
  - Windows mounts the VHDX (`TestWindowsMountsCopiedVHDXWithIdenticalContents`).
  - Choosing the files method never touches D:/E: pairs.

## Task 2: open SQL file timeout on D:
In-use files come from the agent's shadow copy (rule 208, `repl_snapfiles.go`, `vsSnapCopyFile` in `volsync_windows.go`). A large open SQL file (e.g. P_ROD_log.ldf) can time out: the response header timeout is 4 h (`repl_snapfiles.go:334`), and the file is read whole per request.
- Make per-file copies resumable by offset (keep the last confirmed offset per file).
- Use an idle timeout (no bytes for N minutes) instead of a total timeout.
- Acceptance: a test that stops mid-file and resumes without re-reading the earlier chunks.

## Restart C: on PCRODBROCNEW-TA (after Task 1 ships)
1. **Target PCRODBROCNEW-TA:** update the app (update bar, Install and restart).
2. **Target:** in Replicate servers, open the job and choose Change. On the system disk, pick the new method (files, or VHDX with 4 MB blocks). Leave D: and E: as they are. Save.
3. **Target:** if the old copy is kept, delete it. Saving a files-only job removes the job's own idle `C:\Received\PCRODBROCNEW-disk0.vhdx` and its `.copy.json` (rule 226, `vsReclaimSystemCopy`). Otherwise remove both files by hand once the job no longer uses them.
4. **Target:** choose Sync now. C: starts a new first copy; D: and E: carry on.
5. Check the C: card: the data it holds should stay close to used, and the target C: keeps at least 20 GB free.
