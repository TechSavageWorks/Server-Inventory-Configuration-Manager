# Isolated Windows cutover and return

[Scope](#scope) · [Fixture](#fixture) · [Plan](#plan) · [Space and workload options](#space-and-workload-options) · [Review](#review) · [Run](#run) · [Evidence and holds](#evidence-and-holds) · [Standard Windows checks](VALIDATION.md#december-25-standard-windows-integration) · [Earlier rehearsal](VALIDATION.md#december-19-verified-unattended-round-trip) · [Closed-console exercise](VALIDATION.md#december-19-closed-console-exercise)

## Scope

`--isolated-round-trip` is an opt-in Phase 7 rehearsal in the Windows SIMM executable. An administrator reviews one existing protected pair and decides on each action up front. One foreground process drives the move, the return and renewed protection. Keep it running. The paired Target Service records startup evidence and performs the application checks. There is no scheduled cutover, new HTTP approval endpoint or automatic retry after a hold.

**Use only disposable, isolated VMs with synthetic data.** The command shuts down guests, changes which guest can serve traffic and writes whole system disks. It requires a previously completed, verified guided return. A fresh installation must first complete the [operator-led exercise](MIGRATION_PLAN.md#application-check-lab-setup). It does not provision Windows, accounts, shares or SQL. Existing manual jobs keep their settings.

## Fixture

| Component | Required setup |
| --- | --- |
| Controller | Dedicated Windows Hyper-V environment inside the lab. Run elevated under the original paired console profile. The controller also serves as the test client. Keep external links, default routes and forwarding disabled. Use one internal switch with only its host adapter, the two server adapters and one ordinary client adapter. |
| Servers | Two local generation 2 VMs with Secure Boot, one static MAC each, one same-size GPT system disk on SCSI 0 at location 0 and one empty DVD drive each. Use distinct standalone VHDX files. Disable automatic start and automatic checkpoints. Remove no snapshots during a rehearsal. Start with the original serving and the replacement off. |
| Ordinary client | A separate generation 2 guest on the same switch, initially off, with one static MAC, one disk, one empty DVD drive and no automatic start or checkpoints. It observes both ports independently through PowerShell Direct. |
| SIMM | Matching controller, paired Target Service and source agent. Exactly one console pairing to the private service address, a current matching service heartbeat and a completed guided return with background startup and application checks enabled. Preserve the original and replacement disk identities and the paused, verified forward job. All other jobs must also be paused with no cutover scheduled. |
| Storage | Keep an independent fallback before starting. Use local NTFS directories for media and work. Reserve drive letter `W:` for temporary read-only inspection. Leave space for a copy of the original VHDX, receiver images, Windows PE preparation and logs. Keep working folders private. |
| SMB | Only the two synthetic shares `SIMMOrders$` and `SIMMRecovery$`, rooted at `C:\P7Returned\Orders` and `C:\P7Returned\Recovery`. Include `orders.csv` and the [known recovery file](MIGRATION_PLAN.md#application-check-lab-setup). Keep the sample files read-only to the standard test user. |
| SQL | One default instance with trusted TLS for the private service IP on TCP 1433. Use `SIMMRecovery.dbo.Probes` with the documented known row, one data file and one log file under the standard SQL installation path. Keep the separate synthetic negative control database `P7HeldA` offline. Both user databases are required. |
| Clients | For domain members the service performs the fixed file and database probes. On a workgroup the paired agent performs them on the server as LocalSystem. Give SYSTEM read and insert access to the fixture table. Verify shared memory and an existing x64 Microsoft ODBC Driver 18 or 17 for SQL Server. SIMM checks the transport on both SQL connections and stops on a mismatch. Keep the standard test account separate. The standard test identity must be able to read all fixture files and rows, without SQL sysadmin membership. The ordinary client checks TCP 445 and 1433. Drain all writers before review. |

On workgroup servers, the Target Service verifies both ports and the paired agent performs the fixed data operations locally. This evidence retains the **Review** verdict because it cannot establish a network sign-in. The isolated controller separately checks an authenticated standard user's share and trusted SQL readbacks and two denied write attempts. Before ordinary access it rechecks the current service result against the same leg's journal, both client observations and the independent readback. A missing, changed or expired record holds the operation.

On the isolated switch, verify outbound TCP from the controller and the sending server to each of the three receiver addresses and the plan port. A default-deny controller needs a scoped rule for this executable, source address, interface, port and three destinations. A previous plan's addresses do not cover a new plan. Keep the default policy in place. Leave external links disabled. Remove temporary permissions only after the receiver sessions have ended.

## Plan

Use a new job name, the paired agent ID and the completed operation ID from the local SIMM records. The six distinct addresses must be private IPv4 addresses on the dedicated subnet. The three temporary receiver addresses must be unused by previous jobs. No sign-ins belong in this file. The following values are fictional.

```json
{
  "Name": "Rehearsal-02",
  "Agent": "paired-agent-id",
  "Prior": "completed-operation-id",
  "Original": "LAB-ORIGINAL",
  "Replacement": "LAB-STANDBY",
  "Observer": "LAB-CLIENT",
  "TestIP": "10.77.8.20",
  "ObserverIP": "10.77.8.21",
  "ServerIP": "10.77.8.10",
  "MoveIP": "10.77.8.31",
  "ReturnIP": "10.77.8.32",
  "ProtectionIP": "10.77.8.33",
  "Prefix": 24,
  "Port": 44380,
  "MediaDir": "D:\\Lab\\Media",
  "Work": "D:\\Lab\\Records"
}
```

Create the parent and work directories. Leave the new media directory absent. Mount the matching x64 Windows installation DVD inside the controller VM and keep it mounted. The following examples show executable arguments. Use a launcher that can wait for the Windows process, supply standard input in memory and collect its output and exit code.

### Space and workload options

Leave the optional fields out for the usual independent VHDX copy. Review the disk space and available job slots before authorizing a run. The move, return and new protection each need one free slot. With the standard limit of 64, start with at most 61 saved jobs. A paused job still counts. Use a fresh disposable fixture when the agent is full. Retain the earlier jobs and their evidence.

For a fresh run with client draining, SIMM reads the Hyper-V memory balancer during review and again before it claims the approval. The controller needs room for either server and the observer, and for both servers during the copy. Windows can report more available memory than Hyper-V can assign. If the counters are unavailable or there is too little room, check the controller and review again. Leave additional headroom for the workload. A passing reading does not reserve memory or guarantee startup.

| Optional plan setting | Effect and conditions |
| --- | --- |
| `FallbackZIPMiB` | A positive limit requests a compressed recovery file. The run stops if the archive would exceed this many MiB. Without a base it contains the complete original disk. |
| `FallbackBase` and `FallbackBaseSHA` | Use both with a ZIP limit for a two-file recovery set. Give the absolute path of a separate, offline local VHDX and its lowercase SHA-256. The base and source VHDX files must be nonempty multiples of 64 KiB, each at most 128 GiB. Retain the base and the delta together. Losing either prevents reconstruction. Keep the independent recovery copy as well. |
| `ClientDrain` | Enable only with the verified base and a cooperating synthetic client. Before each final copy the client must stop issuing writes, close open handles, settle every outstanding result and provide the current receipt. Keep generating demand in the client queue. The application does not generate the workload. |
| `ProtectOnMediaVolume` | With client drain and a separate media volume, place the last protection ISO there. This leaves space for the reviewed return image. The return image stays in its operation folder. |

Prepare receiver media again when the executable or the controller's Windows time zone changes. SIMM sets the zone on the new Windows PE image and checks it before reuse. It does not change the controller's clock. An unrecognized zone or an unverified image stops preparation.

For each direction, the controller writes `move-client-drain-intent.json` or `return-client-drain-intent.json`. The client supplies the matching `.receipt` file in the run folder, for example `move-client-drain.receipt`. It must name this run, review, direction, job, owner and request digest. The controller allows three minutes for the response, checks the time and last acknowledgement, then rereads the checkpoint, settings, request and receipt. An earlier receipt, a pending write or an error stops the run. Keep workload and administration identities separate.

An approved writer can resume while SIMM prepares return media. The two writer notices record the reviewed owner. Neither notice opens access. Check ordinary access on that owner and verify a fresh file and trusted SQL write before counting a successful reconnection. Measure downtime between acknowledged writes, including the wait for the application and client. Record final copy time separately.

In each direction of a fresh rehearsal with a recovery base, SIMM reads the detached receiver ISO before asking clients to pause. The request records its SHA-256 in `lockedMedia`. Compare it with the same leg's media record. SIMM keeps the file open against writes and replacement through its final check. If the lock is lost or the image changes, the rehearsal stops. Keep the folder for review.

### What SIMM verifies before opening access

SIMM verifies and flushes the locked share definitions before taking the final snapshot. Only the matching destination can restore the saved permissions. A changed share name, path, permission or owner stops the handoff. Keep clients blocked if the restoration result is uncertain.

For a fresh forward rehearsal with `ClientDrain` and a recovery base, SIMM checks the original disk read-only and detaches it. It then saves the original while checking the replacement. Both servers stay off. SIMM requires matching files, permissions and SQL files, a clean detach and a verified recovery copy before asking for the separate restart decision. The `timing` entry in `fallback-readback.json` records when each operation started and finished. It cannot authorize a restart.

If either operation fails, keep both servers off and preserve the work folder. An archive in that folder may be incomplete. Check both disk identities, the inspection mount and the last recorded intent before planning recovery. Do not repeat the command.

For a matching offline receiver, SIMM can read the destination as the final copy runs. It reads all destination blocks and rereads every changed block after flushing. If exclusive access is unavailable at open, SIMM checks the entire disk after flushing. Losing a reservation during the copy stops the run. Keep the disk, journals and recovery files for review. Never use a previous timing entry as a receipt.

## Review

1. Prepare Windows PE from the local installation DVD. The command exports a new image, adds this build and verifies the boot files. The reusable image contains no pairing.
2. Run `review` with the plan. Send a single UTF-8 JSON object on standard input and close the stream. Use `Server` and `Observer` for the respective PowerShell Direct sign-ins, `Test` for the matching local standard reader and, when required, `Discovery` for the separate outbound Windows discovery identity. Each value is an object with `User` and `Password`. Use qualified Windows names. Keep this input out of command arguments, environment variables, files, transcripts and logs.
3. Check the returned server, three VM identities, prior recovery point, plan, hardware, media, service, jobs and live inventory against the intended isolated pair. Examine the ten decisions before accepting any of them. Keep the digest and the sealed review with this operator. A new review is required after 30 minutes or any change.

```text
Server-Inventory-Configuration-Manager.exe --isolated-round-trip prepare E:\ D:\Lab\Media
Server-Inventory-Configuration-Manager.exe --isolated-round-trip review D:\Lab\plan.json
```

## Run

A healthy run needs no further input after the ten decisions below. The two restart decisions, two test admissions and two ordinary access decisions apply only to their named direction. Leave the foreground process open. If a check fails, [preserve the evidence](#evidence-and-holds) and resolve the hold before any further action.

Only after all ten decisions have been authorized, replace `REVIEW_DIGEST` with the reviewed digest. Use the same profile, plan, media and standard-input contract. Each flag is required once in the displayed order.

```text
Server-Inventory-Configuration-Manager.exe --isolated-round-trip run D:\Lab\plan.json REVIEW_DIGEST --approve-setup --approve-move-copy --approve-move-restart --approve-move-test --approve-move-open --approve-return-copy --approve-return-restart --approve-return-test --approve-return-open --approve-protect
```

| Decision | Scope |
| --- | --- |
| `setup` | Check the offline standby, shut down the original, retire the completed isolation policy while both VMs are off, restart the original once and recheck the baseline. |
| `move-copy`, `return-copy` | Authorize each direction separately. Boot a scoped receiver from optical media, copy the whole disk, enforce isolation and verify the final copy and outgoing shutdown. Compare the offline disks. Preserve the original fallback before replacement startup. |
| `move-restart`, `return-restart` | Start the reviewed owner once per leg. Confirm the job receipt, VM, disk, adapter, Windows boot, startup grant and service proof with both client ports closed. |
| `move-test`, `return-test` | Admit the designated test address. Verify the prior data and a distinct new file and SQL row, including readback. Check denial from the ordinary client and read all data through the standard account. |
| `move-open`, `return-open` | Allow ordinary access on the confirmed owner only after fresh checks. Observe both ports from each client again. |
| `protect` | Verify a fresh forward recovery point after the returned client's write. Pause the new job, check the offline image and recheck the fallback. |

## Evidence and holds

Compare the [first standard Windows timings](VALIDATION.md#december-25-standard-windows-round-trip) and the [retest](VALIDATION.md#december-26-online-copy-and-cutover-results). Record the online copy time separately from the gap between acknowledged writes. Keep queued requests separate from submitted ones. If a client cannot confirm that writes have stopped, hold the move and reconcile the last submitted request on the confirmed owner.

Preserve each failed run. A new review after retiring a hold must verify the old receipts and job definitions against the current hardware, isolation and owner. A stopped attempt cannot be resumed by repeating the old command.

### A hold before the first disk boot

If the service check failed at `move-boot-order`, keep both servers off. Preserve the receiver image, client ledger, service watch, sealed review, claim and every event. Confirm the final copy and its readback, independent recovery copies of both disks, both deny rules on each server and every acknowledged write. A waiting watch is still active. Do not change a watch, force its expiry, start the replacement or retry the command.

Only a separate administrator review can return the original to service. The Target Service must first report expiry without a startup request, permit, network claim or test. Verify that result in the paired console. Before retiring isolation, independently verify that both machines are off. Keep the replacement off. Verify the original as sole owner, the rollback of the one new job to paused, the original job definitions, the live data and the prior protected point. Resolve any uncertainty before a new review.

For this one history, the new plan must supply all of the following evidence. It also needs a new name, work directory, media directory, three unused receiver addresses and ten new decisions.

| Plan field | What the new review verifies |
| --- | --- |
| `Retirement` | Digest of the consumed, sealed review that retired the previous completed policy |
| `ClosedHistory` | Name of the earlier rehearsal directory beside the new one |
| `ReconciledOperation` and `ReconciledDigest` | Identifier and digest of the cancelled policy after the separate retirement |
| `PreBootProof` | Digest of the exact preserved files and terminal watch |

For `PreBootProof`, use lowercase SHA-256 for each complete file. Include the 41 event files through `held.json`, `move-client-drain.receipt`, `move.iso` and the earlier `plan.json`, each keyed by its filename. Include the service's expired watch under the key `watch`. Hash the UTF-8 bytes of the compact JSON object of those 45 hashes, sorted by key, with no byte-order mark or final newline. Use the lowercase SHA-256 result. Keep this evidence inside the lab.

SIMM rechecks the files against the paired service, the console's final receipt and the current original. A later intent, a missing or changed record, a different access history or an outstanding decision stops the new review. This check only reads the evidence. It cannot cancel a startup, remove isolation or resume the held operation.

### Review and recovery safeguards

The [December 18 run](VALIDATION.md#december-18-verified-unattended-round-trip) and [December 19 run](VALIDATION.md#december-19-verified-unattended-round-trip) used this command from start to finish. The [December 19 exercise](VALIDATION.md#december-19-closed-console-exercise) used short-lived test operators to observe the service while the console was closed. Keep the foreground process open for this procedure. Do not interrupt it to reproduce the separate service exercise.

The review is sealed to the Windows operator. The controller claims it once and records each intent before acting. The authorization window ends six hours after review. Polling observes receipts and power state. A missing reply never authorizes another write, restart or network change.

On success, compare the run directory under `Work` with the persisted SIMM state. Check the original is the sole writer, the standby is off and denied both application ports, both new acknowledgements survived, the new recovery point was verified and all jobs are paused. A paused point covers data up to its recorded time only.

On a hold, preserve the sealed claims, service receipts, application records, journals, media and fallback. Treat any outstanding action as uncertain. Independently establish both VM states, disk ownership, access rules, service identity and acknowledged data. Keep ordinary traffic blocked until an administrator reconciles the evidence. Never delete a claim, replay the command, or infer ownership from a timeout. The narrowly scoped review of an already confirmed return requires a separate decision and refuses prior test or protection intents. It cannot repeat the return restart.

If a receiver never becomes ready, verify the optical-only boot, recorded image digest and effective outbound policy before touching either guest. A successful boot does not establish connectivity. The controller can time out waiting for an address that Windows has denied locally. Preserve the journal. Never resume the old invocation. If setup already retired the old access policy, the separate recovery review checks that exact retirement, the original service, both disks, the jobs and the live data. A new plan must use unused receiver endpoints. It cannot authorize the old maintenance or policy change again.

If the service reports a busy Hyper-V console, compare the service result time with the foreground inspection. Read-only pair checks can wait up to 30 seconds for the lock. After acquisition SIMM reads both live adapters and both disks. Changes to access rules still refuse a busy lock immediately. An abandoned lock stops the operation for reconciliation.

The Target Service replaces its status file when it publishes a heartbeat. SIMM can wait briefly for that file to open. If it still cannot open the file, reports a version or pairing mismatch, or finds a heartbeat older than 45 seconds or dated in the future, keep both servers isolated. Check the service and its agent pairing. Compare the failure time with the last saved intent and the actual VM state. A healthy heartbeat observed later cannot complete a held action.

After the standard account finishes reading the shares, Windows can keep files open briefly. Before the next check for open files, SIMM allows up to 30 seconds from that successful read. Time already spent on other checks counts. No action is needed while it waits. SIMM then verifies the open files and their owners. It never forces a file closed.

If the check stops, open **Computer Management > Shared Folders > Open Files** on the server that was serving the shares. Match the paths and user to the reviewed test client. More than 32 open entries exceeds the inspection limit. If Windows could not list the entries, verify that the share service and the inspection account can read the list. Preserve the original result even if the files have since closed. Identify any writer, reconcile its last acknowledged data and check both machines before a new review. Never run the held command again.

A failed check after test admission consumes that startup's one opportunity to run the probes. Compare the service result, agent claims, file hashes and SQL row hashes with the inventory taken before the probe. Confirm both power states and the exact client rules. Preserve the hold even when the independent reads match. Those reads cannot replace the failed proof, authorize ordinary access or create a new recovery point. The confirmed-return review excludes a prior test intent. Use a fresh review only from an eligible, completed and protected baseline. See the [December 18 hold](VALIDATION.md#december-18-live-return-held-at-the-application-check).

If SQL times out on the first post-boot consistency check, keep both clients blocked. Preserve the original failure and correlate the boot, check time and SQL events with the recorded phase. A later clean check can help diagnose the failure. It cannot replace the missing proof. See the [SQL hold and independent recovery](VALIDATION.md#earlier-december-18-sql-hold) and the [fresh verified round trip](VALIDATION.md#december-18-verified-unattended-round-trip).

Receiver media carry temporary pairing material. Keep them inside the restricted lab. Publish only synthetic aggregate results. See [the recovery runbook](MIGRATION_PLAN.md#phase-7-recovery-runbook) for separate interruption and configuration trials.
