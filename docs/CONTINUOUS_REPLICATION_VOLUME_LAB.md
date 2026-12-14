# Windows volume capture lab

This is a private Windows Server 2025 x64 experiment for [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7676932287). The app does not import, package or start it. Neither CI nor the host may install or run it. Code and tests are under [tests/volumelab](../tests/volumelab).

## Isolation

Run `python scripts/check_layout.py` before committing. The [layout check](../scripts/check_layout.py) admits the lab's source files and locked dependencies. It checks the first build line of the Windows lab files and the [paired test](../src/app/continuousrepl_volume_windows_test.go) without executing them. Keep the generated `labtarget.h`, SYS, test binaries, signing material, VM disks and evidence outside the checkout. The same check runs on extracted source archives.

Only SIMM909-SRC and SIMM909-DST on the existing private Hyper-V switch are in scope. Keep the destination free of the driver. Management uses PowerShell Direct. Match both saved VM IDs, disk paths and virtual disk identifiers. Verify the guests are off, have no snapshots, have only the expected private NIC and cannot automatically start. Record firmware settings and SHA-256 for all four original disks. Keep the original data disks offline. Give each guest a separate differencing child of its own OS disk and a new 256 MiB dynamic VHDX on SCSI 0, LUN 4. Leave the destination's new disk RAW and Secure Boot enabled. Its test journals live on its disposable OS child. Never attach the scratch disks to another workload. Leave all other VMs, adapters, services and runners alone.

Only the source overlay may use [Windows test signing](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/the-testsigning-boot-configuration-option). Boot the source with guest Secure Boot disabled for the disposable session. Match its VM and hypervisor identity before making guest changes. Check the scratch disk is RAW, nonboot and nonsystem and match its VHD identifier, LUN, size and type before initialization. Initialize GPT with a 24 MiB offset and one 224 MiB test partition at X. Leave X unformatted for the raw tests. Record the guest disk unique ID, partition GUID and matching PnP volume instance. A restored OS can reuse the PnP name at the same offset. Require the freshly provisioned GPT identity on every build and check that X points to the exact device object. The drive letter alone is insufficient. Keep these values outside source control.

## Build on DESKTOP

Set `$out` to a separate empty output directory outside the repository for each build. Set `$packages` to a dedicated NuGet package folder, `$obj` to an external restore directory, `$msvc` to the x64 VS 2022 MSVC toolset directory to build for x64, `$instance` to the exact volume instance verified inside the source and `$partitionGuid` to its fresh GPT partition ID. The kit uses version 10.0.26100.6584, KMDF 1.31 and MSVC 14.44. The test executable uses Go 1.20.14 for Windows amd64.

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

## NTFS file and mapped writes

Finish all RAW cases first. Revalidate the exact empty lab partition identity and both the host and guest scratch identifiers. Only then format this disposable partition as NTFS with 4096-byte clusters and label `SIMM909DRV`. Never format a volume to get past a failed guard. Use the x64 .NET Framework compiler on DESKTOP for [the separate writer](../tests/volumelab/writer/Writer.cs).

```powershell
& "$env:SystemRoot\Microsoft.NET\Framework64\v4.0.30319\csc.exe" /nologo /warnaserror+ /optimize+ /platform:x64 /target:exe "/out:$out\writer1.exe" tests\volumelab\writer\Writer.cs
if ($LASTEXITCODE) { throw 'Writer compilation failed' }
```

Stage that executable on the source overlay at `C:\SIMM909Driver\writer1.exe`. Set `SIMM_WRITER` to the guest path and `SIMM_WRITER_HASH` to its verified SHA-256. Run TestNTFSWindow once per `SIMM_NTFS_MODE` value with a fresh trial ID each time. The modes are `cached`, `mapped` and `overwrite`. The writer opens only a marked 128 KiB fixture file. For mapped writes it flushes the view before the file, following [Microsoft's guidance](https://learn.microsoft.com/en-us/windows/win32/api/memoryapi/nf-memoryapi-flushviewoffile).

Use a read-only volume handle for NTFS scans. The [point experiment](#candidate-recovery-points) uses a separate handle for a final volume flush. Check the device identity, the exact extent, the label and the single nonresident file allocation. Use [extended volume reads](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-fsctl_allow_extended_dasd_io) on that handle only, with a 224 MiB upper bound. Ordinary filesystem reads on this partition stop one cluster short. Never issue raw writes on the formatted volume.

1. Take a [volume lock](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-fsctl_lock_volume) and compare the entire fixture file with its allocated bytes. Discard that preflight image. Unlocking and reopening NTFS can change metadata and issue storage controls whose effect is unknown.
2. Reopen and recheck the file allocation. Take a priming read, then up to five more full samples two seconds apart while disarmed. Require three consecutive samples to match and discard them all. These samples only determine when to start. Arm the driver before the next two full reads. Require identical images, the original file, zero outstanding operations and no captured data changes. Preserve any initial flush records. Stop on a gap or a moving baseline. This boundary depends on control of the test writer.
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

This is a supervised point-in-time reconstruction on a small, exclusively lockable scratch volume. The independent full comparison is mandatory. Staging four inputs by PowerShell Direct does not test online transfer, application consistency, automatic handover or continuity after the replacement.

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
2. Point experiments now require four matching samples before arming, including three quiet intervals. Allow at most six follow-up samples after the first. Always discard these samples. Retain both monitored reads and reject the whole stream on any observed write during the baseline. Verify a rejected start with TestNTFSAbortedBaseline before trying a new epoch.
3. Wait for the source's `point.seed` under `simm909-<epoch>-ntfs`. Stage only `frozen.gz` and then `point.seed` under `simm909-<epoch>-ntfs-seed` on the destination, through PowerShell Direct. Verify hashes before exposing each file under its final name. No final cursor, file, writer output, history or source queue travels with the seed. Return `paired.ready` from the destination's `-target` directory to the sender's `-source` directory only after verified seed installation. Its bytes must match `point.seed`.
4. Require a paused source, target-first resume and a verified seed receipt. The independent writer proceeds without waiting for delivery. Require an acknowledged fragment within the fixture's allocation before it exits. The live receiver is provisional. No progress counter or digest is approval to mount or promote it.
5. For `live-point`, compare the locked image before sending the last observed flush. Withhold the final proof, close and reopen the source queues and require exactly one record still unconfirmed. Repeat over a fresh connection, compare the two receipts byte for byte, then pause and reopen both sides at generation 3. Only after those checks may the source publish `point.seal`. For `live-retry`, also abort the connection immediately after the target commits record six. Wait two seconds, then require new admissions during the interrupted request and the exact original proof on retry.
6. For `live-gap`, close the reader once the receiver has confirmed a file change while the writer is still running. Require a lost epoch, the correct final local file, a paused target at the confirmed prefix, and no seal. Keep `interrupted.bin` only as negative evidence. Do not resume or extend this stream.
7. After the paired processes exit, copy only the resulting marker into the destination seed directory. Remove the isolated firewall rule and verify that the listener is gone. Independently run TestReceivedPoint on the destination and TestDeliveredPoint on the source for complete trials. Use TestReceivedPointGap on the destination for a lost reader. Require the original hashes, the receiver's own journal and the correct Pause generation. Repeat with no live peer after restarting each guest. Retain every failed trial separately.

## Capture contract

The [filter](../tests/volumelab/driver/filter.c) uses KMDF to scope attachment and manage device lifetime. A [separate control device](https://learn.microsoft.com/en-us/windows-hardware/drivers/wdf/using-control-device-objects) receives cleanup directly. The caller must have an administrative or system handle with read and write access and the volume management privilege enabled. No control supplies a kernel address, disk selector, arbitrary file or write operation. A conflicting second consumer cannot steal a window.

Each activation uses the driver's fresh instance GUID and an increasing epoch. The 256 nonpaged slots hold at most 4 MiB of payload. Each record holds up to 16 KiB or one flush boundary. Reserve the whole write before forwarding. Validate its I/O status, completed byte count and sample again at completion. Publish the fragments together. A read is nondestructive until acknowledgment. A repeated last acknowledgment is safe. Only a sealed, drained window or a failed window can reset. There is no persistence guarantee for kernel memory.

In ordinary Arm mode a short or failed write, unsupported buffer, oversized transfer, unknown control, full ring, overlapping in-flight ranges, ambiguous flush order, reader exit or interrupted device invalidates capture. Ordinary local I/O continues. Preserve the first error, reject consumption and require reconciliation. A missing driver or changed instance is a gap even if the old and new sequence numbers match. The parallel-flush and point experiments have separate opt-in commands. A receipt from the volatile ring alone cannot prove target durability.

The two samples cannot exclude a buffer that changes and changes back while the stack owns it. Volume observation sees block writes submitted by the filesystem. A cached application write can merge with a later one before the filesystem submits data. The experiment makes no claim about every application write, persistent write ordering below the filter, physical power loss, raw disk bypass, general VSS consistency, production throughput or cutover.

## Rollback

Close all readers. Use Detach, restart only the verified scratch node or the disposable guest, and confirm the driver is stopped. Clean checks the exact installation receipt, service, signer and image before deleting the service, its file and the temporary trust entry. Verify all volume stacks and verifier settings. Where guest cleanup is impossible, shut down the disposable VM and discard its overlay. Never apply repairs or trust changes to the parent.

With both guests off, restore the original system and data paths, original Secure Boot settings, switch and no-auto-start policy. Compare the original VHDX hashes and confirm there are no leftover test attachments. Keep the private evidence separate. Never use the driver on the host or deploy this experiment by changing the app's build, signing or release workflow.
