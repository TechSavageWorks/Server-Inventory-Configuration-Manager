# Continuous replication engine - development handoff

Owner scope: 2026-12-12, begin Double-Take-style continuous replication. Tracking: #909, related roadmap #847 and #908. Independent from the current Windows release train.

## Checkpoint 1

- `internal/continuousrepl/checkpoint.go`: isolated, side-effect-free protocol metadata for unique epochs, seed verification gating, contiguous source sequence numbers, cumulative target acknowledgments, and a latched reconciliation-required state after capture loss or gaps.
- `internal/continuousrepl/checkpoint_test.go`: synthetic tests for seeding, ordering, acknowledgments, gap handling, overflow, and serialized checkpoint validation.
- Source checkpoint 232bfeb951e6aa9c83efb8d8f4a1a670b8771ea3; test checkpoint 9d3d4ba881afb6c5ab192cb79719bd942fa829be.
- No live capture, durable queue, receiver, network transport, UI integration, driver, or release change yet. This code is not enabled in the application. Test execution and Windows CI are pending. The local environment has Go but cannot resolve github.com for checkout; use a real repository checkout to run tests.

## Next checkpoint

1. Run gofmt and `go test -race ./internal/continuousrepl` from the checkout, then normal source CI. Record real results on #909. Review whether the existing source build includes isolated internal packages in its test scope.
2. Implement an append-only bounded source spool and receiver apply checkpoint with durable ordering, checksums, explicit job/volume/epoch identity, restart validation, corruption and disk-full tests. No acknowledgment until target data and checkpoint are durable; no queue pruning before durable source acknowledgment. No production disk writes. First prove this with synthetic files in a temporary directory.
3. Implement idempotent replay with target-side contiguous sequence checks, explicit replay semantics, payload identity checks, and crash injection between data write and acknowledgment. Treat unprovable continuity as reconciliation-required. Pause, resume and restart must never falsely report a current recovery point.
4. Establish the verified seed/capture boundary, then integrate a synthetic stream with existing authenticated, pinned receiver pairing. Keep the feature off by default. No new remote management or automatic promotion paths.
5. Evaluate Windows capture mechanisms and benchmark source reads, transmitted bytes and target writes independently. A journal identifies changed files, not every write payload. Evaluate signed Windows capture components separately, with isolated lab testing for write ordering, metadata, paging, flush, snapshot and recovery semantics. Do not advertise application-consistent recovery without proof.
6. Add real Windows paired-host validation for sustained workload, network outage, pause, restart, disk-full, corruption, target isolation, full reconciliation, and explicitly approved cutover. Preserve existing file, journal and block replication options. No driver deployment until applicable signing, compatibility and reliability gates pass.

## Release constraints

Follow AGENTS.md and DEVELOPMENT_HANDOFF.md. Do not modify release/VERSION or interfere with current release PRs. No production activation in this checkpoint. Build, validate, sign, publish and verify Windows first when a release is ready; tour and README follow publication. Each subsequent agent should record exact commit, test evidence, limitations, and next action in #909 and this handoff. Do not claim that a metadata test proves durable capture or end-to-end replication.
