# Continuous replication development handoff

## Resume checkpoint 2

Continue [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909) in [draft PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) on feat/continuous-replication-foundation in TechSavageWorks/Server-Inventory-Configuration-Manager. Review the live PR head, [checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911/checks) and latest issue comment first. This work is separate from the 3.5.79 application baseline and the release queue. Related work includes #847 and #908.

| Commit | Scope |
| --- | --- |
| [305e2c8d057ce47c2c30ea4b25420aca7f79762e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/305e2c8d057ce47c2c30ea4b25420aca7f79762e) | Checkpoint 1. Protocol metadata from 232bfeb951e6aa9c83efb8d8f4a1a670b8771ea3 and tests from 9d3d4ba881afb6c5ab192cb79719bd942fa829be. Checkout and test execution were previously blocked. |
| [1db5fcb16fd0cff0b2c8db5af7b81e231b0db6bd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1db5fcb16fd0cff0b2c8db5af7b81e231b0db6bd) | Formatted the original files, registered the isolated package in the layout guard, tested the exception and added focused native Windows coverage. |
| [8f7eb3a2d580df2bb9a7125fd68454e3d7a7a6e9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8f7eb3a2d580df2bb9a7125fd68454e3d7a7a6e9) | Checkpoint 2 implementation and tests in internal/continuousrepl. The handoff commit follows it. |

## What is implemented

The application does not import this package. No production files, jobs, scheduled passes, file or journal copies, block replication, Pause, Resume, cutover, pairing or services changed. There is no driver, network transport, automatic promotion or release.

- CreateSource and CreateTarget take an existing private test directory and a Stream containing job, volume and a unique epoch. Creation refuses existing files. OpenSource and OpenTarget never initialize missing state. Each journal permits one writer. Source capture may start during seeding. Both sides require independent ConfirmSeed calls before delivery and apply. The caller still owns seed verification.
- source.crq has a 4 KiB checksummed header and a fixed ring of the requested logical capacity, up to 1 TiB. Each frame costs 36 bytes plus 1 byte to 4 MiB of payload. The append order, previous digest and stream identity bind each SHA-256 chain. ErrFull leaves the committed range intact. Retain and retry the same input or record capture loss. Never skip an input to free space.
- Source.Next returns the oldest unacknowledged record. Target.Apply verifies the chain and writes opaque bytes to target.crq. It accepts the next sequence or an exact committed replay. A delivery gap requires the missing record. A conflicting history or lost source sequence requires full reconciliation with a fresh epoch. Source.Acknowledge validates the cumulative receipt against the retained prefix before committing the new ring head.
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

## Limits and next work

1. Establish a reproducible baseline and capture cursor in a temporary fixture. Verify seed bytes independently, buffer changes made during seeding, restart at each boundary and force reconciliation when continuity cannot be proven. A full queue or failed first intent write may leave no record of an offered input. The capture owner must retain it durably or require a new epoch, including after a failed loss marker. Counters alone cannot establish a current recovery point.
2. Exercise a synthetic paired stream using the existing authenticated, pinned receiver. Validate reconnect, lost replies, stale epochs, Pause across restart, full reconciliation and target isolation. Checksums do not authenticate a peer or detect rollback of an entire valid file. No new remote management path.
3. The synthetic target retains its full history. Duplicate verification scans the prefix. Design bounded target retention and indexing before sustained operation. Source space is logically recycled, without secure erasure. A single torn header deliberately requires reconciliation. Qualify NTFS creation, power loss, real disk exhaustion, sustained load and outage recovery on disposable Windows hosts.
4. Evaluate Windows capture separately. A change journal identifies changes without preserving every write payload. Measure source reads, transferred bytes, target writes and recovery lag. Validate metadata, paging, flush order, VSS boundaries, any signed capture component and explicitly approved cutover before claiming application consistency.

Follow AGENTS.md and DEVELOPMENT_HANDOFF.md. Keep the package inactive and the PR in draft. Do not change release/VERSION or enter the release queue for this checkpoint. For a future release, build, sign, check, publish and verify Windows and the updater before any related README, tour, screenshot or demo work. Record each source commit, actual checks, limits and next step in both handoffs, #909 and #911.
