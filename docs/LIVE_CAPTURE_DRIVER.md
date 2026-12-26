# Live capture driver (simmcap.sys)

The live capture driver gives continuous Replicate servers jobs a recovery point of seconds instead of one minute. It is an **additional** copy method: snapshot rounds, file copies and every other method stay as they are, and Automatic picks the driver only when it is installed, healthy and signed for that Windows version. Owner decisions and the full plan: [Sub-minute replication driver plan](https://claude.ai/artifact/JFdZuiefsmLkGthnnQTLZU). Rule 342 in docs/agents (docs/agents/rules/331-340.md) holds the rules.

> **Status (2026-12-13): lab only.** The driver is not Microsoft-signed. James put signing on hold, so it is built and test-signed for disposable lab VMs only. Releases do not include it, nothing in the app turns it on, and nothing shipped needs test-signing mode.

## Files

| File | What it is |
| --- | --- |
| `src/driver/simmcap/simmcap.c` | KMDF upper filter on the Volume class: journals completed writes, marks a per-volume change bitmap, answers the agent |
| `src/driver/simmcap/simmcap_ring.h` | The write journal ring, plain C so the build machine tests it |
| `src/driver/simmcap/simmcap_abi.h` | Requests, records and structures shared with the agent |
| `src/driver/simmcap/simmcap.inf` | Lab install: adds `simmcap` to the Volume class `UpperFilters`, boot start |
| `src/livecap/livecap.go` | The agent's mirror of the interface and the record parser |
| `tests/driver/ring_test.c`, `tests/test_driver_ring.py` | Ring against a model, with AddressSanitizer and UndefinedBehaviorSanitizer |
| `src/livecaplab/` | Lab check: writes a numbered pattern to a spare volume and proves the journal holds every write in order, replays to the volume's bytes and is covered by the bitmap; `-vss` also expects an application-consistent marker |
| `scripts/Build-LiveCaptureDriver.ps1`, `.github/workflows/driver.yml` | WDK build and throwaway test signature; artifact `simmcap-lab-only` |

## How it works

- The filter sits on top of each volume's stack, above `volsnap` and `fvevol`, so it sees plain data and VSS's flush-and-hold request.
- On each write to a started volume it marks the bitmap before passing the write down, then, when the write succeeds, appends a `WRITE` record (offset, length, data) to one non-paged ring shared by every volume. A write over 4 MB (`SIMMCAP_MAX_RECORD_DATA`) arrives as several consecutive `WRITE` records of at most 4 MB each, all or none (`RingAppendWrite`); a write's data may come as a chain of up to 16 MDLs. A write larger than an eighth of the ring, with no buffer, or whose data cannot be mapped becomes a `DIRTY` record (range only) whose `Tag` says why (`SIMMCAP_DIRTY_*`; the agent's log and `livecaplab`'s `dirtyReasons` show it in words).
- One sequence counter covers every volume, assigned in completion order under the ring lock.
- A full ring never blocks or fails a write. The volume is marked lost, the bitmap keeps the change, and an `OVERFLOW` record goes ahead of that volume's next record.
- `MARKER` records: crash-consistent markers on request, and an application-consistent marker when VSS's flush-and-hold completes on a volume.
- `RESET` records: the volume grew, changed partition data or went offline. Capture stops on that volume.
- Records stay in the ring until the agent acknowledges them. A new open of the control device delivers every unacknowledged record again, so an agent restart loses nothing.

## Interface

| Request | Sent to | Does |
| --- | --- | --- |
| `VOLUME_START` | `\\.\C:` (read and write) | Takes the ring and bitmaps on first use, starts capture, returns volume info |
| `VOLUME_STOP` | volume | Pass-through again, at once |
| `VOLUME_QUERY` | volume | Flags, counters, bitmap granularity, driver generation |
| `VOLUME_SWAP_BITMAP` | volume | Returns the bitmap and starts a clean one |
| `READ` | `\\.\SimmCapControl` | Whole records, at least `SIMMCAP_READ_MIN` bytes of buffer; waits when empty |
| `ACK` | control | Frees every record up to a sequence |
| `MARKER` | control | Crash-consistent marker; returns its sequence |
| `STATS` | control | Ring use, sequences, drops, driver flags |

The control device is open to SYSTEM only and to one handle at a time.

## Safety

- `DriverEntry` and device add never fail for a reason of the driver's own. Memory is taken at the first `VOLUME_START`, not at boot.
- `HKLM\SYSTEM\CurrentControlSet\Services\simmcap\Parameters\Disabled = 1` makes every volume pass-through. `RingMegabytes` sets the ring (4 to 512, default 64).
- A Volume class filter whose driver file is missing stops volumes from starting. Uninstall removes `simmcap` from `UpperFilters` before the file. If a lab VM will not boot, remove `simmcap` from `HKLM\SYSTEM\ControlSet001\Control\Class\{71A27CDD-812A-11D0-BEC7-08002BE2092F}\UpperFilters` in the recovery environment's registry editor, or restore the VM's checkpoint.

## Lab use

1. Run the **Live capture driver (lab)** workflow, or `scripts\Build-LiveCaptureDriver.ps1` on a Windows machine, and take the `simmcap-lab-only` package.
2. On a disposable VM with a checkpoint, with Secure Boot turned off for that VM (Secure Boot refuses test signing): `bcdedit /set testsigning on`, restart, confirm `bcdedit` shows `testsigning Yes`, import `SIMM-Lab-Test-Driver.cer` into Trusted Root and Trusted Publishers.
3. Only once test signing is on (a boot-start driver whose signature is refused leaves Windows unable to boot, 0xc0000017 in winload): `pnputil /add-driver simmcap.inf /install`, or right-click the INF and Install, then restart.
4. Attach a spare VHDX as `T:`, then run `livecaplab.exe -volume T: -writes 2000 -vss -out C:\simmcap-lab.json` as SYSTEM (for example from a one-time scheduled task). It prints a JSON result with `"pass": true` or the problems found.
5. Never install the lab package on a customer or production server.

## Lab results

- 2026-12-13, Server 2025 Core VM on Hyper-V, package from commit 6c5eb93: loaded as a boot-start filter (`UpperFilters = volsnap,simmcap`), clean restarts. `livecaplab` passed four runs (plain and `-vss`, each before and with Driver Verifier standard checks): about 2,030 to 2,090 records per run, no overflow, every block in order, replay equal to the volume (about 57 MB compared per run), one application marker on each VSS run. No bug check. Ring memory 64 MB as set.
- Installing while test signing was off made the VM unbootable. The future installer must check that Windows will accept the driver's signature on this boot before it adds the filter, and never add it otherwise.

## Stage 2: Replicate servers (rule 343)

Built and covered by tests, off until the driver is signed. A job whose saved spec has `"liveCapture": true` starts capture before each round's snapshot (marker P0), then streams every write to the receiver every 5 seconds between rounds, one crash marker per batch. Each batch is a short receiver session per disk (open, `ranges`, finish), so every disk's copy names the same marker. Anything the stream cannot carry exactly ends it and runs a round at once; rounds still run every hour and for every cutover. Live batches add one recovery point every 15 minutes. Lab use: install the driver as below, set `liveCapture` in the job, let one round finish, then watch the job show "Live: up to date as of …".

- 2026-12-20, Desktop Hyper-V, app from commit 3345ab1, source SIMMCAP-LIVE (Server Core 2025, driver running, no Verifier) to a receiver on SIMMCAP-RECV (Server Core 2025), one 8 GB data disk: the first round took 18 s; with `liveCapture` set the agent logged "Live capture started" and the job read "Live: up to date as of …" from then on, moving in 5 s steps (sometimes 10 s). Twice, 304 files (5.6 MB, 51 then overwritten in place) were written while it streamed; 15 s later, with no round in between, the receiver's copy matched all 304 by SHA-256 both times. A 200 MB file written in 8 MB writes ended the stream ("took a write too large for the live journal": writes over `SIMMCAP_MAX_RECORD_DATA`, 4 MB, become DIRTY records), a round ran at once (31 s) and the job was live again 45 s after the burst, with the file's hash matching. Found: every write over 4 MB cost a full round, so a workload of large writes (backups, big file copies) would run mostly on rounds (fixed after this run: large writes are split into 4 MB records, see above); the agent's hello does not list live capture; resuming a paused job runs a round first. Job set up through the agent's API (the console's own calls), not the console window. Write-up: `G:\Claude\simmcap-lab\live1\RESULT.md` on the Desktop.
- 2026-12-20 (live2), same VMs, driver from commit 4431e9cc (large writes split into 4 MB records): `pnputil` added the package but kept the old file, since `DriverVer` had not changed (the INF's `DriverVer` must now go up with every driver change). 8 and 6 MB unbuffered writes still arrived as `DIRTY` (16 MB is over an eighth of the 64 MB ring by design), cause unproven, so the driver now accepts an MDL chain and records why each write became `DIRTY`. All five test files matched on the receiver. A 1 GB burst filled the ring and fell back to a round as it should, but the next P0 marker found the ring still full of unacknowledged records and failed with insufficient resources, leaving the job on rounds until a reader drained it; the agent now drains and frees those records (they are all before P0) and places P0 again. Write-up: `G:\Claude\simmcap-lab\live2\RESULT.md`.
- 2026-12-20 (live3), same VMs, driver and agent from commit cf6afb6f: 48 MB written in 8 MB and in 6 MB writes, buffered and unbuffered, stayed live with no round (the MDL chain change). 200 MB in 8 MB writes and 120 MB in 6 MB writes no longer arrived as `DIRTY` but filled the 64 MB ring in 8 to 18 s and fell back to a round ("the live capture journal filled up"). After a 1 GB burst the job fell back, came back to live on its own (no more insufficient resources on P0), overflowed once more on the backlog and then stayed live. All 8 test files matched on the receiver. Open: `DIRTY` records still carried Tag 0 (no reason) and the INF still said 0.1.0.0, because the project's `stampinf` setting rewrote `DriverVer`; the build now stamps `0.1.<build>.0` from the workflow run number, and the loaded driver is to be checked again. A round after deleting 1.5 GB of test files found 12 changed chunks the round's change tracking did not report and switched the disk to full reads (likely freed clusters trimmed by NTFS; not the driver's records). Write-up: `G:\Claude\simmcap-lab\live3\RESULT.md`.
- 2026-12-20 (live3b), SIMMCAP-LIVE, driver from commit 3290e48e: plain `pnputil /add-driver simmcap.inf /install` replaced the file this time (DriverVer 0.1.25.0, loaded hash matches the package). `DIRTY` records now carry their reason: `livecaplab` plain reported 5, all "larger than an eighth of the driver's journal", and a 16 MB write while streaming logged "could not hold (the write was larger than an eighth of the driver's journal)" and was live again after one round. The live3 Tag 0 stays unexplained: the two drivers' code sections are byte-identical. On this heavily loaded host the agent service once failed to start at boot (SCM event 7009, 30 s connect timeout) and was started by hand; delayed auto-start and recovery actions do not cover a start timeout.

- 2026-12-20, Desktop Hyper-V, package from commit 040f699, Server Core 2016 (14393.693), 2022 (20348.587) and 2025 (26100.32230): the driver loads and runs on all three (`UpperFilters = volsnap,simmcap`). On 2016, `pnputil /add-driver /install` stages the package but does not install it ("The required line was not found in the INF"): its pnputil does not run `DefaultInstall`, so install through that section (right-click Install, or `rundll32 setupapi.dll,InstallHinfSection DefaultInstall 132 simmcap.inf`). The future installer must take that route on 2016. Plain and VSS checks passed on all three (about 2,050 to 2,090 records, 57 MB compared, one application marker per VSS run). The write-order check passed on 2016 (296 markers) and reported problems on 2022 and 2025 that all fit markers answered late, behind a pending READ on the same handle; the check accepted only the first write in flight, and from commit 299bf6c accepts any write in flight across the request and times each marker. Under Driver Verifier's low resources simulation the driver falls back to DIRTY ranges by design; from 299bf6c such runs count as degraded (bitmap coverage checked) rather than failed. No bug check. Full write-up: `G:\Claude\simmcap-lab\results\RESULT.md` on the Desktop.
- 2026-12-20 to 12-21, soak run 1 (Driver Verifier standard plus low resources, `livecaplab -soak`, same three VMs): 25.7 h before a host restart shut the VMs down cleanly (not a guest failure). 2016: 2,058 checks, 0 failed; 2022: 2,012, 2 failed; 2025: 2,016, 4 failed. Every check was degraded (low resources), no bug check, no dump, no gap over 15 minutes, Verifier still set. The 6 failures were skipped sequences and a crash marker that never arrived, with no OVERFLOW record. Cause: `livecaplab` dropped a READ that completed just as it was cancelled for being idle; the driver had already moved those records past its delivery point, so the lab tool lost them (the driver does not number dropped records, so it cannot make a sequence gap). The agent's reader already keeps such a READ. Fixed in `livecaplab`; the driver is unchanged. Run 2 (72 h, `C:\soak3.jsonl`, resumes after a host restart and logs the gap) started 2026-12-22 about 09:10 to 09:25 UTC. Write-up: `G:\Claude\simmcap-lab\RESULT.md`.
- 2026-12-22, soak run 2 first 6 h (Server 2022 at 1 GB, starved to about 40 MB free): twice, after the ring overflowed (503 and 294 OVERFLOW records), `livecaplab` reported a 64 KB WRITE record outside the run's bitmap. Two causes, neither a loss in the shipped agent (it does not use the driver's bitmap; it falls back to a round on any gap): the tool took its first sequence after a 3 s drain that had not reached its own bitmap swap, so backlog records from before the swap were checked against the new bitmap; and a write in flight across a swap was marked only in the old bitmap while its record came after `SequenceAtSwap`. The driver now marks the bitmap again after a write's record (or its drop), so every record after `SequenceAtSwap` is in the current bitmap, and the tool starts at `SequenceAtSwap + 1`.

- 2026-12-23 to 12-26, soak run 4 (driver 0.1.30.0 with the bitmap fix above, `livecaplab` with the READ fix, Driver Verifier standard plus low resources, Server 2016, 2022 and 2025 at 1.5 GB): **passed**. Each VM ran 72 active hours with no gap or restart: 2016 5,718 checks, 2022 5,582, 2025 5,626, 0 failures of any kind (no skipped sequence, missing marker, bitmap miss or overflow left unexplained). No bug check, no dump, no events 41, 1001 or 6008. The driver's nonpaged pool stayed flat at 3 allocations, 67,145,728 bytes, peak equal to current. Run 3 (same build) had been clean for 15.6 h before a host restart. Write-up: `G:\Claude\simmcap-lab\RESULT.md`, files in `soak-run4\<vm>\final\`.
- 2026-12-26, write-order proof with Driver Verifier off (same driver, `verifier /reset` and a restart on each VM): 12 of 12 runs passed. `-order 4` twice on each VM found every marker in order (2016: 349 and 324, 2022: 364 and 295, 2025: 161 and 260), plain and `-vss` passed (2,039 writes, one application marker per VSS run), with 0 skipped sequences, missing markers, bitmap misses or overflow records. Every run counted as degraded because 2 to 5 writes over 8 MB, outside the test pattern, became DIRTY records ("larger than an eighth of the driver's journal", by design), so the plain and VSS runs checked bitmap coverage rather than byte-for-byte replay; the replay match was shown on 2026-12-13 and 12-20. Files: `G:\Claude\simmcap-lab\order-proof\<vm>\`.

## Still to prove (stage 1 gate)

The load, 72 h Verifier and write-order items are done (see above). Left:

- The position above `fvevol` (BitLocker) on a real VSS snapshot; the flush-and-hold marker is proven under `volsnap` by every `-vss` run.
- Replay equal to the volume on a run with no DIRTY records under the 0.1.30.0 driver (the large writes outside the pattern now make every run degraded).
