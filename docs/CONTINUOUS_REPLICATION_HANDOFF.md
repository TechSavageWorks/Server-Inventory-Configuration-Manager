# Continuous replication development handoff

## Resume checkpoint 3

Continue [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909) in [draft PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) on feat/continuous-replication-foundation in TechSavageWorks/Server-Inventory-Configuration-Manager. Review the live PR head, [checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911/checks) and latest issue comment first. This work is separate from the 3.5.79 application baseline and the release queue. Related work includes #847 and #908.

| Commit | Scope |
| --- | --- |
| [305e2c8d057ce47c2c30ea4b25420aca7f79762e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/305e2c8d057ce47c2c30ea4b25420aca7f79762e) | Checkpoint 1. Protocol metadata from 232bfeb951e6aa9c83efb8d8f4a1a670b8771ea3 and tests from 9d3d4ba881afb6c5ab192cb79719bd942fa829be. Checkout and test execution were previously blocked. |
| [1db5fcb16fd0cff0b2c8db5af7b81e231b0db6bd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1db5fcb16fd0cff0b2c8db5af7b81e231b0db6bd) | Formatted the original files, registered the isolated package in the layout guard, tested the exception and added focused native Windows coverage. |
| [8f7eb3a2d580df2bb9a7125fd68454e3d7a7a6e9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8f7eb3a2d580df2bb9a7125fd68454e3d7a7a6e9) | Checkpoint 2 implementation and tests in internal/continuousrepl. The handoff commit follows it. |
| [f30eb77e0222b44089f5f8982e7e9ff77e7594d3](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f30eb77e0222b44089f5f8982e7e9ff77e7594d3) | Checkpoint 3. Verified synthetic seed, independent capture history, restart gates and reconstruction tests. |

## What is implemented

The application does not import this package. No production files, jobs, scheduled passes, file or journal copies, block replication, Pause, Resume, cutover, pairing or services changed. There is no driver, network transport, automatic promotion or release.

- MeasureSeed hashes a frozen synthetic snapshot. Its length, SHA-256 and last included absolute cursor are part of Stream along with job, volume and unique epoch. The first subsequent change maps to sequence 1. The fixture supplies the snapshot and cursor together. This package does not acquire a Windows snapshot.
- CreateSource and CreateTarget take an existing private test directory and a Stream. Creation refuses existing files. OpenSource and OpenTarget never initialize missing state. Each journal permits one writer. Version 2 rejects version 1 test files because they lack a seed binding. Use a fresh directory and a new epoch to reconcile.
- InstallSeed writes the exact snapshot to a reserved region after the target header, flushes, independently hashes it from storage and commits before issuing a SeedReceipt. Retry an incomplete transfer from byte zero. OpenTarget verifies confirmed seed bytes at restart. Target.SeedReceipt checks the bytes again after a lost reply. Only Source.ConfirmSeed with a matching receipt permits delivery.
- The independent CaptureLog owner must retain its durable head, loss status and all changes after the last persisted capture. Persist input before CatchUp and persist a loss before MarkCaptureLost. OpenSource checks the committed chain against the retained suffix and pending intent before returning a handle. A gap, fork or missing proof requires a fresh epoch. A failed first write can leave no evidence in the queue itself.
- CatchUp can queue changes during the copy. On ErrFull keep unqueued input, drain confirmed changes and retry. DeferredThrough records the last verified input still owed. Next returning EOF only describes the ring. Progress reports an absolute AppliedCursor only during Streaming. These values do not prove a current recovery point.
- source.crq has a 4 KiB checksummed header and a fixed ring of the requested logical capacity, up to 1 TiB. Each frame costs 36 bytes plus 1 byte to 4 MiB of payload. The append order, previous digest and stream identity bind each SHA-256 chain. ErrFull leaves the committed range intact. Retain and retry the same input or record capture loss. Never skip an input to free space.
- Source.Next returns the oldest unacknowledged record. Target.Apply verifies the chain and writes opaque bytes after the verified baseline in target.crq. It accepts the next sequence or an exact committed replay. A delivery gap requires the missing record. A conflicting history or lost source sequence requires full reconciliation with a fresh epoch. Source.Acknowledge validates the cumulative receipt against the retained prefix before committing the new ring head.
- Each append flushes and reads back a pending digest and length, the data, then the new checkpoint. Progress distinguishes pending retries from committed bytes. After a write or flush failure, close and reopen. Recovery checks the header, size, identity, range and all retained frames, then flushes before allowing a receipt. Retry a pending append with identical bytes only. A torn checkpoint or corrupt committed data fails closed. Never reset an existing epoch or guess an earlier position.

## Validation on December 12, 2026

[Original CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49011594348) failed quick and windows-source because the root guard rejected internal. Both jobs passed on the [layout fix](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49012215322). That run covered the metadata tests only. The quick job runs all Go packages on Linux. The Windows application test binary covers src/app, so windows-source now also runs this package separately on Go 1.20.14. Consult the [PR checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911/checks) for the implementation run and the PR checkpoint for its result.

Local Linux amd64, Go 1.26.0, from the repository root. The original three tests passed after formatting. On the storage implementation all 16 top-level tests passed with the race detector, 93.3% statement coverage and no skips. Focused vet passed for both platforms. The Windows test binary cross-compiled locally. Native results must come from Windows. Use a temporary output location for coverage and the executable.

    gofmt -l internal/continuousrepl
    go test -count=1 -race -coverprofile=../coverage.out -v ./internal/continuousrepl
    go vet ./internal/continuousrepl
    GOOS=windows GOARCH=amd64 go vet ./internal/continuousrepl
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o ../continuousrepl.test.exe ./internal/continuousrepl

Layout, five layout guard tests, baseline provenance, release note validation, renderer verification, five CI sharding tests and git diff --check passed locally. Tests use temporary files with synthetic bytes. They cover identity, seed gates, ordering, duplicate and divergent history, cumulative and lost receipts, bounded wraparound, concurrent replay, restart, corrupt or truncated storage, torn acknowledgments and write readback. A child process exits after target data flush or after checkpoint flush, before replying. Disk-full, short writes and failed flushes are injected. No host disk was filled.

### Checkpoint 3 verification

Linux amd64 Go 1.26.0 passed all 24 top-level package tests with the race detector, no skips and 92.8% statement coverage. The first local compile exposed outdated test calls to the old confirmation API. They now use actual seed receipts. Linux and Windows vet, Windows amd64 test cross-compilation, layout, provenance, release notes, renderer, layout and sharding tests and whitespace checks passed. Check the PR for native Windows CI on the exact pushed head.

TestFrozenSnapshotAndQueuedChanges interrupts a 128 KiB copy, makes overlapping changes while the retry is stalled, fills a two-record queue, drops seed and data receipts, reopens both journals and independently reconstructs the final bytes. TestSeedProcessExit exits without cleanup at the seed flush and both confirmation commits. Tests also cover corrupt or truncated seeds, cursor overflow, a missing or rewritten suffix, failed first intent and loss writes, pending retries and an older epoch. The external input log is a temporary fixture.

## Limits and next work

1. Exercise a synthetic paired stream using the existing authenticated, pinned receiver. Validate reconnect, lost replies, stale epochs, Pause across restart, full reconciliation and target isolation. Checksums do not authenticate a peer or detect rollback of an entire valid file. No new remote management path.
2. A stale but internally consistent rollback of both the external log and queue cannot be detected here. CatchUp checks the entire outstanding suffix even on a full queue. The synthetic target retains its full history. Duplicate verification scans the prefix. Design bounded target retention and indexing before sustained operation. Source space is logically recycled, without secure erasure. A single torn header deliberately requires reconciliation. Qualify NTFS creation, power loss, real disk exhaustion, sustained load and outage recovery on disposable Windows hosts.
3. Evaluate Windows capture separately. A change journal identifies changes without preserving every write payload. Measure source reads, transferred bytes, target writes and recovery lag. Validate metadata, paging, flush order, VSS boundaries, any signed capture component and explicitly approved cutover before claiming application consistency.

Follow AGENTS.md and DEVELOPMENT_HANDOFF.md. Keep the package inactive and the PR in draft. Do not change release/VERSION or enter the release queue for this checkpoint. For a future release, build, sign, check, publish and verify Windows and the updater before any related README, tour, screenshot or demo work. Record each source commit, actual checks, limits and next step in both handoffs, #909 and #911.
