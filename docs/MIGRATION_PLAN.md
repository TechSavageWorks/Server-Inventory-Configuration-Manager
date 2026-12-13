# SIMM migration and replication development

Start with [issue #847](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/847) and the latest **Resume here** entry on its active pull request. Check the PR head, exact checks, main, release/next and public updater feed. A candidate version is not evidence of publication. See [repository rules](../AGENTS.md) and [handoff](../DEVELOPMENT_HANDOFF.md).

The [3.5.77 review](MIGRATION_REVIEW_3.5.77.md) is a fixed baseline with all 308 original requirements, source references, 17 outcomes, 10 readiness checks, 12 roadmap batches and the isolated lab plan. It records 113 available, 152 partial, 16 gaps and 27 awaiting proof. The nine delivery priorities below group those batches by risk. Preserve the original evidence and record subsequent changes here.

## Delivery order

| Priority | State | Required evidence before closing |
| --- | --- | --- |
| 1. Per-source services | Shipped in 3.5.80 | One and multiple sources, manual and picker input, empty and deliberate no-stop decisions, recheck, export and resulting job agree. |
| 2. Shared readiness | Built, release pending | Separate copy health from takeover approval. Show blockers, unknowns and stale results. Re-evaluate the exact job and target for immediate, scheduled and bulk actions. |
| 3. Cutover and rollback | Built with #921, #923, #924; release pending | Prove isolation before identity activation. Preserve recovery before shutdown. Rehearse delayed or failed shutdown, client access and rollback including new writes. |
| 4. Monitoring | Built, release pending | Distinguish measured bytes, observed paths, last complete comparison and recovery age. Treat unknown separately from zero. Preserve Pause. |
| 5. Replication settings | Built, release pending | Show supported options per method. Validate limits, persistence and compatibility with older agents. |
| 6. Job management | Built, release pending | Show the same readiness result and actionable corrections in job lists, details and bulk operations. |
| 7. Server comparison | Built, release pending | Compare storage mappings, mount points, roles and access. Identify unavailable and incompatible evidence. |
| 8. Closeout reports | Built, release pending | Generate a technical record and separate client summary from the same timeline, approvals, exceptions and actual outage. |
| 9. Continuous replication research | Open | Benchmark source reads, transfer bytes and target writes independently. Preserve full reconciliation. Require independent driver feasibility, signing and reliability evidence before any driver rollout. |

## Resume here

- [#951](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/951) adds the shared Windows drive wizard to live file migration and paired targets in 3.5.91. The console matches the Scale VM and disk and the Windows target verifies the partition layout. Keep the lab check for a real Scale snapshot, guest expansion and recovery boot separate from synthetic and disposable-disk CI. See AGENTS rule 281.
- Review gaps outside the nine priorities (items 190/191, 343/344, 312, 395, 537, 640/641) are being closed one at a time. Items 190 and 191 (save and resume an unfinished New migration) are built (AGENTS rule 275). Items 343 and 344 (computer name after a live move) are built (AGENTS rule 276). Item 312 (dynamic or fixed disk files) is built (AGENTS rule 277). Item 395 (data still waiting to copy) is built for quick NTFS checks (AGENTS rule 278). Items 537 and 535 (startup type and description in the cutover service picker) are built (AGENTS rule 279). Items 640 and 641 (application start and checking time in the downtime estimate) are built (AGENTS rule 280).
- Priority 5 (AGENTS rule 263): a save now names every setting an older agent dropped. Limits were already validated on the agent (`validateReplSpec`). The job editor now lists which settings each copy method uses (AGENTS rule 269). Still needs a real-host check: saving a new job on an agent older than the console.
- Priority 4 (AGENTS rule 262): Ongoing replication shows measured bytes, observed changes, last complete comparison and recovery age as separate rows; unreported quick checks read Unknown, not zero. Still needs a real-host check: quick NTFS checks on a busy volume and a paused job's growing recovery age on a real agent.
- Priority 3: a cutover moves the name in DNS only once the old address stops answering (AGENTS rule 261). Live-target isolation, after-cutover client checks and rollback from any console are in #921, #923 and #924 (rules 257 to 259). The agent already shuts the source down only after the verified final round is saved, and Roll back already warns that writes made on the new server since the cutover stay there. Still needs a real-host rehearsal: delayed and failed shutdown, client access after the move, and a rollback with new writes on paired Windows hosts.
- Priority 2 (AGENTS rule 260): `readiness.go` evaluates one result for the job page, Cut over, Schedule cutover and bulk Cut over in All jobs. A blocked job is refused on every path; a job changed since its readiness was shown is refused until reviewed again. A scheduled cutover is held when a round fails after it was scheduled. Unit tests cover the decision table, stale and missing evidence, revision changes and the bulk refusal. Still needs a real-host rehearsal: readiness against a live agent and target, and a schedule held across a real failed round.
- 3.5.78 changed notification and initial copy display. 3.5.79 added target Pause behavior. [3.5.79 publication](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49009393449) passed. Preserve both changes.
- Priority 1 changes the console only. The wizard keeps the no-stop acknowledgment per source while editing. A saved job with no stops receives an empty service list. A future readiness check must not infer fresh approval from an empty list.
- Local Playwright passed the service review and single server submission checks against synthetic data. Use SIMM_CHECK with "per-source service review" and "Windows and Linux servers replicate" in scripts/test_workspace.cjs. See the PR for the exact commit tested by Windows CI.
- For priority 2 start with rpSeededLine, canCut, the job action handler and the scheduled and bulk paths. Preserve stronger role checks. For priority 3 inspect repl_job.go, livecut.go and livecut_windows.go. A shutdown acknowledgment alone does not prove isolation.
- No paired Windows rehearsal or production cutover has been run for this review. Start the [disposable-host rehearsal](MIGRATION_REVIEW_3.5.77.md#isolated-windows-rehearsal) alongside priorities 2 and 3. Keep service tests synthetic outside disposable hosted Windows runners.

## Checkpoint protocol

At each change, record the branch, commit, tests actually run, failures, limitations and next action in the active PR. Push before a long build. Record verified release and updater links in the issue and next handoff. Keep the batch merge and publication commits separate. Run README, tour, screenshots and demo follow-up only after Windows verification. Keep customer data, credentials and machine-specific paths out of the record.
