# SIMM migration and replication development

Start with [issue #847](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/847) and the latest **Resume here** entry on its active pull request. Check the PR head, exact checks, main, release/next and public updater feed. A candidate version is not evidence of publication. See [repository rules](../AGENTS.md) and [handoff](../DEVELOPMENT_HANDOFF.md).

The [3.5.77 review](MIGRATION_REVIEW_3.5.77.md) is a fixed baseline with all 308 original requirements, source references, 17 outcomes, 10 readiness checks, 12 roadmap batches and the isolated lab plan. It records 113 available, 152 partial, 16 gaps and 27 awaiting proof. The nine delivery priorities below group those batches by risk. Preserve the original evidence and record subsequent changes here.

## Delivery order

| Priority | State | Required evidence before closing |
| --- | --- | --- |
| 1. Per-source services | 3.5.80 candidate | One and multiple sources, manual and picker input, empty and deliberate no-stop decisions, recheck, export and resulting job agree. |
| 2. Shared readiness | 3.5.81 candidate, source and drive checks | Separate copy health from takeover approval. Show blockers, unknowns and stale results. Re-evaluate the exact job and target for immediate, scheduled and bulk actions. |
| 3. Cutover and rollback | Open | Prove isolation before identity activation. Preserve recovery before shutdown. Rehearse delayed or failed shutdown, client access and rollback including new writes. |
| 4. Monitoring | Open | Distinguish measured bytes, observed paths, last complete comparison and recovery age. Treat unknown separately from zero. Preserve Pause. |
| 5. Replication settings | Open | Show supported options per method. Validate limits, persistence and compatibility with older agents. |
| 6. Job management | Open | Show the same readiness result and actionable corrections in job lists, details and bulk operations. |
| 7. Server comparison | Open | Compare storage mappings, mount points, roles and access. Identify unavailable and incompatible evidence. |
| 8. Closeout reports | Open | Generate a technical record and separate client summary from the same timeline, approvals, exceptions and actual outage. |
| 9. Continuous replication research | Open | Benchmark source reads, transfer bytes and target writes independently. Preserve full reconciliation. Require independent driver feasibility, signing and reliability evidence before any driver rollout. |

## Resume here

- Priority 2. The source agent checks the latest normal round, test hold, recovery, pending edits, pause intent and recovery point before the final round. The console combines that reason with drive completion and identifies a changed plan before dispatch. A failed final attempt still uses its existing recovery and retry rules. Editing a copy or service plan invalidates its scheduled cutover.
- Local Chromium passed the replication summary, job confirmation, history, local live target and paired remote target fixtures. Go tests passed for readiness, cutover and server lists. Repeat with the pinned Windows toolchain in CI. No real systems were moved.
- Remaining section 7.1 evidence includes method-specific DNS approval, external application access, rollback and operator exception history. Keep those distinct from source checks. Next implement a stop before target preparation if source isolation is unconfirmed.

### Earlier checkpoints

- 3.5.78 changed notification and initial copy display. 3.5.79 added target Pause behavior. [3.5.79 publication](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49009393449) passed. Preserve both changes.
- Priority 1 changes the console only. The wizard keeps the no-stop acknowledgment per source while editing. A saved job with no stops receives an empty service list. A future readiness check must not infer fresh approval from an empty list.
- Local Playwright passed the service review and single server submission checks against synthetic data. Use SIMM_CHECK with "per-source service review" and "Windows and Linux servers replicate" in scripts/test_workspace.cjs. See the PR for the exact commit tested by Windows CI.
- For priority 2 start with rpSeededLine, canCut, the job action handler and the scheduled and bulk paths. Preserve stronger role checks. For priority 3 inspect repl_job.go, livecut.go and livecut_windows.go. A shutdown acknowledgment alone does not prove isolation.
- No paired Windows rehearsal or production cutover has been run for this review. Start the [disposable-host rehearsal](MIGRATION_REVIEW_3.5.77.md#isolated-windows-rehearsal) alongside priorities 2 and 3. Keep service tests synthetic outside disposable hosted Windows runners.

## Checkpoint protocol

At each change, record the branch, commit, tests actually run, failures, limitations and next action in the active PR. Push before a long build. Record verified release and updater links in the issue and next handoff. Keep the batch merge and publication commits separate. Run README, tour, screenshots and demo follow-up only after Windows verification. Keep customer data, credentials and machine-specific paths out of the record.
