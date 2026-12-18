# Windows volume capture lab

This is a private Windows Server x64 experiment for [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7676932287). The app does not import, package or start it. Neither CI nor the host may install or run it. Code and tests are under [tests/volumelab](../tests/volumelab).

## Windows Server coverage

These results cover two isolated 224 MiB partitions on a disposable x64 Server Core source and a separate, driver-free Server 2025 Core receiver on the same host. Each successful driver run requires the two live bindings on the eight present volume stacks, one-boot Verifier on the lab module alone and clean removal. Use the build numbers below to identify what ran. They do not establish support for every patch or storage stack.

| Source build | KMDF | RAW and control passes | Paired RAW captures | NTFS cases | SQLite pairs including writer exits | Change records | Paired deliveries to 2025 |
| --- | --- | ---: | ---: | ---: | --- | ---: | --- |
| 2025 26100.32230 | 1.35 | 96 | 3 | 9 | 3 including 0 exits | 1,954 | 3 of 3 |
| 2022 20348.587 | 1.33 | 96 | 3 | 9 | 4 including 2 exits | 2,700 | 4 of 4 |
| 2019 17763.3650 | 1.27 | 96 | 3 | 9 | 4 including 2 exits | 2,510 | 4 of 4 |
| 2016 14393.693 | 1.19 | 96 | 3 | 9 | 4 including 2 exits | 2,577 | 4 of 4 |
| 2025 26100.32230 (follow-up) | 1.35 | 96 | 3 | 9 | 2 including 2 exits | 1,363 | 2 of 2 |

The prototype targets [KMDF 1.19](https://learn.microsoft.com/en-us/windows-hardware/drivers/wdf/kmdf-version-history), and [PowerShell Direct](https://learn.microsoft.com/en-us/windows-server/virtualization/hyper-v/manage/manage-windows-virtual-machines-with-powershell-direct) manages the isolated lab. The oldest Windows Server version for that combination is 2016. This driver has no qualification on Server 2012 or 2012 R2. SIMM's existing replication methods and Pause behavior keep their current requirements. Do not offer this path on an unqualified system.

### What the two-volume capture required

The [writer](../src/app/continuousrepl_volume_pair_windows_test.go) measured each hold from just before requesting its reservation until rollback released it. Both competing connections had to report busy. The interval includes application checks and the coordinated shadow set. It measures the synthetic writer's wait, separate from SIMM's Pause command. Each two-volume trial had two holds, at transfers 8 and 24. The backlog is the highest observed sample on either member. Brief higher levels between samples are possible.

| Source | Holds | Shortest (s) | Longest (s) | Driver records | Pages reread | Peak sampled records |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 | 6 | 12.515 | 19.918 | 1,550 | 398 | 49 |
| 2022 | 8 | 17.527 | 19.021 | 2,144 | 548 | 36 |
| 2019 | 8 | 16.809 | 18.713 | 1,938 | 564 | 24 |
| 2016 | 8 | 15.806 | 16.218 | 2,005 | 564 | 24 |
| 2025 follow-up | 4 | 13.108 | 13.504 | 1,079 | 280 | 42 |

Each of the 34 partition replays had at least one difference between the write-only reconstruction and the [locked reread of trimmed pages](#deleted-extents-in-the-sqlite-trial). Always reread the entire indicated set. Keep the lock, recheck the map and compare the whole partition. Guessing the contents of deleted extents would invalidate the comparison. Across both series the 8,716 driver records, 2,354 page rereads and 34 terminal marks accounted for all 11,104 change records.

### Cold recovery results for the first series

One untagged Windows x64 engine test executable passed all 107 tests and 357 subtests on each clean source with Secure Boot enabled and its peer off. A separate application test executable passed 14 Pause or rollback cases and eight paired-channel cases on each build. Both suite durations include PowerShell Direct overhead. Server 2016 used the [verified SQLite fixture](#server-2016-fixture). The other three sources used the system runtime. The separate receiver used Server 2025 with SQLite 3.51.1.

| Source | SQLite | Engine (s) | App (s) | Histories | Five sessions (s) | Longest interval (s) | Files returned |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 | 3.51.1 | 69.072 | 7.843 | 3 | 522.625 | 130.769 | 48 |
| 2022 | 3.29.0 | 65.218 | 8.044 | 4 | 541.508 | 149.284 | 64 |
| 2019 | 3.23.2 | 66.664 | 7.388 | 4 | 543.943 | 149.627 | 64 |
| 2016 | 3.55.0 | 58.867 | 6.535 | 4 | 533.770 | 150.552 | 64 |

The [offline trial](#offline-continuation-of-a-paired-transaction-history) used five boot sessions per source build. Each session handled its entire batch of histories. The longest interval runs from the last verification in one session to the last verification in the next. Both offline measurements include guest shutdown, startup, staging and checks. They exclude the [separate archive transfer](#return-of-the-archived-database-files). Each archived file counts once, even though both roles reopened their journals. These timings apply to a supervised trial on one host and cannot establish a recovery objective.

For the ordinary regression check, compile without either lab tag. Use a new temporary directory and a fresh process for each suite on the isolated guest after driver removal. Compare every top-level test name with the selected branch tests. Reject skips, failures and leftover child processes. These cases use synthetic jobs, temporary files and loopback channels.

- Engine checks cover seven [volume group cases](../internal/continuousrepl/frozen_group_test.go), four [pair cases](../internal/continuousrepl/frozen_pair_test.go) and the other 96 ordinary replication cases.
- Application checks cover all five [volume sync Pause cases](../src/app/volsync_pause_windows_test.go), two [file replication race tests](../src/app/repl_job_test.go), two [per-VM cases](../src/app/movebatch_pause_test.go), [plan Pause](../src/app/movebatch_test.go), migration history, rollback, test failover and the whole recovery point boundary. Eight [paired-channel cases](../src/app/continuousrepl_test.go) include the four [epoch switch and restart combinations](../src/app/continuousrepl_switch_test.go) as subtests. The shipping app excludes the engine.

### Interrupted writers on fresh Server 2025 disks

The follow-up used new OS children and new data disks on both guests. It added two interrupted database histories and three paired RAW transfers. Each of the four source builds now has two trials in which the writer exited during transfer 17. Each source recovered commit 16 and continued through 24. The clean 2025 receiver independently rolled back both new histories in both orders and reproduced the final files byte for byte. The additional five [offline sessions](#offline-continuation-of-a-paired-transaction-history) took 472.082 seconds with a longest interval of 121.031 seconds between completed batches. The subsequent return delivered 32 archived files. On the clean 2025 source, the expanded ordinary suite passed 108 tests and 357 subtests in 70.134 seconds, including the [idle third volume](#checking-larger-groups-of-journals). The earlier four-build results above use the original 107 tests.

Across the 17 application histories the receiver accepted all 289 matching transaction positions and rejected 4,624 mixed positions, 289 swapped pairs and 17 altered histories that still balanced. All 34 journal rebuilds matched. The first 15 application receipts and the last two were rechecked in separate receiver boots with the source off. The archive returns delivered 272 files in 289 attempts. Both peers reopened their own journals separately. No live ownership changed.

| Forward stage across 17 histories | Confirmations | Attempts | Bytes sent by source | Bytes read by source |
| --- | ---: | ---: | ---: | ---: |
| Seeds and proof | 1,706 | 1,723 | 39,485,523 | 406,093 |
| Debit changes | 6,244 | 6,261 | 47,423,765 | 1,377,195 |
| Credit changes | 4,860 | 4,877 | 39,103,622 | 1,081,040 |
| Total | 12,810 | 12,861 | 126,012,910 | 2,864,328 |

These are socket counts, including connection overhead and one exact retry per stage per history. They exclude RAW traffic and the separate archive returns. The [process measurements](#accounting-for-a-paired-transfer) include verification work. For the 13 histories with complete process totals, the receiver read 28,180,052,795 bytes and wrote 6,298,181,640. Server 2019 ran before these counters were added.

### Server 2016 fixture

On 14393.693 the Storage module reserved 32 MiB automatically and the 24 MiB data offset was unavailable. Stop at that error. Only on a new, empty 256 MiB lab disk with the expected virtual disk ID and slot, verify that the sole partition is the automatic Microsoft reserved partition. Use the [16 MiB MSR layout](https://learn.microsoft.com/en-us/windows-hardware/manufacture/desktop/configure-uefigpt-based-hard-drive-partitions?view=windows-11#microsoft-reserved-partition-msr) at offset 1 MiB before creating the usual 224 MiB partition at offset 24 MiB. Recheck every identifier. Never repurpose an existing data disk.

Build 14393 ran KMDF 1.19 and selected `0x000209bb` for standard Verifier. Its two scratch stacks contained `volsnap → VERIFIER_FILTER → SimmVolLab → VERIFIER_FILTER → volume → volmgr`. Require that complete order, the exact flags and just the one module before accepting the instrumented stacks. The other six stacks had no lab filter. Do not ignore arbitrary filters. Keep the existing adjacent-driver checks on newer images.

The 14393.693 image had no system SQLite. For this **source workload only**, use the [official x64 SQLite 3.55.0 archive](https://www.sqlite.org/2026/sqlite-dll-win-x64-3550000.zip) with the [publisher's SHA3-256](https://www.sqlite.org/download.html) `5f7a30b2c16df8173222e9f2d32713ee894c0b8bc71e378d5880043ed3820a14`. Copy only the verified `sqlite3.dll` into the fresh disposable source as `C:\SIMM909\simm909-sqlite3550000.dll`. Do not install a system library, distribute the DLL or change the driver. Run TestVolumeLegacySQLite with the private source identity, `SIMM_LAB_RECOVERY=disposable` and the private TEMP and TMP directory `C:\SIMM909Driver` before seeding. The [test fixture](../src/app/continuousrepl_volume_sqlite_windows_test.go) pins the resolved path, single link, byte length and SHA-256 while holding the file against writes and deletion. Check the runtime version, required exports, truncated data and three individual changes. The newer servers and receiver use their native library. The additional dependency belongs only to the synthetic writer and verification tests.

## Application recovery and backlog targets

These engineering targets apply to a supervised Server 2025 trial with two 224 MiB partitions. They measure the last quiesced boundary, catch-up of already captured changes and time to validate the recovered files. They exclude client reconnection, a machine boot, application startup, a full server restore and any production RPO or RTO commitment.

| Trial | Acceptance criteria |
| --- | --- |
| Admission under pressure | Each of the two 41,376-byte rings fills exactly. The writer finishes with 40 records still in the driver. No missing writes, extra reads, skipped records or unacknowledged space reclamation. |
| Catch-up on the private switch | Withhold a durable reply for 2 seconds and pace retries at 768 KiB/s. For an interrupted ledger writer use 5 seconds and 192 KiB/s. Discard the first and middle replies on each change stream. Require exactly two extra attempts per stream and zero outstanding payload within 90 seconds per leg from the start of paced catch-up. |
| Recovery point | All three applications agree at 8 and 24. Exclude the incomplete 25th transaction and event. Reopen the independently continued copies at 32. Any lost acknowledged change, surviving partial operation, mismatched epoch or changed mounted image fails the trial. |
| Receiver validation | Allow 180 seconds per TestVolumePairLedgerMount invocation for local journal replay, temporary disk creation, seed and final inspections, private continuation, detach and hash verification. Repeat after a cold guest restart with the source off. Use test elapsed time from that guest. |

### Exact capacity on the disposable source

Before formatting X, run [TestCaptureBacklogRecovery](../tests/volumelab/backlog_windows_test.go) under the same RAW guards. Each ring holds eight writes and two flushes, including the synthetic offsets, flush sequence and 36-byte headers. During Pause, let the writer finish its 48 writes and 12 flushes. Refuse the 21st record before the input callback and require the identical driver record after sealing. Verify the local partition bytes before replay.

Use the private in-guest target journal for three cycles of 20 records. Lose a receipt at relative position 1, 10 and 19 respectively. Close and reopen both journals with the backlog full, after each loss and after each drain. Require the identical duplicate reply, the exact byte and record counts, a final Pause generation of 7 and independent reconstruction of the complete image. Also run TestCapturePressure and TestCaptureBatchPressure to verify that loss beyond the bound still invalidates the window.

The [source measurement](../internal/continuousrepl/backlog.go) counts the capture and delivery rings under one lock. It excludes the seed and rejects ambiguous journal state. [TestBacklogCapacityAndReceipts, TestBacklogUncertainHandoff and TestBacklogConcurrentCapture](../internal/continuousrepl/backlog_test.go) use ordinary files and require no driver.

#### Measured backlog after a lost receipt

On Server 2025 build 26100.32230, six fresh runs reconstructed all 360 records and 1,476,576 payload bytes. Each run held 40 records in the driver while both journals were full. Each journal occupied exactly 41,376 bytes, including ten headers. All 18 cycles finished with zero records outstanding. The source and target reopened together 54 times. Ten additional single-record and batch overload cases correctly invalidated the affected capture.

The table measures the paced drain after reopening the two journals. The sender retries the first pending record and gets the same durable receipt. These are six observations per row at 512 KiB/s with a local journal in the source guest. They exclude the restart and network transport.

| Lost reply in batch of 20 | Records still pending | Payload bytes | Minimum (ms) | Median (ms) | Maximum (ms) |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 20 | 82,032 | 474.50 | 481.83 | 486.70 |
| 10 | 11 | 41,028 | 261.30 | 270.14 | 276.66 |
| 19 | 2 | 6,160 | 31.64 | 43.01 | 48.25 |

In the ordinary [process exit test](../internal/continuousrepl/buffered_test.go), a crash before queuing leaves the frame in capture. A crash before trimming leaves a single delivery record after reconciliation. The [group tests](../internal/continuousrepl/frozen_group_test.go) check that only the member missing an acknowledgment reports pending work. An idle member with an unconfirmed seed still blocks the group even when every source reports zero pending records.

### Catalog and report profile

Follow [the paired SQLite procedure](#two-databases-in-one-shadow-set) with a fresh ID for each history. Append the optional argument `reports` to every [joint supervisor](../tests/volumelab/driver/joint.ps1) invocation. Set `SIMM_JOINT_WORKLOAD=reports` for the capture or crash test and source reopen. Leave it unset for the original ledger-only profile. The supervised writers use separate trial directories beside each ledger. No supplied path, report data or SQL reaches the writers.

1. Seed a [SQLite catalog](../src/app/continuousrepl_volume_catalog_windows_test.go) on X. At update, TestVolumePairCatalogWriter holds a reader at 8, commits through 24 under FULL synchronization with automatic checkpointing disabled and checks both views. Use [SQLite cache flush](https://www.sqlite.org/c3ref/db_cacheflush.html) on the next uncommitted transaction and exit the child without closing either connection. Require the previous log prefix, 16 WAL commit markers and an uncommitted suffix containing whole frames.
2. On Y, [append and sync one JSON event per transfer](../src/app/continuousrepl_volume_workload_windows_test.go). Build the SIMM HTML report from a fictional inventory and publish a ZIP with the inventory JSON, HTML and completed events by replacing a closed file on the same volume. After 24, append exactly the first 19 bytes of the next event. These writers finish before each coordinated shadow. Only the two ledgers participate in the attached SQLite transaction.
3. Compute SHA-256 over the ordered binary SHA-256 values for the catalog, its WAL when present, the log and the archive. Require identical results before the freeze, from both exposures together and from the live files afterward. Keep only the two 32-byte application digests in the existing proof, encoded as lowercase hex. The [WAL index](https://www.sqlite.org/walformat.html) is disposable. Check its presence at the final boundary but rebuild it on a private copy. Never open the dirty source catalog with SQLite.
4. Retire the driver and restore a clean source boot before connecting to the clean receiver. The [paced transport](../src/app/continuousrepl_volume_backlog_windows_test.go) retains the original Pause sequence. It closes and reopens the source journals after the first lost receipt and again after a middle receipt. Require the same verified replies on redelivery, ordered progress, the correct lagging byte counts and a complete drain on each leg. The seed package keeps its single deliberate retry.
5. On the receiver, [construct the seed and final VHDs](../tests/volumelab/joint_mount_windows_test.go) from the received journals. Inspect the seed once and both attachment orders of the final pair. Require the same frozen database hashes and application digests as the source. Only temporary copies may be written. The main catalog alone must still show 8. With the WAL, require database integrity, every expected row through 24 and no 25th row. Check the ZIP directory, entry sizes, CRC, inventory, HTML identity and complete event prefix. Reject damaged, missing, reordered or duplicated events, incorrect tails, truncated WALs, incomplete archives and mismatched report versions. Continue copies to 32 and verify the originals again.

Application bytes travel only in the partition histories. The agreed endpoints say nothing about the consistency of arbitrary intermediate positions. A correct ledger prefix alone cannot certify the other applications.

### Restart between application volume deliveries

Run [TestVolumePairLedgerHalf](../tests/volumelab/joint_half_windows_test.go) on both clean guests after the debit stream completes and before starting the credit stream. Supply the same independently delivered seed package. Require a frozen debit journal, a paused credit queue with no confirmed changes and no credit receipt or published application files. The receiver must reconstruct the debit image and still reject the pair.

Use two fresh histories to exercise both power-up orders. With the interrupted writer, shut down the source first and then the receiver. Start the receiver alone and repeat the partial check. With the ordinary writer, reverse the order and check the isolated source. In each case start the second guest only after the first passes. Verify that both boot times changed, check the remaining guest and then send the credit stream. Retain the first delivery across both boots. Do not deliver a replacement seed or infer readiness from an empty queue.

These are orderly shutdowns of disposable VMs. Abrupt writer exits and lost application receipts are different faults. A shared Hyper-V host cannot establish independent storage failure or physical power loss behavior.

### Server 2025 application capture results

These four new histories are separate from the 17 ledger histories in the Windows Server table. The source ran Server 2025 build 26100.32230. The driver was present on two of eight volume stacks under one-boot Driver Verifier. All 96 RAW controls, three paired RAW captures and nine NTFS cases passed before the application trials. The [full-queue measurements](#measured-backlog-after-a-lost-receipt) used a local target journal.

| History | Ledger writer exit during 17 | Hold at 8 (s) | Hold at 24 (s) | Debit records | Credit records | Locked page rereads |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 1 | No | 31.316 | 16.706 | 444 | 362 | 157 |
| 2 | Yes | 13.505 | 14.111 | 471 | 381 | 166 |
| 3 | No | 13.818 | 14.516 | 461 | 374 | 153 |
| 4 | Yes | 15.045 | 23.890 | 486 | 398 | 163 |

All eight shadow sets had nine stable writers before and after each hold. Both competing ledger connections reported busy during each hold. The median hold was 14.780 seconds. Each partition needed a locked reread of trimmed pages. The replay using writes alone differed in all eight cases. Together 2,730 driver records, 639 rereads and eight final markers accounted for 3,377 journal records. The largest observed backlog on either driver queue was 41 records. It is a sample, so it can miss brief peaks.

Each source replay matched the complete locked partition and both shadow boundaries. All four catalog processes exited after flushing uncommitted work. In each case SQLite recovered the 16 new commits to reach transaction 24, excluding nine uncommitted log frames. The event log and inventory archive agreed at 24. Both rollback orders recovered transaction 16 for each interrupted ledger writer and reproduced the final ledger pair at 24. Reversing roles or mixing versions failed validation.

The inventory, event log and catalog finish their changes before the coordinated shadow. The trials exercise agreement at the two held boundaries. They provide no atomic commit across independent applications between those boundaries.

### Uneven volume backlogs after a sender exit

Run [TestLabUnevenVolumeRecovery](../internal/continuousrepl/uneven_outage_test.go) with the `simm_repl_lab` test build in the clean disposable guest. Keep its peer off. This is a file-backed three-member fixture. It requires neither an installed driver nor a network connection. Use a fresh guest-local temporary directory and the same executable for child processes. Run [TestLabPacedOutageCycles](../internal/continuousrepl/outage_test.go) separately in the same suite to check new input arriving during catch-up.

Each of 24 batches replaces 64 pages of 4 KiB each in a different order. During Pause the first member holds eight frames in delivery and 56 in capture. The second member carries one SHA-256 digest of the completed page image. The third keeps its one-byte page count unchanged. Alternate sending the digest before or after the pages. Stop the sender process immediately after the receiver durably applies the first, 32nd or 64th page record and before the sender receives the reply. Only the test supervisor retains a fingerprint of the missing receipt.

On the clean Server 2025 receiver, every retry reproduced the expected receipt without moving the target twice. In four batches the digest and all pages had already arrived. Target-only validation could read the correct images, yet joint inspection refused to call the application until the source confirmed the missing receipt. All 24 groups passed only after catch-up, another Pause and a fresh reopen. The final profile covered 1,536 page updates, 24 digest updates and 24 duplicate deliveries. The page-count member stayed idle.

| Page records applied before exit | Page records outstanding | Minimum (s) | Median (s) | Maximum (s) |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 64 | 2.093 | 2.175 | 2.199 |
| 32 | 33 | 1.106 | 1.190 | 1.235 |
| 64 | 1 | 0.096 | 0.118 | 0.147 |

Each row includes four digest-first and four digest-last runs. Timing starts after the child exits and includes reopening the journals, checking the incomplete group, draining pages at 256 KiB/s, sending any pending digest, reopening again and validating all three images. Exclude child launch, outage duration, physical disk recovery, VM startup and network transmission from these figures. An earlier development pass used sparse page changes and did not compare receipt fingerprints. It is excluded from the table.

The separate 12-cycle outage test confirmed 2,755,200 payload bytes in 672 records from 2,804,400 attempted bytes. It retained the 96 records added during catch-up for subsequent drains. Its longest observed interval from admission through completion of the associated replay batch was 2.039 seconds. This is an upper bound for the fixture, separate from the measurement above.

The clean Server 2025 source repeated both cases separately with the receiver off. Its local recovery range was 2.178–2.239 seconds for 64 outstanding pages, 1.152–1.214 seconds for 33 and 0.098–0.159 seconds for one. The respective medians were 2.227, 1.165 and 0.124 seconds. The second 12-cycle run retained the same 96 additional writes. The longest interval through the replay batch was 2.450 seconds. These are separate observations of the same workloads.

### Backlog during grouped delivery

The [group delivery tests](../internal/continuousrepl/group_test.go) check both source rings before delivery, while waiting for a cumulative receipt and after reopen. Each record contains five payload bytes plus its header. A lost response must retain the original group even when two later changes arrive. A Pause followed by a resume still invalidates the older reply.

| Exit after a sync | Capture records on reopen | Delivery records on reopen |
| --- | ---: | ---: |
| Transfer intent or queue data | 5 | 0 |
| Queue checkpoint or release of capture space | 0 | 5 |
| Receiver intent, data or checkpoint | 0 | 5 |
| Source receipt | 0 | 0 |

Each of the eight exits then adds two new changes. A completed source receipt allows only those two to travel. Otherwise require all seven, with the original group preserved if the receiver recorded its intent. Check the reconstructed image and an empty backlog afterward. In the 24 write, sync and partial-write cases, a failed source or input journal must return an error without reporting a backlog. A failed receiver must leave all six outstanding records on the sender.

The shuffled Windows race run passed 111 tests and 357 subtests in 118.816 seconds. Five additional runs of the backlog and grouped delivery tests passed 55 tests and 235 subtests in 13.076 seconds. Neither run skipped a case. These were ordinary file tests with no volume driver dependency.

### Recovery when one member fills its target history

Run [TestLabGroupHistoryExhaustion](../internal/continuousrepl/group_exhaustion_test.go) with the same file-only lab build, in a clean disposable guest with its peer off. Use new temporary directories for each case. The three members hold six 4 KiB pages, their SHA-256 digest and the page count. Begin with zeroed pages and their correct digest. Keep the writer stopped throughout the change of epoch.

1. Admit six distinct page changes. Fill the target with the first two. Require a refusal without a receipt on the third page. Four records must remain outstanding across the two full source rings. An additional capture must stop before reading its input. Apply the new digest separately and lose its receipt. Leave the count unchanged.
2. Pause each member and require refusal to stage a new seed. Resume the target before the source. Separately stage all three replacement seeds at their own captured positions using the same new epoch and an exact two-slot budget. Each selector must still point to its old history.
3. Exercise all six orders for selecting the three replacements. Exit the child after the first selection, then repeat from fresh fixtures after the second. Reopen each selector and require exactly the selected prefix. Reject mixed epochs. Check that the old journals still contain the same histories and four, one and zero outstanding records respectively.
4. Replay the entire selection plan, including any already completed steps. Reject the old records and receipts. Pause, reopen through the selectors and validate the new pages, digest and count together. Resume, change the first page, update the digest and leave the count idle. Pause and reopen again. The original three histories must remain readable and unchanged.

The supervisor supplies the frozen snapshots, common epoch and intended membership. Selecting one member does not atomically change the others. Recovery depends on replaying the same plan before allowing new writes. These file checks cannot establish disk failure recovery or automatic group switching.

### Pause during a batch read

Run [TestLabPauseDuringAdmission](../internal/continuousrepl/admission_pause_test.go) from the file-only lab build inside a clean disposable guest with its peer off. The writer and two journals are local test fixtures. This measures the experimental queue only. Existing SIMM Pause controls stay unchanged.

1. Use a 64 KiB image and overlapping 4 KiB writes. Each change contains a four-byte offset. Fill the four-slot delivery queue. Commit the first record at the receiver but hold back its reply.
2. Admit a batch of 63 changes. Hold the first or last read open for 50, 250 or 1,000 milliseconds. Submit Pause while the read owns the lock. Require the batch to finish intact before the command can complete. Pause the receiver and add one more change during Pause, filling the 64-slot input ring. The next read must be refused before consuming input. The source must reject a request to declare recovery complete.
3. Release the old reply with both sides paused, then repeat from a fresh fixture with both sides resumed first. Neither path may free any of the 68 changes. Reopen both sides. Recheck the exact byte counts, cursor and Pause generation. Verify delivery remains blocked on the paused path. Resume the receiver first. Reject earlier commands at both ends.
4. Pace the retry at 512 KiB/s. Require the same first receipt, all 68 payloads in order and an empty backlog. Pause and reopen both sides again. Check the entire image, its independent SHA-256 and both committed positions together.

Record the local Pause delay from the request, the portion after releasing the read, the time through receiver Pause, the paced replay and total time from first admission through confirmation. For this fixture, allow 10 seconds after releasing the read for local Pause and 45 seconds for replay. A stalled producer can delay Pause indefinitely. These limits apply only after releasing the hold or starting replay, respectively.

### Paired delivery and restart results

The four [application histories](#server-2025-application-capture-results) crossed the private switch after the source driver, test certificate and test signing were removed. Both Server 2025 guests ran with Secure Boot enabled. The receiver confirmed 458 seed records and 3,377 change records. The 3,855 attempts included one deliberate duplicate per seed package and two per change stream. Each lost receipt left the corresponding data outstanding until acknowledged. The eight change queues all drained to zero.

| History | Guest started first between deliveries | Seed records | Change payload (bytes) | Rate (KiB/s) | Debit catch-up (s) | Credit catch-up (s) | First local recovery (s) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | No restart | 109 | 3,887,840 | 768 | 11.289 | 8.675 | 45.30 |
| 2 | Receiver | 113 | 4,056,064 | 192 | 19.064 | 16.453 | 43.28 |
| 3 | Source | 116 | 3,851,084 | 768 | 10.971 | 8.609 | 44.14 |
| 4 | No restart | 120 | 4,048,000 | 192 | 19.801 | 16.497 | 50.87 |

The receiver held the first reply of each stream for 2.001–5.015 seconds. Catch-up starts after that loss, with the first retry, and includes the second lost reply and journal reopen. The median across the eight measured streams was 13.871 seconds. Total change payload was 15,842,988 bytes. The initial packages added 7,465,765 bytes before transport framing. Across the four packages and eight streams the sender wrote 35,695,011 socket bytes and read 857,711 in 32 connections. These counts include retries and protocol overhead. The [90-second and 180-second targets](#application-recovery-and-backlog-targets) apply to separate operations.

In every partial pair the receiver verified the debit image and withheld the application files. Histories 2 and 3 also passed [after both guests shut down](#restart-between-application-volume-deliveries). The first guest to restart checked the pause state or incomplete receiver independently while the other was still off. Both kept the original seed and first delivery. Neither reused a stale receipt to complete the second delivery.

The comparison of the two ledger histories accepted 68 aligned positions. It rejected 1,088 mixed positions, 68 reversed pairs and four balanced history substitutions. Only the held points at 8 and 24 carried evidence for the entire application set. All four publication tests rejected incomplete results and conflicts. Each exact rebuild succeeded after three stale receipt combinations and two damaged seeds were refused. The three separate RAW pairs confirmed 375 records in 381 attempts.

Across all 12 forward stages, the two roles recorded the following [process counters](#accounting-for-a-paired-transfer). The times overlap. Reads and writes include verification, cached access and network activity. The 1,910,011,178 journal bytes on the receiver are the measured logical file lengths after delivery. None of these values measures physical disk wear.

| Role | Read operations | Bytes read | Write operations | Bytes written | Journal bytes | User CPU (s) | Kernel CPU (s) | Sum of elapsed times (s) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Source | 268,415 | 817,052,538 | 16,250 | 80,054,013 | 80,576,896 | 12.625 | 3.906 | 159.505 |
| Receiver | 293,557 | 8,701,196,396 | 69,235 | 1,949,098,099 | 1,910,011,178 | 31.453 | 4.609 | 188.447 |

The [offline rehearsal](#offline-continuation-of-a-paired-transaction-history) ran in five distinct boots. Hyper-V confirmed the other guest was off at each of the 20 checks. The first and last confirmations were 737.545 seconds apart across all four histories. The longest interval between confirmations in any one history was 226.273 seconds, including startup and supervision of the other cases. The stopped ledgers stayed at 24. Receiver copies reopened at 32 and the source copies reopened at 33.

### Read-only inspection after a failed exit

The first receiver restart with the source off produced three passes in 128.76, 122.91 and 127.72 seconds. In history 4 the seed at 8 verified, then the Windows inspection process returned status 1 after printing a volume path. The test stopped at 114.17 seconds. The old diagnostic did not record the process deadline, so the cause of that exit is unknown. No recovery at 24 was credited for that attempt.

The [inspection helper](../tests/volumelab/mount_windows_test.go) now checks both attachments in one Windows storage session. It resolves the file and disk number from each owned handle, validates the original scratch partitions and checks both read-only disks, their partitions, labels and distinct volume paths before the application can read either one. The three inspections per history replace six independent process starts. Each still has a 45-second limit. A nonzero exit, cancellation, diagnostic output, missing or additional path or repeated identity prevents inspection. Failure logs record elapsed time, process status, context and a bounded stage name. The [regression cases](../tests/volumelab/joint_mount_windows_test.go) include a failed exit after valid output.

A separate diagnostic replay of history 4 passed in 43.33 seconds with the source still off. Its three identity checks took 3.669, 3.002 and 5.556 seconds. Keep this replay separate from the cold measurements.

After a clean shutdown and a fresh receiver boot, with the source still off, all four histories passed. Each verified the original receipts, rejected failed inspection output, checked the application set at 8, read the final pair in both orders at 24 and continued private copies through 32. Each detached partition and whole disk matched its original hash. The times below exclude guest startup.

| History | First cold attempt (s) | New cold run (s) | Longest identity check in new run (s) |
| --- | ---: | ---: | ---: |
| 1 | 128.76 | 55.06 | 11.278 |
| 2 | 122.91 | 51.25 | 8.493 |
| 3 | 127.72 | 47.62 | 7.112 |
| 4 | Failed at 114.17 | 43.22 | 5.474 |

The median for the new cold run was 49.435 seconds. The 12 identity checks ranged from 3.082 to 11.278 seconds. These are separate runs on a shared host. Differences in timing cannot be attributed solely to the helper change.

#### Storage observations

In the clean receiver, Windows logged storage errors during read-only inspections. To separate the OS disk from the temporary attachments, trace the guest Storport provider at informational level with the IO_Performance keyword. Read event 201 by port, target, LUN, command, SRB and SCSI status. Check the mapping to the guest disks and correlate with the Hyper-V virtual disk counters on the host. The clean source stayed off. The volume filter was absent. The traces ran only inside the receiver.

| Diagnostic trial | Guest events | Successful data reads | Successful data writes | Increase on OS disk | Unsuccessful 0x83 / 0x84 on OS disk | Unsuccessful cache syncs on read-only attachments |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 32 MiB file, synced and read back | 7,719 | 6,478 | 603 | 0 | 0 / 0 | 0 |
| History 4 replay | 55,585 | 46,621 | 4,761 | 11 | 6 / 5 | 30 across six attachments |
| History 1 earlier point | 42,038 | 27,013 | 7,458 | 12 | 6 / 6 | 20 across four attachments |
| Blank Windows VHD | 7,042 | 5,902 | 297 | 20 | 10 / 10 | 5 on one attachment |

The Windows-only control used a new, fixed 256 MiB blank VHD in the private guest directory. The 20 unsuccessful [copy offload](https://learn.microsoft.com/en-us/windows-hardware/drivers/storage/offloaded-data-transfer) commands occurred during file creation, before attachment. Windows then [mounted the file read-only without a letter](https://learn.microsoft.com/en-us/powershell/module/storage/mount-diskimage?view=windowsserver2025-ps). The five unsuccessful cache synchronizations occurred in the same second that Windows attached the disk. The disk had no partitions. Eleven seconds later Windows detached it and recorded a surprise-removal notification. The SHA-256 of the file matched before removal.

The traces include other guest activity and device probes. Opcode names follow the Windows development kit storage headers. No recorded data read or write failed. No data write targeted a read-only attachment. All recorded OS disk cache synchronizations succeeded. These samples reproduce the command errors without SIMM. They do not establish the cause of the earlier process exit, account for untraced intervals or prove physical storage durability.

##### Earlier recovery from Server 2022

Hyper-V counted 60 errors on the clean Server 2025 receiver’s OS disk during the four original checks. Neither scratch disk reported one. After a fresh boot with the Server 2022 guest off, the receiver repeated the 32 MiB control and all four earlier-point checks under a separate trace per trial. Both attachment orders recovered commit 8 and refused commit 24. Each test inspected four read-only attachments. The original files retained their hashes.

| Trial | Events | Data reads | Data writes | OS errors | Failed 0x83 / 0x84 | Successful OS cache syncs | Failed attachment cache syncs |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 32 MiB file | 693 | 232 | 261 | 0 | 0 / 0 | 65 | 0 |
| History 1 | 51,118 | 35,948 | 7,398 | 4 | 2 / 2 | 2,599 | 20 |
| History 2 | 41,941 | 34,402 | 3,630 | 8 | 4 / 4 | 788 | 20 |
| History 3 | 52,968 | 33,639 | 11,753 | 27 | 14 / 13 | 2,615 | 20 |
| History 4 | 33,989 | 26,056 | 3,840 | 16 | 8 / 8 | 878 | 20 |

Across the four repeats, the OS disk counter rose by 55 and the traces showed 55 unsuccessful offload commands. The read-only attachments returned 80 unsuccessful cache synchronizations. All 156,666 recorded data reads and writes succeeded. No data write targeted an attachment. All 6,880 recorded OS disk cache synchronizations succeeded. These traces cannot identify which commands caused the original 60 errors.

Several other SCSI commands did not return success. The file control recorded 14 for 0x00. The four recovery tests recorded 1,646 for 0x00, 16 for 0x12, and 48 for 0x1A. These are separate from the data, offload and cache commands above.

#### Rejected receiver reads

The first Server 2016 trial stopped after the Server 2025 receiver failed its storage health check. The table uses VHDMP event 2 for the removal of the read-only ledger disk as time zero. Times refer to log timestamps. They do not measure the start or duration of an I/O request.

| Sector | Read type | ClassPnP command | Completion | Command time (ms) | Completion time (ms) |
| ---: | --- | ---: | ---: | ---: | ---: |
| 49,152 | Read | 505 | 500 | 4.8174 | 4.8185 |
| 49,152 | Paging read | 505 | 502 | 4.8937 | 4.8944 |
| 507,903 | Paging read | 505 | 502 | 4.8967 | 4.8969 |

The two System warnings occurred at 4.0761 ms. Each of the three ClassPnP completions had the same thread, device number, sector and status as the adjacent [read command](https://www.t10.org/lists/op-num.htm) in record order. Count these as three requests. The command records reported zero retries. The paging reads shared one activity identifier. The additional read had a different activity identifier and thread. The retained records do not identify the requesting application.

The [disk layout](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntdddisk/ns-ntdddisk-_drive_layout_information_ex) contained one occupied [partition entry](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntdddisk/ns-ntdddisk-_partition_information_ex) at byte 25,165,824 with length 234,881,024. Each failed command addressed one 512-byte sector on its boundary. The follow-up analysis checked the binary data of the two System warnings and refused 17 altered copies of the ClassPnP evidence. These checks used the preserved rejection. They did not repeat the work or establish that detachment caused the reads.

#### Server 2016 repeat with traced receiver exports

The Server 2025 receiver ran alone. The file control wrote, flushed and read back 32 MiB. Four earlier recoveries then withheld five inputs each. Four exports followed on the same boot. Each export included a recovery at 8 and both mount orders at 24. The first four columns of counts below cover storage service events and successful operations. The final three count unsuccessful commands.

| Phase | Events | Data reads | Data writes | OS flushes | Offload | LOG SENSE | Read-only sync |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 32 MiB file | 422 | 188 | 120 | 25 | 0 | 0 | 0 |
| Commit 8 | 170,076 | 123,822 | 23,215 | 6,613 | 77 | 0 | 80 |
| Exports | 284,074 | 244,379 | 23,246 | 1,276 | 190 | 3 | 120 |

The eight application traces had 414,662 successful data reads and writes. No data write addressed a read-only attachment. All 7,889 OS disk flushes succeeded. The receiver's OS disk counter rose from 3 to 271. The traces recorded 134 unsuccessful 0x83 and 133 unsuccessful 0x84 commands, plus one unsuccessful [LOG SENSE](https://www.t10.org/lists/op-num.htm) command (0x4D) on that disk. The two scratch disks each recorded one 0x4D and a counter increase of one. The three requests spanned seven microseconds in the first export. The trace does not identify the caller. Separately, the application traces recorded 3,908 unsuccessful 0x00, 40 unsuccessful 0x12 and 120 unsuccessful 0x1A commands. The file control recorded 12 unsuccessful 0x00 commands.

Two assumptions in the first analysis failed. The counter advanced from 35 to 36 while the second earlier trace was stopping. An independent read of the same 43,873 events found the 21st unsuccessful offload 164 ms before the end of the trace. The original count was 15. The final value stayed at 36 on both subsequent reads. Also, the storage stack reused logical unit numbers. Each export used four distinct numbers for six attachments. The virtual disk event log confirmed all 24 attachments and all 24 removals. Correlation by time and mount order accounted for all 949 reads of those attachments. The additional checks rejected 21 altered in-memory copies of the observations. No application run was repeated to obtain these counts.

The 12 paired mount windows contained 949 successful attachment reads totalling 10,637,312 bytes. Each attachment accounted for six 512-byte reads. The final 512-byte read per pair preceded the first logged removal by 7.994–19.454 seconds. The final read of any size preceded removal by 2.924–4.332 seconds. These are differences between recorded timestamps. Event 201 reports the transfer size and logical unit without the sector address. The repeat cannot establish whether these reads targeted the same sectors as the rejected trial.

Across the four initial mounts, four cold mounts, four earlier recoveries and four exports, the 44 paired idle checks each had six stable samples. Quiet intervals ranged from 1,115 to 1,186 ms. The receiver health checks and review of ten event channels found no new System storage warnings. The original trial remains rejected for its three failed reads. Keep the separate idle timeout and its diagnostic passes outside these figures.

#### Later boot for Windows tests

The later Server 2025 boot used for the untagged engine and SQLite tests took about nine minutes to pass startup checks. The first heartbeat observations showed no contact. The guest recovered without another restart. The Hyper-V error count on its OS disk rose from 3 to 4 before startup checks finished. The next observed values, during the first suite, were 5 for the OS disk and 4 on each scratch disk, up from 3 on each. All later samples through the end of testing retained those values. Neither scratch disk showed a write.

Retained ClassPnP records on that guest showed no read or write failure in the repeat. No ClassPnP events 500 through 507 were found for the later boot. The enabled Server 2016 channel was empty at final review. Only informational events matched the receiver name or ID in seven host channels. The host VHDMP channel had already rolled past startup. These are partial observations. No command trace identified the cause of these counter increases. The earlier export traces cannot explain them.

### Earlier recovery and archive results on Server 2025

After the [offline rehearsal](#offline-sqlite-handoff-rehearsal), each guest reopened its own archive in a fresh boot while the other was off. The receiver returned 64 closed ledger files over eight connections. Four deliberately lost replies raised the attempt count to 68. The sender wrote 1,212,154 socket bytes and read 23,344. Across the four transfers the measured sender and receiver processes took 8.755 and 9.869 seconds respectively. The originating guest validated 32 joined ledger pairs and rejected 128 switched or mixed pairs and four incomplete sets, both during receipt and at independent reopen.

On another boot, with the source still off, the receiver performed the [earlier recovery](#recovering-the-earlier-application-boundary) from the retained prefixes. In each trial the two positions matched the prior independent rebuild checks. The original inputs remained intact. Five transfer inputs were unavailable during each of the eight application inspections. Both mount orders accepted commit 8. Requesting commit 24 from those prefixes failed.

| History | Debit cursor | Credit cursor | Isolated recovery (s) | Whole earlier-point test (s) |
| --- | ---: | ---: | ---: | ---: |
| 1 | 443 | 361 | 63.439 | 76.19 |
| 2 | 144 | 97 | 55.058 | 65.86 |
| 3 | 460 | 373 | 42.933 | 56.02 |
| 4 | 152 | 108 | 30.014 | 40.97 |

A cursor counts changes on its own volume. The shared application point comes from the snapshot and both receipts. Equality of the two cursors is neither required nor sufficient.

### Bounded application return

The receiver then exported the [closed application files](#returning-the-private-catalog-and-report) at 32. Both mount orders produced the same file set. The four test durations were 107.88, 122.92, 55.80 and 42.72 seconds. The 32 identity checks across the complete cold rerun, earlier recovery and export took 1.194–36.409 seconds each.

The [initial return](#returning-the-private-catalog-and-report) of history 1 failed. The catalog contained 8,192 bytes, the event log 2,067 bytes and the ZIP 50,180 bytes. Sending the entire ZIP in a single record exceeded the 32 KiB limit even before JSON encoding. The guest returned HTTP 400. The sender exited unsuccessfully and no completed transfer receipt was recorded. Keep this result separate from subsequent runs.

The revised [sender](../src/app/continuousrepl_volume_return_windows_test.go) keeps the original receiver limit, file lengths, hashes and file order. The catalog and event log each use a single record. The ZIP uses four. A new seed identifies the changed framing. The [private replay](../src/app/continuousrepl_volume_replay_windows_test.go) validates the prefix and rejects release of a partial application set or a set missing its final acknowledgment.

Both guests were healthy after the rejected request. After both shut down, the receiver started alone and repeated the exports with four fresh transfer identities. The following results came from this second set of exports. The original source started only after both mount orders agreed for every pair.

| History | Local validation in seconds | ZIP bytes | All three files in bytes | Sender seconds | Receiver seconds | Largest encoded record in bytes | Rejected whole report request in bytes |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 94.07 | 50,180 | 60,439 | 2.000 | 2.455 | 22,736 | 67,790 |
| 2 | 99.65 | 50,179 | 60,438 | 1.848 | 2.229 | 22,739 | 67,785 |
| 3 | 69.98 | 50,176 | 60,435 | 1.849 | 2.397 | 22,720 | 67,774 |
| 4 | 41.27 | 50,183 | 60,442 | 1.875 | 2.563 | 22,731 | 67,796 |

The sender and receiver times are respective guest process intervals for the reverse transfer. They overlap. The original receiver sent 241,754 application bytes in 24 records. One lost reply per history raised the attempt count to 28. The sender wrote 416,700 bytes and read 14,788 bytes across eight connections. The original source verified all 12 files, continued private copies to 33 and rejected a balanced catalog edit, a reordered event archive with fresh checksums and changed HTML with otherwise correct contents.

After a cold restart with its peer off, the original source repeated the comparisons in 0.83–0.90 seconds per history. The last two columns are measurements from its local replay. Each unbounded report request returned HTTP 400 without altering the prior image or cursor. The bounded replay withheld all 24 replies once each and reopened both journals 28 times in total. Each replay refused to certify recovery before its last confirmation.

The original receiver then reopened the four sender journals with the source off. It verified all 24 receipts in 1.64–1.75 seconds per history. Each role had a different boot time from the network exchange. Neither guest had a loaded driver, test signing, active Verifier settings, a crash dump or unresolved disk health issues at the final check.

### Interrupted replacement and Pause results on Server 2025

These measurements came from file-backed workloads with the peer powered off, after guest driver removal. Each guest passed all 111 ordinary engine tests and 357 subtests, with no skips. The source took 73.363 seconds and the receiver took 85.003 seconds.

Each guest ran the [three-member replacement](#recovery-when-one-member-fills-its-target-history) in all six orders with exits after the first and second changes. All 24 interrupted replacements rejected the mixed group. All 48 valid reopens succeeded, first after replaying the plan and then after another update. The 12 cases took 8.097 seconds on the source and 9.817 seconds on the receiver.

The [admission trials](#pause-during-a-batch-read) covered the first and last read, releasing the old acknowledgment during Pause and after Resume, and both guests. Each row below covers eight observations. Durations include the time the read held the queue lock.

| Requested hold in milliseconds | Minimum local Pause in milliseconds | Median | Maximum |
| --- | --- | --- | --- |
| 50 | 57.569 | 63.971 | 68.287 |
| 250 | 255.920 | 261.192 | 269.967 |
| 1,000 | 1,003.275 | 1,017.393 | 1,105.627 |

After releasing the read, the median additional wait was 7.635 milliseconds and the maximum was 92.736 milliseconds. The longest time through receiver Pause was 1,106.997 milliseconds from the request. All 1,632 changes and 6,691,200 payload bytes were confirmed in 1,656 attempts. One stale reply per case required another attempt. Paced replay took 1.404–7.010 seconds. From first admission through confirmation the median was 1.895 seconds and the maximum was 8.549 seconds. The tests cannot bound Pause while an input read remains blocked.

After both guests were off, the original four disks were reattached without booting them. Their hashes and the saved configuration for each VM matched the previous baseline and the checks before this series. The six detached scratch and OS disks and 27 temporary build files were removed after a separate ownership check. The private lab reports remain outside this repository.

### Cross-version application results

Each row covers four independent two-volume histories on a disposable source and a separate Server 2025 receiver. Each history has a shadow set before and after the measured application writes. The source takes both snapshots before removing the driver and exchanging the recorded history through the private switch. The interval between those operations is deliberately outside the catch-up measurement. Neither measurement establishes a production recovery time or data loss limit.

Each source passed 96 RAW and control cases, three paired RAW transfers and nine NTFS cases. Eighteen full-ring recovery cycles per source delivered 360 records with 54 journal reopens. The RAW maximum covers one such cycle. A sample can miss short backlog peaks. Changes include the driver entries, one record for each distinct trimmed page reread while locked and eight final markers.

| Source | Build | Stable writers | RAW max (ms) | Holds (s) | Driver entries | Rereads | Peak records | Changes |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 initial | 26100.32230 | 9 | 486.697 | 13.505–31.316 | 2,730 | 639 | 41 | 3,377 |
| 2022 | 20348.587 | 9 | 516.516 | 17.017–18.520 | 2,753 | 639 | 40 | 3,400 |
| 2019 | 17763.3650 | 9 | 537.232 | 16.310–18.916 | 2,487 | 698 | 34 | 3,193 |
| 2016 | 14393.693 | 9 | 381.334 | 14.821–17.216 | 2,552 | 714 | 27 | 3,274 |

The totals include the compressed seeds, their proof and all changes. Each source made 20 extra attempts after intentionally discarding replies. For four ordinary streams the receiver withheld the first reply for two seconds and the sender resumed at 768 KiB/s. The four streams from the interrupted histories used a five-second hold and 192 KiB/s. The catch-up columns start when paced delivery resumes and exclude the initial hold. Each stream must finish within 90 seconds.

| Source | Seed records | Confirmed | Attempts | Change payload (bytes) | Ordinary (s) | Writer exit (s) | Median (s) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 initial | 458 | 3,835 | 3,855 | 15,842,988 | 8.609–11.289 | 16.453–19.801 | 13.871 |
| 2022 | 458 | 3,858 | 3,878 | 15,949,616 | 8.491–10.514 | 16.128–20.183 | 13.321 |
| 2019 | 378 | 3,571 | 3,591 | 16,139,652 | 9.277–12.055 | 16.375–20.530 | 14.215 |
| 2016 | 418 | 3,692 | 3,712 | 16,152,264 | 5.782–8.847 | 13.874–17.223 | 11.361 |

The [process counters](#accounting-for-a-paired-transfer) cover four initial transfers and eight change streams per row. Socket bytes include retries and framing in each direction. Process I/O includes local staging, checks and journal activity. Journal sizes are the sum of the final logical file lengths. Physical storage traffic, driver capture and application recovery are outside these counters. All quantities in this table are bytes.

| Source | Sent | Received | Source reads | Source writes | Receiver reads | Receiver writes | Receiver journals |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 initial | 35,695,011 | 857,711 | 817,052,538 | 80,054,013 | 8,701,196,396 | 1,949,098,099 | 1,910,011,178 |
| 2022 | 35,857,345 | 862,627 | 823,131,488 | 80,451,574 | 8,701,733,241 | 1,949,392,903 | 1,910,117,922 |
| 2019 | 34,061,661 | 801,204 | 773,102,143 | 74,414,684 | 8,672,902,575 | 1,943,339,026 | 1,907,709,206 |
| 2016 | 35,058,516 | 827,088 | 804,112,530 | 77,271,209 | 8,687,463,974 | 1,946,281,651 | 1,909,015,842 |

The [resumed Server 2016 history](CONTINUOUS_REPLICATION_HANDOFF.md#checkpoint-61-resumption) adds the return, recovery and application checks below. Its 331.168-second gap includes an interruption of the supervising session. It cannot establish a failover target.

All times below are seconds. First and cold cover complete local mount tests with a 180-second limit, including the detached image checks. The earlier point at 8 was recovered with five inputs unavailable. Export includes both mount orders and the saved private copy. The longest gap measures successive confirmations for one history across five offline sessions, including guest switches. Return reopens and [downstream ESE trials](#recovering-a-windows-event-index) cover both roles after separate restarts. The [first failed inspection](#read-only-inspection-after-a-failed-exit) remains recorded separately.

| Source | First | Cold | Earlier point | Export | Longest gap | Return reopen | Event index |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 initial | 43.28–50.87 | 43.22–55.06 | 30.014–63.439 | 41.269–99.653 | 226.273 | 0.83–1.75 | Not run |
| 2022 | 41.69–59.21 | 37.43–42.17 | 18.601–20.770 | 38.521–42.021 | 149.658 | 0.70–1.61 | 2.282–2.738 |
| 2019 | 41.81–63.49 | 40.25–45.80 | 19.282–22.734 | 39.599–40.648 | 156.449 | 0.66–1.65 | 2.334–3.283 |
| 2016 | 48.78–72.00 | 45.94–58.52 | 19.884–28.750 | 46.328–74.916 | 331.168 | 0.54–1.67 | 1.492–2.169 |

Every source checked 64 returned ledger files plus four catalogs, event logs and reports. Application bytes count the latter 12 files. Compare the largest encoded request with the smallest whole-report control. All whole-report controls exceeded 32 KiB and left the target unchanged. Pause measures only the longest wait **after** releasing the blocked input. A stalled input can still delay Pause indefinitely. The replay column measures the longest paced retry in the same 24 trials.

| Source | SQLite writer | Excluded frames per catalog | Application bytes | Max request (bytes) | Min whole (bytes) | Pause (ms) | Replay (s) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2025 initial | 3051001 | 9 | 241,754 | 22,739 | 67,774 | 92.736 | 7.010 |
| 2022 | 3029000 | 9 | 241,751 | 22,738 | 67,785 | 32.199 | 1.603 |
| 2019 | 3023002 | 9 | 241,758 | 22,741 | 67,781 | 8.118 | 1.796 |
| 2016 | 3055000 | 9 | 241,766 | 22,739 | 67,791 | 38.296 | 1.614 |

### Windows engine checks on private files

After the paired application trials, each disposable guest ran alone on two virtual processors and 2 GiB of memory with Secure Boot on. The lab driver was absent. Both ordinary Windows builds used Go 1.20.14 for amd64 with CGO disabled. The [builds and hosted inventories](CONTINUOUS_REPLICATION_HANDOFF.md#checkpoint-61-resumption) identify the two source revisions. Every top-level and nested test name matched the corresponding hosted Windows inventory, with no skips. Times include subtests.

| Server | Commit | Shuffle | Tests | Subtests | Elapsed (s) |
| --- | --- | ---: | ---: | ---: | ---: |
| 2016 | 1077030e | 90961 | 267 | 814 | 116.825 |
| 2016 | 30a95937 | 90962 | 281 | 926 | 144.229 |
| 2025 | 1077030e | 90961 | 267 | 814 | 138.320 |
| 2025 | 30a95937 | 90962 | 281 | 926 | 162.022 |

The first launcher stopped at its switch check before copying any tests. Two private wrapper variables hid the list of allowed VM names. Both adapters and the expected private switch were verified before renaming those variables. No check was removed. Both builds ran with private temporary files. The original checkpoint used its own saved images.

#### Data sent and work done locally

The [full transfer](../internal/continuousrepl/chunk_large_test.go) and [5 GiB incremental transfer](../internal/continuousrepl/chunk_large_delta_test.go) used local files and test callbacks. All eight runs checked two complete readbacks against the expected data. Independent SHA-256 calculations matched all four datasets. Each full transfer covered two nonempty files and one empty member. The timings measure these tests, including local work. They do not measure throughput on a physical link.

| Server | Trial | Payload (MiB) | Time (s) | Largest Go heap sample (MiB) |
| --- | --- | ---: | ---: | ---: |
| 2016 | 1 GiB full | 1,024 | 27.808 | 5.037 |
| 2016 | 4 GiB full | 4,096 | 132.882 | 8.210 |
| 2016 | 10 GiB full | 10,240 | 329.512 | 6.755 |
| 2016 | 5 GiB incremental | 4 | 400.298 | 13.174 |
| 2025 | 1 GiB full | 1,024 | 33.377 | 5.038 |
| 2025 | 4 GiB full | 4,096 | 135.443 | 8.208 |
| 2025 | 10 GiB full | 10,240 | 333.948 | 6.755 |
| 2025 | 5 GiB incremental | 4 | 387.492 | 13.297 |

Each incremental transfer reused 5,117 MiB and sent 3 MiB plus a 1 MiB retry. The receiver still wrote 5 GiB and seven staged bytes. The [256 MiB cases](../internal/continuousrepl/chunk_scale_test.go) reused 255 MiB. Losing a receipt required no further download. A disconnect added 1 MiB. These checks leave the 8 MiB reconstruction limit in the original paired journal test unchanged.

#### Writer history limits

The [switch limit test](../internal/continuousrepl/copy_register_limit_test.go) checked 16,383 releases and 16,383 acceptances. Each uses the [entry check](../internal/continuousrepl/copy_authority.go) and [transition comparison](../internal/continuousrepl/copy_handoff.go). The [registered owner](../internal/continuousrepl/copy_register.go) checks the exact current point and calls the [full prefix check](../internal/continuousrepl/guard_log.go). Appending calls that check again on the longer history.

For a transition starting with n entries, two scans of the old prefix and one scan after append hash at least 136 × (3n + 1) bytes. Summing n from 1 to 32,766 gives 219,027,734,664 bytes, about 204 GiB, for a 4,456,312-byte final register. This is a lower bound derived from the tested code. It excludes checks on reopen and says nothing about physical disk reads or how much time hashing alone took. A valid final signature cannot establish that the earlier bytes are still intact. Retain the full history and the independent current point.

| Server | First batch (ms/switch) | Last batch (ms/switch) | Final reopen (s) | Switch test (s) | Rollover test (s) |
| --- | ---: | ---: | ---: | ---: | ---: |
| 2016 | 18.126 | 64.307 | 1.054 | 684.23 | 1395.36 |
| 2025 | 19.487 | 67.222 | 1.077 | 714.83 | 1574.41 |

With 32,767 entries occupied and one free, the writer register refused another release and a capture without calling the writer. The current grant, exact tip and archived entries all verified. In the separate [supervisor test](../internal/continuousrepl/guard_supervisor_test.go), 10,922 replacements filled a 32,768-entry signed history. The supervisor sealed it, checked the old archive and accepted grant 10,923 at entry 5 in the new segment. That continuation covers the data history. The writer register still needs its own capacity plan. A real installation also needs an independently durable current point.

#### Recovery with different Go memory targets

Each [eight-stream run](../internal/continuousrepl/scheduled_load_test.go) confirmed 960 MiB and attempted another 120 MiB on retries across eight rounds with 512 stream reopens. The second set reversed the order. Each round matched the independently rebuilt digest. These are soft Go process targets inside a fixed-size VM. The largest sampled heap can exceed the target and excludes OS memory.

| Server | Target (MiB) | First (s) | Repeat (s) | First collections | Repeat collections | Heap (MiB) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 2016 | 128 | 347.98 | 339.89 | 120,426 | 161,550 | 161.9 |
| 2016 | 384 | 263.35 | 262.43 | 531 | 529 | 281.0 |
| 2016 | 768 | 262.01 | 263.68 | 543 | 539 | 282.6 |
| 2025 | 128 | 361.78 | 362.46 | 155,763 | 154,583 | 145.6 |
| 2025 | 384 | 281.81 | 280.64 | 536 | 521 | 286.7 |
| 2025 | 768 | 281.62 | 280.31 | 540 | 525 | 286.8 |

At 384 MiB the eight rounds finished 23.6% sooner on average on Server 2016 and 22.3% sooner on Server 2025 than at 128 MiB. At 768 MiB the additional gain was less than 0.3 seconds on each guest. The 128 MiB trials recorded 120,426–161,550 garbage collections each. The other trials recorded 521–543. The one-hour scheduled tests used 384 MiB. Two runs per target support that lab choice. The two guests ran at different times under different host loads, so these figures cannot rank the operating systems or size a production service.

Two Server 2025 preflight checks stopped before the 768 MiB test ran. Only 933 and 932 MiB of RAM were available inside the 2 GiB guest. A separate measurement showed that the inspection shell grew from 167 to 223 MiB while it loaded the checks. Letting that shell exit before starting a fresh test session freed its memory. Both launches rechecked the same boot, test image, isolation, disk space and driver state. Four readings per launch ranged from 998 to 1,002 MiB. The minimums remained 948 MiB of available RAM and 1,044 MiB of available commitment. No test deadline or VM allocation changed.

#### Pacing and interruptions

The single-stream [pacing tests](../internal/continuousrepl/adaptive_load_test.go) ran three policies in both orders with an 8 MiB/s ceiling. Each completed 96 MiB. Losing four acknowledgements added 1 MiB to the attempts in each interrupted trial. The table gives the average duration over the two orders. Service credit accounts for time already spent delivering the prior group. Adaptive pacing also changes the next rate.

| Server | Offer (MiB/s) | Lost replies | Full wait (s) | Service credit (s) | Adaptive (s) |
| --- | ---: | ---: | ---: | ---: | ---: |
| 2016 | 4 | 0 | 24.19 | 24.16 | 24.16 |
| 2016 | 4 | 4 | 24.20 | 24.16 | 24.16 |
| 2016 | 8 | 0 | 18.65 | 15.31 | 15.25 |
| 2016 | 8 | 4 | 18.94 | 15.35 | 15.59 |
| 2016 | 16 | 0 | 18.63 | 15.35 | 15.25 |
| 2016 | 16 | 4 | 18.89 | 15.47 | 15.78 |
| 2025 | 4 | 0 | 24.23 | 24.17 | 24.17 |
| 2025 | 4 | 4 | 24.23 | 24.18 | 24.18 |
| 2025 | 8 | 0 | 20.44 | 16.00 | 15.98 |
| 2025 | 8 | 4 | 20.86 | 16.39 | 16.60 |
| 2025 | 16 | 0 | 20.43 | 16.14 | 16.07 |
| 2025 | 16 | 4 | 20.94 | 16.16 | 17.24 |

Each guest passed seven [simulated outage schedules](../internal/continuousrepl/virtual_outage_test.go). Five drained the queue. Two deliberately lost a retained change after a ten-minute or six-hour interruption. Both refused replay, append and reopen with zero records confirmed. The [interrupted writer](../internal/continuousrepl/retained_outage_test.go) and [Pause under load](../internal/continuousrepl/retained_load_test.go) checks also passed. The original analysis applied the 36-record overload limit to every schedule. The independent reader now uses the capacity for each case. The tests passed without a rerun. Nine [clock models](../internal/continuousrepl/adaptive_clock_test.go) per guest also matched an independent reconstruction of each simulated 24-hour schedule. The following sustained trials used elapsed time.

#### Sustained delivery on Windows

The [mixed workload](../internal/continuousrepl/mixed_endurance_test.go) used two streams. The [scheduled workload](../internal/continuousrepl/scheduled_load_test.go) used eight, with pairs of adaptive and fixed runs at each offer rate. Each command continued for at least one hour and finished the current round. Independent Python regeneration matched every cumulative digest. Each row is a separate run.

| Server | Streams | Time (s) | Rounds | Records | Confirmed (MiB) | Retried (MiB) | Reopens |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2016 | 2 | 3608.21 | 332 | 191,232 | 4,482 | 747 | 5,312 |
| 2016 | 8 | 3612.91 | 109 | 334,848 | 13,080 | 1,635 | 6,976 |
| 2025 | 2 | 3608.66 | 315 | 181,440 | 4,252.5 | 708.75 | 5,040 |
| 2025 | 8 | 3619.98 | 103 | 316,416 | 12,360 | 1,545 | 6,592 |

The fixed rate in the eight-stream case uses the same [controller](../internal/continuousrepl/adaptive_groups.go) as the adaptive rate. It gives credit for service time with minimum and maximum set to 16 MiB/s. This matches the policy called service credit in the single-stream table. That table also includes the older full-wait policy.

The eight-stream trial used a soft Go target of 384 MiB and a pacing ceiling of 16 MiB/s. Each round confirmed 120 MiB of work and retried 15 MiB. Early means all currently due work cleared before the last scheduled offer. Delay is the median of the round-level 95th percentiles, from the scheduled offer through confirmation. It includes time waiting to enter the queue.

| Server | Offer (MiB/s) | Fixed early | Adaptive early | Fixed delay (s) | Adaptive delay (s) |
| --- | ---: | ---: | ---: | ---: | ---: |
| 2016 | 4 | 14 of 14 | 0 of 14 | 4.867 | 5.121 |
| 2016 | 8 | 0 of 14 | 0 of 14 | 11.837 | 17.518 |
| 2016 | 16 | 0 of 13 | 0 of 14 | 17.367 | 23.412 |
| 2016 | 32 | 0 of 13 | 0 of 13 | 20.266 | 26.363 |
| 2025 | 4 | 12 of 13 | 0 of 13 | 4.978 | 6.744 |
| 2025 | 8 | 0 of 13 | 0 of 13 | 13.161 | 19.556 |
| 2025 | 16 | 0 of 13 | 0 of 13 | 18.634 | 25.416 |
| 2025 | 32 | 0 of 12 | 0 of 13 | 21.539 | 28.323 |

At 4 MiB/s the backlog emptied before the last scheduled offer in 26 of 27 fixed rounds and 0 of 27 adaptive rounds across both guests. At 8 MiB/s and above, 0 of 158 rounds cleared early. Each ordinary pair ran adaptive first. The actual amount due at the end of the interruption could vary even with the same schedule. The next control changed the order while preserving the scheduled demand. These timings include paced waits, local disk operations and verification. They do not establish a service target.

#### Checking the pacing order

The ordinary eight-stream test always ran the adaptive policy first at each rate. A separate Server 2025 test reversed the order using a private Go build overlay. It changed just the comparison in [scheduled_load_test.go](../internal/continuousrepl/scheduled_load_test.go) from `adaptive := round%2 != 0` to `adaptive := round%2 == 0`. Neither the engine nor the Git checkout changed. Two independent caches produced byte-identical copies of each untagged Windows build. Both builds with the original ordering matched the ordinary 30a95937 executable.

Four consecutive runs on the same boot started with adaptive, fixed, fixed and adaptive pacing. Each ran eight rounds at a 384 MiB soft target. The comparison paired rounds by number across runs 1 and 2, then across runs 3 and 4. Each comparison used the same ordered input, arrival schedule, sizes and faults. Equal demand counts pairs with the same unconfirmed bytes due on resumption. Gaps are the median of the individual differences in seconds, adaptive minus fixed. Positive values favor fixed. Finish covers the first timed offer through the last confirmation. Wait counts time spent pacing. Delay is the 95th percentile from offer through confirmation.

| Offer (MiB/s) | Equal demand | Fixed faster | Finish gap | Wait gap | Delay gap | Fixed early | Adaptive early |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 4 | 3 of 4 | 4 of 4 | 6.516 | 6.344 | 2.143 | 2 of 4 | 0 of 4 |
| 8 | 4 of 4 | 4 of 4 | 7.850 | 7.638 | 6.478 | 0 of 4 | 0 of 4 |
| 16 | 1 of 4 | 4 of 4 | 7.612 | 7.641 | 6.554 | 0 of 4 | 0 of 4 |
| 32 | 0 of 4 | 4 of 4 | 7.427 | 7.736 | 6.407 | 0 of 4 | 0 of 4 |

Fixed pacing finished sooner in all 16 pairs, with a median advantage of 7.61 seconds. It also finished sooner in the 8 pairs with equal demand at restart. All 32 cumulative digests matched an independent replay. The median finish gap was 7.66 seconds with adaptive first and 7.23 seconds with fixed first. The [test callback](../internal/continuousrepl/mixed_stream_test.go) checks the group and refills the source before it starts its receiver timer. This work contributes to the recorded response time. The timing gaps cannot identify network latency or isolate one cause.

The [feedback rules](../internal/continuousrepl/adaptive_feedback.go) help explain the difference. Each stream deliberately failed its first attempt at groups 8, 16, 24, 32, 40 and 48. After each forced error the controller subtracts a quarter of the current rate, rounded up to the next whole byte per second. It stops at the minimum. The retry and next seven groups allow only eight successful attempts between cuts. A four-turn hold and a four-sample requirement permit at most one increase of 1.5 MiB/s in that interval. The fourth turn can count toward the four samples.

Starting at 16 MiB/s, the upper bounds immediately after each forced error were 12, 10.125, 8.719, 7.664, 6.873 and 6.280 MiB/s, rounded to three decimal places. An independent calculation checked the exact integer limits by tracking all possible rate increases, holds and additional cuts. Across 171 adaptive rounds in the short, sustained and order checks, the lowest observed rate in each round ranged from 4.00 to 4.74 MiB/s. It reached the 4 MiB/s floor in 57 rounds. The bound applies to this fault pattern. It gives no production bandwidth or recovery guarantee.

#### SQLite recovery inside each Windows guest

The [SQLite package](../tests/continuousrepl) ran separately with the [Python 3.14.11 embedded runtime](https://www.python.org/downloads/release/python-31411/) and SQLite 3.50.4. The same package and engine trees were present at 30a95937 and af49b49f. Two independent offline Windows builds matched. Each guest verified the executable, four scripts and 37 runtime files before and after each counted run. Both guests passed 13 tests and 71 subtests with shuffle 90963 and no skips. No runtime was installed. These tests include local loopback requests. Both simulated writer roles run inside one guest at a time.

Two contending SQLite writers and an older reader snapshot exercised log growth. The fixtures included process exits with uncommitted work, a truncated log, removal and recreation. The [incremental case](../tests/continuousrepl/incremental_stock_test.go) checked 11 stopped inventories per run, 640 committed movements, 27 whole-file comparisons and six signed history segments. The table separates the original seed from the ten successors. Bytes sent for successors include short responses.

| Server | Rows | Seed (MiB) | Later total (MiB) | Local (MiB) | Sent (MiB) | Time (s) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 2016 | 393,216 | 219.99 | 2,046.05 | 1,863.96 | 186.08 | 194.76 |
| 2025 | 393,216 | 219.99 | 2,046.05 | 1,863.96 | 186.08 | 201.29 |

The [overlapping copy](../tests/continuousrepl/overlapping_seed_test.go) kept four seed transfers open as the application advanced from commit 2 to 130 across 64 intervals. One journal restarted halfway through. Recovery had to reproduce the paired ledger digests in both open orders. [Planned failback](../tests/continuousrepl/planned_switch_test.go) also completed with 2,048 and 8,192 rows. A separate [registered failback](../tests/continuousrepl/registered_switch_test.go) completed with 8,192 rows and four role changes.

The table includes one full hour of planned failback and one full hour of registered failback per guest. The planned trial ran three away-and-back cycles per history. The registered trial rotated 256, 1,024, 2,048 and 8,192 rows. Each registered history lost 15 replies, refused two older role records and checked both application copies at 11 positions. The final lost reservation could not issue a second grant.

| Server | Trial | Histories | Writer switches | Movements | Reopens | Lost role replies | Older roles refused |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 2016 | planned | 126 | 756 | 28,224 | 6,426 | n/a | n/a |
| 2016 | registered | 200 | 800 | 32,000 | 6,600 | 3,000 | 400 |
| 2025 | planned | 123 | 738 | 27,552 | 6,273 | n/a | n/a |
| 2025 | registered | 192 | 768 | 30,720 | 6,336 | 2,880 | 384 |

A separate Python calculation reproduced all balances, row markers and ordered movements at the 4,312 registered positions in the two sustained runs. It matched the stopped and continuation digests, as well as the cumulative digest after each history. The receiver only consumed stopped inventories. The tests do not demonstrate live capture, physical power-loss durability or protection when all copies of the independent current point are rolled back together.

**Recording interruption.** The host session restarted during the first Server 2025 registered trial. The guest remained on the same boot. Its host log ended during history 79 after 78 complete histories. The original process later exited with code 0. The missing final log and post-run checks prevent verification of the full hour. All counts above exclude that attempt. A fresh run used the same binary, fixture hashes, limits and workload. The guest saved each line before forwarding it to the host. All 4,997 lines of the two progress logs matched byte for byte.

## Two isolated volumes

The original single-volume procedure below still uses X alone. For the paired test use a new source OS child, keep its original data disk detached and attach two new 256 MiB dynamic disks on SCSI 0 at LUNs 4 and 5. Verify both VHD identifiers against the virtual disks in the guest. Use a separate 224 MiB GPT partition starting at 24 MiB on each, numbered 1 and 2 by disk and assigned X and Y respectively. Require both disks to be nonboot, nonsystem, writable and unformatted. Never use a real data volume. Keep the destination on a separate disposable child with Secure Boot on, no observer and no write target except its local test journals.

On DESKTOP the [build script](../tests/volumelab/driver/build.ps1) accepts the original X parameters and an optional pair of `-SecondInstanceId` and `-SecondPartitionId` for Y. Supply both or neither. Compile into a new external folder for each identity. The [KMDF version table](https://learn.microsoft.com/en-us/windows-hardware/drivers/wdf/kmdf-version-history) and [down-level allocation guidance](https://learn.microsoft.com/en-us/windows-hardware/drivers/kernel/updating-deprecated-exallocatepool-calls) guided the target of KMDF 1.19 and the zero-initialized nonpaged NX allocation wrapper. The filter initializes the runtime before allocating either buffer. The Windows build choice limits the trial and does not establish OS support.

Before the paired NTFS cases, compile the [separate writer](#ntfs-file-and-mapped-writes) on DESKTOP using `writer2.exe` as the output name. Stage it only on the disposable source at `C:\SIMM909Driver\writer2.exe`. Check that its SHA-256 matches the build, then set `SIMM_WRITER` and `SIMM_WRITER_HASH` in the guest. The Go test binaries do not include this executable. If it is missing or differs, stop before starting a writer trial.

Inside SIMM909-SRC only, add `SecondDiskId`, `SecondPartitionId` and `SecondInstanceId` to the original guest parameter set. Set `ExpectedBuild` to exactly the observed server build. The allowed values are 26100, 20348, 17763 and 14393, with 26100 the default. Match the Hyper-V identities, PnP instance, device object, GPT partition, LUN, offset and size before changing either binding. The pre-signing check matches each complete compiled binding including its role. The two registered device instances must use the same signed binary. A failed second registration must undo the first and leave any still-referenced service intact.

Restoring the same Server 2025 parent reused both PnP instance names in the same slots. Across the five source runs, ten distinct disk IDs and ten distinct GPT partition IDs produced eight distinct PnP names. Compare the full identity of each role. Reject repeated disk or partition IDs across fresh runs, or a mismatch between the Hyper-V disk, slot, guest partition, PnP instance and generated build target. A familiar PnP name cannot establish identity. The [guest setup](../tests/volumelab/driver/guest.ps1) checks both compiled bindings before signing. On power-up the [filter](../tests/volumelab/driver/filter.c) checks the actual partition ID, offset and length before enabling observation.

Use the one-boot standard Driver Verifier settings for this driver only. Restart the disposable source, then verify the receipt, signature, running service, both PnP nodes and the exact Verifier scope. Run `guest.ps1 -Action Verify` with the same complete identities and unsigned build hash used at installation. Also try a wrong hash and require a refusal. `Inspect` reports the registration. `Verify` checks the active PnP stack independently on every present volume using `DEVPKEY_Device_Stack`, checks the signed image and receipt, and requires the temporary signing certificate to have left the personal store. On the two scratch volumes require the filter exactly once between volsnap and volume above volmgr. Reject any membership elsewhere or an unreadable stack. Use a separate Verifier query to confirm that only the test module is under verification. Set `SIMM_VOLUME_LAB=SIMM909-SRC`, `SIMM_SCRATCH_GUID` and `SIMM_SECOND_GUID` for the guest test process. Set `SIMM_VOLUME_TRIAL` to a fresh lowercase 32-digit hexadecimal epoch for each capture. Never reuse an interrupted input.

- TestVolumePairIsolation alternates write order on both locked RAW volumes, rejects commands with the peer identity and checks the untouched reader after each first write. Different cursor values are expected.
- TestVolumePairLoss fills each 256-slot ring in turn. The partner must continue recording and the most recent local bytes must remain readable. Abandon both windows before a new seed.
- TestVolumePairCapture holds both locks, records 12 transfers and an extra opening statement on the credit side, and checks every write and flush against two independently generated chains. Acknowledge a driver record only after durable admission. Require clean terminal marks, independent readbacks, the same epoch and transaction on every page, correct balances and 60 and 65 records respectively. Reopen both paused journals before writing the common marker. Withhold delivery on a missing or inconsistent member.
- TestVolumePairTransport runs separately for `pair-debit` and `pair-credit` using the tagged guest application test binary, fresh pairing and the existing pinned channel for each leg. A dropped first reply requires an exact retry after the sender reopens. The first receiver must decline the incomplete transfer. The second receiver must reopen both histories and validate both accounts. TestVolumePairSent and TestVolumePairReceived recheck the closed inputs and targets separately. Bracket target inspection with the source check while holding the same writer witness.

The [paired check](../internal/continuousrepl/frozen_pair.go) compares the two durable positions for the same job, seed epoch and Pause generation. It rejects a missing member, unexpected seed, unconfirmed receipt, deferred input or changed generation. The application validator runs without journal locks. Both images are hashed again and the receipts are rechecked before returning. This observes a frozen synthetic writer. Pause alone cannot freeze a writer or publish either volume.

Before detaching a pair, stop both readers, verify both recorded identities and remove only those device bindings. Restart the guest before removing the stopped service and guest trust entry. Check that test signing is off and no verifier setting, driver service, guest listener or shadow-copy association remains. Shut down the guest, restore the original attachment and firmware configuration, compare the original disk hashes and retire only verified disposable files.

### Observing several backlogs during a blocked read

[TryBacklogs](../internal/continuousrepl/backlog_group.go) accepts the ordered stream identities and matching local source handles. Use one job and one epoch, with a distinct volume per member. A caller can ask about one volume. For a group, require every expected member. Keep the handles and the order fixed while sampling.

The observer tries each journal lock once per visit. It releases the first before attempting the next. After the final member it visits the preceding members in reverse. The committed head advances on a new capture. If that stays fixed, a handoff reduces the capture count and a receipt reduces the delivery count. Pause and Resume advance the generation even when the final Pause state matches the initial state. An unchanged second sample therefore brackets the last forward read on the same open handle.

If any journal is busy or changes during the check, the caller gets `ErrBacklogBusy` and no samples. Skip that observation. A missing sample cannot lower the last observed high-water mark, release space or justify a reseed. Propagate a known storage, identity or closed-handle error. An unavailable journal can conceal a later error until the caller tries again. A busy job can stay unobservable. The original [blocking single-volume check](../internal/continuousrepl/backlog.go) remains available.

A partially applied Pause is a valid observation. Keep each member's state and generation separate. A zero count proves neither seed installation nor a usable recovery point. The [frozen group checks](../internal/continuousrepl/frozen_group.go), independent application evidence and existing Pause rules still apply.

1. Run TestTryBacklogs, TestBacklogObservationDuringCapture and TestBacklogObservationBracket with the ordinary engine suite. Check the exact subset and order, stale seed, partial resume, a held callback, an uncertain handoff with a simulated out-of-space error and a reopen. Between observations apply a capture, a handoff, a receipt, a Pause and Resume cycle, a close or a busy result. Reject a partial answer in every case.
2. In a clean disposable guest with the peer off, run TestLabGroupHistoryExhaustion. After the selection process exits, try the mixed identities and then the intended identities against the actual open handles. Both reads must refuse the mixed epoch. After a complete replacement, observe the empty group, the page update, the digest update and the empty group again. The idle layout member must agree each time.
3. Run TestLabPauseDuringAdmission. Before starting the Pause timer, query the source held inside the producer callback. Require an explicit busy result before releasing it. Fail the test after five seconds if the observer waits for the callback. After release, compare each full-ring sample to the single-source result across Pause, reopen and Resume. Keep the original Pause and replay time limits. On Windows, record the two readings on the caller and log the difference in ticks and the frequency in hertz. Multiply the difference by 1,000 and divide by the frequency to obtain milliseconds. Reject a missing, reversed or unresolved interval.

#### Backlog observations on clean guests

Each row includes a source and its Server 2025 receiver, tested one at a time. Both passed the 114 ordinary engine tests and 364 subtests without skips. In 24 interrupted replacements per row the observers refused 48 mixed requests and verified 96 complete group samples. Another 24 probes per row reported a busy queue while a read was held. The probe time includes scheduling the observing goroutine. Measure the post-release wait separately from both the probe and the intentional 50, 250 or 1,000 millisecond hold.

| Source | Shortest probe (ms) | Median probe (ms) | Longest probe (ms) | Longest post-release wait (ms) | Longest replay (s) |
| --- | ---: | ---: | ---: | ---: | ---: |
| 2022 | 0.0075 | 0.0193 | 0.0367 | 8.059 | 1.574 |
| 2019 | 0.0088 | 0.0227 | 0.1038 | 8.118 | 1.796 |
| 2016 | 0.0088 | 0.0274 | 0.0728 | 38.296 | 1.614 |

On Server 2022, all 12 initial observations correctly returned busy, but the elapsed times were zero. The timing audit rejected that series. The timed rerun records the difference between two [Windows performance counter](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps) readings and the guest frequency. It uses the same five-second deadline. Only the tagged timing code changed. Each Pause series confirmed 1,632 changes in 1,656 attempts and preserved all earlier receipt and restart checks. The separate Server 2022 trial used a fresh boot of each clean guest after the Windows event index qualification.

### Checking larger groups of journals

The [ordinary engine](../internal/continuousrepl/frozen_group.go) can inspect an ordered group of two or more synthetic volumes. The driver fixture still binds at most two volume stacks on disposable virtual disks. Do not infer wider kernel or VSS coverage from a software group.

- The cooperative writer supplies the entire ordered list of expected members while frozen. Give `NewFrozenGroup` an independently measured position and image digest for each member. Use distinct volume IDs and one job, epoch and nonzero Pause generation. Keep the writer frozen until the last confirmation check. The group copies its membership. It cannot discover a missing volume if the writer supplied an incomplete list at the outset.
- With both sides local, call `Inspect` with every source and target in that exact order. Across guests, use the same witness to call `CheckSources` before and after `InspectTargets`. Check both the bytes and an independent application invariant. A receiver receipt alone cannot prove the sender confirmed delivery.
- For four open journals, the order of checks is 1, 2, 3, 4, 3, 2, 1. A resumed generation, new write, missing confirmation or handle closed during validation invalidates the observation. The application callback runs without locks. It must finish using the images before returning. The final checks reject changed image contents or replacement of a nonempty view.
- Synthetic reconstruction retains the previous pair's maximum memory budget of 8 MiB per image and 16 MiB combined. Larger receipts can be checked separately without materializing an image. The 224 MiB partitions still use the separate full replay and locked reread procedure. The existing [two-member interface](../internal/continuousrepl/frozen_pair.go) uses the same group checks and keeps its fixed order and callback.

Run [the ordinary membership tests](../internal/continuousrepl/frozen_group_test.go) without either lab tag. Exercise two, three, four and eight independent journals. Close and reopen before repeating the inspection. Drop the last acknowledgment of each member in a four-volume run in turn. Require exact retry and a fresh common generation. Check that overlapping inspectors all reject an intervening source write or receiver Resume. These tests use temporary ordinary files. They do not load a filter, start a network listener or grant a recovery point.

In `TestFrozenGroupRestart/mixed_histories`, build two four-member histories with different earlier transactions. Both end with the same stream identities, cursors, generation, balances and image bytes. Reopen all the journals. Select each of the four sources and four targets independently from either history. For each writer witness, require exactly one of the 256 combinations to reach application validation. This includes rejecting a complete alternate history even when its source and target agree with each other.

In `TestFrozenGroupIdleVolume`, supply two changing accounts and a third volume that still holds only its seed. The third member supplies the account count and expected total. Lose its seed reply. The receiver can verify the three images, but the combined check must stop before application validation. Resume the receiver first and reissue the seed receipt after reopening. Require the sender to stay paused until its own Resume. With no new writes, reopen the group before the last source Pause and again before the last receiver Pause. Reject both partial states, a delayed Resume and the old witness. Accept the complete new generation after another restart.

## Two databases in one shadow set

Use a fresh two-volume session as above. On the disposable source only, verify the two identities again, then format only those empty scratch partitions as NTFS with 4 KiB clusters. Label X `SIMM909DRV` and Y `SIMM909PAIR`. Keep the tagged test executables outside the repository. Do not run either executable on the host or a runner. Use a new trial ID for **each** NTFS test that creates a file.

This test fixes the application workload. The [test writer](../src/app/continuousrepl_volume_pair_windows_test.go) uses Windows SQLite by default, the [private runtime on Server 2016](#server-2016-fixture), an on-disk main database, [an attached database](https://www.sqlite.org/lang_attach.html), DELETE journals and FULL synchronous mode for both files. It transfers an independently computable amount from X to Y in each commit. Each database has three 4 KiB pages. Require both exact histories, the correct roles and trial ID, and a conserved total of 200000. A read-only integrity check on two unrelated files cannot establish that total. Only the two held application boundaries are candidates.

1. Use PowerShell Direct to run [joint.ps1](../tests/volumelab/driver/joint.ps1) inside the disposable source. Pass `Epoch`, `Step`, `Writer`, `WriterHash`, `Folder`, `BuildHash`, `ExpectedBuild`, `Boot` and `Verifier` in that order. Use a fresh 32-digit lowercase hex epoch, the verified paired test filename in `C:\SIMM909`, its SHA-256, the matching driver folder and unsigned build hash, the guest build, its UTC boot timestamp in round-trip format and the eight hex digits of the observed Verifier flags. Confirm that C is the disposable OS child, at least 6 GiB is free there, R and S are unused, and the guest has no existing shadows or diff areas. Check the two filtered stacks and the current boot before every stage.
2. Run `seed`. TestVolumePairWriter creates the two private files, commits transfers 1 through 8 and checks a one-sided rollback. It holds one writer reservation on the attached pair. Two other connections must each receive SQLITE_BUSY. The helper creates one persistent writer-enabled [Diskshadow](https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/diskshadow) set with X and Y, verifies the same nonempty set ID, two different member IDs, the exact volume paths, both exposures, metadata and every VSS writer before and after. Only the new identified shadows and the two reserved 1 GiB diff associations on C are removed. Confirm empty shadow, exposure and storage lists. Stop on any mismatch.
3. Set both scratch GUIDs, `SIMM_VOLUME_LAB=SIMM909-SRC`, `SIMM_LAB_RECOVERY=disposable`, `SIMM_VOLUME_TRIAL`, `TEMP` and `TMP` as for the source ledger trial. Set `SIMM_LEDGER_WRITER` and `SIMM_LEDGER_HASH` to the same paired test filename and hash. Leave `SIMM_JOINT_STEP` and `SIMM_POINT_WIRE` unset. Run TestVolumePairLedgerCapture once. It verifies both mounted baselines before invoking the separate writer for transfers 9 through 24. Do not start a second writer or take snapshots in this interval. The reader alternates durable groups and keeps draining for 25 seconds after writer exit to observe delayed deallocation. The timer proves nothing. Each side must produce its own nonempty TRIM map, a later undisputed flush and a verified full reread under both locks. Retain separate positions, maps, digests and Pause state.
4. On a refusal, preserve the logs and stop the reader. Check for incomplete local evidence. TestVolumePairAbandon reports both readers and resets only lost windows before a **new** trial. Never complete a pair from an abandoned window. On success run the supervisor with `final`, then `inspect`. The second set must have a different ID. TestVolumePairWriter reopens both snapshots and rejects both stale combinations and reversed roles. TestVolumePairLedgerReopen must then independently replay both paused histories, verify all 224 MiB on each side, match the initial and final database bytes against the snapshots, and reject edited or incomplete evidence. The paired proof records no grant to activate or restore.
5. For the separate offline transfer trial, keep the application stopped. Explicitly set `SIMM_JOINT_INPUTS=staged` on the receiver only for this three-file procedure, including its later verification processes. Clear the setting before any direct transfer. The absence of a fourth file must never select this mode. Stage only `joint.proof`, `debit.gz` and `credit.gz` in the new receiver directory `simm909-<epoch>-joint-seed` under its lab temp folder. The two compressed files are the corresponding original `frozen.gz` seeds. Verify each hash independently. Never stage the final databases or the input journals. Run TestVolumePairLedgerTransport in the same pinned two-guest protocol as the RAW pair, with `joint-debit` then `joint-credit` and fresh pairing for each. Require the incomplete first leg to be refused and exactly one lost-reply retry on each stream. Bracket TestVolumePairLedgerReceived and TestVolumePairLedgerReceipt on the driver-free receiver with TestVolumePairLedgerSent on the source. The receiver reads its own paused target journals and reconstructs one partition at a time. Keep the ordinary small fixture limit unchanged. Check SQL again on its private copies. A successful file comparison does not authorize a live handoff, production restore or change of ownership.

### Interrupted paired transfers and receiver publication

Use a fresh source trial for TestVolumePairLedgerCrash in place of TestVolumePairLedgerCapture. Never supply `SIMM_JOINT_FAULT` or a stop position to the parent. Only the separate guest writer may exit during transfer 17. Require both dirty databases and their rollback journals to be visible before SQL restarts. The last committed writer evidence must still be transfer 16. The test records the two journal positions, the file extents and the hashes before opening either database again. The uncommitted transfer deliberately conserves the total but has an incorrect amount. Verify that SQLite rolls both members back to the exact bytes at commit 16 before resuming ordinary transfers through 24. Then run the same final snapshot, inspection and independent reopen. Keep the paired proof within 8 KiB. The original per-member limit remains 4 KiB.

After independent replay run TestVolumePairLedgerRecovery under the tagged paired application test binary with the same trial settings and no live role. Use the dirty files reconstructed from the histories in that guest. Work on temporary copies only. Check rollback in both orders and refuse a half-recovered pair. Verify that continuing through 24 produces exactly the two final snapshot files. Repeat the check on the receiver after its own full replay. No dirty journal or interrupted database may be supplied over the management channel.

Run TestVolumePairLedgerPublish only inside the disposable receiver, using the same epoch and `C:\SIMM909Driver` for TEMP and TMP. The child processes stop after each synced file and after the directory rename. Check for no visible partial result, an intact abandoned sibling, and a successful independent retry. Require an exact match for a previously completed directory. Reject a change to any of the four database files or the proof, an extra journal, and a concurrent publisher. Preserve all conflicting directories. A process exit tests publication ordering only. It does not simulate a power failure or establish crash durability on other storage.

### Transferring both initial images on the private switch

Use a fresh application trial that has passed capture, inspection and separate reopen. The writer remains stopped and both original inputs must still be paused with no confirmed changes. Leave `SIMM_JOINT_INPUTS` unset. This test replaces the file staging step in the preceding procedure. Run TestVolumePairSeedFiles on the disposable source with the original trial ID. It joins the 24 pairs of writer hashes into a 1,536-byte `commits.bin` only after checking both original seal digests, the two snapshot boundaries and, if interrupted, the last committed hashes. Require two exact images and rejection of a changed or truncated package, a swapped pair, an incomplete or concatenated gzip stream and a modified proof. Several negative cases recompute all outer lengths and hashes to exercise the inner checks.

1. Measure `joint.proof`, `debit\frozen.gz`, `credit\frozen.gz` and `commits.bin` inside the source, in that order. Build a 160-byte reference from the original 16-byte epoch followed by four pairs of unsigned big-endian 32-bit length and raw SHA-256 digest. Give both roles only the lowercase hex reference through `SIMM_JOINT_REFERENCE`. Use a different new 16-byte epoch for the transfer in both `SIMM_VOLUME_TRIAL` and `-lab-epoch`. No file bytes go through the supervisor. Keep the whole package, including the header, within 8 MiB. Each extracted baseline has a separate 224 MiB expansion limit and eight-byte logical trailer.
2. Run TestVolumePairSeedTransfer with `-lab-stage joint-seeds`, the private paired connection, TEMP and TMP under the lab root and the same disposable role guards as the paused journal test. The two guests independently derive the seed and chunk boundaries. Require the lost reply, reconnect and one repeated delivery. The receiver checks the paused journal, ordered patches, compressed hashes, single gzip members and underlying seed digests. It writes the hash history and two baselines, then writes the proof last, verifies the directory and renames it once without replacement. Reopen the receipt and compare it with the files again. An unfilled journal or occupied destination must fail. No application receipt is created.
3. Run TestVolumePairSeedFiles on the driver-free receiver using the original application epoch. Require the same sizes and patch count. Remove the transfer reference from the environment. Use that original epoch for the two ordinary change streams with fresh pairing material on each leg. Check paused receipts and replay both complete partitions as above. A first leg alone never permits use of a pair. Keep transfer evidence separate from application verification and operator authorization.
4. Run TestVolumePairLedgerTimeline on the source after preparing the four files and before either change stream resumes. Repeat it on the receiver after both are paused and independently replayed. For transfers 9 through 24 match every recorded database hash in order on its own volume, first after a data record and then at an uncontested flush. Require strictly increasing positions within each stream. Compare the two vectors of positions on the receiver against those on the source. A missing, disputed or regressing observation fails this diagnostic. Matching a database file on one volume does not prove that SQLite had committed on both. Only the two writer-held VSS sets serve as reference boundaries.

### Accounting for a paired transfer

For each of `joint-seeds`, `joint-debit` and `joint-credit` keep the complete output of TestVolumePairSeedTransfer or TestVolumePairLedgerTransport on each side. Require one matching `joint cost` line per role and stage, no failures or skips and a successful exit. These are [process I/O counters](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-getprocessiocounters) and [process CPU time](https://learn.microsoft.com/en-us/windows/win32/api/processthreadsapi/nf-processthreadsapi-getprocesstimes). Subtract the first sample from the last in each guest process. Report read and write counts and bytes separately. Express user and kernel time in 100 ns units and monotonic elapsed time in ns. Process I/O can include the network, cached reads and verification work. The figures cannot establish physical disk traffic or flash wear.

The measured interval starts after choosing the role, validating the reference and selecting the journal directory. It includes journal preparation or reopening, the transfer and the checks and closes inside that stage. The receiver also waits for the sender. Sum the three serial intervals for each guest separately. They overlap between guests. Application holds, offline VM time and independent recovery tests are outside this interval. The sender's journal length is the sum of `source.crq`, `capture.crq` and `capture.head`. The receiver's is the closed `target.crq`. Compare the latter with the earlier journal-length observation on each member. Sum logical lengths separately from process I/O or TLS socket bytes. Never interpret any one of these as a recovery objective.

For more detail on each member, collect the four `joint interval` lines in the receiving test. Require one line for each name. The supervisor consumes standard output until it sees the listener, so the installer records its sample before serving and prints it during test cleanup. Use the names instead of the print order. The intervals measure installation including decompression and digest verification, serving the sender including its confirmation request, reopening the closed target, and checking the pair. The first pair check must find the debit journal alone. The second checks both journals. Compare the sum of the four intervals to the target member total. They must fit within that total. Work between intervals, setup and logging account for additional I/O. Reopening calls [journal validation](../internal/continuousrepl/journal.go) and a [fresh seed digest](../internal/continuousrepl/seed.go). Counting these reads does not authorize skipping them.

### Restart between volume deliveries

Use separate transfer and application epochs for the four-file procedure. Keep only these identifiers with the lab record. Never retain connection secrets. Run TestVolumePairLedgerHalf between the debit and credit connections in fresh processes on both guests with the application epoch in `SIMM_VOLUME_TRIAL` and the transport epoch in `SIMM_JOINT_TRANSFER`. Remove `SIMM_JOINT_REFERENCE` before readback. Keep both guests idle during these observations.

1. Rebuild the header independently from the original files on the source and the four received files on the destination. Open the original baseline journal by the distinct transfer epoch. Its exact paused position must match the ordered patches derived from that header and the files. Require generation 3 and reject the early pause. Compare the two guests' baseline chain and record count before and after restart.
2. Require a completely confirmed debit stream and an untouched paused credit stream on the source. Refuse the initial and complete states. On the receiver, require precisely the debit directory, check the closed debit journal, reconstruct its entire partition into memory and verify the two database hashes. Use a temporary location for any interrupted prefix. Close all handles and confirm again that credit and the application result are absent.
3. Stop both roles. Retire the source driver and verify cleanup as below before restarting either clean guest. Keep the original disks detached. Confirm new boot times, Secure Boot on, the same synthetic disks, no test mode and no driver. Repeat the readback separately before connecting the second volume. A partial delivery may never be promoted or represented as a completed pair.
4. Send only credit with fresh pairing material. On each side run TestVolumePairSeedReceipt with the same two epochs. Verify the same baseline chain and both complete paused endpoints. Repeat the independent source, receiver and SQLite checks, including the position vectors. Recheck the same receipt after publication. The transfer journal, application hashes and the operator decision remain distinct.

### Open both recovered NTFS volumes by name

Run TestVolumePairLedgerMount only on the driver-free disposable receiver after complete delivery, independent replay, publication and SQLite checks. Use the same two epochs as for the closed receipt. Verify that both original destination scratch partitions are still unformatted on their two 256 MiB GPT disks. Require Secure Boot, the two scratch partition GUIDs and the same drive letters. Keep at least 4 GiB free on the receiver system disk. Set `SIMM_LEDGER_MOUNT=readonly`, and point `SIMM_LEDGER_INSPECTOR` and `SIMM_LEDGER_HASH` at the pinned application test filename in `C:\SIMM909` and its measured SHA-256. Use `C:\SIMM909Driver` for TEMP and TMP. The supervisor never takes a caller-supplied disk path.

1. Reopen the sealed baseline and change journals, replay each entire NTFS partition and compare the completed database files with the published result. For each verified partition create a fresh fixed 256 MiB VHD under a private test directory on the guest. Write only detached temporary files. Check the partition and the entire file independently. Do not populate X or Y.
2. Attach the temporary disks using the [read-only and no-drive-letter flags](https://learn.microsoft.com/en-us/windows/win32/api/virtdisk/ne-virtdisk-attach_virtual_disk_flag). Match each handle to the expected file, disk number, read-only partition, NTFS label and volume GUID. Require different GUIDs. In the child TestVolumePairLedgerMounted open `SIMM909-<epoch>\live.db` by name on each mounted volume. Check both hashes, balances, exact histories and SQLite integrity. Join both databases in one transaction. Require [SQLite to report both schemas as read-only](https://www.sqlite.org/c3ref/db_readonly.html), the total to equal 200,000, and all 24 transfers to agree. Reject swapped and repeated accounts.
3. Copy only the two verified database files into a fresh test directory. Continue the attached copies through transfer 32. Make tentative changes on both copies and attempt a duplicate credit insert. Require a primary key conflict, roll back and recover both transfer 32 hashes. Verify the two original mounts again at transfer 24.
4. Close both VHD handles, detach and verify the same whole-file and partition hashes. Repeat in the opposite attachment order. Confirm that both receipt sets still match. This is an isolated read-only recovery rehearsal. A successful result grants no right to start a live application or promote a node.

### Checking all observed database pairings

A clean local flush can identify database bytes without establishing a common point for an application. This diagnostic uses a closed, fully delivered pair on SIMM909-DST. It never publishes a flush position, exposes a volume, opens a network role or writes to a target partition.

1. After the two receipts, independent replay and SQL checks, give TestVolumePairLedgerCombinations the original trial ID, the separate baseline transfer ID and `SIMM_JOINT_STATES=inspect`. Use the same private recovery directory and verified inspector executable and hash as the [read-only mount test](#open-both-recovered-ntfs-volumes-by-name). Leave the mount variables and live roles unset.
2. The [receiver](../tests/volumelab/joint_states_windows_test.go) reopens the baseline receipt, both paused journals and the original digest history. It starts each replay at the frozen seed at transfer 8. For 9 through 24 it copies the three database pages at the first clean local flush that matches that member's independent commit hash after an earlier data observation. It requires strictly increasing positions, the exact final partition and database hashes and any interrupted journal evidence.
3. Send the 17 reconstructed debit files followed by the 17 credit files through an in-guest pipe to TestVolumePairLedgerStates. The child verifies the exact length and all 34 positions against the separate commit-major hash table before opening any database. It rejects extra or missing bytes and a single changed byte in each position.
4. The [SQL check](../src/app/continuousrepl_volume_states_windows_test.go) verifies each member and then opens the pair read-only in one attached transaction. It checks roles and epochs, conservation of the total 200,000, equal histories in both directions, contiguous sequence numbers, exact amounts and the debit balance. Require 17 matched and 272 mixed results out of 289 combinations. Also require 17 reversed pairs to fail. A query error always fails the test.
5. In two private copies swap the amounts of transfers 1 and 2 on **both** sides. The databases still pass SQLite integrity, agree with each other and conserve the total. Require the independent amount rule to reject this change. Verify the unmodified observations and original paused receipts again.

This demonstrates the distinction between matching database states and a common recovery boundary. The receivers still require the held VSS sets. The intermediate database pages alone do not prove filesystem, rollback journal or arbitrary application consistency.

### Rebuild from an intact reference

Use TestVolumePairLedgerRebuild only in the driver-free disposable receiver after the completed application's receipt checks. Supply the same two trial identifiers used by TestVolumePairSeedReceipt, the private recovery directory and at least 4 GiB free there. Close the sender and receiver processes. Keep the checked reference pair read-only throughout this test.

1. The [rebuild test](../tests/volumelab/joint_rebuild_windows_test.go) reopens the baseline and both receipts. It hashes each entire closed journal. It independently parses the delivered records and seeds two new journals in a fresh test directory. For an interrupted trial it stops at the dirty writer position. For a normal trial it omits only the final marker.
2. Close and reopen the earlier copies. They must each verify against their own exact cursor and digest at Pause generation 3. Check the current pair, then substitute the earlier debit alone, credit alone and both together. Require a sequence error for all three combinations against the original receipt.
3. Change one byte in the middle of each earlier **temporary** seed and flush it. Both open attempts must require reconciliation for a bad seed. Leave the original files and the two damaged copies alone.
4. Starting from the intact reference, create two more private journals by installing each seed and applying each record in order. Refuse the incomplete pair after only debit. After closing both, require the two complete receipt checks, byte-exact journal hashes and unchanged reference hashes. Report the rebuild interval separately from the complete fault trial.

This simulates stale and damaged copies in the guest. It relies on a separate intact reference. It cannot recover missing bytes without another copy or establish physical storage independence.

### Recovering the earlier application boundary

In the clean disposable receiver, shut down the source and close all transfer and application processes. Check the original guest and media identities, private switch, Secure Boot, absence of the lab driver and at least 4 GiB free on the disposable OS disk. Use [TestVolumePairPriorPoint](../tests/volumelab/joint_prior_windows_test.go) with the same identifiers, inspector hash and read-only settings as TestVolumePairLedgerMount. Leave `SIMM_APPLICATION_RETURN` unset.

1. Verify the complete receiver histories. Install the two seeds in temporary journals. Reapply the actual records up to the interrupted writer or immediately before the final marker. Close the copies, check their size bounds and require their hashes to differ from those of the complete journals.
2. Hold read-only, non-sharing handles to the original change journals, the original transfer journal and both compressed seeds. Do not rename or delete any of them. Require the earlier journals to pass at their own paused positions and to fail the final paired receipt check.
3. Read the seed of each earlier journal, check it against the held partition hash and build two temporary fixed disks. Invoke [TestVolumePairEarlierSeed](../src/app/continuousrepl_volume_mount_windows_test.go) from the supervisor in both attachment orders. The child must observe a sharing violation on all five original inputs before and after the read. The proof and hash history remain available. Require both read-only databases, the catalog, events and SIMM report to agree at 8. Never continue or publish these earlier copies.
4. Detach and rehash the temporary disks, recheck the closed earlier journals, release all five handles and require the original delivery evidence to verify again. The isolated interval covers the earlier journal checks through the detached disk and journal comparisons. Creating the artificial backlog and rechecking the restored references are outside that interval.

This measures the last verified application boundary in a controlled interruption. With the complete point at 24 unavailable, 16 later operations per application lie beyond point 8. This exercise cannot establish when an arbitrary application can restart or guarantee a time-based recovery point.

### Offline continuation of a paired transaction history

Use [TestVolumePairLedgerHandoff](../src/app/continuousrepl_volume_handoff_windows_test.go) only on the clean disposable source and Server 2025 receiver. Complete both incoming histories and the read-only volume inspections first. Keep the stopped source files on X and Y and both published receiver files at transfer 24. Keep all new work in private OS directories. This rehearsal tests an application with a known set of operations. It never writes a recovered partition or promotes a replica.

1. Shut down the receiver. Confirm the peer is off in Hyper-V before and after each step. Require Secure Boot, the original private switch and disk identities, no lab driver, writer or listener, a fresh boot when changing steps and the exact role. Run only this test with the original trial identifier. Supply the stopped peer name in `SIMM_SWITCH_OFF`, the SHA-256 of the original joint proof in `SIMM_SWITCH_SEAL` and the current step in `SIMM_JOINT_HANDOFF`. The guest cannot establish peer power state by itself.
2. Run `source-stop` with neither receipt nor orders. Recheck both paused inputs and the source files. Save the verified proof digest separately and shut down the source. Boot only the receiver. Check both receipts, the original proof, each file digest and every committed amount. Run `receiver-continue` with no prior instructions. Let this guest choose eight distinct amounts from 54 through 255 for transfers 25 through 32. Apply each to both private files under one attached SQLite transaction. Require the exact accounts, histories, balances and integrity after every commit. Force a duplicate credit after a debit, check the primary-key conflict and roll back. Both database hashes must stay unchanged.
3. Save all sixteen new database files and their raw digests locally. Build a separate comparison series using the [new SQLite write check](#new-sqlite-writes-across-windows-versions) against the original writer. Verify the exact runtime on every new file. For different runtimes only, project bytes 96 through 99 in memory. Reject even a one-byte change at offset 95, offset 100 or the last byte. Bind the eight ordered amounts and the sixteen comparison digests to the original proof digest with SHA-256. Retain the independent reference outside the guests. Independently rehash the raw files and recalculate the comparison and receipt from the original headers, new files and orders inside the guest. The only return data consists of the eight bytes and the 32-byte digest. Reject an altered binding, missing or reversed members, edited histories, duplicate amounts and swapped orders. After an independent receiver restart, run `receiver-verify` with the two values in lowercase hexadecimal in `SIMM_SWITCH_ORDERS` and `SIMM_SWITCH_RECEIPT`. Recreate the transactions from 24 in a fresh directory and compare every row to the persisted copy. Shut down the receiver.
4. Boot only the source and run `source-return` with the same evidence. First try an order with the first and last amounts exchanged on throwaway copies. The SQL rows must form a valid balanced history through 32, with the same final balances. The ordinary admission check must refuse it before 33 and leave the publication directory absent. Then use new copies for the intended history. Require the sixteen exact new source file hashes to match the comparison series before transferring 256 units in transfer 33. Close both files, verify the private result and move the complete candidate into an unused directory without replacement. Reboot only the source and run `source-verify`. Recreate all nine additional transfers and compare the saved local results byte for byte. Each role must match its own original commits exactly, even across a restart. Reject unexpected files and repeated, missing or altered commit hashes. Recheck the originals and the full receipt or input history at every step.

Retain separate boot times, confirmation of the offline peer and the time through each verified private copy. One trusted supervisor controls the sequence and checks the return evidence. This does not establish automatic failover, independent fencing, replication of arbitrary new writes, or any service-level recovery objective.

### Return of the archived database files

After all five offline steps succeed, run [TestVolumePairLedgerReturnAudit](../src/app/continuousrepl_volume_return_windows_test.go) as a separate, read-only application comparison. Both guests must be driver-free, with Secure Boot on. Check both guest identities, private addresses, disk bindings, inactive writers and the absence of any existing listener. The handoff must already be closed. Do not run either application writer during this check.

1. Keep the handoff's original trial in `SIMM_VOLUME_TRIAL`. Supply the same proof, order bytes and receipt, but leave `SIMM_JOINT_HANDOFF` and `SIMM_SWITCH_OFF` unset. On SIMM909-DST independently hash the 16 unchanged private files in transfer order, debit before credit. Supply that digest as `SIMM_RETURN_HASH` and the observed SQLite library number as `SIMM_RETURN_WRITER` on both machines. No database file crosses the management session.
2. Use a new epoch with the `joint-return` stage. In both return trials, SIMM909-DST sends and SIMM909-SRC receives. Use the usual private pairing, with a new code, pinned listener certificate and a temporary guest firewall rule for this executable and peer only. Both sides form the same seed from the original proof digest, return receipt, hash of all the files, amounts and writer version with blank space for the files. Measure the seed. Queue 16 records while paused, one per file. Refuse a drain before Resume. Discard the first valid reply, close the connection, reopen the queue and require an exact retry. Close the journals paused at generation 3. Remove the temporary rule and check that no listener remains.
3. Reconstruct all 196,608 file bytes and check the measured hash, all 16 ordered member comparisons and the complete record chain against the paused receipt. The receiving guest must already have reproduced those transfers locally. Reject a missing final member. Substitute each member's peer and then the same role from the next pair, wrapping at the end. Require all 32 rejections even after recalculating the outer hash. Inspect the eight accepted pairs on private copies through read-only joined SQLite queries. Require exact original file bytes after inspection.
4. Close both roles and shut down both guests. Boot one at a time. Repeat the same test with `joint-return-reopen`, that guest's previous audit role and epoch and no network parameters. Check the frozen sender before checking the closed receiver again. Require clean restarts and the original, unchanged evidence on both sides. Keep the original data volumes untouched.

This is a small application archive. A successful check gives evidence for receiving the exact Server 2025 files on the named Windows build. It does not validate continuous reverse capture, writable target volumes, live role switching or unattended recovery.

### Returning the private catalog and report

Use this additional trial only after the [ledger archive](#return-of-the-archived-database-files) has passed its two independent reopens. Reconfirm both SQLite runtime versions from the closed ledger trial and apply the [private catalog checks](#comparing-a-catalog-continued-on-another-windows-version). Keep Secure Boot on, the driver absent, the original data stopped at 24 and each guest on its original private adapter. All continuation writes go to temporary directories on disposable OS disks.

1. With the source off, choose a fresh 32-character lowercase hexadecimal epoch for the return. It must differ from the capture, seed and ledger transfer epochs. Confirm the corresponding applications folder under the private guest temporary directory is absent. Set `SIMM_APPLICATION_RETURN` to that epoch on the receiver. Repeat TestVolumePairLedgerMount with the original trial, seed transfer and inspector. Require the initial history at 8 and the final pair at 24. The first final mount order retains its private catalog, complete event log and SIMM report at 32. The other order independently recreates all three files and must match them exactly. Refuse extra files or a remaining WAL. Recheck the detached images.
2. Revalidate the closed ledger files against the prior return. Use [TestVolumePairApplicationReturn](../src/app/continuousrepl_volume_return_windows_test.go) with that ledger evidence, its original workload trial and the new epoch in both `SIMM_APPLICATION_RETURN` and `-lab-epoch`. Use the same two stages, private pairing rules and reversed network roles as the ledger audit. Leave the export variable unset for all ordinary ledger trials.
3. The original source independently recovers its frozen applications and repeats the eight known operations on local copies. The former receiver reads the private files retained from its mounts. Each forms its own seed from the ledger evidence, lengths and hashes in catalog, event log and report order. No application files or expected application hashes travel through the management session. [Split each file](../src/app/continuousrepl_volume_return_windows_test.go) into chunks of at most 16 KiB. Start a new record at every file boundary. Keep the four-byte offset and the complete JSON request inside the [32 KiB single-record limit](../src/app/continuousrepl_test.go). Discard the first reply, reconnect, require an exact retry and close both journals paused at generation 3. Remove the temporary private rule and check that no listener remains.
4. Verify the complete record history and every returned byte before opening a copy. Read the actual received database and compare the inventory, events and report at 32. Change two rows without changing the total, and separately rebuild a matching report over reordered events. Compare the complete HTML with the expected page rendered at the fixed fixture time. Rebuild a ZIP with a changed page but the same server identity, closing tag, JSON and events. Require rejection even with valid ZIP checksums. All three changes must be detected. Roll back the catalog edit. Continue the private copies to 33, close and reopen the catalog and recheck the archive. The journal must still verify at its original boundary.
5. Shut both guests down. Reopen each journal in a fresh boot with the other guest off and no network parameters. Repeat the file checks, reject the same edits and reconfirm the stopped inputs. This deterministic exchange covers only the validated source and receiver builds. It establishes no live reverse replication, general writer coordination or automatic promotion.

In the original source guest, use [a fresh pair of local journals](../src/app/continuousrepl_volume_replay_windows_test.go) to replay the actual three files received. Use their original order and a new epoch. Test lengths immediately below, at and above a chunk boundary, exact multiples and a single trailing byte. At the first report record, submit the valid unsplit report to the private handler. Require HTTP 400, no reply bytes and no change in the target cursor or image. After applying each bounded record, withhold its receipt, pause and reopen both sides. Verify that the target contains exactly the received prefix and the seed bytes beyond it. Confirm that Pause refuses both a duplicate and its acknowledgment. Even when all three files are present locally, joint verification must wait for the missing reply. Resume the receiver first, require the identical retry and receipt and check the pending payload bytes. After the final confirmation, pause at the next odd generation, reopen and verify the complete image against the original return. This check uses no additional network transfers.

### Comparing a catalog continued on another Windows version

Use only the two runtime versions already measured by the [ledger return](#return-of-the-archived-database-files). The captured databases, WAL, events, report and independent rollback checks retain their original byte comparisons. Do not rewrite a received file or change the SQLite version on a guest.

For the **private** catalog only, set SQLite [user_version](https://www.sqlite.org/pragma.html#pragma_user_version) in the transaction committing row 32 and again at 33. This gives the application a generation number and requires a change to page one. Require zero for the original rows through 24. Validate the 8,192-byte file, SQLite header, two 4 KiB pages, WAL mode, matching nonzero change counters, expected generation and [last writer](https://www.sqlite.org/fileformat.html#write_library_version_number_and_version_valid_for_number) before comparing the continuation.

The sender at 32 must present its own unchanged bytes with the measured writer version. Only on the original source, form a comparison copy of its independent continuation in memory. If the versions differ, put the known sender value at bytes 96–99 in that copy. Bind the entire expected file, event log and report to a new version 3 return seed. Require exact values for every byte of the real return. Verify the original source's writer again after committing 33 on a separate private copy. Reject malformed headers, stale counters, wrong writer, wrong generation, a truncated file and any unrelated payload change.

### Recovering a Windows event index

Use [TestVolumeApplicationIndex](../src/app/continuousrepl_volume_index_windows_test.go) only after the [application return](#returning-the-private-catalog-and-report) passes both independent reopens. This is a downstream consumer of the recovered events. No ESE database or ESE logs participate in the original shadow set. Neither the supervisor nor the ESE workers open a network connection. The replay uses a new pair of local file journals and a new database in the disposable guest.

1. Start one clean guest after a further shutdown. Keep the other off. Reuse the completed private return evidence and the role for `joint-return-reopen`, with no addresses or pin. Set `SIMM_INDEX_RETURN` to the already verified application transfer ID. Leave `SIMM_INDEX_STEP` and `SIMM_INDEX_COUNT` unset. The supervisor repeats the receipt or file checks. The original receiver reads the retained event log. The original source uses the received event range from the frozen journal. Verify all 32 complete events before replay.
2. Install a zero-filled 3,072-byte seed. Pack each event into one 96-byte slot, adding the four-byte offset to its record. Use four groups of eight, a 1,088-byte ring for each source stage and exactly 32 records of target history. Reject the ninth admission to a full input ring before reading it. Confirm the transition from eight captured records to eight pending delivery records and 800 outstanding payload bytes.
3. Apply each group to the local receiver. In a separate process, open a private database with the [Windows Extensible Storage Engine (ESE)](../src/app/continuousrepl_volume_ese_windows_test.go). Verify the previous committed state. Stop after inserting four records in a transaction without committing. Withhold the receipt, pause and reopen the two journals. Require an exact target, an unconfirmed source and no release of space. Resume the target first.
4. Require the same eight records and identical receipt. A fresh process must [recover the prior state](https://learn.microsoft.com/en-us/windows/win32/extensible-storage-engine/jetinit-function) with none of the four pending inserts. Insert the full group, [commit with default durability](https://learn.microsoft.com/en-us/windows/win32/extensible-storage-engine/jetcommittransaction-function), begin another transaction, insert the next event and verify it is visible. Exit without closing the database or returning a receipt. Repeat both journal reopens.
5. Retry once more. Require exactly one copy of each committed event and no pending extra row. Check every byte by sequence independent of table scan order. Reject an altered event and a duplicate in place of a new event. Roll back the duplicate and verify the table again before acknowledging. Confirm zero pending records and bytes. After the fourth batch, pause at generation 17, reopen both journals, compare the full image and check the closed database in another process.
6. Repeat with the other guest alone. Compare the two event digests to each other and to the independently calculated digest of the canonical 32 events for each history. Count an abrupt worker exit only when its exact progress marker and exit code both match. Also require successful completion markers from every clean worker. Keep process-exit results separate from guest boot, storage power loss, VSS capture and application cutover measurements.

#### Recovering an ESE database without the writer paths

Use TestVolumeApplicationIndexRelocation only on the clean Server 2025 receiver with the other guest off. After both [independent replays](#recovering-a-windows-event-index), make another cold start and recheck the export, both receipts and the two replay reports. Supply the original application return context, the source role for the return transfer, the joint-return-reopen stage and SIMM_INDEX_RELOCATE equal to the application return ID. Leave SIMM_INDEX_RETURN and the worker flags unset. No listener or scratch mount is required.

The test uses the 32 real exported events. It creates the database and log folders separately inside a single private temporary directory. The test configures [512 KiB log files](https://learn.microsoft.com/en-us/windows/win32/extensible-storage-engine/transaction-log-parameters) for this split layout. An isolated worker checks the seed at 8, commits through 24 and exits with code 85 while it can see the unfinished insert at 25. Verify the clean and dirty database headers before starting recovery. The worker's original directory is then renamed inside that test's temporary folder. Require the old paths to stay absent throughout each recovery.

Preserve the complete, ordered file list. For each file, seal its member, ASCII name, length and SHA-256. Reject an omitted file, a changed byte and an incorrect member for each entry. Also reject an unknown name, a duplicate and both combinations of otherwise valid members from different points. These controls test the external witness before native recovery. A file header or a successful database open cannot replace that witness.

Reconstruct the two sets in different private directories. Use [JET_paramAlternateDatabaseRecoveryPath](https://learn.microsoft.com/en-us/windows/win32/extensible-storage-engine/backup-and-restore-parameters) so ESE replays the copied logs against the private database. Require exactly eight rows from the seed and 24 from the dirty database. Check every row against the independent event file before adding 25 through 32. Detach, check for a clean shutdown, open again and compare every row. Redigest the retained inputs and recheck the earlier return proof. These timings cover the two private recoveries and their checks. This rehearsal uses one OS volume and a single ESE version.

Each row covers four histories from the indicated source. The same clean Server 2025 receiver build created and recovered both local ESE file sets in every case. The cold boot and the initial export checks precede the timed recovery interval. All four worker exits left event 25 uncommitted, and each private continuation reached exactly 32. The source version identifies the origin of the events. Cross-version ESE file recovery is outside this test.

| Event source | Files at 8 / 24 | Altered sets refused | Mixed pairs refused | Minimum (s) | Median (s) | Maximum (s) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 2022 | 7 / 7 | 184 | 8 | 0.5515 | 0.5743 | 0.6066 |
| 2019 | 7 / 7 | 184 | 8 | 0.5480 | 0.5698 | 0.6243 |
| 2016 | 7 / 7 | 184 | 8 | 0.5752 | 0.5854 | 0.5992 |

#### Recovering older Windows ESE files on Server 2025

The previous rehearsal changes the paths on one machine. This test transfers the database and its matching log files between Windows versions. It runs after both independent event replays and the path rehearsal. Both guests must be clean, driver-free and restored to Secure Boot. Use the two disposable guests on the private switch. Keep the peer off for every step except delivery. Check both boot identities and guest health before and after each session. Never mount the scratch volumes for this exercise.

Keep the original application trial, archive return, writer, hash and handoff receipts. Use the same return ID in SIMM_APPLICATION_RETURN and SIMM_INDEX_RETURN. Use a fresh SIMM_NATIVE_STREAM per history, the source build number in SIMM_NATIVE_BUILD and the stopped guest name in SIMM_NATIVE_PEER. For delivery alone, use paired in SIMM_NATIVE_PEER. Leave all worker flags unset. The [three guest tests](../src/app/continuousrepl_volume_native_windows_test.go) use these values for SIMM_NATIVE_ACTION.

1. With export, run TestVolumeNativeIndexExport on the older source as the original return target at native-export. Read the 32 returned events. Save the native files at eight clean commits, then exit the writer at 85 after committing 24 and starting 25. Confirm dirty shutdown before exporting. Keep the byte count, archive SHA-256 and final chain digest as the period-separated SIMM_NATIVE_PROOF for every later step.
2. With send, run TestVolumeNativeIndexTransfer on both guests at joint-return with the new stream. Start the Server 2025 receiver first. The older source sends the [bounded file archive](../src/app/continuousrepl_volume_native_files_windows_test.go) in at least two records of up to 16 KiB. Withhold the first reply. Require one extra attempt, all receipts and a paused target at generation three. The supervisor relays the proof and trial settings. The archive itself crosses the private switch.
3. With sender, repeat TestVolumeNativeIndexTransfer on a new boot of the older guest at joint-return-reopen. Recheck its original interrupted files and closed receipts.
4. With receiver and then repeat on separate boots, run TestVolumeNativeIndexImport on Server 2025 as the original return source at native-restore. Check that the original writer paths are absent before and after recovery. Read the frozen journal, then restore private copies of both checkpoints. Verify the clean eight and the interrupted 24 against the independently returned event history. Continue only the interrupted copy to 32. Recheck the unchanged journal, chain and bytes.

Each row covers four distinct exports and eight private recoveries of both checkpoints. The two logical members are directories on one disposable system disk per guest. The archive accepts at most 24 files and 16 MiB per checkpoint, 8 MiB per file, 32 MiB plus 4 KiB of framing before compression and 512 KiB after compression. The table counts both sets of files, includes framing in the raw bytes and excludes transport overhead from the compressed bytes. Archive refusals count six inspections per export including malformed compressed input. File refusals count changed private sets during both receiver sessions. Each row also refused 48 mixed database and log pairs. Times cover the journal check, decoding, negative controls, both private recoveries, continuation and final verification. They exclude boot, transport and the preceding event read. These measurements cover only the tested builds, direction and small application histories.

| Source | Files | Raw bytes | Compressed bytes | Records / attempts | Archive refusals | File refusals | First boot (s) | Repeat (s) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 2019 (17763.3650) | 56 | 25,363,712 | 163,093 | 12 / 16 | 2,232 | 368 | 0.9667–1.0797 | 0.8952–1.0775 |
| 2016 (14393.693) | 56 | 25,363,712 | 163,084 | 12 / 16 | 2,232 | 368 | 0.9478–1.1290 | 0.9696–1.0627 |

### New SQLite writes across Windows versions

Keep the recovered bytes separate from the bytes a different SQLite build writes later. Compare both original partitions, the two databases at each VSS boundary, both interrupted files and journals if present, and the results of both rollback orders without any exception. Run TestVolumePairLedgerRecovery for the interrupted case on the source and on a matching receiver. That test also requires an exact final hash after repeating the remaining writes. Retain any failure and its first differing offsets.

Run TestVolumePairLedgerContinuation on both guests after both change streams are closed. Require the original hashes from the paired proof and the history from the four-file transfer. Verify that the two seed and two final database headers agree. The source must match [the loaded SQLite runtime](https://www.sqlite.org/c3ref/libversion.html). Compare its reported integer with the receiver's observed source value. Record the receiver runtime independently. Continue only private copies from transfer 8 and, on interrupted trials, from transfer 16 after each rollback order. Reopen each committed pair, check both histories and balances, and roll back a debit-only change each time.

A matching runtime must reproduce every recorded database hash exactly. For a different runtime, require the [last writer field](https://www.sqlite.org/fileformat.html#write_library_version_number_and_version_valid_for_number) at offsets 96 through 99 to identify the local library after every new write. Require a current version counter. For the comparison only, replace those four bytes in memory with the validated source value and require the original SHA-256 for that transfer. Compare every other final byte directly as well. Reject a changed version or any unrelated edit. Do not modify a file, accept a different rollback image or use this diagnostic to pass an exact-byte check.

## Isolation

Run `python scripts/check_layout.py` before committing. The [layout check](../scripts/check_layout.py) admits the lab's source files and locked dependencies. It checks the first build line of the Windows lab files and the [paired test](../src/app/continuousrepl_volume_windows_test.go) without executing them. Keep the generated `labtarget.h`, SYS, test binaries, signing material, VM disks and evidence outside the checkout. The same check runs on extracted source archives.

Only SIMM909-SRC and SIMM909-DST on the existing private Hyper-V switch are in scope. Keep the destination free of the driver. Management uses PowerShell Direct. Match both saved VM IDs, disk paths and virtual disk identifiers. Verify the guests are off, have no snapshots, have only the expected private NIC and cannot automatically start. Record firmware settings and SHA-256 for all four original disks. Keep the original data disks offline. Give each guest a separate differencing child of its own OS disk and a new 256 MiB dynamic VHDX on SCSI 0, LUN 4. Leave the destination's new disk RAW and Secure Boot enabled. Its test journals live on its disposable OS child. Never attach the scratch disks to another workload. Leave all other VMs, adapters, services and runners alone.

Only the source overlay may use [Windows test signing](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/the-testsigning-boot-configuration-option). Boot the source with guest Secure Boot disabled for the disposable session. Match its VM and hypervisor identity before making guest changes. Check the scratch disk is RAW, nonboot and nonsystem and match its VHD identifier, LUN, size and type before initialization. Initialize GPT with a 24 MiB offset and one 224 MiB test partition at X. Leave X unformatted for the raw tests. Record the guest disk unique ID, partition GUID and matching PnP volume instance. A restored OS can reuse the PnP name at the same offset. Require the freshly provisioned GPT identity on every build and check that X points to the exact device object. The drive letter alone is insufficient. Keep these values outside source control.

## Build on DESKTOP

Set `$out` to a separate empty output directory outside the repository for each build. Set `$packages` to a dedicated NuGet package folder, `$obj` to an external restore directory, `$msvc` to the x64 VS 2022 MSVC toolset directory to build for x64, `$instance` to the exact volume instance verified inside the source and `$partitionGuid` to its fresh GPT partition ID. The kit uses version 10.0.26100.6584, KMDF 1.19 and MSVC 14.44. The test executable uses Go 1.20.14 for Windows amd64.

```powershell
$driver = 'tests\volumelab\driver'
dotnet restore "$driver\WDK.csproj" --locked-mode --packages $packages "-p:BaseIntermediateOutputPath=$obj\"
if ($LASTEXITCODE) { throw 'Restore failed' }
foreach ($file in Get-ChildItem $packages -Filter '*.nupkg' -Recurse) {
    dotnet nuget verify --all $file.FullName
    if ($LASTEXITCODE) { throw 'Package signature failed' }
}
& "$driver\build.ps1" -Packages $packages -Msvc $msvc -Output $out -InstanceId $instance -PartitionId $partitionGuid
go test -buildvcs=false -trimpath -tags=simm_volume_lab -c -o "$out\volume.test.exe" ./tests/volumelab
if ($LASTEXITCODE) { throw 'Test compilation failed' }
```

Compilation ends here on the development workstation. Keep SYS, PDB, generated headers, test executables, signing material and VM state outside Git. A different partition requires a new build.

## Guest-only execution

Inside the disposable source, create a fresh directory such as `C:\SIMM909Driver\driver-001`. Stage the SYS and [guest.ps1](../tests/volumelab/driver/guest.ps1) there. Put the test executable on the disposable OS volume. Verify each hash against its build input. Retain the unsigned driver hash for all steps. Run the guest script from Windows PowerShell with the same arguments and directory for Inspect, Install, Detach and Clean.

```powershell
$guard = @{
    DiskId = $scratchUniqueId
    PartitionId = $partitionGuid
    InstanceId = $instance
    BuildHash = $unsignedSha256
}
.\guest.ps1 @guard -Action Inspect
.\guest.ps1 @guard -Action Install
```

The guest setup checks both compiled identities before adding trust. The driver independently queries the lower stack for [the partition layout and GPT ID](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntdddisk/ni-ntdddisk-ioctl_disk_get_partition_info_ex) on power-up. A failed check leaves observation offline. Install creates a nonexportable short-lived guest certificate, signs the staged driver, deletes the signing key and keeps the public trust entry only in this guest pending cleanup. It refuses a preexisting device filter list or service. It registers a demand-start kernel service and a [device-specific upper filter](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/devpkey-device-upperfilters). The volume class list is never edited. Recheck the exact scratch identity before restarting only that node with PnPUtil. Inspect the running driver, signature and stacks of every present volume. Require exactly one match on X. A service entry or successful boot alone proves nothing about attachment.

Set `SIMM_VOLUME_LAB=SIMM909-SRC` and `SIMM_SCRATCH_GUID` to the brace-delimited partition GUID in the test process. Run the following inside the source only.

```powershell
.\volume.test.exe -test.v '-test.run=^Test(VolumeControl|OwnerExit|ReaderProcessExit|RawTrace|RawOverflow|RawWrap|RawConcurrency|RawSeal|RawLargeTransfer)$'
```

Require every named test to run and pass. Raw tests require an unrecognized filesystem, the fixed single disk extent and an exclusive lock. They write only in a 4 MiB window starting at 8 MiB. Recheck the volume type before opening the direct handle. For targeted [Driver Verifier](https://learn.microsoft.com/en-us/windows-hardware/drivers/devtest/verifier-command-line) runs, first confirm no existing verifier selection. Select standard checks for SimmVolLab.sys alone in one-boot mode. Verify the actual module load, rule flags, boot time and diagnostics after restart. Never enable system-wide verification.

Use one manual-reset event per [overlapped operation](https://learn.microsoft.com/en-us/windows/win32/sync/synchronization-and-overlapped-input-and-output). Keep the event, completion packet and data alive at stable addresses through completion. For the pinned Go compiler, add `-gcflags=serverinventory/tests/volumelab=-m=2` to the compile-only test command and confirm that the asynchronous packet, extent output and aligned data are heap allocated. An event alone cannot protect a moving stack address. Never treat a short or undetermined byte count as success.

Run TestRawConcurrency with `-test.failfast -test.count=100` as a separate stress check, then repeat all nine cases. If a test aborts, preserve its log and inspect the first error. Closing an armed reader can leave a lost window. After recording the evidence, restart only the verified scratch node and confirm its single binding and verifier selection before a fresh baseline.

## Interrupted raw write trial

Run this only before formatting X. Use a new 32-character lowercase hexadecimal `SIMM_VOLUME_TRIAL`. Verify the copied test executable hash, flush the executable and the guest C volume, then check the hash again. With `SIMM_POWER_STAGE=arm`, run only TestPowerArm. The test writes one block, flushes it, peeks its first completed record and stores a pending acknowledgment in the guest OS overlay. It keeps the writer locked and the receipt outstanding.

The Hyper-V operator must match the saved source VM ID, attached overlay and scratch disk, switch and live test process. Validate the new 40-byte pending file under `C:\SIMM909Driver`, flush C, and record both hashes and the prior boot time. Only then interrupt power to this disposable source. Stop if any guard fails. Do not interrupt the host or another VM.

After restart check the new boot time, artifact hashes, driver stack and precise partition identity. No other test should open a capture window first. Use the same trial ID with `SIMM_POWER_STAGE=recover` and run only TestPowerRecovery. Require byte-exact source data, a new disarmed driver instance and rejection of the old receipt even with matching epoch and sequence. Input loss requires a fresh locked baseline. A guest power cut does not qualify physical power loss.

After the stale receipt check in TestPowerRecovery, repeat the flushed block until the new ring reports a gap. Sample the eligible counter. Send the new epoch and exact count with only the old instance ID substituted. Require refusal, unchanged evidence, unchanged writer bytes and a final disarmed state. Neither boot may publish that history.

## Partial receipts and interrupted admission

Use [the two batch cases](../tests/volumelab/power_batch_windows_test.go) on the same disposable source under the [interruption safeguards](#interrupted-raw-write-trial). Keep the receiver offline. Use a separate fresh trial ID, independent files and a new driver instance after each interruption. Run only TestPowerBatchArm with `SIMM_POWER_STAGE=batch-arm` and one explicit `SIMM_POWER_BATCH` value per trial. Leave all journal handles open. The driver and application receipts are distinct. There is no receiver acknowledgment here.

Each case starts with a verified, locked 16 KiB baseline and a paused source. Commit four writes and one flush in one group. Make four further writes and flush again. Verify the ten-record chain and all final local bytes independently. Keep the original device identity, outstanding sequence and exact command in the 40-byte pending file. Bind the command hash, saved chain through five, observed chain through ten and local image hash in a separate 128-byte comparison file. The operator must match those files, the exact live process and binary, the driver, partition, VM, power state and attached disks before interrupting the source.

- In `committed`, issue only receipts one and two. Withhold three. The first group is durable and the second group remains in the volatile driver queue. Require the exact paused five-record journal on restart.
- In `intent`, issue receipts one through five. Start admitting the second group. Stop inside its third read callback after the journal has cleared its publication head. Withhold receipt six. Require a zero head and refusal by both the independent decoder and the normal journal open on a copy. Inspect the five earlier frames only as evidence. Never reconstruct or replace the missing head.

As the first driver test after startup run TestPowerBatchRecovery with `SIMM_POWER_STAGE=batch-recover`, the same batch case and trial ID. Require the fresh, empty instance, both comparison files and the entire local image through record ten. Only after comparing the local bytes, restore the deterministic baseline under the same lock and reissue the ten requests. Substitute the current epoch into the stored command while retaining the stale instance. Reject the command with every other byte equal to the next valid acknowledgment. Check the ten new records and unchanged final bytes. Allow ten minutes from power interruption to verification. Disarm and abandon this experiment.

Verify the original delivery queue header and chain separately. It must still be waiting for seed confirmation, paused at generation one with no queued or delivered record. Require each earlier prefix to remain unsealed, reject a damaged frame and never deliver or fill in the missing suffix. After recording file hashes, repeat TestPowerBatchReopen with `SIMM_POWER_STAGE=batch-reopen` on a separate boot. That readback uses no device, opens only disposable copies of the journals and must preserve all original hashes. A real gap still requires a new seed.

## Replacing the interrupted range

For the two group interruption cases supply a second, fresh 32-character lowercase hexadecimal ID in `SIMM_VOLUME_REPLACEMENT` for the recovery step only. Leave it unset to reproduce the original refusal checks alone. Never reuse either ID. Keep the receiver off and hold the original volume lock. The [source recovery check](../tests/volumelab/power_batch_windows_test.go) reads the whole 16 KiB before a control write, reproduces the old ten records to test the stale device command and compares every byte again.

Use the saved local bytes and a fresh zero flush counter as the new seed. Independently derive the expected seed, apply four new writes and one flush and compare the full range. Repeating just these writes on the stale original or its journaled prefix must yield a different image. Create a separate journal, keep it paused and require one group commit through five. Check the old journal again. Only the replacement may have a seal. Include this step in the ten minutes allowed for verified local recovery. Save its seed, chain and final volume digest outside the interrupted guest.

After both interruption tests, use paired stage `recovered-volume` with each replacement ID. Recheck the signed source driver and both staged executables. Require authenticated seed transfer and the same first-receipt loss and retry as the [paused capture](#paused-capture-and-independent-replay) trial. Require five confirmations in six attempts, final Pause at generation three and the same chain and final bytes. Report delivery separately from local recovery. Run TestPowerReplacementReopen on both guests and again after independent cold starts with the peer off. Compare the five original source files and single target file across the restarts. Keep the older interrupted files for the separate refusal checks.

The recovered range is a complete new baseline for this fixture. The old driver slots and unjournaled history are gone. This procedure cannot recover a write that the underlying storage lost.

## Paused capture and independent replay

Before formatting X, set a fresh lowercase hexadecimal trial ID in `SIMM_VOLUME_TRIAL`. Run TestCapturePausedWindow on the source with the other guest settings above. It takes a direct 16 KiB baseline under the volume lock. It then issues 48 writes and 12 flushes without waiting on the ring consumer. A test-only eight-byte trailer in the receiver image holds the last flush sequence. The trailer never touches X and makes no claim about physical flush propagation.

The reader accepts only the exact closed window. It peeks without consuming, checks the head again inside the admission callback, and acknowledges only after the existing buffered source commits the change. The source remains paused. The test publishes `sealed.bin` after direct comparison, complete acknowledgment and successful journal reopen. Never transmit a partial or unsealed trial. Use a new trial after any error.

The receiver has two separate checks. Always use the approved private pair. Only the synthetic trial files are suitable for transfer.

- For an independent readback, use PowerShell Direct to transfer only `capture.crq`, `capture.head`, `seed.bin` and `sealed.bin` from the source trial directory `C:\SIMM909Driver\simm909-<id>-source` to the matching fresh `simm909-<id>-offline` directory on the destination. Verify hashes at both ends. Set `SIMM_VOLUME_LAB=SIMM909-DST` and the same trial ID there. Run TestStoredWindow. It decodes the initial unwrapped input journal, checks five negative cases in memory and replays into a temporary file-only target. These checks can run with one guest powered at a time.
- For live delivery, compile the app test executable on DESKTOP with `go test -buildvcs=false -trimpath '-tags=simm_volume_lab,simm_repl_lab' -c -o "$out\paired.test.exe" ./src/app`. Keep the normal app separate. Follow the [private paired protocol](CONTINUOUS_REPLICATION_HANDOFF.md#request-loss-receipt-loss-and-sustained-replay) with TestContinuousReplicationVolumeLab, stage `volume` and the same epoch. In each guest set its own volume lab role, the same trial ID, `SIMM_LAB_RECOVERY=disposable` and TEMP and TMP to `C:\SIMM909Driver`. Use a fresh one-time code over stdin, a pinned endpoint and a temporary firewall rule restricted to the two private addresses, port and target test executable. The receiver never attaches a driver or writes a live disk. Require a paused source before sending, target-first resume, one deliberately discarded proof, identical redelivery and both sides reopened paused at the expected digest. Remove the test rule and check the listener closed.

## Live intake and journal pressure

Use two more fresh trial IDs inside SIMM909-SRC while X is still RAW. Run TestCaptureWhileWriting and TestCapturePressure separately. Their temporary journals belong on the disposable guest OS disk. Neither trial publishes a source for the paired receiver.

- TestCaptureWhileWriting starts from a locked seed. An independent goroutine offers a write every 125 ms and flushes every fourth write. It never waits for journal space or an acknowledgment. The reader copies completed records while the writer runs and must cycle through the 256 slots. Compare all 240 writes and 60 flushes against the expected chain, require concurrent durable admissions, read back the source and reopen the paused journal. The reported high water mark samples the backlog at peek time. This paced test provides no production throughput guarantee.
- TestCapturePressure deliberately sizes the input journal to fit the second change alone. The first committed change leaves too little room for the second. Require refusal before the callback, the same unconsumed record on the next peek and an unchanged durable prefix. Let local writes exhaust the driver ring. Require a sticky loss, refusal to accept the outstanding receipt or seal the window, and correct local data. Check the paired sender's publication gate rejects both a missing seal and the digest of the readable prefix. Only a new locked baseline may start another trial.

## Bounded group reads

Run TestRawLookAhead with the RAW suite and again under targeted one-boot verification. The same control owner may inspect up to 64 consecutive records starting at the first unacknowledged sequence. A short buffer, an unobserved predecessor or a request beyond the bounded window cannot expose another slot. A request whose I/O is unfinished yields no data. Acknowledgments remain per record and must advance in order.

Run TestCaptureBatchPressure with a fresh trial ID. The pair of records fits in an empty journal, but not after the first committed record. Require the input callback to stay uncalled and both driver records to remain identical. Simulate reader exit and check the next reader sees a lost window and cannot consume either record.

Use a fresh trial ID for each of TestCaptureBatchPausedWindow and TestCaptureBatchWhileWriting. Compare each against the ungrouped equivalent. The reader takes the first completed record and inspects only the contiguous, ready part of the tail it observed. It never waits for a larger group. Recheck each record during CaptureBatch. Only after the group is durable may the reader acknowledge its members one by one. Any error still disqualifies the trial. A complete sealed journal uses the existing per-record format and the same independent receiver and private paired checks.

When comparing elapsed times, keep the writer, partition, journal capacity, storage and verification mode the same. Alternate the order of the runs. Report the sampled queue depth, receipts completed during writing, count of journal commits and largest group. The source disk flushes, driver acknowledgments and receiver receipts stay separate.

## Sustained delivery with a delayed receiver

Use the [tagged source reader](../tests/volumelab/soak_windows_test.go) and [paired trial](../src/app/continuousrepl_volume_windows_test.go) before formatting X. Compile only on the workstation. Stage both test executables on the disposable source and only the paired test on the receiver for live delivery. Use the [private guest setup](#guest-only-execution), the existing PowerShell Direct management path, independent test pairing input and the pinned private TLS connection. Keep the receiver's scratch disk RAW and its driver absent.

1. Give the pair one fresh lowercase 32-digit hexadecimal epoch. Use the established live pair arguments and environment with stage `raw-soak`, `TestContinuousReplicationLiveVolume`, a 16-minute timeout and no NTFS writer or seed transfer. Start the receiver first. The authenticated sender starts only TestSustainedCapture in the reader. Both ends independently generate the fixed seed. The source writes, flushes and rereads it under the exclusive RAW volume lock. The receiver installs it and starts paused. The stream name is `locked-soak`.
2. Request 2,400 writes at a nominal eight per second across the same 16 KiB range. Flush after every four writes. Use the 256-slot driver ring, 1 MiB input ring, 64 KiB delivery queue and 16 MiB receiver history. The independent writer never waits for intake or a remote reply. All 3,000 records, the final bytes, flush trailer and chain must match. Any missing record, unknown gap, changed proof, unexpected control generation or unresolved receipt fails the trial.
3. Delay each ordinary data reply by 250 ms. Hold the first committed reply that reaches sequence 100 for five seconds. Request local Pause 500 ms into the exchange. The delayed proof must verify but cannot advance the paused sender. Require the receiver to stop at that group's last record. Make twenty delivery attempts at 200 ms intervals while paused. All must report Pause without sending data while intake advances. Resume the receiver first and replay exactly the retained group on a new connection. Require the original proof, then advance to the final Pause at generation five. Reopen both journals.
4. Record the elapsed time from the local Pause request until local persistence and until confirmation of the paired Pause. Measure record age on one monotonic clock from write issue until observation of a durable cumulative receipt. Charge a flush to the start of its write. A sample can include a later journal scan. Measure final drain from writer exit to the last observed confirmation. Keep the integrity result separate from any timing failure.

| Synthetic regression check | Upper limit |
| --- | ---: |
| Local Pause | 2 s |
| Paired Pause including the outstanding exchange | 10 s |
| 95th percentile of observed receipt age | 5 s |
| Maximum observed receipt age | 20 s |
| Drain after the writer exits | 30 s |
| Writer duration | 360 s |

These are acceptance limits for this fixture only. Count encrypted bytes at the sender socket, including TLS setup, HTTP framing and repeat delivery. Exclude TCP/IP framing and management traffic. Sample guest process private bytes and available memory. Compare raw Hyper-V counters for each temporary VHDX and the two host physical disk counters over the same trial. Require no new storage counter errors and no receiver scratch writes. Host totals include unrelated activity. Virtual flush counts cannot prove persistence through power loss.

For a successful trial keep the sender's two journals and capture head and the receiver's target journal. After [separate cold starts](#separate-cold-starts), run TestSustainedReopen in each guest with its own role and the original trial ID. This test only needs the staged test executable and local evidence. It reopens a private copy of the drained sender and checks the receiver's original seed, header, frame digests, every writer offset and payload, every flush sequence and final bytes. Require refusal of in-memory changes to the header, seed and early and late history, a short file and an earlier Pause. Verify original hashes before and after.

Use a new epoch for `raw-batch`. It retains the same writer rate, transport, queue sizes and limits. Once the first completed slot is visible to this reader, the reader may wait while fewer than five slots are outstanding. Stop waiting at the final tail, on writer exit or after 400 ms, plus scheduler delay. The wait is outside both the journal and driver locks. The reader still checks each slot before admission and acknowledges it only after the durable batch commit. This trades additional time in volatile memory for fewer small journal writes. The ordinary `raw-soak` reader still admits available records immediately.

Log the first and last sequences over five seconds, the sequence with maximum delay, the total number over five seconds and the actual duration of the twenty Pause checks. Schedule checks at 200 ms intervals from one monotonic start. A blocked attempt may make the next one late. Still issue all twenty attempts, require at least four seconds between the initial and final queue observations and include all waiting time in the record ages. Never waive a failed timing check when the bytes match.

## Temporary pressure and an hour of intake

Keep the [delayed receiver and Pause checks](#sustained-delivery-with-a-delayed-receiver) in both cases. Start each with an empty target, a fresh epoch and the same batched reader. Select only a fixed profile in the paired lab. A peer cannot request arbitrary capacity or runtime.

- Use stage `raw-pressure` and stream `locked-pressure`. The input ring is 320 KiB, with the original 64 KiB delivery queue and 3,000 records. Require at least one actual refusal for lack of input space. The [reader](../tests/volumelab/soak_windows_test.go) may retry only a complete group refused before the first capture callback. Recheck the durable position and first unconsumed slot. Keep the exact group and recheck each member on admission. Leave every driver acknowledgment pending until the batch commits. Any other error or driver gap ends this attempt. After final Pause run TestPressureReopen separately on both guests.
- Use stage `raw-hour` and stream `locked-hour`. Set the outer test timeout to 86 minutes. The authenticated pair uses 82 minutes and its child reader uses 80. Issue 28,800 writes with 7,200 flushes at the same nominal rate and allow 72 minutes for the writer. Keep a 1 MiB input ring and 64 KiB delivery ring. Allow 160 MiB for receiver history. Require 36,000 confirmed records and all original limits for individual receipt age, Pause and drain. Use TestHourReopen on both guests for independent recovery.

For these two additional trials, require at most 200 admitted records awaiting confirmation and at most 128 occupied driver slots at the sample points. These limits apply to the observed values. Shorter peaks between observations may be missed. Preserve source and target results, the complete chain, retry counts, observed wait, counter deltas and infrastructure errors even on exclusion. Repeat each successful reopen after separate cold starts. Never treat a stalled worker, missed timing limit or missing full-queue observation as a pass.

## Restart after a locked RAW replacement

Use [these cases](../tests/volumelab/rearm_windows_test.go) only on the disposable source before formatting. LabRearmDirty uses the existing [local control](../tests/volumelab/driver/control.c). A complete LabReadDirty copies the current map and count. With the same reader, device instance and epoch, the new command checks that the map is still usable, the supplied count matches both the sample and the current count, and no requests remain in flight. Only a full ring or a conflict qualifies. The driver checks and starts a new strict epoch under one lock. The earlier window stays lost. The check cannot prove the caller locked the volume or copied the right bytes. Always verify the entire replicated range separately while holding the same exclusive lock.

1. Run TestRearmAfterOwnerExit and TestOverlapRearm. Losing the owner must invalidate an existing sample. Require a real conflict between two outstanding 128 KiB writes. Check both completions, the complete change map and two identical reads. Check each sector against the writer buffers without inferring a winner. Start a new epoch, refuse the old acknowledgment, then require exact replay of a new write and flush. Exclude a trial that never observes a conflict.
2. Run TestRearmedCapture with a fresh trial ID. Preserve one durable paused record, fill the ring, then write again to the already marked page. Require the same bits and a higher count. Reject guessed counts, short buffers, a different owner and a stale sample. Under the volume lock compare all 16 KiB against independently expected bytes, create the replacement journal and start a fresh epoch. Reject old commands. Commit 48 new writes and 12 flushes before publishing the new seal. Keep the lost prefix unsealed.
3. Use the [paired test](../src/app/continuousrepl_volume_windows_test.go) with stage `rearm-volume` and the same trial ID. Only the replacement can be delivered. Require the independently derived new seed, identical retry after an interrupted receipt, final Pause and complete image. Run TestRearmedReopen on both guests. Check the earlier prefix on a copy, its exact position and missing seal. Decode the receiver history independently and refuse altered evidence. Recheck the original hashes after separate cold starts.

Run TestRearmWriteRace separately with no publication or paired delivery. First force both orderings. Then submit 32 writes against 32 restart attempts, each on a fresh full-ring loss in the same locked volume. When the write enters first, require a refused restart, an increased count and a complete page reread. Otherwise require the entire write in slot one of the replacement epoch. Verify the final flush and exact bytes in both paths. Report the scheduling outcomes separately from the two forced controls.

There is no permission to roll forward a paused job across a gap or to rely on the map alone for changed bytes. The [NTFS trials](#replacement-after-a-capture-gap) require their own complete replacements.

## NTFS file and mapped writes

Finish all RAW cases first. Revalidate the exact empty lab partition identity and both the host and guest scratch identifiers. Only then format this disposable partition as NTFS with 4096-byte clusters and label `SIMM909DRV`. Never format a volume to get past a failed guard. Use the x64 .NET Framework compiler on DESKTOP for [the separate writer](../tests/volumelab/writer/Writer.cs).

```powershell
& "$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /warnaserror+ /optimize+ /platform:x64 /target:exe "/out:$out\writer1.exe" tests\volumelab\writer\Writer.cs
if ($LASTEXITCODE) { throw 'Writer compilation failed' }
```

Stage that executable on the source overlay at `C:\SIMM909Driver\writer1.exe`. Set `SIMM_WRITER` to the guest path and `SIMM_WRITER_HASH` to its verified SHA-256. Run TestNTFSWindow once per `SIMM_NTFS_MODE` value with a fresh trial ID each time. The modes are `cached`, `mapped` and `overwrite`. The writer opens only a marked 128 KiB fixture file. For mapped writes it flushes the view before the file, following [Microsoft's guidance](https://learn.microsoft.com/en-us/windows/win32/api/memoryapi/nf-memoryapi-flushviewoffile).

Use a read-only volume handle for NTFS scans. The [point experiment](#candidate-recovery-points) uses a separate handle for a final volume flush. Check the device identity, the exact extent, the label and the single nonresident file allocation. Use [extended volume reads](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-fsctl_allow_extended_dasd_io) on that handle only, with a 224 MiB upper bound. Ordinary filesystem reads on this partition stop one cluster short. Never issue raw writes on the formatted volume.

1. Take a [volume lock](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-fsctl_lock_volume) and compare the entire fixture file with its allocated bytes. Discard that preflight image. Unlocking and reopening NTFS can change metadata and issue storage controls whose effect is unknown.
2. Reopen and recheck the file allocation. Take a priming read, then up to six more full samples two seconds apart while disarmed. Require four consecutive samples to match and discard them all. These samples only determine when to start. Arm the driver before the next two full reads. Require identical images, the original file, zero outstanding operations and no captured data changes. Preserve any initial flush records. Stop on a gap or a moving baseline. This boundary depends on control of the test writer.
3. Launch the separate writer. Recheck the allocation and take the lock again. Seal only after the driver reports a healthy window with no unfinished I/O. Require all six expected file states at flush boundaries, byte-for-byte equality against a locked read of the entire partition and a matching reopened file. In overwrite mode report how many intermediate versions reached the volume before replacement. Never infer that every application write was captured.
4. With a fresh trial ID and `SIMM_NTFS_MODE=cached`, run TestNTFSRemountGap on this Server 2025 fixture. It deliberately arms before unlocking. Require the independent writer to finish locally and the first unsupported control to invalidate the entire window. No peek, seal, acknowledgment or second-reader takeover may succeed. Only the current owner may read the list of up to sixteen distinct control numbers. The original error must survive owner exit. Abandon that window and start a fresh baseline before any positive trial.

The observer accepts the documented [media removal lock](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/ni-ntddstor-ioctl_storage_media_removal) with the expected input and output sizes, [hotplug information](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/ni-ntddstor-ioctl_storage_get_hotplug_info) and [GPT attribute queries](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/ni-ntddstor-ioctl_volume_get_gpt_attributes). Unknown operations still invalidate capture. Do not assume that undocumented controls are harmless because the filesystem remounted.

## Full partition replay

Run TestNTFSImage separately in each mode with a fresh trial ID. The source preserves a compressed copy of the quiet baseline. Its paused input journal holds volume-relative changes and a logical flush sequence. The extra eight bytes used to identify a flush are outside the partition. Recheck each group before durable admission, acknowledge its members in order and reopen the paused journal. Publish the checksummed `image.seal` only after both locked partition and reopened file readback pass. Reject any partial trial.

Transfer only `frozen.gz`, `capture.crq`, `capture.head` and `image.seal` from the matching `simm909-<id>-ntfs` directory on the source to a new `simm909-<id>-ntfs-offline` directory under `C:\SIMM909Driver` on the destination. Use PowerShell Direct, matching SHA-256 at each hop. Keep the destination free of the driver. Set the destination role and matching trial ID and run TestStoredNTFS there.

The destination independently checks the journal header and every frame in the first, unwrapped journal. Reject a missing seal, a prefix digest in place of a seal, a different trial ID and edits to the seal, independent head, page or first payload. It bounds the compressed input and checks the length, starting digest, trial marker and initial file bytes. Replay into an ordinary temporary file, sync at each logical flush, and check the six observed states in order. Reopen and require exactly 234,881,024 bytes and the final locked partition digest. The test leaves the replica unmounted and never opens a destination disk device. This offline procedure does not exercise the paired transport or enlarge the app's synthetic target.

## Live NTFS intake

Use a fresh trial ID and run TestNTFSImage with `SIMM_NTFS_MODE=mixed` under the same guards. The writer makes 108 changes with a 125 ms delay before each. It cycles through six cached, six memory-mapped and six same-offset overwrites six times. Each change ends with a file flush. The extra 36 transient versions do not have their own flushes.

The paused journal uses a 5 MiB input ring. Start the consumer with the writer. Check every storage request's first and last fragments, adjacent offsets and flags even when a request crosses a group boundary. Recheck each group before committing. Require more than 256 acknowledged records before process exit, a complete final seal, all 108 file states at volume flushes and exact comparison of the entire partition. This trial accepts at most 2,048 records and requires the input journal to remain unwrapped. The separate 256-slot driver ring must wrap. Use the same independent destination check as for the shorter trials.

If a mixed trial stops with a lost driver window and a partial input journal, keep the same trial ID and run TestNTFSLossStatus in the source before any reset. It requires the writer's final local bytes, denied consumption and no published seal. An interruption during admission can leave the independent head zero. Require both the decoder and a normal reopen on a temporary copy to reject it. If the journal committed before the failed driver acknowledgment, verify the exact prefix and its lead of no more than one batch. Neither state permits delivery.

On a concurrency conflict, the low eight bits of the loss detail hold the new request flags, the next eight hold the first conflicting slot's flags and the high sixteen hold the earlier in-flight count, capped at 65,535. For example, 0x00010e11 records a paging write arriving with one unfinished flush. Preserve the loss. A retry requires discarding this whole window and observing a fresh seed.

## Paired NTFS delivery

Require a completed TestNTFSImage trial. The source keeps the sealed epoch under `C:\SIMM909Driver\simm909-<id>-ntfs`. Copy only `frozen.gz` and `image.seal` to a new `simm909-<id>-ntfs-seed` directory under the same base path on SIMM909-DST. Use PowerShell Direct and verify both SHA-256 hashes at both ends. No source queue or offline image belongs there.

Use the same double-tagged test build, guest role checks, isolated addresses, private port, temporary rule, one-time pairing input and certificate pin as in [the RAW paired test](#paused-capture-and-independent-replay). Use TestContinuousReplicationVolumeLab with stage `ntfs-volume` and the same epoch. Both role directories must be new. The source copies its three paused queue files into its own role directory and checks the reopened head against the seal. The paired receiver installs the seed and eight zero trailer bytes into its own bounded target journal. Verify the seed before listening and start paused. The seed confirmation and ordered changes use pinned TLS. There is no change to the request size limit.

Require an initial paused drain to send nothing. Resume the receiver first. Lose the first proof, reopen the sender at zero confirmed, repeat the first change and require an identical proof. Both sides must reopen at the exact sealed cursor, paused at generation 3. Require exactly one more attempt than confirmed records. Close the listener and remove the temporary rule.

On the destination run TestReceivedNTFS with that epoch after the receiver closes. This check reads only the manifest and `simm909-<id>-target\target.crq`. Independently verify the target role, paused generation, lengths, seed, trailer, chain, every flushed file state and the full reopened partition digest. Reject changes to the journal header, beginning or end of history, and truncation. This reader streams the seed to an ordinary temporary file. Do not raise the app's fixture image limit, attach an image or open a target volume.

## Replacement after a capture gap

Use only the source overlay with its marked NTFS fixture. The [observer](../tests/volumelab/driver/capture.c) keeps one bit per 4 KiB page of this 224 MiB partition from Arm. It counts attempted writes, including previously acknowledged ranges and local writes that continue after capture fails. A set bit may overstate changes. The [control](../tests/volumelab/driver/control.c) returns the count followed by 7,168 bytes only to the current owner after a full ring or conflicting I/O with no requests pending. An unknown operation, invalid range, device interruption, reader loss or reset invalidates this hint even after a qualifying gap. The first loss stays visible. The map is volatile. It cannot authorize a receipt or repair missing history.

Use fresh IDs and run one case per session. A failed monitored baseline disqualifies the whole trial. If the reader exited without starting the writer, use TestNTFSAbortedBaseline with that ID to require an unchanged file, owner loss, zero acknowledgments, no journal directory, no readable map and no seal. It abandons the failed window. Start a new trial only after the filter is disarmed.

1. Run TestNTFSMapInvalidation, TestNTFSMapOwnerExit and TestNTFSMapReset independently. Each exhausts the ring with 273 synchronous [unbuffered file writes](https://learn.microsoft.com/en-us/windows/win32/fileio/file-buffering) to a marked 4 KiB range. Check local readback and the first map under the exclusive lock. Require rejection after remount or loss of the owner. The reset test exhausts the next epoch using a second file. The new epoch must reject the old command and exclude the earlier file page.
2. Set `SIMM_NTFS_MODE=mixed` and use the independently built, hash-checked writer. Run TestNTFSReseed for a stopped consumer and TestNTFSFullRingReseed to force saturation before launching the mixed workload. Use TestNTFSInterruptedReseed to saturate the ring between a durable group intent and its first recheck. Use TestNTFSLiveReseed to continue admitting records while the independent writer runs. Require additional receipts and an actual driver refusal. A run without a conflict or full ring cannot qualify recovery. The source first journals a flushed marker while paused. After the reader stops, let the writer finish and flush a second marker. Keep the original owner open throughout. The original stream must reject acknowledgment and sealing. Reject an unrelated reader, a truncated reply buffer and a nonzero sequence.
3. Require the five known file ranges in the map. Hold the exclusive volume lock while rereading marked pages into a copy of the old seed and comparing **every byte** against a separate full read. Reject over 16 MiB of page data or any movement in the write count, bitmap or journal boundary. Reset, unlock and reopen the writer file. Require a fresh paused stream at zero and no `image.seal` for the failed window.
4. Use PowerShell Direct and verify SHA-256 at both ends for exactly `frozen.gz`, `dirty.bin`, `pages.bin` and `reseed.seal` from the source's `simm909-<id>-ntfs` into a new `simm909-<id>-reseed-offline` on the driver-free destination. Use the same ID. Run TestRebuiltNTFS. Independently rebuild an ordinary temporary file and compare the full hash, old seed and expected writer file. Refuse the eight invalid inputs. A separate temporary target with one marker left at its old value must require reconciliation and refuse a receipt even after reopening.
5. Install the verified image into a fresh synthetic target journal. Require the new seed receipt, reject it for the prior stream and reopen the new target paused at zero. Return only the verified `seed.receipt` to the source's original trial directory. Run TestPausedReseedReceipt. Pause must withhold confirmation. The new seed must reopen unchanged. Hash all three original files before and after the proof. A valid prefix must reopen paused and remain unsealed. A group interrupted during journal admission must retain a zero head, require reconciliation and refuse reopen on a copy.
6. Gracefully shut down and restart the guests. Run TestPausedRebuiltTarget in the destination and TestPausedReseedReceipt in the source with the original trial ID. Do not recopy files, install a seed or issue another proof. Compare boot times, reopened boundaries and hashes.

Use TestNTFSLaggingReseed as a separate live case with a fresh ID and the same mixed writer. Admit and acknowledge the first expected writer page at file offset 16,384 before withholding further reads. Require growth in occupied slots with no acknowledgment change, and a genuine refused read before the writer exits. Record the actual cause. A write conflict does not prove saturation. For ring pressure require the attempted fragments to exceed remaining capacity. Use the same marker, full locked comparison, independent target and paused receipt checks. Never convert a non-triggering live run into a recovery pass.

This is a supervised point-in-time reconstruction on a small, exclusively lockable scratch volume. The independent full comparison is mandatory. Staging four inputs by PowerShell Direct does not test online transfer, application consistency, automatic handover or continuity after the replacement.

## Direct transfer of NTFS recovery files

This [paired trial](../src/app/continuousrepl_volume_windows_test.go) carries the four inputs to [independent reconstruction](#replacement-after-a-capture-gap). Use the same two guarded guests, add no host adapter and open only the existing test port on the private receiver for the selected process and source. Compile with the same opt-in tags. Verify hashes of the app and reader in both guests. Keep SQLite work, VSS and all other transfers stopped. Do not use a previously staged or delivered recovery trial.

1. Run TestRebuildTransferLimits in each disposable guest. On the source prepare a new failed stream and a checked replacement as above. Stop before exporting any files. Preserve the failed stream unsealed and the replacement paused at zero. Use a distinct random ID for transport. Both transport directories and the destination reconstruction directory must be absent.
2. Measure the four regular files inside the source and retain only their lengths and SHA-256 digests on the supervisor. Set `SIMM_REBUILD_PIN` in both guests to the lowercase hexadecimal encoding of the [160-byte descriptor](../tests/volumelab/transfer_windows.go). The first 16 bytes are the abandoned trial ID. Append the length as an unsigned four-byte big-endian integer and the 32 digest bytes for each file in this order.

   | Input | Required size |
   | --- | --- |
   | reseed.seal | 33 to 4,096 bytes |
   | dirty.bin | 7,176 bytes |
   | pages.bin | A positive multiple of 4,096 bytes |
   | frozen.gz | Positive and within the combined bound |

   Require more than one 16 KiB record and at most 8 MiB including the descriptor. The staging seed contains only that descriptor and zeros. The old capture, the new volume and the file transfer use three distinct IDs. No filename, volume selector or destination path comes from the connection.
3. Set `SIMM_VOLUME_TRIAL` to the transport ID. Run TestRebuildTransferPin in both guests. Require 27 malformed descriptors or identities to fail and save the source's expected record count and chain. Use TestVolumeRebuildTransfer on both sides with `-lab-stage rebuild-input`, the transport ID as `-lab-epoch`, the existing private addresses, disposable recovery setting and a fresh pairing. Start the receiver first. Use the normal pinned connection and pipe the pairing code separately. Measure traffic and the four virtual storage counters.
4. Capture the inputs in groups of at most 64 records with 16 KiB of data per record, except for a shorter last record. Use a 9 MiB input journal, 64 KiB delivery queue and 9 MiB receiver history. Require refusal while paused, receiver-first Resume, one discarded verified receipt, a new connection, a reopened sender with no advance, exact retry and final Pause at generation three. Require the independent chain and complete staging image after reopen. Save the four files in a new sibling directory, with the descriptor last. Verify the complete set before [publishing the directory](#receiver-exit-during-recovery-file-publication). Close the temporary listener and remove the matching guest rule even on failure.
5. Before reconstructing anything, run TestRebuildTransferStaged with the transport ID and the same pin on both guests. Require unchanged closed queues and no replacement receipt. Reject a valid chain for reverse order even though it reconstructs the same bytes. Reject every individual header-byte edit, changes to each file, truncation and extension. Never treat confirmation of file transport as acceptance of a volume.
6. Use the **abandoned** ID for TestRebuiltNTFS in the receiver. Require every independent reconstruction and refusal check above. Return only the verified 36-byte receipt using PowerShell Direct. Run TestPausedReseedReceipt in the source. Do not advance either replacement. Inventory the transport journals separately from the files, old inputs, replacement journals and receipt.
7. After separate cold starts with the driver removed and peer off, run TestRebuildTransferReopen on each side using the transport ID and pin. Check the copied journals at final Pause. Verify the receipt against the new volume and refuse it for both other streams. Repeat TestPausedRebuiltTarget or TestPausedReseedReceipt with the abandoned ID as appropriate and recheck all hashes.

## Receiver exit during recovery file publication

Run the [publication test](../tests/volumelab/publication_windows_test.go) only on SIMM909-DST after a successful cold reopen, with SIMM909-SRC off. Keep the driver absent, Secure Boot on and the receiving data disk RAW. Require the original two attachments and no listener, writer or snapshot. Use the same pin, transport ID, guest temp root and hash-checked reader as for TestRebuildTransferReopen. Leave SIMM_REBUILD_PUBLISH_STOP unset in the supervisor. Do not rerun delivery or install another seed.

1. Inventory the original transfer journal, four reconstruction inputs, paused volume journal and proof. Run TestRebuildTransferPublish. The parent supplies each child with a fresh directory containing only a copy of the closed receiver journal. Each child must validate the exact paused history and check the independent lengths, hashes and record order before writing anything.
2. Write in a unique temporary sibling. Sync and close each file before starting the next. Write the descriptor last. Recheck all four entries and their contents before using [MoveFileExW](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-movefileexw) in the same parent directory with write-through and no replacement or copy flags.
3. Exit after each closed file in four separate processes. Require exits 81 through 84 and only the expected subset in the temporary sibling. Even after four files the final directory must be absent. Reopen the journal, publish a verified set from scratch and verify the abandoned subset again. A fifth process exits with code 85 after the rename. Its complete set must be usable and refuse replacement. No extra entry or new receipt may appear.
4. On three more private copies, change a descriptor byte, add an unexpected entry or occupy the final path just before publication. Refuse all three and preserve the competing file. Require the original chain and unchanged input hashes after the exercise.

This covers process termination at the recorded boundaries. It does not establish durability through physical power loss or authorize automatic recovery. Leave unknown directories alone. The supervisor discards only verified temporary disks at rollback.

## Final writer inventory

Before uninstalling the filter, supply the known original file IDs and expected outcomes to [TestNTFSRetainedFiles](../tests/volumelab/retained_windows_test.go) in SIMM909-SRC. Use `SIMM_RETAINED_FILES` with a comma-separated list of `id=outcome` entries. Use `original` for an untouched baseline, `burst` for saturated map fixtures, `short` for the final state of a short writer, `marked` for a completed mixed writer with only the first recovery marker and `rebuilt` for a complete two-marker recovery. Only the internally generated second file of a map reset can instead use `page=number` with its independently recorded test page. Keep IDs and page numbers local. Check all marked files with the same list after the driver-free cold boot. Matching local data cannot certify an abandoned capture.

## Limits of a locked NTFS restart

For TestNTFSMapInvalidation, TestNTFSMapOwnerExit and TestNTFSMapReset, submit the old restart command as well as a request for the change map. Even the exact sampled count must fail after the hint becomes invalid. Never accept a command from a prior epoch at a later sampled count.

For TestNTFSRearmRemount run the three short writer modes independently with fresh IDs. First force 273 synchronous writes into a single marked file page. Rebuild the entire volume while locked using the map, check every byte against a separate read and require a stable sample. Start a new strict epoch without releasing the lock in between. Close only the volume handle after unlocking. Keep the reader open while reopening the file through NTFS.

Require a real unsupported control on remount, exact local file data, no acknowledged record and refusal to read, seal, sample or restart that window. Require this loss at the first observation. Allow up to ten seconds only for outstanding completions to settle with that same loss. A trial without the expected refusal does not prove this scenario. Discard both previous windows. Take a new monitored baseline after the filesystem mounts, refuse the stale acknowledgment and run the separate writer. Require each intended state at a flush, whole-partition comparison and file readback. Do not publish any of these three windows.

## Disk attribute query during NTFS capture

The [documented disk attribute query](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-ioctl_disk_get_disk_attributes) has no input. The Windows SDK header `ntdddisk.h` defines the result as one `GET_DISK_ATTRIBUTES` structure. This lab observed a 16-byte response with version 16. The [filter](../tests/volumelab/driver/capture.c) accepts only this device control with minor function zero, no input and exactly 16 bytes of output space. It forwards the request without looking at the result. Keep internal controls, different sizes, input payloads, setters and unknown controls on the loss path. Never issue a disk attribute setter as a test.

Use only the bound NTFS scratch partition inside the disposable source. Keep all unrelated writers, snapshots and paired listeners stopped.

1. For the prior driver only, set `SIMM_VOLUME_OLD_QUERY=observe` and run [TestNTFSDiskAttributesBefore](../tests/volumelab/disk_attributes_windows_test.go). Require both a successful exact query and an unsupported-control loss. Clear the variable before using the updated build.
2. With the updated filter, run TestNTFSDiskAttributeShapes. Repeat eight exact queries in each of four capture modes and require an unchanged log. Check a 24-byte output in each mode and separate zero-length, short and nonempty input cases. Loss must not depend on whether the lower driver completed the request.
3. Run TestNTFSDiskAttributeMap on a fresh file. After 273 writes and ring saturation the same exact query must leave the map and sampled count unchanged under lock. The larger output buffer must invalidate the map and prevent a restart at that same count without masking the first loss.
4. Run TestNTFSDiskAttributeWriter with a new trial per short writer. Check the exact query in the live window and require ordinary flush ordering and full comparison. Repeat the existing map, remount and mixed reader checks without changing their failure criteria.

If an unarchived short writer completes but strict capture reports a concurrency conflict, stop both processes and preserve the original diagnostic. With that trial ID and writer mode, run TestNTFSShortWriterConflict. Require no driver acknowledgments, no input directory, all the final local bytes and rejection of reads, marking, sealing, acknowledgment and restart. Confirm the same first loss before abandoning the failed epoch. After a separate boot with the receiver off and the driver removed, run TestNTFSShortWriterReopen with the same inputs and compare the file hash before and after. Neither check can recover the lost ordering or credit the trial.

### Inspect an excluded live reseed

The ordinary writer check assumes an unmarked mixed file. A live reseed writes a page at offset 4,096 before starting the mixed writer. If a disk attribute query stops that trial after the acknowledged prefix and before the last recovery marker, run [TestNTFSMarkedReseedLoss](../tests/volumelab/marked_loss_windows_test.go) with the original ID. Use this only for the matching ownerless failure with every reserved slot already acknowledged.

Require the original four journal and seed files, a valid unsealed prefix and no publishable image. Measure the complete original seed, locate the single fixture in that image and replay the saved records to verify the initial marker. Reject both an ordinary file and one with the later recovery marker. Compare all 128 KiB to the expected final file. Only after these checks may the failed window be reset. Repeat TestNTFSMarkedReseedReopen after a separate boot against the same files with the filter removed and the receiver off. Check all five original file hashes before and after. Never resume, deliver or count this interrupted stream as a successful reseed.

A live recovery trial can miss its intended fault when intake keeps up with the mixed writer. Record the failed test, writer completion and acknowledged count. Only when more than one ring was acknowledged and the reader exited without sealing, use TestNTFSMarkedOwnerExit. Require owner loss with the original file, seed, marker and all acknowledged records intact. Recheck this exclusion with TestNTFSMarkedReseedReopen after shutdown, just like the control failure. A non-triggering run proves neither successful recovery nor a complete captured image.

## Concurrent ordinary flushes

The default Arm command treats any overlap involving a flush as a loss. The separate LabArmParallelFlushes action permits a new ordinary flush to overlap another ordinary flush only. Both must have minor function zero and zero stack flags, without paging I/O. In this experiment they have no write payload and no intervening observed write. See [IRP_MJ_FLUSH_BUFFERS](https://learn.microsoft.com/en-us/windows-hardware/drivers/kernel/irp-mj-flush-buffers) and the installed WDK flush minor function definitions in ntddk.h.

The filter checks every unfinished slot, reserves and completes each request independently and keeps admission order. It forwards each local flush without serializing them. A failed completion, a conflicting write or an ineligible flush still stops capture. The sealed reply's Detail field counts incoming ordinary flushes admitted behind at least one unfinished ordinary flush. It counts each new request once. Loss retains its original diagnostic instead. Reset clears the option and the count.

1. Use TestNTFSStrictFlushes and TestNTFSParallelFlushes on separate fresh file fixtures. Both release eight file handles together in each of twelve waves and require all 96 Sync calls to succeed. The strict case requires an actual flush conflict with no consumption or seal. The other must report a nonzero overlap count and keep every volume flush record. Verify idempotent receipts, the locked partition, the unchanged file and a cleared counter. File calls and storage flush counts need not be identical.
2. Use TestNTFSParallelImage with a new ID per mode and the same independent writer. The three short workloads append the concurrent flush exercise before the final lock. The mixed writer is unchanged. The seal carries the arm choice and overlap count. Only a verified image may be staged. A lost live test still fails. Use TestNTFSLossStatus to check the failed input and local file.
3. Repeat [offline reconstruction](#full-partition-replay) and [paired delivery](#paired-ntfs-delivery) on complete images. Both readers must bound the reported overlaps by neighboring flush records. Reject a nonzero count in strict mode and a count as large as the total number of records. Preserve the original flush sequence and test a lost receipt using the actual receiver journal.
4. In a separate TestNTFSParallelReseed trial, require live admission followed by a real write conflict. Keep the original owner and run the [replacement checks](#replacement-after-a-capture-gap) without changing the failed journal. A clean window cannot count as a recovery trial.

After independent guest restarts, rerun TestReceivedNTFS on the destination and TestDeliveredNTFS on the source with the original ID. The source check opens a copy of the three completed delivery files and compares against the original seal. Require equal confirmed and captured cursors, no deferred or pending work, no queue backlog and Pause at generation 3. Keep the other guest off. Never retransmit or rebuild the target for this check.

These checks cover the synthetic volume's observed byte history. They cannot establish storage controller persistence or the wall-clock order of completion of overlapping operations.

## Candidate recovery points

The separate LabArmPoints experiment records a flush that races a write as uncertain. This applies on either arrival order. It marks the unfinished flush once, before that record can be read. The filter still checks every unfinished range. Two conflicting writes, an incomplete request, a failed completion, an unknown control or lost input still stop capture. The original strict and parallel-flush modes retain their rules.

LabMarkPoint requires the current owner, instance and epoch, no pending I/O and a nonzero tail already read and acknowledged through an uncontested flush. Seal must see that same tail again. No operation waits for local writes in order to grant a point. The filter never supplies an application consistency guarantee.

Locking can submit NTFS metadata after the writer's last flush. Inside the disposable source only, recheck the exact volume identity and extent, take the exclusive lock and request [FlushFileBuffers](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-flushfilebuffers) on the locked volume. This API needs write access. No caller writes directly to the NTFS partition. Retain a read-only duplicate of the locked file object and close the original before any extended reads. Require a new observed flush and a clean tail.

1. Before formatting X run TestRawPointGate, TestRawPointConcurrency, TestRawPointRaces and TestRawPointReverse with the other RAW checks and targeted verification. The locked RAW handle on this guest submits a flush with stack flag 0x02, minor function zero and no paging flag. Only LabArmRawPoints accepts exactly that combination. TestRawPointGate requires rejection of this request in the NTFS experiment. Neither mode rewrites a request. Check stale epochs, gaps, premature marks, data after a mark and replayed receipts.
2. Require a real collision in each direction. Count only flushes whose records carry the uncertain bit. A disputed flush cannot become a point, even if it is the last record. Verify the next clean flush, the local disk bytes and the exact count in the sealed response. Keep disjoint writes and the deliberate overlapping-write tests separate.
3. After RAW testing, use the NTFS setup with the separate writer, a new trial ID and `SIMM_NTFS_MODE=mixed`. Run TestNTFSPointImage. Ordinary point mode requires zero stack flags, zero minor code and no paging flag on flushes. The test keeps the source paused. It encodes uncertainty in the high bit of the eight-byte sequence beyond the partition, in a distinct stream. This changes the record chain. Never pass a point to an older receiver.
4. Require a complete journal, a stable acknowledged point under the final volume lock, an exact comparison of every partition byte, the reopened writer file and the expected digest chain. Check the count of uncertain flushes independently. A retained value at a clean flush is an observation only. A missing intermediate file value cannot be inferred from the final image.
5. After a failed attempt, keep its log, inspect the input and require absence of a usable seal. For a lost owner use TestAbandonPoint with the original ID and guest settings. It checks that reading, consuming, marking, sealing and rearming fail before resetting the lost epoch. Use TestNTFSAbortedBaseline for failure before input creation. Never continue that stream.

For an offline cross-check, stage only `capture.head`, `capture.crq`, `frozen.gz` and `point.seal` from the closed, paused source under `C:\SIMM909Driver\simm909-<epoch>-ntfs-offline` on the driver-free destination. Use PowerShell Direct and verify each hash. Run TestStoredPoint there with the destination role and matching trial ID. It checks the journal independently, challenges the seal and the final flush, and reconstructs a temporary file. Report observed ordered states, all disputed flushes and the reopened partition digest. No test mounts the replica.

## Live private delivery

Build both Windows test executables as above and verify the hashes in the guests. Use a fresh epoch and the paired guest settings, pinned destination, one-time input over stdin, fixed private port and temporary per-executable firewall rule. Set TEMP and TMP to `C:\SIMM909Driver`. On SIMM909-SRC only, stage the capture test as `volumeNNN.test.exe` in that directory. Set `SIMM_VOLUME_READER` to its base name and `SIMM_VOLUME_READER_HASH` to its verified hash. Supply the scratch GUID, separate writer settings and mixed workload as above. The paired harness resides under `C:\SIMM909`.

1. Start TestContinuousReplicationLiveVolume on the destination and obtain its pin. Start the same test on the source. Use stage `live-point`, `live-gap` or `live-retry` on both sides. The source starts TestLivePointCapture in a separate process. This process owns the driver handle and both source queues. It sends bounded messages over inherited pipes. The parent owns the pinned TLS channel. The one-time code never enters the child. No paths or device commands cross the channel.

Run TestPointPipe on the disposable destination to check the bounded local message format. Reject short writes, unterminated messages, oversized input and output and alternate or duplicate fields.
2. Use the same four matching samples before arming as for ordinary file capture. Allow at most six follow-up samples after the first. Always discard these samples. Retain both monitored reads and reject the whole stream on any observed write during the baseline. Verify a rejected start with TestNTFSAbortedBaseline before trying a new epoch.
3. Wait for the source's `point.seed` under `simm909-<epoch>-ntfs`. Stage only `frozen.gz` and then `point.seed` under `simm909-<epoch>-ntfs-seed` on the destination, through PowerShell Direct. Verify hashes before exposing each file under its final name. No final cursor, file, writer output, history or source queue travels with the seed. Return `paired.ready` from the destination's `-target` directory to the sender's `-source` directory only after verified seed installation. Its bytes must match `point.seed`.
4. Require a paused source, target-first resume and a verified seed receipt. The independent writer proceeds without waiting for delivery. Require an acknowledged fragment within the fixture's allocation before it exits. The live receiver is provisional. No progress counter or digest is approval to mount or promote it.
5. For `live-point`, compare the locked image before sending the last observed flush. Withhold the final proof, close and reopen the source queues and require exactly one record still unconfirmed. Repeat over a fresh connection, compare the two receipts byte for byte, then pause and reopen both sides at generation 3. Only after those checks may the source publish `point.seal`. For `live-retry`, also abort the connection immediately after the target commits record six. Wait two seconds, then require new admissions during the interrupted request and the exact original proof on retry.
6. For `live-gap`, close the reader once the receiver has confirmed a file change while the writer is still running. Require a lost epoch, the correct final local file, a paused target at the confirmed prefix, and no seal. Keep `interrupted.bin` only as negative evidence. Do not resume or extend this stream.
7. After the paired processes exit, copy only the resulting marker into the destination seed directory. Remove the isolated firewall rule and verify that the listener is gone. Independently run TestReceivedPoint on the destination and TestDeliveredPoint on the source for complete trials. Use TestReceivedPointGap on the destination for a lost reader. Require the original hashes, the receiver's own journal and the correct Pause generation. Repeat with no live peer after restarting each guest. Retain every failed trial separately.

## SQLite transaction boundaries

Use a fresh trial and the same isolated volume checks. Keep the Windows Volume Shadow Copy Service (VSS) files, snapshot metadata, disposable test binaries and writer log inside the guest overlays. Before using [Diskshadow](https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/diskshadow), require no existing shadows or storage association, an unused R drive, a healthy source, 10 GiB free on the disposable OS disk and stable VSS writers. Limit the scratch X volume's [shadow storage](https://learn.microsoft.com/en-us/previous-versions/windows/it-pro/windows-server-2012-r2-and-2012/cc788051(v=ws.11)) to 1 GiB on the disposable C volume. Never change the system defaults or an existing association. Check the binding by both volume identifiers.

1. Run TestVolumeLedgerWriter in a separate tagged app test process inside SIMM909-SRC with the source settings and `SIMM_LEDGER_STEP=seed`. It creates a new 12 KiB SQLite database in `X:\SIMM909-<epoch>`. It commits 16 transfers and records the last database digest outside X under `C:\SIMM909Driver\simm909-<epoch>-ledger`. It then holds an immediate transaction and requires a competing writer to receive SQLITE_BUSY.
2. For each reservation, wait for `seed.ready` or `final.ready` in that evidence directory. Compare its 32 bytes to the database SHA-256. Make a writer-enabled persistent shadow of X in a backup session. Save the metadata cabinet outside X, expose only that new shadow at R and check the shadow's origin, ID, writer status, exposure and the database digest. Require every VSS writer to be stable without errors before and after. The cooperating SQLite process separately holds its reservation. The Windows writer count does not include an assumed SQLite writer.
3. Copy the frozen files from the guest shadow to its evidence directory as `seed.db` or `final.db`. For the final snapshot also copy the matching cold rollback journal as `final.db-journal`. Require the exact source and shadow journal hashes, no WAL or shared-memory file and an invalidated journal header. Remove only the shadow with the recorded ID, verify the R mapping is gone and return the verified digest as the corresponding `.done` file. A missing file, failed competing writer check, invalid header or failed snapshot blocks the trial.
4. For the live test use stage `live-ledger` with `SIMM_NTFS_MODE=ledger`, the capture reader and the verified app test base name and digest in `SIMM_LEDGER_WRITER` and `SIMM_LEDGER_HASH`. The source checks that the interval from the starting shadow to the armed image preserves the exact database at transaction 16. Its update process uses [SQLite PERSIST mode](https://www.sqlite.org/pragma.html#pragma_journal_mode) with full synchronization. It records each committed hash and its sequence outside X before moving on. Capture has no say in the writer's pacing.
5. After 64, close the writer, verify both file allocations and require the entire locked volume to match the replay. Stop observation before the separate final application reservation. Require the final shadow to reproduce the locked database and its complete journal at 64. After thaw, require a successful transfer 65 on the live source alone. The two snapshot checks bracket the monitored interval. Neither VSS operation runs inside that interval.

Validate the persistent journal's physical extent, size, full digest and zeroed 28-byte header separately. TestLedgerEvidence on the destination challenges the two file ranges, the transaction chain, all header bytes and the post-thaw entry. Do not infer that an earlier transfer was present at an uncontested flush solely from its row in the recovered database.
6. Only after delivery is paused and confirmed, stage the compact `writer.log` and `point.seal` in the destination seed directory. Never supply a completed database or journal to the receiver. Run TestReceivedPoint and TestDeliveredPoint. Use TestVolumeLedgerReceipt with `SIMM_LEDGER_STEP=check` on the driver-free guest to open its reconstructed database read-only. Verify SQLite integrity, the transaction count, amounts, balances, epoch and exclusion of transaction 65. Repeat after independent restarts. Do not use a stream with unsupported storage controls, missing witnesses or a contradictory journal.

If a live ledger capture stops before the last receipt, retain the failed source and partial destination. Verify that no seal exists. For a partial, unpaused ledger receiver with confirmed records, run TestUnsealedLedger on the destination. It checks the header directly, requires no extracted files and refuses the incomplete chain. A new trial must get a fresh seed and epoch.

## Deleted extents in the SQLite trial

Keep ordinary modes strict. The [storage management control](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/ni-ntddstor-ioctl_storage_manage_data_set_attributes) carries multiple actions. TestNTFSDeleteProbe deletes only four new, synced and byte-checked fixtures on the isolated NTFS partition. Require a lost window, no data, no change map and no seal. LabDsmSummary reports only counts, flags, an action and the validated shape for the first failure. Check the owner, session, buffer size and reset behavior. Do not issue a raw storage control to reproduce the event.

1. Run TestNTFSTrimPoint with a fresh trial. Record the four files' actual extents before deleting them. LabArmTrimPoints starts strict. After both monitored baseline reads match, LabBeginTrim requires an idle window with no previous writes, acknowledgments or TRIM. Only this mode may remember validated, successful file system TRIM requests. Require kernel mode, the documented system buffer, the [WDK validation](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/nf-ntddstor-devicedsmvalidateinput), action 1, flags 0x80000000, no output or parameters and 1–16 complete, aligned ranges within the selected volume. Limit the entire trial to 512 submitted 4 KiB pages, counting repeats. Unknown, malformed, oversized or unsuccessful requests invalidate capture. Never change the local request.
2. Require the exact 80 pages for this fixture. LabReadTrim is available only to the original owner after all records have been acknowledged and a clean flush has been submitted after the last TRIM completed. Mark and seal while holding the volume lock. The ordinary dirty map cannot be reused. Read every selected page from the locked volume, even when its prior contents might already match. Independently compare all 224 MiB. Reject any discrepancy.
3. For `live-delete`, repeat the two SQLite snapshots with a fresh database and FULL synchronization. Require the absence of the rollback journal on both the held and shadow copies. The separate `ntfs-delete` stream must end with the clean driver flush, followed by the bytes of each distinct reread page in ascending order and one logical end marker. The marker never counts as an observed flush. Bind the exact map, submission count, driver tail and last completion to the point evidence. No selected page may overlap the live database.
4. On the destination run TestReceivedPoint, TestVolumeLedgerReceipt and TestLedgerEvidence. Check all image bytes, reconstruct the same page map from the committed suffix, validate the database independently, and reject gaps, reordering, duplicate or misaddressed pages, a contested last flush, a changed map or an unexpected journal. Run TestDeliveredPoint on the source. Keep both peers paused. The special reread mode has no general deletion or application recovery guarantee.

## Grouped delivery

The isolated package also offers DrainGroups and ApplyGroup. They retain the original frame sequence, per-record checksums and cumulative proofs. Use a single delivery owner and a single protocol per epoch. The default sender and receiver still exchange single records. The application has no route to the experiment.

1. Run the ordinary delivery group tests on temporary journal files. A group must fit an empty delivery ring, 64 records and one maximum encoded frame. Verify the retained input through the current head, persist its digest, write and check the selected prefix, commit the new delivery queue and only then release the input. Keep a whole outstanding group until its exact proof is checked. Do not hold a journal lock over network I/O. A change in Pause generation requires a fresh request, even if Resume has already arrived.
2. Verify every record, stream identity and position before the receiver persists the intent for the entire group. Check each data flush and the final checkpoint before responding. A full duplicate must match every committed frame. Reject overlaps, missing records, capacity overrun, pending substitution and conflicting histories. Test process exit after each source, input and destination journal flush, then reopen and add more input before retrying.
3. Repeat the paired transaction procedures using `live-group` for PERSIST and `live-groupdelete` for DELETE. These tests use the same 64 KiB delivery ring, a maximum of 64 records per request and a bounded 192 KiB JSON message on the private pipes and paired test endpoint. Only the explicit grouped test handler accepts these messages. Compare destination receipts before writer exit, backlog at lock, time to check the final transaction, and the writer's own duration. Do not combine separate trials into a throughput guarantee.
4. In `live-groupretry`, terminate the HTTP exchange after the first multi-record commit. Admit more changes during a two-second interruption and retry the same group on a fresh connection. Withhold the last group response again at the source, close and reopen the sender, and require the exact original group and proof. Verify every received record independently with the same workload checks as the single-record trial. The grouped path never changes the driver protocol.

## Recovery after writer termination

Only use `live-crash` with a new disposable source fixture and the dedicated `ntfs-crash` stream. Use the DELETE-mode and grouped procedures above. This is an abrupt application exit. Power and the filesystem cache remain available.

1. Run the independent SQLite writer through transfer 48. Flush the application log on the separate OS disk. Start an immediate transaction, debit the first account by 4,096, insert an invalid transfer 49 and call [sqlite3_db_cacheflush](https://www.sqlite.org/c3ref/db_cacheflush.html) before crediting the second account. Exit that child with status 78 without COMMIT, rollback or close. Reject a skipped check, timeout or any other exit.
2. Before another connection opens, require a different 12 KiB database and a [hot rollback journal](https://www.sqlite.org/lockingv3.html#hot_journals) in fully allocated, disjoint sets of NTFS clusters. Flush both ordinary files, account for the driver prefix and recheck their bytes and offsets. Retain the exact record position, chain, extents and hashes as diagnostic evidence. Do not use this position as an accepted point.
3. Restart only the test application. Its first read must recover exactly the committed file at 48, with both balances intact and no sidecars. Continue with the real transfers 49–64 on the same stream. Require further capture and acknowledgments including database bytes. Check the held snapshot at 64, exclusion of 65 and both paused journals as usual.
4. Send no dirty database or journal files through the supervisor. In TestReceivedPoint, reconstruct them from the receiver's seed and records through the interrupted prefix before replaying the rest of the partition. Require the bound digests and verify the complete final image. Keep both originals unchanged. In TestVolumeLedgerReceipt use a private ordinary-file copy. The dirty database alone must fail the 48 and 49 checks. Add its exact rollback journal, reopen with SQLite and require the original digest at 48, integrity, both balances and every amount. Independently check the final database at 64.
5. In TestLedgerEvidence reject missing or overlapping extents, changed position or chain, stream substitution, changed database or journal bytes, or a truncated journal. Recheck the original evidence after a separate receiver boot. Any gap still requires a new stream and independent seed.

## Receiver rollback before source restart

Use a fresh `live-hold` trial and the `ntfs-hold` stream. Follow the interrupted-writer steps, with this additional check between termination and source rollback.

1. Drain through the interruption, request Pause generation 3 on both sides and check the exact frozen sender. Keep the driver owner and capture window open. A paused drain must make no network call. Do not allow the writer to restart, the commit history to advance or a final seal to appear.
2. Transfer only `prefix.meta` through the supervisor. It names the seed, prefix chain, record number, database and journal extents and hashes. Do not provide the commit history, application files or any later frames. In the driver-free guest run TestInterruptedPrefix against the separately opened, paused target journal. Require the exact generation and prefix, recheck the seed and every frame, then extract the changed files. Reject a malformed prefix or a prefix presented as a terminal seal.
3. In a separate receiver process run TestVolumePrefixRollback with the disposable guest environment and ledger step `prefix`. SQLite must reject the balances in the dirty database alone. It must recover the exact hash and balances at 48 from a private copy with its journal. Keep the extracted originals. Return only the 32-byte `prefix.ok` confirmation after both processes pass and the supervisor has rechecked that the source is still interrupted. The supervisor compares hashes at both ends and stages each file under a new name before publishing it.
4. Require an unchanged paused cursor, live driver identity and matching confirmation. Resume at generation 4. Reopen the source application and continue the interrupted-writer procedure on the same epoch. Require new database fragments to reach the receiver after Resume and repeat the terminal proof before final Pause generation 5. Reopen both queues. Reject generation 3 at the final position. Recheck the preserved early files against the later independent replay and writer log. Only the locked, separately verified final image is a candidate. Other live trials retain final generation 3.

The live target owns an exclusive journal handle. Close it only after durable Pause generation 3. Hash the closed journal before returning the Pause response. During inspection the test endpoint rejects data, confirmation and other control requests. Permit only the exact Resume from generation 3 to 4. Require the matching confirmation, identical whole-journal hash and the same persisted progress after exclusive reopen. No directory or target selection comes from the request. If inspection stops before confirmation, leave the prefix provisional. Use TestUnconfirmedPrefix only on a failed held trial to verify the paused journal, missing confirmation and absence of a seal or final database. Never use an abandoned stream for the next run.

## Basic volume query during capture

The 10.0.26100.0 SDK header `shared/ntddvol.h` defines IOCTL_VOLUME_IS_DYNAMIC (0x560048) with no input and a single BOOLEAN output. The filter forwards the request unchanged. Only the documented shape on the ordinary device-control path is exempt from capture loss. Internal requests, widened buffers, other unknown controls and storage operations retain their existing rules.

On the guarded basic scratch partition, run TestNTFSVolumeTypeSize. Windows returns a one-byte false result even for a four-byte output buffer. Require capture loss with the exact control number, refusal of seal, reads and change-map access, and explicit abandonment. A successful lower-stack result alone cannot qualify the control.

In separate fresh mixed trials, run TestNTFSVolumeTypePoint with the documented one-byte request while the point window is armed. Require the correct false value, the same active epoch, independent cached, mapped and overlapping writes, a complete locked comparison and a new point. Transfer the closed synthetic evidence for TestStoredPoint on the driver-free guest. Ordinary requests should never depend on a particular disk inventory tool or on the state of other volumes.

## Fragmented SQLite files

The original mixed binary fixture still requires one contiguous run. For the SQLite database and its rollback journal, use [NTFS retrieval pointers](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ns-winioctl-retrieval_pointers_buffer) only on the identified scratch partition with 4 KiB clusters and zero retrieval base. File order follows virtual cluster numbers. Never sort by physical location. Verify exact coverage starting at virtual cluster zero, a strictly increasing end for each run, no reused or unallocated clusters, no overlap between application files and no address outside the partition. The limit is 32 pages per file. Reject a moved database at remount, interruption or final verification.

For a fragmented file, the descriptor retains the first byte offset and adds `Continuation`, the subsequent physical cluster numbers in file order as two-byte big-endian values in lower-case hex. Omit it for a contiguous file so prior descriptors remain byte-for-byte identical. An empty or inconsistent mapping, an alternate encoding of a contiguous layout or a continuation on the mixed binary fixture must fail.

1. Run TestLedgerExtentMap on the driver-free guest. Include decreasing physical addresses, a partial final page, incorrect coverage or bounds, duplicate clusters, sparse or short data, overlap on a later page and invalid persisted maps.
2. For an earlier unused split seed only, run TestNTFSSplitSeed in the source guest. Require the sole transfer-16 witness, absence of any started input journal, an independent locked read, exact logical order and the same file and layout after reopening. Never arm or reuse that trial.
3. Start new paired trials with fresh seeds. Count delivery of writes that intersect any mapped database range. Keep all live database pages out of TRIM rereads. For each clean flush, the early paused copy, the final locked comparison and the independently reopened receiver image, assemble in logical order and compare against the separately recorded bytes or digest. Validate all journal pages including the partial final page. A mapping is metadata and cannot substitute for the captured bytes or a trusted application check.

For a required split, set `SIMM_LEDGER_LAYOUT=split` on the source at both seed creation and capture. The guarded writer creates a clean transfer-16 template on its disposable OS disk. In the fresh trial directory it interleaves three 4 KiB writes to a new `live.db` with two 32 KiB writes to a separate new `allocation.bin` before freezing the seed. NTFS chooses the layout. No raw writes or placement requests are used. Keep the allocation file unchanged throughout capture. The actual retrieval map must be split before arming. A contiguous result in this mode ends that attempt.

## Delivery during the final snapshot

1. On the driver-free guest run TestFrozenTargetReceipt in the ordinary engine package and TestLedgerSnapshotWindow in the tagged lab. Check the paused receipt again under the reopened target journal lock before Resume 4. It must match the original stream, cursor and digest at generation 3. A matching cursor alone is insufficient.
2. For a separate live-hold experiment set `SIMM_LEDGER_PIPELINE=1` only for source capture. The usual held-writer test omits it. Complete the transfer-48 recovery, Resume, 49–64, locked whole-volume comparison and any required TRIM rereads first. Reset and close the driver window as usual. Keep the real writer reservation through the second shadow copy.
3. While the writer is still running and final.ready matches the locked application digest, drain complete groups ending strictly below the final record. Stop at final.done, writer exit or the group containing that record. Count a receipt during the reservation only if its local commit finished before a subsequent check of the open reservation. Require nonzero confirmed progress, a retained group, no terminal receipt, no seal and the unchanged input head.
4. After the writer exits, verify the shadow bytes, commit history through 64 and separate post-thaw transfer 65. Only then release the remainder, withhold the last proof and recover the identical proof as in the serial trial. Compare the delivery backlog at volume lock, records confirmed during the reservation, reservation duration, age of transaction 64 at confirmation and the independent receiver result. A provisional receipt cannot authorize application recovery.

## Exiting with a retained delivery group

Before starting either peer, stage the matching tagged capture test executable and paired app test on **both** disposable guests. Verify all four hashes against this build. The receiver needs the capture reader before the first recovery handoff, even though no driver runs there. Use the live-hold procedure with provisional delivery. Set `SIMM_LEDGER_REOPEN=exit` on the source capture process and the driver-free guest's TestInterruptedPrefix process. Only their private children set `SIMM_LEDGER_CHILD`. Do not run TestLedgerOwnerExit directly.

1. After the original target closes at Pause 3, the helper opens the original target journal exclusively. Reject a one-bit change to the chain even at the correct cursor. Verify the exact paused receipt. Write its digest to the parent pipe and exit with code 79 without running cleanup. Require that exact exit status and digest, reopen, check the dirty files, run SQLite recovery on a copy and only then confirm the interrupted transaction.
2. After locked capture has ended and provisional delivery has stopped, verify the retained group using a digest of the complete input head, queue progress and every record in order. Close the ordinary sender. A separate helper reopens the same queue, enters the send callback and exits with status 79 and the matching digest before any transport. Reopen again. Require identical progress, head and group, no receipt advancement and no seal. The driver is already disarmed.
3. On private copies, remove or alter the final log, snapshot, current or post-thaw database and prior history. An invalid decision must leave an empty log digest and the identical group queued. Also reject a mismatched seed, chain, interruption record, TRIM proof or missing or malformed log before final delivery. Only the actual independently verified evidence may release the remaining records. Require the same final proof retry, Pause and independent full replay as in the uninterrupted case.

These are abrupt exits of journal owners in guest processes. The original network coordinators, Windows and its storage cache stay up. Neither helper loads a module or writes to the scratch partition.

## Read-only storage information query

Use only the designated synthetic volume handle on SIMM909-SRC. The [Windows storage information control](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/ni-ntddstor-ioctl_storage_firmware_get_info) uses buffered input and returns slot information. The test sends only that query. It does not select a physical disk or request any firmware change. No firmware contents are recorded.

1. Before replacing build 023, set `SIMM_STORAGE_BASELINE=023` on the source test process only and run TestNTFSStorageInfoBounds. Query with capture off and again after arming. Require identical successful replies with a header and one slot. The previous module must lose the window with detail 0x2d1c00 on all four input/output byte counts of 20/56, 16/60, 16/56 and 16/88. Reject reading, marking, sealing and acknowledgment before resetting each lost window.
2. Remove the old filter and its guest trust according to the rollback procedure. Install the new build only on the same disposable scratch device under Driver Verifier. Omit the baseline setting. Require the 20/56 and 16/60 requests to continue to invalidate capture even if the lower stack answers them. Only a fixed 16-byte device inquiry with matching version and size, zero flags and reserved field, and room for a header and a whole number of slots representable by the slot count is eligible. Internal controls are still ineligible.
3. With fresh epochs and `SIMM_NTFS_MODE=mixed` run TestNTFSStorageInfoPoint. Require the same one-slot reply on the 16/56 and 16/88 requests before and after arming, no change of epoch and a complete locked comparison. Export only that trial's four offline files, run TestStoredPoint on the driver-free guest, and retain the record count, disputed flushes and exact intermediate file checks. Repeat on an independent stream. Recheck the paired application and Pause under the new module.

A control number in a loss report cannot identify the caller, request shape, timing or cause of an earlier supervisor failure.

## Independent NTFS and SQLite recovery

Run only in SIMM909-DST with its original test target journal, paused receipt, frozen data and independent final evidence. Require the driver to be absent, the guest system and RAW scratch attachments to be the only disks, no live transfer and at least 4 GiB free on the disposable OS child. Check both guest executable hashes and use the same guest settings as TestVolumeLedgerReceipt. No new source data is needed.

1. For a previously verified ledger set `SIMM_LEDGER_MOUNT=readonly`, `SIMM_LEDGER_INSPECTOR` to the paired application test executable's basename on that guest and `SIMM_LEDGER_HASH` to its SHA256. Clear `SIMM_LEDGER_STEP`. Invoke TestReceivedPoint on the driver-free receiver. Ordinary replay omits these options. Confirm that the existing seed, log, receipt, reconstructed file and complete 224 MiB image all pass the normal checks first.
2. Create a [new fixed virtual disk file](https://learn.microsoft.com/en-us/windows/win32/api/virtdisk/nf-virtdisk-createvirtualdisk) only in the private test folder. Keep it detached while writing its inert partition table and the verified bytes at 24 MiB. Use a fresh disk signature. The original source disk, partition table and any boot code outside that partition are excluded. Compare the embedded partition hash with the locked image. Record the hash of the entire file.
3. [Attach only that file](https://learn.microsoft.com/en-us/windows/win32/api/virtdisk/ne-virtdisk-attach_virtual_disk_flag) read-only, without a drive letter or permanent lifetime. Cross-check the returned disk number, file path, guest identity, read-only state, size, partition, NTFS type and label. Require Windows to open the original trial directory, live.db and any expected journal by name on the returned volume GUID. The paired process uses Windows SQLite in read-only mode. Require integrity, the correct epoch and balances through 64 and absence of 65. A missing or unexpected journal is a failure.
4. Copy only those named application files into a new temporary folder on the disposable receiver OS disk. Execute the deterministic transfer 65 with the same journal policy, reject an attempted duplicate and roll it back. Close and reopen the private database. Require its SHA256 to match the separately logged source commit at 65. Recheck the read-only original at 64. Never continue the mounted image itself.
5. Detach the VHD and close its handle even on failure. Require the partition hash and the complete temporary VHD hash to be unchanged. Confirm the original two guest disks remain, with the second still RAW. Retain the original journals and replay checks after an independent guest restart with the source off. This test has no restore, boot or promotion authority.

## Accounting for intermediate file states

For the mixed writer only, run TestPointObservation on SIMM909-DST. Check repeats, a disputed marker followed by a clean one, partition writes crossing either or both file boundaries, adjacent writes, a changed partition image and a regression. The four categories must account for every expected step exactly once.

Repeat TestStoredPoint for the offline mixed streams and TestReceivedPoint for the paired mixed streams. Reconstruct the 128 KiB file in memory from the frozen bytes and the data portion of every intersecting record. Compare it byte for byte with the separately patched partition file at each clean flush. Preserve the original ordered-state count, terminal checks and whole-image hash.

A step outside that count can match at a disputed marker, appear only after a data fragment, or remain absent from the reconstructed stream. Report the one-based step and its first matching record in the strongest observed category. A disputed marker followed by a clean observation of the same step counts only once, in the clean total. Record order is not proof of completion order. None of the additional observations can establish a recovery point or prove the cause of a missing flush.

## Separate cold starts

Retain an external inventory of trial IDs and expected outcomes before shutdown. No reuse of a stopped trial is permitted. Keep guest credentials, keys, logs, internal IDs and disk paths out of the repository.

1. Finish the live runs. Require no active writer, inspector, shadow, exposed drive or listener. Record each guest's boot time. Inventory each regular evidence file by guest, stream, path, size and SHA256. Include the input journals, independent head, sender and target journals, frozen seeds, seals, application data, sidecars, private commit logs and interruption evidence. Record the absence of the final marker for each refused case. Verify the exact guest tools before running them.
2. Follow [rollback](#rollback) through guest driver removal. Check the source stacks, temporary trust and any remaining snapshot storage association. Disable guest test signing. Shut both guests down cleanly. Do not remove the temporary OS or data disks until all checks finish.
3. Start SIMM909-DST with SIMM909-SRC off. Check its fresh boot time, absence of the driver and any active transfer, both disk identities, the RAW scratch disk, Secure Boot, verifier status and unchanged evidence hashes. Run the destination column below using only the retained guest files. Repeat the hashes and shut the guest down.
4. Start SIMM909-SRC with SIMM909-DST off. Require a fresh boot, test signing and targeted verifier off, no remaining driver, the same scratch identity and unchanged evidence. Run the source column on temporary copies of the queues. Recheck the hashes. Compare the two independent reports before [restoring the original guest disks](#rollback).

| Expected stream | SIMM909-DST | SIMM909-SRC |
| --- | --- | --- |
| Mixed offline capture | TestStoredPoint | TestStoredSourcePoint |
| Mixed paired delivery | TestReceivedPoint | TestDeliveredPoint |
| Paired SQLite delivery | TestLedgerEvidence, TestReceivedPoint with [read-only inspection](#independent-ntfs-and-sqlite-recovery), then TestVolumeLedgerReceipt in ordinary check mode | TestDeliveredPoint |
| Lost reader | TestReceivedPointGap | TestUnsealedSourcePoint |
| Incomplete ledger without a final seal | TestUnsealedLedger | TestUnsealedSourcePoint |
| Held writer without early confirmation | TestUnconfirmedPrefix | TestUnsealedSourcePoint |

Match every paired final cursor and record-chain digest. For each database compare the recovered file with the source's shadow at transfer 64 and the continued private copy with the independently retained database after transfer 65. Compare persistent rollback journals exactly. Require no missing or skipped case.

For offline streams require a valid sealed input, zero delivery, the original generation-one Pause and refusal of a changed head. An offline descriptor cannot satisfy a final receipt check. For unsealed streams distinguish a missing input commitment, the retained reader-loss backlog, a provisional queue and a held application prefix. An invalidated input head must require reconciliation. A held receipt may pass at generation three, but it must fail the final generation-five check. Never contact the receiver, resume a sender or create missing evidence during this inspection.

For any provisional ledger, compare the reports for the same epoch and seed. TestUnsealedLedger remeasures the receiver seed and verifies its entire committed frame chain. TestUnsealedSourcePoint checks the checksum, phase and committed range of each ring, their common boundary and any deferred position against the remaining input. A zero input head in this stopped fixture must coincide with the stored reconciliation state. Require the target cursor to be within the sender's retained range, beginning at its last acknowledged position. Require the target digest at that cursor to equal the corresponding logged sender digest. Log both counters separately. A receiver can have stored a record before the source persists its reply. The observation cannot acknowledge that record, repair a broken capture or establish a recovery point.

Verify the offline sender in seeding phase with zero applied and queued records. Its deferred cursor and digest must match the entire sealed input. The seed has no peer confirmation. A drain must report Pause and final delivery validation must report the wrong phase.

## Independent checks at every application transfer

This optional check exercises the complete transaction history of the bounded SQLite fixture on the disposable driver-free receiver. The ordinary image and recovery checks remain mandatory. Use a stopped source, an idle receiver with the two expected disks, no listener or active writers, unchanged evidence and independently verified guest tool hashes.

1. Use the same receiver environment, test application basename and SHA256 as [read-only inspection](#independent-ntfs-and-sqlite-recovery). Set `SIMM_LEDGER_HISTORY=verify` and clear `SIMM_LEDGER_STEP`. Run TestLedgerEvidence and TestReceivedPoint. If read-only inspection is also requested, require it to detach the disk before the history check.
2. Keep the seed at 16 and the first complete database matching each successive writer digest through 64 at an uncontested driver flush. Ignore repeated observations. Refuse to bridge any missing step, count a contested flush, substitute a page from a locked reread after the driver tail or include transfer 65. Finish the original partition, journal, interruption and extracted-file comparisons first.
3. Pass exactly 49 database images of 12,288 bytes each to a second, local TestVolumeLedgerReceipt process over a private pipe. It reads its own sealed writer log on the receiver. Reject a short or long transcript, a missing post-thaw entry, a duplicated database and a one-byte change to each of the 49 images.
4. Start every step from that step's original observed bytes in a new private file with no sidecars. Check integrity, both balances, all transfers and the epoch. Apply only the next transfer with the writer's journal policy. Require a duplicate primary key failure, rollback, close and reopen. Compare the result with the independent next digest and, for 17–64, the next observed image byte for byte. Never reuse locally calculated output as input for a later step. Require the last result to match the independent source digest at 65. Recheck all original hashes.

These are standalone committed database copies. Intermediate NTFS metadata and sidecars are outside this check. A matching file does not establish a safe intermediate volume boundary, an arbitrary application recovery point, or ordering below the volume filter.

## Offline SQLite handoff rehearsal

Run [TestLedgerReturnEvidence](../tests/volumelab/continuation_windows_test.go) inside each guest. Require refusal of incomplete, reordered, repeated, edited, truncated and extended data and a different binding. Check the chain even with a recomputed outer hash. Recalculate both hashes on 21 invalid histories spanning the first, middle and last transfer. Reject invalid sequence numbers, zero or repeated ledger digests and references to the old frozen or stopped state. Reject short and oversized database images. The [fixed record format](../tests/volumelab/continuation_windows.go) carries only a sequence number, a database digest and a cumulative digest bound to the original seal. A local comparison is meaningful only with a trusted copy of the expected digest.

Use a complete `live-hold` epoch. Finish the [application recovery checks](#recovery-after-writer-termination), the [retained group checks](#exiting-with-a-retained-delivery-group), final Pause, whole-partition and SQLite comparisons first. Save and compare the original hashes. The frozen database ends at 64. The writer log deliberately continues one transfer past the snapshot. That difference matters even after byte-exact delivery.

The Hyper-V operator must verify the exact IDs, private adapters, temporary disks, no automatic start and the other guest powered off before and after each operation. Close all writers and listeners, remove the two owned shadows and temporary association, and remove the filter and test trust before this part. Use PowerShell Direct and the verified paired executable. Run only TestVolumeLedgerHandoff with the same trial and role, `SIMM_LAB_RECOVERY=disposable`, TEMP and TMP at the lab root and the expected scratch GUID on the source. Set `SIMM_SWITCH_OFF` to the exact other guest name after verifying it is off. The guest variable cannot fence a peer. The private host record supplies `SIMM_SWITCH_SEAL`, the lowercase SHA-256 of the source's point.seal. Give each transition a fresh directory and each case its exact `SIMM_SWITCH_STEP`.

For PowerShell Direct, calculate the reference digest from the retained seal on the supervisor. Compare the guest digest with that value and store the local string in the record. Serializing a returned string directly can include remoting metadata. If a saved value has that shape, stop before writing a copy. Keep the original record, verify the guest identity and compare its value with the stop log, independent file inventories and retained seal before continuing. A correction does not reset the original shutdown clock.

1. With the receiver off, run `source-stop`. Require the seal, original writer log, last frozen digest and original stopped database on X at 65. Check for a missing pin, a stale pin, a shortened log and an edited log. Shut down the source cleanly and verify it is off.
2. Boot only the receiver. Use `receiver-continue` without any return pin. Check the receiver's own copy of the same seal and log and the recovered database at 64. Create a separate disposable OS copy and use the deterministic application to repeat 65 there. Require the exact stopped image at 65 before accepting new work. Commit transfers 66 through 96. At each step verify SQLite integrity, both balances, all transfers and amounts, rejection of a duplicate primary key and rollback. Record the hash of the resulting 2,108-byte return file separately.
3. After a full receiver shutdown and startup with the source still off, run `receiver-verify` with that hash in `SIMM_SWITCH_RECEIPT`. Reconstruct from the original 64, compare every transfer digest and verify the persisted copy at 96. Transfer only the verified return file to private host storage. Shut down the receiver and verify it is off.
4. Boot only the source. Reverify both stored hashes. Stage only return.bin in a new trial inbox. Run `source-return` with the same pins. Start another private OS copy from the unchanged original at 65. Apply 66 through 96 and require every digest before advancing to 97. Only then save the final completion digest. After another full source shutdown and startup, run `source-verify`. Independently reconstruct and compare transfer 97, the full ledger and the original at 65.

For each direction measure from the prior guest stop request through verification of the new private copy, including startup. Exclude a time over ten minutes, any missing committed transfer after explicit replay, an online peer, mismatched evidence or an unresolved duplicate. Preserve failed attempts separately. The offline interval, cooperative writer and fixed operations are part of the fixture. There is no general recovery of arbitrary application writes, automatic promotion or real cutover.

## Capture contract

The [filter](../tests/volumelab/driver/filter.c) uses KMDF to scope attachment and manage device lifetime. A [separate control device](https://learn.microsoft.com/en-us/windows-hardware/drivers/wdf/using-control-device-objects) receives cleanup directly. The caller must have an administrative or system handle with read and write access and the volume management privilege enabled. No control supplies a kernel address, disk selector, arbitrary file or write operation. A conflicting second consumer cannot steal a window.

Each activation uses the driver's fresh instance GUID and an increasing epoch. The 256 nonpaged slots hold at most 4 MiB of payload. Each record holds up to 16 KiB or one flush boundary. Reserve the whole write before forwarding. Validate its I/O status, completed byte count and sample again at completion. Publish the fragments together. A read is nondestructive until acknowledgment. A repeated last acknowledgment is safe. Only a sealed, drained window or a failed window can reset. There is no persistence guarantee for kernel memory.

In ordinary Arm mode a short or failed write, unsupported buffer, oversized transfer, unknown control, full ring, overlapping in-flight ranges, ambiguous flush order, reader exit or interrupted device invalidates capture. Ordinary local I/O continues. Preserve the first error, reject consumption and require reconciliation. A missing driver or changed instance is a gap even if the old and new sequence numbers match. The parallel-flush and point experiments have separate opt-in commands. A receipt from the volatile ring alone cannot prove target durability.

The two samples cannot exclude a buffer that changes and changes back while the stack owns it. Volume observation sees block writes submitted by the filesystem. A cached application write can merge with a later one before the filesystem submits data. The experiment makes no claim about every application write, persistent write ordering below the filter, physical power loss, raw disk bypass, general VSS consistency, production throughput or cutover.

## Rollback

Close all readers. Use Detach, restart only the verified scratch node or the disposable guest, and confirm the driver is stopped. Clean checks the exact installation receipt, service, signer and image before deleting the service, its file and the temporary trust entry. Verify all volume stacks and verifier settings. Where guest cleanup is impossible, shut down the disposable VM and discard its overlay. Never apply repairs or trust changes to the parent.

With both guests off, restore the original system and data paths, original Secure Boot settings, switch and no-auto-start policy. Compare the original VHDX hashes and confirm there are no leftover test attachments. Keep the private evidence separate. Never use the driver on the host or deploy this experiment by changing the app's build, signing or release workflow.
