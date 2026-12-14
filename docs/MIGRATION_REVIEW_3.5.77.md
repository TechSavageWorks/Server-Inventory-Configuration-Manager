# SIMM migration and replication | Development review

**12 December 2026**
Roadmap baseline 3.5.73 · Windows [3.5.77][src-r77] · Branches main and release/next at [d4b234b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/d4b234bfe62cfc2059a94f359a58dfb7596e725a) · [Open migration initiative][src-epic]

## What to build next

**Start batch 4, the shared readiness check.** First fix the service review from batch 3. Start the paired Windows lab from batch 9 now, and use it to verify the handoff and rollback work in batch 5. Hold off on new replication methods until the same saved job can pass a complete rehearsal.

SIMM can start and monitor a copy. A successful transfer alone cannot establish that a replacement server can safely assume the production identity. The most consequential unresolved question is whether the original server is reliably isolated before automatic takeover.

Of the 17 completion criteria in section 16, **7 are available within the reviewed scope, 9 are partial and 1 is missing**. The remaining deliverable is a distinct client completion report. Controlled cutover, application access and rollback still need end-to-end verification.

## What shipped after the roadmap

| Version | Development since 3.5.73 | Evidence |
| --- | --- | --- |
| 3.5.74 | The roadmap listed this release as pending. Migration review, rechecks, capacity recommendations, network previews, alert mail changes and the estimate tooltip fix shipped. Live mailbox delivery is outside this review. | [#864][src-n864] · [#877][src-n877] · [3.5.74][src-r74] |
| 3.5.75 | Report navigation, interactive preview, branding and export design advanced. The engineering record and client closeout report still need to be assembled from the same migration evidence. | [#880][src-n880] · [3.5.75][src-r75] |
| 3.5.76 | Merged the interrupted source service work. Dependency handling, protected services, named SQL instances and recovery for eligible failed final copies shipped. Guide and demo followed Windows verification. | [#888][src-n888] · [#895][src-n895] · [3.5.76][src-r76] |
| 3.5.77 | Current signed release. A successful NTFS journal check can show Healthy even when zero files changed. Drive Inspector keeps the details. This display change does not alter the copy engine. | [3.5.77][src-r77] · [Signing and updater][src-verify] · [#897][src-n897] |

## Findings that affect the next build

### 1. Service review can contradict itself

**Reproduced.** In the current offline demo, APP03 showed W3SVC in the summary while Checks reported “No services selected.” Recheck repeated it. With APP03 and web03.example.com, the summary listed W3SVC and postgresql.service and the warning still appeared. The simulated jobs retained both choices.

The summary and submission use the service map for each source. The check reads an older single field. Reuse the per-source decision for the check and checklist. [Service review][src-wizreview] · [Review controls][src-wizardchecks] · [Per-source choices][src-bulk]

### 2. A current copy is only one part of readiness

**Source review.** A replication row can show “Ready to cut over” after the first copy or completed rounds. The current dashboard also tracks lag and per-drive failures. Separate screens check DNS, network choices, role health and post-start tasks.

Label copy completion as “In sync” where appropriate. Reserve “Ready to cut over” for a current, complete job assessment. Keep existing role-specific protections. [Copy state][src-seed] · [Cutover controls][src-ready] · [Dashboard states][src-allstate] · [Final review][src-review]

### 3. Source shutdown needs a confirmed result

**Source review.** On the live Windows path, the agent acknowledges a shutdown request and schedules the operating system action after a delay. A later shutdown error is logged. The reviewed sequence advances to preparation after the request succeeds.

I found no independent confirmation of source isolation in this sequence. Test delayed and failed shutdown before relying on automatic takeover. No incident was observed during this review. [Shutdown request][src-shutdown] · [Stage execution][src-sequence] · [Target preparation][src-stage]

### 4. Recovery changes once the target takes over

**Boundary.** Updated agents restore only services stopped for an eligible attempt. The same live target can request recovery of its own failed final drive pass before shutdown or target preparation. VM rollback and reverse replication are separate paths.

After takeover, establish which host owns production writes. Isolate the replacement, account for new data and use the appropriate rollback or failback procedure before restoring the original identity. [Final copy recovery][src-safecopy] · [Service restoration][src-restore] · [VM rollback][src-rb] · [Agent failback][src-reverse]

## Acceptance tests for the next changes

### 01  Make the service review truthful

Use the saved selections for each chosen source when checking the plan. Flag only the sources that are missing a decision. A deliberate choice to stop nothing should be explicit.

**Pass condition.** Pass single-source, mixed Windows and Linux, partly selected, empty and older-agent cases. The summary, Recheck, exported checklist and saved job must agree. [Service review][src-wizreview] · [Review controls][src-wizardchecks] · [Per-source choices][src-bulk]

### 02  Use one readiness decision

Evaluate the ten checks below for the exact job, destination and attempt. Each result needs a status, source, observed time, expiry and corrective action. Keep warnings and approved exceptions distinct from passes.

**Pass condition.** Changing the target, drive map, network settings or service plan invalidates affected results. Required errors, missing evidence and stale checks cannot produce Ready. Immediate, scheduled and bulk cutovers agree. [Cutover controls][src-ready] · [SQL and DC checks][src-rolecheck] · [Final review][src-review]

### 03  Prove the original server is isolated

Treat a shutdown request as pending. Confirm the source is off or reliably isolated before activating the replacement with its production identity. Loss of connectivity alone is inconclusive.

**Pass condition.** Delay or reject shutdown, interrupt the console and restart the receiver. The replacement must stay isolated if the source could still be active. Preserve a recoverable attempt record. [Shutdown request][src-shutdown] · [Target preparation][src-stage] · [Stage execution][src-sequence]

### 04  Run the paired Windows rehearsal

Use two disposable Windows systems and an isolated client. Start the rehearsal alongside readiness work. Capture the baseline, exercise failure paths, complete a clean cutover, then rehearse rollback.

**Pass condition.** Retain hashes, permissions, service states, identity, DNS, application and client evidence. Reconcile writes made after takeover. Compare projected downtime to the actual client outage. [Windows service test][src-native] · [NTFS test][src-ntfs] · [Windows runbook][src-livebook] · [VM rollback][src-rb]

### How the shared decision should work

Record the job revision, target, attempt, check time, expiry, evidence and operator. Give each check a clear outcome. Track warnings, required failures, missing evidence, non-applicable checks and approved exceptions separately. Save an owner, reason and expiration for exceptions. Require a new evaluation after a material change or before a scheduled or bulk run.

| Section 7.1 check | Current coverage | Recommended decision rule | Evidence |
| --- | --- | --- | --- |
| Initial copy | Copy completion and recovery points are tracked. | Require a usable recovery point for every included disk and drive. | [Copy state][src-seed] · [Dashboard states][src-allstate] |
| Latest sync | Last successful times and errors are available. | A failed latest attempt must remain visible even if an older copy succeeded. | [Change monitoring][src-monitor] · [Round counters][src-jobstate] |
| Outstanding replication | Age thresholds and observed NTFS paths exist. | Compare known backlog and age with policy. Show an unknown result if coverage is incomplete. | [Change monitoring][src-monitor] · [Dashboard states][src-allstate] |
| Destination storage | Capacity, claims, identity and selected permission checks exist. | Re-read the exact target and reject a changed or undersized destination. | [Job checks][src-pre] · [Disk verification][src-diskrule] |
| Network mapping | Live IPv4 selections and VM switches have their own checks. | Bind approval to the current adapter set, IP plan, DNS preview and target identity. | [Live IPv4 mapping][src-net] · [Final review][src-review] |
| Service plan | The picker is per source. The wizard check uses an older field. | Show each server’s explicit selection or a reviewed no-stop decision. Refresh dependencies. | [Service review][src-wizreview] · [Stop order][src-svcplan] |
| Test failover | VM tests and scheduled replica checks exist. An ended test alone is insufficient. | Record a passed test on the current configuration or a scoped, approved exception. | [Replica tests][src-isolated] · [Test completion][src-teststatus] |
| Application validation | Selected roles have automated checks. Other tasks remain manual. | Record an application-specific success criterion before cutover and verify it again from a client afterward. | [SQL and DC checks][src-rolecheck] · [Follow-up checks][src-post] |
| Rollback plan | Some VM moves record a recovery path. Agent failback differs. | Confirm a usable recovery point, authority to revert and a plan for writes made after takeover. | [VM rollback][src-rb] · [Agent failback][src-reverse] |
| Operator authorization | Typed or checked confirmation and DNS approval exist. | Tie the authorization to the attempt and the evidence reviewed. Invalidate it on material changes. | [Explicit approval][src-confirm] · [DNS approvals][src-dns] |

### Isolated Windows rehearsal

Use two disposable Windows hosts and a separate client on an isolated network. Existing service and NTFS tests provide component evidence. [Verification record][src-v] · [Windows service test][src-native] · [NTFS test][src-ntfs]

| Stage | Required evidence |
| --- | --- |
| Baseline | Record both identities, addresses, service states, file hashes, permissions, shares, disk assignments and a recoverable checkpoint. |
| Before takeover | Exercise cancellation and failed final copies. Confirm reverse restart order, leave pre-stopped services off and make an incomplete recovery visible after reopening the console. |
| During handoff | Delay or fail shutdown, restart each agent separately, simulate a failed boot and interrupt network changes. Confirm that two active machines cannot claim the same production identity. |
| After startup | Verify DNS, approved address assignments, named SQL or another representative application, shares, permissions and a real read and write from the test client. |
| Rollback | Create a traceable test write on the replacement. Account for it before reverting. Prove exclusive identity, restored access and a consistent application state. |
| Evidence | Capture the last successful source transaction and first successful replacement transaction. Compare actual interruption with the approved forecast. Retain results, errors, exceptions and both closeout reports. |

## Progress against the supplied roadmap

These are counts of the 308 original checkboxes. They include tests, maintenance and research. They have unequal effort and overlap, so the counts do not measure percent complete. I compared the published source and recorded test results against the attached roadmap. I also replayed the 3.5.77 wizard offline with fictional servers. I did not run a paired-host cutover, production rollback or a new full Windows test suite.

**Available**. I found the capability or a completed task within the stated scope. This is not certification across all methods.

**Partial**. Only some methods, controls or tests meet the requirement, or a remaining defect limits coverage.

**Gap**. I did not find the requested behavior in the reviewed path, or the issue is still unresolved.

**Needs proof**. The evidence needed to verify the requirement is missing. The feature might already exist.

| Area | Available | Partial | Gap | Needs proof | Total | Priority |
| --- | --- | --- | --- | --- | --- | --- |
| 3. Recovery of earlier work | 7 | 3 | 0 | 0 | 10 | The 18 affected files were preserved. Service integration shipped separately from its documentation. |
| 5. Migration configuration | 33 | 46 | 5 | 4 | 88 | Use the existing six steps. Add resumable drafts, invalidate dependent settings and show a final identity summary. |
| 6. Replication and monitoring | 21 | 19 | 1 | 0 | 41 | Keep the first copy, ongoing activity and the last full comparison distinct. Make data age and missing measurements explicit. |
| 7. Cutover and automation | 22 | 31 | 3 | 0 | 56 | Unify readiness first. Then enforce source isolation and capture application and rollback evidence. |
| 8. Management and reporting | 21 | 20 | 2 | 0 | 43 | Connect existing inventory, runbooks, comparison and history to one job and separate engineering from client reports. |
| 9. Replication engine research | 2 | 14 | 4 | 1 | 21 | Measure source reads, transfer bytes and target writes independently. Keep continuous capture separate. |
| 10. Windows lab verification | 1 | 18 | 0 | 22 | 41 | Component checks exist. Prove the complete move and rollback on disposable hosts before claiming operational readiness. |
| 11. Release maintenance | 6 | 1 | 1 | 0 | 8 | Documentation is current. Automatic creation of the review request still fails. |
| **Total** | 113 | 152 | 16 | 27 | 308 |  |

## Twelve development batches

The rows follow the original order. Batches 4 and 5 can use the lab in batch 9 as development proceeds. Keep the continuous write capture study in batch 12 separate from file synchronization.

| Batch | Assessment | Current position | Next step | Evidence |
| --- | --- | --- | --- | --- |
| 1. Preserve interrupted work | Available | The original 14 edits and four new files were preserved on a separate local branch. The earlier working copy is intact. | Do not reapply those older files to current main. | [Service integration][src-pr888] · [Integration record][src-handoff] |
| 2. Finish the pending release | Available | 3.5.74 shipped. Three subsequent releases are verified through 3.5.77. | Keep the existing Windows-first release sequence. | [Windows 3.5.77][src-shipped] · [Signing and updater][src-verify] |
| 3. Finish service recovery | Partial | Source selection, dependencies, recovery and protection shipped. The review can still report an empty selection. | Fix the review mismatch. Distinguish source stop choices from target startup actions and record each outcome. | [Service review][src-wizreview] · [Source service fields][src-svc] |
| 4. Unify migration readiness | Partial | The job editor, wizard, agent and VM plans evaluate different subsets of evidence. | Use the same result in the job, checklist, scheduled run, bulk command and final authorization. | [Cutover controls][src-ready] · [Final review][src-review] · [SQL and DC checks][src-rolecheck] |
| 5. Complete cutover and rollback | Partial | A live Windows sequence and VM rollback already exist. Their failure boundaries differ. | Confirm exclusive identity ownership, then validate applications and rehearse rollback after new writes. | [Stage execution][src-sequence] · [Shutdown request][src-shutdown] · [VM rollback][src-rb] |
| 6. Expand monitoring | Partial | Initial copy, observed paths, recovery age, rates and history are visible. | Add outstanding bytes where measurable, last full comparison, age and confidence. Unknown must stay unknown. | [Change monitoring][src-monitor] · [Journal watch][src-watch] |
| 7. Finish replication settings | Partial | Common scheduling, retry, compression, bandwidth and fallback controls exist. | Document capabilities by method, use standard defaults and explain unavailable advanced controls. | [Job editor][src-jobedit] · [File comparison][src-jcopy] |
| 8. Improve job management | Partial | The dashboard already combines jobs, state, actions and details. | Use one shared readiness decision and link directly to the specific failed check for that job. | [Bulk actions][src-allguide] · [Job details][src-panel] |
| 9. Rehearse a Windows move | Needs proof | Native service and NTFS tests passed. There is no paired-host acceptance record. | Begin early. Inject failures before and after takeover, then repeat a clean migration and a rollback. | [Verification record][src-v] · [Windows service test][src-native] · [NTFS test][src-ntfs] |
| 10. Compare both servers | Partial | Inventory package comparison already covers many datasets. ACL checks are separate. | Add missing mappings, mount points and effective permissions. Mark incompatible and unverified items explicitly. | [Inventory comparison][src-compare] · [Live copy review][src-checkguide] |
| 11. Generate closeout reports | Partial | Branded exports, migration history and runbooks exist. | Generate an engineering record and a client summary from the same evidence. Include exceptions and actual downtime. | [History report][src-stats] · [Report formats][src-repformat] |
| 12. Evaluate continuous write capture | Gap | Changed chunks, journal checks and sparse range work are available. Per-write capture remains separate. | Benchmark allocation-heavy changes first. Establish a measurable benefit before planning a driver. | [Block tracking][src-track] · [Changed file test][src-sizechunks] · [Tracking issue][src-engine] |

## Completion criteria from section 16

| Outcome | Assessment | What the evidence supports | Evidence |
| --- | --- | --- | --- |
| 1. Select a source server | Available | The guided entry covers both VM and agent sources. | [Wizard steps][src-wizard] |
| 2. Select a migration method | Available | Multiple transfer methods and specific workload routes are available. | [Wizard steps][src-wizard] · [Specialized routes][src-route] |
| 3. Select a destination | Available | The available destinations depend on source and method. | [Wizard steps][src-wizard] |
| 4. Configure disks and network adapters | Partial | Disk proposals and static IPv4 pairings work on selected paths. Coverage varies. | [Receiver mapping][src-wizmap] · [Live IPv4 mapping][src-net] |
| 5. Configure replication | Available | Job schedule, bandwidth, compression and verification choices exist. | [Job editor][src-jobedit] |
| 6. Configure application service handling | Partial | Source selection and recovery shipped. A wizard finding is wrong and target startup remains method-specific. | [Service review][src-wizreview] · [VM actions][src-vmact] |
| 7. Validate migration readiness | Partial | Several partial decisions exist. No combined decision was found across all entry points. | [Cutover controls][src-ready] · [Final review][src-review] |
| 8. Resolve configuration issues | Partial | Corrective links and limited repair exist. Exceptions and their resolution history are incomplete. | [Job checks][src-pre] · [Live copy review][src-checkguide] |
| 9. Start initial synchronization | Available | Supported job paths can start an initial copy. | [Bulk actions][src-allguide] |
| 10. Monitor ongoing replication | Available | Ongoing transfer status, health, pending paths and history exist. Backlog measurement is incomplete. | [Change monitoring][src-monitor] · [Timing and exports][src-hguide] |
| 11. Perform test failover | Partial | Supported hosts can test replicas. Confirm the outcome against the same job and destination. | [Failover guidance][src-targettest] · [Replica tests][src-isolated] |
| 12. Review estimated downtime | Available | A four-phase estimate presents a range and confidence. | [Timing and exports][src-hguide] |
| 13. Execute controlled production cutover | Partial | A staged sequence exists. Confirm isolation and prove safe completion on a live paired test. | [Stage execution][src-sequence] · [Shutdown request][src-shutdown] |
| 14. Verify application functionality | Partial | Role checks and a manual checklist exist. An end-user transaction has not been demonstrated. | [Follow-up checks][src-post] · [SQL and DC checks][src-rolecheck] |
| 15. Recover or roll back when required | Partial | Eligible pre-shutdown recovery and some VM rollback are present. Full failback needs proof after new writes. | [Final copy recovery][src-safecopy] · [Agent failback][src-reverse] |
| 16. Generate complete engineering documentation | Partial | Available exports are still separate. Assemble the complete job record with approval and exception history. | [History report][src-stats] · [Replication runbook][src-runbook] |
| 17. Generate a client-facing completion report | Gap | No distinct complete client acceptance package was identified. Existing branded reports provide the starting point. | [Report formats][src-repformat] · [Copy verification][src-verifycopy] |

## Release and branch follow-up

The application, release files, tests and workflows match between the released source [b272030](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b272030b91a5d129f16c4471afe3f1745af92878) and the reviewed branch tips. Preserve the previous 18-file snapshot separately. Avoid replaying it over newer code.

Windows 3.5.77 took 9 minutes 21 seconds to reach public verification, 81 seconds over the upper target. Keep validation, release notes, signing, installation checks, public download and updater verification. Run guide, screenshot and tour updates after Windows publication. [3.5.77 checks][src-ci77] · [Signing and updater][src-verify] · [Verification record][src-v]

GitHub denied the automated pull request after the tour checks passed. The updated guide and 32 tour captures were merged separately. Add a tested fallback that hands the completed branch to a reviewer. [3.5.73 documentation job][src-oldwf] · [Documentation job][src-wf] · [Latest documentation][src-pr897]

| Open requests | Current assessment | Suggested follow-up | Evidence |
| --- | --- | --- | --- |
| #845 and #848 | Both are still open. The merged #850 explicitly includes the reviewed cutover settings and server disk mapping commits. These features are already part of 3.5.71. | Compare the final changes for unique work, then retire duplicates. Do not merge both branches again. | [#845][src-n845] · [#848][src-n848] · [Integrated wizard work][src-pr850] |
| #853 | The older 3.5.69 verification record remains open. | Preserve any missing test scope and release evidence without replacing newer handoff entries. | [#853][src-n853] · [Verification record][src-v] |
| #869 | The published UI already checks the sign-in waiting flag and focuses a missing client ID. That matches the main behavior in the older request. | Compare the remaining changes and test mail separately. Sign-in and live message delivery are different checks. | [#869][src-n869] · [Sign-in handling][src-mail] |
| #881 | Idle check text can still repeat under a drive badge. The 3.5.77 Healthy change addresses a separate message. | Reproduce the idle state and review the display-only change separately from migration readiness. | [#881][src-n881] · [Idle drive line][src-idle] |

## Item register

Line numbers and requirements come from "SIMM - Migration and Replication Development Roadmap.md". A gap reflects the implementation reviewed. A missing test record is tracked separately. The tables above overlap with this register and do not increase its total.

### 3.5 Required Recovery Tasks

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 99 | Preserve all relevant uncommitted changes | Available | All 14 tracked edits and four new files were preserved separately before integration. The original working copy remains on its older base. | [Service integration][src-pr888] · [Integration record][src-handoff] |
| 100 | Preserve all relevant untracked files | Available | All 14 tracked edits and four new files were preserved separately before integration. The original working copy remains on its older base. | [Service integration][src-pr888] · [Integration record][src-handoff] |
| 101 | Compare interrupted development against current main | Available | Compared the preserved work with both current branches and the overlapping requests. The two branch tips match. | [Integrated wizard work][src-pr850] · [Service integration][src-pr888] |
| 102 | Compare against release/next and active pull requests | Available | Compared the preserved work with both current branches and the overlapping requests. The two branch tips match. | [Integrated wizard work][src-pr850] · [Service integration][src-pr888] |
| 103 | Identify overlapping implementations | Available | Compared the preserved work with both current branches and the overlapping requests. The two branch tips match. | [Integrated wizard work][src-pr850] · [Service integration][src-pr888] |
| 104 | Integrate the service management changes | Available | The service work shipped in 3.5.76 and remains in 3.5.77. | [Service integration][src-pr888] · [Service release][src-pr889] |
| 105 | Resolve compatibility issues | Partial | Manual entry supports earlier agents. Automatic recovery still requires matched capabilities. A full mixed-version matrix is outstanding. | [Final pass tests][src-finaltest] · [Service guide][src-sguide] |
| 106 | Preserve existing migration functionality | Partial | Regression tests passed on the integrated source. A complete two-host rehearsal is still missing. | [Verification record][src-v] · [Windows validation][src-ci] |
| 107 | Repeat all relevant validation | Partial | Regression tests passed on the integrated source. A complete two-host rehearsal is still missing. | [Verification record][src-v] · [Windows validation][src-ci] |
| 108 | Separate documentation changes from Windows publication | Available | Release verification preceded the separate guide, demo and tour changes. | [Signing and updater][src-verify] · [Guide and demo][src-pr895] · [Latest documentation][src-pr897] |

### 5.1 Unified Migration Wizard

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 189 | Complete unified nine-step workflow | Partial | Six visible steps guide the operator. Some methods hand off to other tools. Close the functional gaps before adding more screens. | [Wizard steps][src-wizard] · [Specialized routes][src-route] |
| 190 | Save incomplete migration configurations | Gap | Saved profiles and plan IDs exist. No complete, resumable draft of an unfinished cross-method job was identified. | [Saved defaults][src-profile] · [Source selection][src-wizstore] · [Saved plan][src-wizplan] |
| 191 | Resume previously saved configurations | Gap | Saved profiles and plan IDs exist. No complete, resumable draft of an unfinished cross-method job was identified. | [Saved defaults][src-profile] · [Source selection][src-wizstore] · [Saved plan][src-wizplan] |
| 192 | Preserve settings when navigating between steps | Partial | The wizard keeps session state. Test backtracking and changes of target for each migration method. | [Wizard steps][src-wizard] · [Receiver mapping][src-wizmap] |
| 193 | Automatically revalidate dependent settings | Partial | Changing a receiver or adapter can invalidate earlier choices. Broader dependency checks and specific explanations are still needed. | [Job checks][src-pre] · [Adapter preview][src-netui] |
| 194 | Identify invalidated configuration choices | Partial | Changing a receiver or adapter can invalidate earlier choices. Broader dependency checks and specific explanations are still needed. | [Job checks][src-pre] · [Adapter preview][src-netui] |
| 195 | Provide a complete configuration summary | Partial | Review summarizes the job and links back to steps. The service check contradicts the summary in the tested agent route. | [Service review][src-wizreview] · [Review controls][src-wizardchecks] |
| 196 | Support editing existing migration jobs | Available | Existing replication jobs can be edited through Change, subject to job state. | [Cutover controls][src-ready] · [Service guide][src-sguide] |
| 197 | Maintain consistency across migration methods | Partial | The entry points are shared. The steps, evidence and completion behavior still vary by method. | [Specialized routes][src-route] · [Wizard steps][src-wizard] |
| 198 | Preserve existing replication methods | Available | The agent, VM, file, image and restored-copy paths remain available. | [Wizard steps][src-wizard] · [Windows server moves][src-wguide] |

### 5.3 Comprehensive Migration Validation

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 224 | Available destination capacity | Available | Capacity, missing destinations and duplicate assignments are checked on supported mappings. Unconfirmed capacity is identified separately. | [Job checks][src-pre] · [Receiver mapping][src-wizmap] |
| 225 | Missing destination volumes | Available | Capacity, missing destinations and duplicate assignments are checked on supported mappings. Unconfirmed capacity is identified separately. | [Job checks][src-pre] · [Receiver mapping][src-wizmap] |
| 226 | Destination disk conflicts | Available | Capacity, missing destinations and duplicate assignments are checked on supported mappings. Unconfirmed capacity is identified separately. | [Job checks][src-pre] · [Receiver mapping][src-wizmap] |
| 227 | Disk partition compatibility | Partial | VM and boot preparation paths cover some layouts and firmware. Add a consistent disk and boot compatibility verdict to each applicable job. | [VM volume checks][src-vmvol] · [VM migration][src-vmdeploy] · [Windows stages][src-live] |
| 228 | Boot mode compatibility | Partial | VM and boot preparation paths cover some layouts and firmware. Add a consistent disk and boot compatibility verdict to each applicable job. | [VM volume checks][src-vmvol] · [VM migration][src-vmdeploy] · [Windows stages][src-live] |
| 229 | BIOS and UEFI compatibility | Partial | VM and boot preparation paths cover some layouts and firmware. Add a consistent disk and boot compatibility verdict to each applicable job. | [VM volume checks][src-vmvol] · [VM migration][src-vmdeploy] · [Windows stages][src-live] |
| 230 | Dynamic and spanned disks | Partial | The wizard warns about spanned, striped, mirrored or LVM members. Verify the full set and boot behavior on representative layouts. | [Drive review][src-disc] · [Block tracking][src-track] |
| 231 | Filesystem compatibility | Partial | Filesystem-specific tracking and fallback exist. Expose an explicit compatibility result for every source and target volume. | [Block tracking][src-track] · [File comparison][src-jcopy] |
| 232 | Mount points | Needs proof | Drive assignments are visible. Prove nested mount point preservation and path conflicts before marking this checked. | [Drive destinations][src-disk] · [Windows server moves][src-wguide] |
| 233 | Hard links | Partial | Some copy paths handle links. Validate hard links, reparse points and unsupported cases as named preflight results. | [Link handling][src-links] · [File comparison][src-jcopy] |
| 234 | Reparse points | Partial | Some copy paths handle links. Validate hard links, reparse points and unsupported cases as named preflight results. | [Link handling][src-links] · [File comparison][src-jcopy] |
| 235 | BitLocker status | Partial | VM checks surface encrypted volumes. Coverage of every agent and restored-copy route remains unverified. | [VM volume checks][src-vmvol] · [VM migration][src-vmdeploy] |
| 236 | Storage provisioning compatibility | Partial | Capacity and placement checks exist. Confirm provisioning constraints for each destination type. | [Drive destinations][src-disk] · [VM checks][src-vmcheck] |
| 240 | Network adapter availability | Available | Active source adapters can be paired with connected target adapters and reviewed on the live Windows path. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |
| 241 | Network adapter mapping | Available | Active source adapters can be paired with connected target adapters and reviewed on the live Windows path. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |
| 242 | Duplicate IP address detection | Partial | The code checks the selected target and address settings. It cannot establish network-wide uniqueness or routability. | [Live IPv4 mapping][src-net] |
| 243 | Subnet compatibility | Partial | The code checks the selected target and address settings. It cannot establish network-wide uniqueness or routability. | [Live IPv4 mapping][src-net] |
| 244 | Default gateway configuration | Available | Live static IPv4 checks include gateway and DNS validation. DNS record changes use a separate approved preview. | [Live IPv4 mapping][src-net] · [DNS approvals][src-dns] |
| 245 | DNS configuration | Available | Live static IPv4 checks include gateway and DNS validation. DNS record changes use a separate approved preview. | [Live IPv4 mapping][src-net] · [DNS approvals][src-dns] |
| 246 | Virtual switch availability | Available | VM planning checks the available switches and identifies missing mappings. | [Switch mapping][src-vmnetwork] · [VM checks][src-vmcheck] |
| 247 | VLAN configuration where supported | Partial | Supported VM routes have VLAN choices. Check the effective destination VLAN and connectivity in the lab. | [Switch mapping][src-vmnetwork] · [Saved defaults][src-profile] |
| 248 | Source and destination connectivity | Available | Receiver and source checks report reachability and distinguish an unconfirmed connection. | [Job checks][src-pre] · [Drive review][src-disc] |
| 252 | Operating system compatibility | Partial | Workload-specific checks exist. A unified operating system support decision is incomplete. | [VM checks][src-vmcheck] · [Role preflight][src-roles] |
| 253 | CPU compatibility | Partial | VM sizing and placement are available. Confirm CPU features and actual memory headroom across target types. | [Drive sizing][src-volsize] · [Job placement][src-location] |
| 254 | Memory requirements | Partial | VM sizing and placement are available. Confirm CPU features and actual memory headroom across target types. | [Drive sizing][src-volsize] · [Job placement][src-location] |
| 255 | Driver compatibility | Partial | Target-specific driver handling exists. Verify the boot driver set before authorizing takeover. | [Guest drivers][src-guest] · [Target preparation][src-stage] |
| 256 | Pending reboot detection | Partial | The domain controller route checks for a pending restart. Apply an equivalent check to other relevant Windows jobs. | [DC restart check][src-dc] |
| 257 | Domain membership | Partial | Directory and identity tools exist. Require a final job-level computer account, name and IP conflict decision. | [Role preflight][src-roles] · [Post-move identity][src-vmbackup] |
| 258 | Computer identity conflicts | Partial | Directory and identity tools exist. Require a final job-level computer account, name and IP conflict decision. | [Role preflight][src-roles] · [Post-move identity][src-vmbackup] |
| 259 | Required Windows components | Partial | Host and role checks cover selected Windows components. Expand the compatibility matrix by method. | [Drive review][src-disc] · [Role preflight][src-roles] |
| 263 | Source agent health | Available | Source and receiver checks display connectivity and operational state. | [Agents and versions][src-agent] · [Job checks][src-pre] |
| 264 | Destination agent health | Available | Source and receiver checks display connectivity and operational state. | [Agents and versions][src-agent] · [Job checks][src-pre] |
| 265 | Agent version compatibility | Partial | Versions and updates are visible. A capability decision for every required cutover action still needs testing. | [Agents and versions][src-agent] · [Final pass tests][src-finaltest] |
| 266 | Receiver availability | Available | The server wizard and job editor check the receiver and its destinations. | [Drive review][src-disc] · [Job checks][src-pre] |
| 267 | VSS writer health | Partial | Shadow copies and volume review exist. A fresh writer-by-writer health verdict is a distinct requirement. | [VSS processing][src-vss] · [Final review][src-review] |
| 268 | Change tracking availability | Partial | Tracking availability, delays and fallback are visible for supported file copies. Confirm before job approval. | [Change monitoring][src-monitor] · [Durable pending changes][src-journal] |
| 269 | Conflicting replication jobs | Partial | Destination claims and some conflicting jobs are checked. Prove conflicts across concurrent methods. | [Job checks][src-pre] · [Dashboard data][src-all] |
| 270 | Locked file handling | Available | File copies report open-file exceptions and include retry and shadow-copy handling. | [Windows server moves][src-wguide] · [Copy retry tests][src-voltest] |
| 271 | NTFS permissions | Available | Staged Windows files have permission and persistent share comparisons. Their scope does not cover every migration method. | [Live copy review][src-checkguide] · [File verification][src-vsgate] |
| 272 | Share permissions | Available | Staged Windows files have permission and persistent share comparisons. Their scope does not cover every migration method. | [Live copy review][src-checkguide] · [File verification][src-vsgate] |
| 273 | Application-specific requirements | Partial | SQL and domain controller checks exist. Other applications need explicit workload acceptance criteria. | [Role preflight][src-roles] · [SQL and DC checks][src-rolecheck] |

### 5.4 Graphical Disk and Volume Mapping

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 304 | Graphical source and destination disk mapping | Partial | Per-disk tables and previews are available. Physical and live-volume routes have different editors. | [Receiver mapping][src-wizmap] · [Job checks][src-pre] |
| 305 | Automatic disk matching | Available | Capacity-based suggestions and manual choices exist on supported routes. | [Receiver mapping][src-wizmap] · [Drive destinations][src-disk] |
| 306 | Manual disk matching | Available | Capacity-based suggestions and manual choices exist on supported routes. | [Receiver mapping][src-wizmap] · [Drive destinations][src-disk] |
| 307 | Match disks using capacity and volume labels | Partial | Capacity is used and volume details are shown. Consistent label-aware matching has not been established. | [Receiver mapping][src-wizmap] · [Drive destinations][src-disk] |
| 308 | Display used and available capacity | Available | Used and free space checks identify insufficient and unconfirmed capacity. | [Job checks][src-pre] · [Drive destinations][src-disk] |
| 309 | Identify insufficient capacity | Available | Used and free space checks identify insufficient and unconfirmed capacity. | [Job checks][src-pre] · [Drive destinations][src-disk] |
| 310 | Create new virtual disks where supported | Available | Supported receiver paths create VHDX files for selected disks. | [Windows server moves][src-wguide] · [VM migration][src-vmdeploy] |
| 311 | Specify virtual disk capacity | Partial | Sizing calculations exist. A consistent operator-selected capacity for each virtual disk is unconfirmed. | [Drive destinations][src-disk] · [Receiver mapping][src-wizmap] |
| 312 | Configure thin or fixed provisioning | Gap | No shared thin versus fixed provisioning selection was identified in the agent job editor. | [Receiver mapping][src-wizmap] · [Job checks][src-pre] |
| 313 | Exclude optional data volumes | Available | The operator can choose which disks and data drives to include on supported jobs. | [Job checks][src-pre] · [Windows server moves][src-wguide] |
| 314 | Preserve mount points | Needs proof | Verify nested mounts, changing drive letters and reparse targets after startup. | [Drive destinations][src-disk] · [Link handling][src-links] |
| 315 | Identify destructive destination changes | Available | The boot-media review names overwrite destinations and requires confirmation before submission. | [Service review][src-wizreview] · [Receiver mapping][src-wizmap] |
| 316 | Require confirmation when destination disks change | Available | The boot-media review names overwrite destinations and requires confirmation before submission. | [Service review][src-wizreview] · [Receiver mapping][src-wizmap] |
| 317 | Revalidate disk mappings before execution | Partial | Receiver checks and disk identity checks exist. Confirm changed hardware always invalidates the old approval. | [Disk verification][src-diskrule] · [Receiver mapping][src-wizmap] |

### 5.5 Network Adapter Mapping

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 325 | Graphical adapter mapping | Partial | Pairing tables and previews exist, with different controls on VM and Windows routes. | [Adapter preview][src-netui] · [Switch mapping][src-vmnetwork] |
| 326 | Automatic adapter matching | Available | The live Windows path supports automatic behavior and manual static IPv4 pairing. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |
| 327 | Manual adapter matching | Available | The live Windows path supports automatic behavior and manual static IPv4 pairing. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |
| 328 | Preserve source network configuration | Available | The source supplies the approved static IPv4 settings on the live Windows path. | [Live IPv4 mapping][src-net] |
| 329 | Retain destination network configuration | Needs proof | Keeping the source IP differs from retaining the target configuration. Demonstrate the latter in each supported method. | [Live IPv4 mapping][src-net] · [Service guide][src-sguide] |
| 330 | Specify custom network configuration | Partial | Static IPv4 pairing, IP changes and automatic DHCP behavior exist. A general per-adapter custom or DHCP editor was not established. | [Live IPv4 mapping][src-net] · [VM actions][src-vmact] · [Service guide][src-sguide] |
| 331 | Configure DHCP | Partial | Static IPv4 pairing, IP changes and automatic DHCP behavior exist. A general per-adapter custom or DHCP editor was not established. | [Live IPv4 mapping][src-net] · [VM actions][src-vmact] · [Service guide][src-sguide] |
| 332 | Configure static IPv4 settings | Partial | Static IPv4 pairing, IP changes and automatic DHCP behavior exist. A general per-adapter custom or DHCP editor was not established. | [Live IPv4 mapping][src-net] · [VM actions][src-vmact] · [Service guide][src-sguide] |
| 333 | Review IPv6 support | Needs proof | The reviewed explicit mapping contract is IPv4. Document how each method treats existing IPv6 settings. | [Live IPv4 mapping][src-net] |
| 334 | Disconnect selected adapters | Partial | VM routes offer switching and isolation. Confirm selective disconnect and port group options by platform. | [Switch mapping][src-vmnetwork] · [VM rollback][src-rb] |
| 335 | Assign virtual switches or port groups | Partial | VM routes offer switching and isolation. Confirm selective disconnect and port group options by platform. | [Switch mapping][src-vmnetwork] · [VM rollback][src-rb] |
| 336 | Detect conflicting mappings | Available | Static IPv4 mapping rejects duplicate choices, previews settings and rechecks the saved plan before preparation. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |
| 337 | Preview final destination network settings | Available | Static IPv4 mapping rejects duplicate choices, previews settings and rechecks the saved plan before preparation. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |
| 338 | Revalidate mappings before cutover | Available | Static IPv4 mapping rejects duplicate choices, previews settings and rechecks the saved plan before preparation. | [Live IPv4 mapping][src-net] · [Adapter preview][src-netui] |

### 5.6 Server Identity Configuration

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 342 | Preserve source hostname | Available | A whole-server move can bring the replacement up with the original server identity. | [Service guide][src-sguide] · [Windows stages][src-live] |
| 343 | Retain destination hostname | Gap | The common agent cutover plan does not expose a three-way choice of source, destination or new hostname. | [Saved settings][src-cutplan] · [Service guide][src-sguide] |
| 344 | Assign a new hostname | Gap | The common agent cutover plan does not expose a three-way choice of source, destination or new hostname. | [Saved settings][src-cutplan] · [Service guide][src-sguide] |
| 345 | Configure DNS record updates | Available | Supported Windows DNS changes have a preview, explicit approval and saved rollback records. | [DNS approvals][src-dns] |
| 346 | Review domain membership requirements | Partial | Identity guidance and manual isolation confirmation exist. Record a specific decision and evidence in the job. | [Post-move identity][src-vmbackup] · [Explicit approval][src-confirm] |
| 347 | Prepare source server isolation | Partial | Identity guidance and manual isolation confirmation exist. Record a specific decision and evidence in the job. | [Post-move identity][src-vmbackup] · [Explicit approval][src-confirm] |
| 348 | Prevent duplicate production identities | Partial | Supported VM paths isolate the replacement during rollback. A queued source shutdown alone does not prove exclusive ownership. | [Shutdown request][src-shutdown] · [Stage execution][src-sequence] · [VM rollback][src-rb] |
| 349 | Provide rollback configuration | Partial | Saved recovery records and cutover summaries exist. Add one final before-and-after identity view with an executable recovery plan. | [VM rollback][src-rb] · [Saved settings][src-cutplan] · [Readiness summary][src-planview] |
| 350 | Display final identity configuration before execution | Partial | Saved recovery records and cutover summaries exist. Add one final before-and-after identity view with an executable recovery plan. | [VM rollback][src-rb] · [Saved settings][src-cutplan] · [Readiness summary][src-planview] |

### 6.1 Separate Initial Synchronization and Live Replication

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 393 | Separate initial copy and ongoing replication progress | Available | The job distinguishes the first copy from ongoing rounds. Ongoing replication includes per-drive observations. | [Initial copy and rates][src-prog] · [Change monitoring][src-monitor] |
| 394 | Display pending change count | Partial | NTFS watch shows observed paths, including unknown or minimum counts. It is a bounded sample. | [Change monitoring][src-monitor] · [Journal watch][src-watch] |
| 395 | Display estimated outstanding data | Gap | Last batch bytes are visible. I found no reliable estimate of the remaining file backlog in bytes. | [Journal watch][src-watch] · [Change monitoring][src-monitor] |
| 396 | Display replication lag | Available | The dashboard uses the recovery point and oldest applicable drive time. The job shows last successful copies. | [Dashboard data][src-all] · [Dashboard states][src-allstate] · [Change monitoring][src-monitor] |
| 397 | Display current transfer speed | Available | Transfer rates appear while data moves. An idle check is distinguished from a transfer. | [Initial copy and rates][src-prog] · [Dashboard data][src-all] |
| 398 | Display historical transfer speed | Partial | Per-run bytes and time are saved. A consistent historical rate series is still needed. | [History store][src-history] · [History report][src-stats] |
| 399 | Display last successful synchronization | Available | The dashboard uses the recovery point and oldest applicable drive time. The job shows last successful copies. | [Dashboard data][src-all] · [Dashboard states][src-allstate] · [Change monitoring][src-monitor] |
| 400 | Display last full reconciliation | Partial | The application distinguishes successful passes from quick checks. Expose a separate, explicit last full reconciliation timestamp. | [Drive copy state][src-pstate] · [Journal watch][src-watch] |
| 401 | Display active change tracking method | Partial | Tracking detail and verification results exist. Consolidate effective method, fallback, scope and age into the job. | [Change monitoring][src-monitor] · [Live copy review][src-checkguide] |
| 402 | Display verification status | Partial | Tracking detail and verification results exist. Consolidate effective method, fallback, scope and age into the job. | [Change monitoring][src-monitor] · [Live copy review][src-checkguide] |
| 403 | Display estimated final synchronization time | Available | The first estimate phase covers the final copy with time ranges and confidence. | [Downtime model][src-est] · [Timing and exports][src-hguide] |
| 404 | Identify stale or unavailable metrics | Partial | Unavailable counts and some stale estimates are marked. Require consistent timestamps and expiry for every readiness input. | [Change monitoring][src-monitor] · [Timing evidence][src-historyest] |
| 405 | Ensure quick copies do not reset full reconciliation timestamps | Available | Quick updates preserve regular copy timestamps. The watch cursor is separate from a confirmed regular pass. | [Journal watch][src-watch] · [Watch tests][src-watchtest] |

### 6.2 Advanced Replication Settings

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 433 | Confirm existing controls across all migration methods | Partial | Intervals, compression, throttling and checks exist. The standard and advanced choices differ by method. Document unsupported combinations. | [Job editor][src-jobedit] · [Job settings][src-job] · [Windows server moves][src-wguide] |
| 434 | Implement missing applicable controls | Partial | Intervals, compression, throttling and checks exist. The standard and advanced choices differ by method. Document unsupported combinations. | [Job editor][src-jobedit] · [Job settings][src-job] · [Windows server moves][src-wguide] |
| 435 | Preserve backward compatibility | Partial | Manual fallback and old-agent handling are present. Verify the version combinations required for unattended recovery. | [Final pass tests][src-finaltest] · [Agents and versions][src-agent] |
| 436 | Explain unavailable options | Partial | Intervals, compression, throttling and checks exist. The standard and advanced choices differ by method. Document unsupported combinations. | [Job editor][src-jobedit] · [Job settings][src-job] · [Windows server moves][src-wguide] |
| 437 | Identify change tracking failures | Available | A gap defers quick updates to the regular comparison. The next full comparison and the final pass retain their verification role. | [Durable pending changes][src-journal] · [File comparison][src-jcopy] · [Change monitoring][src-monitor] |
| 438 | Automatically fall back to full comparison when required | Available | A gap defers quick updates to the regular comparison. The next full comparison and the final pass retain their verification role. | [Durable pending changes][src-journal] · [File comparison][src-jcopy] · [Change monitoring][src-monitor] |
| 439 | Report fallback behavior to the operator | Available | A gap defers quick updates to the regular comparison. The next full comparison and the final pass retain their verification role. | [Durable pending changes][src-journal] · [File comparison][src-jcopy] · [Change monitoring][src-monitor] |
| 440 | Verify interrupted transfer recovery | Partial | Interrupted full reads and file checkpoints have focused tests. Restart both peers during transfer and compare the resulting files. | [Resume tests][src-rt] · [Resume records][src-resume] · [Transfer checkpoints][src-jobrun] |
| 441 | Validate behavior with older agents | Partial | Manual fallback and old-agent handling are present. Verify the version combinations required for unattended recovery. | [Final pass tests][src-finaltest] · [Agents and versions][src-agent] |

### 6.3 Job Management Dashboard

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 467 | Overview | Available | The common dashboard has a job overview, state, transfer detail and contextual actions. | [Job details][src-panel] · [Bulk actions][src-allguide] |
| 468 | Replication | Available | The common dashboard has a job overview, state, transfer detail and contextual actions. | [Job details][src-panel] · [Bulk actions][src-allguide] |
| 469 | Disks and volumes | Available | Per-drive status and Drive Inspector are available for applicable jobs. | [Job details][src-panel] · [Windows server moves][src-wguide] |
| 470 | Networking | Partial | Network choices, cutover settings, job checks and logs exist in linked views. One consistent details pane remains unfinished. | [Job details][src-panel] · [Readiness summary][src-planview] · [Job checks][src-pre] |
| 471 | Cutover | Partial | Network choices, cutover settings, job checks and logs exist in linked views. One consistent details pane remains unfinished. | [Job details][src-panel] · [Readiness summary][src-planview] · [Job checks][src-pre] |
| 472 | Validation | Partial | Network choices, cutover settings, job checks and logs exist in linked views. One consistent details pane remains unfinished. | [Job details][src-panel] · [Readiness summary][src-planview] · [Job checks][src-pre] |
| 473 | Events and logs | Partial | Network choices, cutover settings, job checks and logs exist in linked views. One consistent details pane remains unfinished. | [Job details][src-panel] · [Readiness summary][src-planview] · [Job checks][src-pre] |
| 474 | History | Available | History is reachable for a selected job or server and for an individual drive. | [Timing and exports][src-hguide] |
| 478 | Start | Available | Create, start, pause, resume and sync are available for supported states. The UI explains several unavailable actions. | [Bulk actions][src-allguide] · [Cutover controls][src-ready] |
| 479 | Pause | Available | Create, start, pause, resume and sync are available for supported states. The UI explains several unavailable actions. | [Bulk actions][src-allguide] · [Cutover controls][src-ready] |
| 480 | Resume | Available | Create, start, pause, resume and sync are available for supported states. The UI explains several unavailable actions. | [Bulk actions][src-allguide] · [Cutover controls][src-ready] |
| 481 | Sync now | Available | Create, start, pause, resume and sync are available for supported states. The UI explains several unavailable actions. | [Bulk actions][src-allguide] · [Cutover controls][src-ready] |
| 482 | Verify | Partial | Copy verification and rechecking are available by method. They do not constitute one action to refresh every readiness input. | [Live copy review][src-checkguide] · [Copy verification][src-verifycopy] · [Review controls][src-wizardchecks] |
| 483 | Revalidate | Partial | Copy verification and rechecking are available by method. They do not constitute one action to refresh every readiness input. | [Live copy review][src-checkguide] · [Copy verification][src-verifycopy] · [Review controls][src-wizardchecks] |
| 484 | Edit migration | Available | Change opens a saved replication job. Availability depends on its state. | [Cutover controls][src-ready] · [Service guide][src-sguide] |
| 485 | Test cutover | Available | Test and production cutover actions exist for eligible jobs and plans. Support varies by destination. | [Bulk actions][src-allguide] · [Failover guidance][src-targettest] |
| 486 | Cut over | Available | Test and production cutover actions exist for eligible jobs and plans. Support varies by destination. | [Bulk actions][src-allguide] · [Failover guidance][src-targettest] |
| 487 | Roll back | Partial | Automated VM recovery and some failback workflows exist. Other situations need guided recovery. | [VM rollback][src-rb] · [Agent failback][src-reverse] · [Rollback guide][src-rbguide] |
| 488 | Export report | Available | A single migration or the combined history can be exported in four formats. | [Timing and exports][src-hguide] |

### 7.1 Automated Cutover Readiness

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 519 | Consolidate readiness checks | Partial | Readiness summaries exist. Copy state, role checks and the final review do not form one shared decision across routes. | [Readiness summary][src-planview] · [Cutover controls][src-ready] · [SQL and DC checks][src-rolecheck] |
| 520 | Identify blocking errors | Available | Errors, warnings and unknown results are distinguished. Blocking errors prevent the wizard from starting. | [Review controls][src-wizardchecks] · [Job checks][src-pre] |
| 521 | Identify warnings | Available | Errors, warnings and unknown results are distinguished. Blocking errors prevent the wizard from starting. | [Review controls][src-wizardchecks] · [Job checks][src-pre] |
| 522 | Identify incomplete checks | Available | Errors, warnings and unknown results are distinguished. Blocking errors prevent the wizard from starting. | [Review controls][src-wizardchecks] · [Job checks][src-pre] |
| 523 | Identify stale validation results | Partial | Some changed destinations and DNS approvals are detected. Every required result needs age and invalidation rules. | [Job checks][src-pre] · [Final review][src-review] |
| 524 | Provide corrective actions | Available | Review links, retry actions and selected safe fixes are already available. | [Review controls][src-wizardchecks] · [Job checks][src-pre] |
| 525 | Permit documented exceptions where appropriate | Partial | A role-check override exists. Require a recorded reason, approver, scope and expiry for eligible exceptions. | [SQL and DC checks][src-rolecheck] · [Saved settings][src-cutplan] |
| 526 | Recheck readiness immediately before cutover | Partial | Some checks repeat at cutover. The same full decision still needs enforcement for immediate, scheduled and bulk starts. | [Final review][src-review] · [SQL and DC checks][src-rolecheck] · [Agent eligibility][src-readyserver] |
| 527 | Export readiness results | Partial | Checklist and file verification exports exist. Export the exact approved readiness record for the attempt. | [Review controls][src-wizardchecks] · [Live copy review][src-checkguide] |
| 528 | Preserve readiness history | Partial | Plans, checkboxes and migration events persist. A versioned history of readiness evidence and approvals is still needed. | [History store][src-history] · [Saved settings][src-cutplan] |

### 7.2 Application Service Management

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 534 | Discover installed application services | Available | A paired source provides service identity and state for selection before cutover. | [Source service fields][src-svc] · [Service picker][src-svcui] |
| 535 | Display service names and descriptions | Partial | Internal and display names are available. The service picker does not return descriptive text from the service configuration. | [Source service fields][src-svc] |
| 536 | Display current service status | Available | A paired source provides service identity and state for selection before cutover. | [Source service fields][src-svc] · [Service picker][src-svcui] |
| 537 | Display startup type | Gap | The inventory comparison can show startup mode. The cutover picker does not expose a startup type field. | [Source service fields][src-svc] · [Inventory comparison][src-compare] |
| 538 | Select services for shutdown | Available | A paired source provides service identity and state for selection before cutover. | [Source service fields][src-svc] · [Service picker][src-svcui] |
| 539 | Select services for startup | Partial | VM plans can start services. The agent picker configures source stops, with follow-up checks on the replacement. | [VM actions][src-vmact] · [Follow-up checks][src-post] |
| 540 | Identify service dependencies | Available | The source resolves active dependents, protects critical services and only restores services it stopped. | [Stop order][src-svcplan] · [Service restoration][src-restore] · [Windows service test][src-native] |
| 541 | Preserve original service state | Available | The source resolves active dependents, protects critical services and only restores services it stopped. | [Stop order][src-svcplan] · [Service restoration][src-restore] · [Windows service test][src-native] |
| 542 | Protect essential operating system services | Available | The source resolves active dependents, protects critical services and only restores services it stopped. | [Stop order][src-svcplan] · [Service restoration][src-restore] · [Windows service test][src-native] |
| 543 | Handle named SQL Server instances | Available | Named SQL services and manual entry for older agents are supported. Test a live named instance separately. | [Service picker][src-svcui] · [Service guide][src-sguide] |
| 544 | Support manual entry for older agents | Available | Named SQL services and manual entry for older agents are supported. Test a live named instance separately. | [Service picker][src-svcui] · [Service guide][src-sguide] |
| 545 | Preserve configuration across sessions | Partial | Selections are stored on saved jobs per source. Review still reads the old field and full draft persistence remains unverified. | [Job settings][src-job] · [Per-source choices][src-bulk] · [Service review][src-wizreview] |
| 546 | Recover services following failed synchronization | Available | Updated agents can restore services on qualifying failures before shutdown. The live target must identify the same attempt. | [Final copy recovery][src-safecopy] · [Agent recovery][src-asvc] |
| 547 | Report individual service failures | Available | If a service fails to restart, the agent records the failure and flags the job for manual attention. | [Service restoration][src-restore] · [Agent recovery][src-asvc] |
| 548 | Record all service actions in migration history | Partial | Agent logs and phase history exist. I found no complete per-service action ledger in the migration report. | [Service restoration][src-restore] · [Recorded phases][src-phases] |

### 7.4 Pre-Cutover and Post-Cutover Automation

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 593 | Configurable preparation tasks | Partial | VM plans support scripts and ordered actions. Agent jobs support service stops. A shared preparation and startup sequence remains. | [VM actions][src-vmact] · [Stop order][src-svcplan] |
| 594 | Configurable application service actions | Partial | VM plans support scripts and ordered actions. Agent jobs support service stops. A shared preparation and startup sequence remains. | [VM actions][src-vmact] · [Stop order][src-svcplan] |
| 595 | Post-synchronization verification | Available | Final disk checks and staged-file checks run on their respective paths. Keep failures visible. | [Completion record][src-control] · [File verification][src-vsgate] |
| 596 | Post-startup validation | Partial | Selected VM tests perform guest checks. Live Windows application and client access are still partly manual. | [Follow-up checks][src-post] · [Replica tests][src-isolated] |
| 597 | Execution timeouts | Partial | Timeouts, retries and actionable failures exist at several steps. Confirm timeout and recovery rules across the entire sequence. | [Target preparation][src-stage] · [Agent recovery][src-asvc] |
| 598 | Clear failure handling | Partial | Timeouts, retries and actionable failures exist at several steps. Confirm timeout and recovery rules across the entire sequence. | [Target preparation][src-stage] · [Agent recovery][src-asvc] |
| 599 | Operator approval controls | Available | Operator confirmations and DNS preview approvals exist. Bind the final authorization to fresh readiness results. | [Explicit approval][src-confirm] · [DNS approvals][src-dns] |
| 600 | Complete action logging | Partial | Step timing and failure messages are saved. Capture service-by-service results, exceptions and client confirmation together. | [Stage execution][src-sequence] · [History store][src-history] |
| 601 | Manual intervention options | Available | Manual shutdown, operator checks and fallback instructions exist for applicable workflows. | [Explicit approval][src-confirm] · [Service guide][src-sguide] · [Rollback guide][src-rbguide] |

### 7.5 Failure Recovery and Rollback

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 611 | Failed final synchronization | Available | Recovery for the same eligible failed copy is implemented and covered by focused tests. Do not apply this after takeover. | [Agent recovery][src-asvc] · [Final copy recovery][src-safecopy] · [Windows service test][src-native] |
| 612 | Service restart recovery | Available | Recovery for the same eligible failed copy is implemented and covered by focused tests. Do not apply this after takeover. | [Agent recovery][src-asvc] · [Final copy recovery][src-safecopy] · [Windows service test][src-native] |
| 613 | Interrupted cutover | Partial | Interrupted source service recovery and some repeated steps are tested. Rehearse console, agent and receiver restarts together. | [Recovery tests][src-st2] · [Sequence tests][src-lt] |
| 614 | Source shutdown failure | Partial | The agent accepts a delayed shutdown and logs a later failure. Require positive evidence of isolation before activating a conflicting identity. | [Shutdown request][src-shutdown] · [Target preparation][src-stage] · [Stage execution][src-sequence] |
| 615 | Destination startup failure | Partial | Failure reporting and some recovery paths exist. Test boot, address and application failures separately and decide which host owns writes. | [Follow-up checks][src-post] · [Target preparation][src-stage] · [VM rollback][src-rb] |
| 616 | Network configuration failure | Partial | Failure reporting and some recovery paths exist. Test boot, address and application failures separately and decide which host owns writes. | [Follow-up checks][src-post] · [Target preparation][src-stage] · [VM rollback][src-rb] |
| 617 | Application validation failure | Partial | Failure reporting and some recovery paths exist. Test boot, address and application failures separately and decide which host owns writes. | [Follow-up checks][src-post] · [Target preparation][src-stage] · [VM rollback][src-rb] |
| 618 | Controlled rollback after destination takeover | Partial | Supported VM rollback verifies the replacement is off. Other paths may require reverse replication or manual recovery, especially after new writes. | [VM rollback][src-rb] · [Agent failback][src-reverse] |
| 619 | Prevention of duplicate production identities | Partial | Confirmation and VM isolation reduce risk. Prove source isolation for automatic live Windows takeover even when shutdown fails. | [Explicit approval][src-confirm] · [VM rollback][src-rb] · [Shutdown request][src-shutdown] |
| 620 | Preservation of recovery information across application restarts | Partial | Recovery information persists in several stores. A single restart-safe record for the entire attempt is still needed. | [Recovery records][src-rbstore] · [Recovery tests][src-st2] |
| 621 | Clear indication when automatic recovery is no longer appropriate | Partial | Recovery instructions and eligibility checks exist. Show the last safe recovery option beside every failed stage. | [Service guide][src-sguide] · [Final copy recovery][src-safecopy] |
| 622 | Documented manual recovery procedures | Available | Rollback procedures and job-specific instructions exist. Rehearse them under realistic failure conditions. | [Rollback guide][src-rbguide] · [Windows runbook][src-livebook] |

### 7.6 Estimated Downtime

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 634 | Outstanding replication volume | Partial | Some estimates use pending forwarded chunks. General outstanding file bytes and age are not established. | [Transfer estimate][src-forward] · [Change monitoring][src-monitor] |
| 635 | Recent transfer performance | Available | The calculation uses measured sync performance and prior cutover information where available, with fallback assumptions. | [Timing evidence][src-historyest] · [Service timing][src-delay] |
| 636 | Historical final synchronization performance | Available | The calculation uses measured sync performance and prior cutover information where available, with fallback assumptions. | [Timing evidence][src-historyest] · [Service timing][src-delay] |
| 637 | Application shutdown duration | Partial | Service-stop timing and shutdown or restart phases exist. Confirm actual power and startup milestones on the target. | [Service timing][src-delay] · [Startup estimate][src-time4] · [Round counters][src-jobstate] |
| 638 | Source shutdown duration | Partial | Service-stop timing and shutdown or restart phases exist. Confirm actual power and startup milestones on the target. | [Service timing][src-delay] · [Startup estimate][src-time4] · [Round counters][src-jobstate] |
| 639 | Destination startup duration | Partial | Service-stop timing and shutdown or restart phases exist. Confirm actual power and startup milestones on the target. | [Service timing][src-delay] · [Startup estimate][src-time4] · [Round counters][src-jobstate] |
| 640 | Application startup duration | Gap | Application startup and client validation are not independent measured stages of the four-part estimate. | [Downtime model][src-est] · [Follow-up checks][src-post] |
| 641 | Application validation duration | Gap | Application startup and client validation are not independent measured stages of the four-part estimate. | [Downtime model][src-est] · [Follow-up checks][src-post] |
| 642 | Historical estimate accuracy | Partial | History includes estimates and actual phase durations. Freeze the approved forecast and compare it with measured service interruption. | [History report][src-stats] · [Recorded phases][src-phases] |
| 643 | Comparison of estimated and actual downtime | Partial | History includes estimates and actual phase durations. Freeze the approved forecast and compare it with measured service interruption. | [History report][src-stats] · [Recorded phases][src-phases] |

### 8.1 Centralized Server Management

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 655 | Server inventory | Partial | Discovery collects server and hardware data. The jobs dashboard does not bring every configuration field into a single server view. | [Inventory operations][src-inventory] · [Agents and versions][src-agent] · [Job details][src-panel] |
| 656 | Operating system information | Partial | Discovery collects server and hardware data. The jobs dashboard does not bring every configuration field into a single server view. | [Inventory operations][src-inventory] · [Agents and versions][src-agent] · [Job details][src-panel] |
| 657 | CPU and memory | Partial | Discovery collects server and hardware data. The jobs dashboard does not bring every configuration field into a single server view. | [Inventory operations][src-inventory] · [Agents and versions][src-agent] · [Job details][src-panel] |
| 658 | Storage capacity | Partial | Discovery collects server and hardware data. The jobs dashboard does not bring every configuration field into a single server view. | [Inventory operations][src-inventory] · [Agents and versions][src-agent] · [Job details][src-panel] |
| 659 | Network configuration | Partial | Discovery collects server and hardware data. The jobs dashboard does not bring every configuration field into a single server view. | [Inventory operations][src-inventory] · [Agents and versions][src-agent] · [Job details][src-panel] |
| 660 | Agent version | Available | Source rows show the agent version and update information. | [Agents and versions][src-agent] |
| 661 | Agent service health | Partial | The UI indicates whether the agent answers. Distinguish service state, connectivity and version support. | [Agents and versions][src-agent] |
| 662 | Connection status | Available | Agent and job lists show source connections and related jobs. | [Agents and versions][src-agent] · [Bulk actions][src-allguide] |
| 663 | Associated source jobs | Available | Agent and job lists show source connections and related jobs. | [Agents and versions][src-agent] · [Bulk actions][src-allguide] |
| 664 | Associated destination jobs | Partial | Target views and receiver details exist. Confirm reverse lookup for each target and all related jobs. | [Agents and versions][src-agent] · [Windows server moves][src-wguide] |
| 665 | Recent events | Partial | Logs, notices and run history are split across views. Aggregate recent events around the server. | [Job details][src-panel] · [History store][src-history] |
| 666 | Migration history | Available | Persistent migration history can be opened for the selected job. | [History store][src-history] · [Timing and exports][src-hguide] |
| 667 | Outstanding configuration issues | Partial | Problems appear during configuration and review. Keep unresolved items attached to the server between sessions. | [Job checks][src-pre] · [Review controls][src-wizardchecks] |
| 668 | Agent installation controls | Available | Installation and updates are available from supported management views. | [Bulk actions][src-allguide] · [Agents and versions][src-agent] |
| 669 | Agent repair controls | Partial | Re-pairing and update options address some problems. A general repair and service-health workflow is unverified. | [Agents and versions][src-agent] |
| 670 | Agent update controls | Available | Installation and updates are available from supported management views. | [Bulk actions][src-allguide] · [Agents and versions][src-agent] |

### 8.2 Source and Destination Configuration Comparison

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 676 | CPU | Partial | The inventory summary compares logical processor count. CPU compatibility and features remain a different question. | [Inventory comparison][src-compare] |
| 677 | Memory | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 678 | Physical disks | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 679 | Virtual disks | Partial | The disk dataset is present. Distinguishing virtual disk identity, backing and provisioning within the job needs more evidence. | [Inventory comparison][src-compare] · [VM migration][src-vmdeploy] |
| 680 | Volumes | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 681 | Mount points | Gap | The volume comparison keys on drive letter. I found no dedicated nested mount point comparison in this report. | [Inventory comparison][src-compare] |
| 682 | Network adapters | Partial | IP addresses, routes, DNS and adapter mapping exist. Complete a source-to-target adapter comparison by identity and configuration. | [Inventory comparison][src-compare] · [Live IPv4 mapping][src-net] |
| 683 | IP configuration | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 684 | Installed applications | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 685 | Windows services | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 686 | File shares | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 687 | NTFS permissions | Partial | Staged Windows verification compares NTFS security. The general package comparison does not cover a whole file tree. | [Live copy review][src-checkguide] · [Inventory comparison][src-compare] |
| 688 | Scheduled tasks | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 689 | DNS configuration | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |
| 690 | Relevant Windows roles and features | Available | A before-and-after package comparison covers this dataset. It requires suitable input packages and is separate from job readiness. | [Inventory comparison][src-compare] · [Migration comparison][src-agentcompare] |

### 8.3 Automated Migration Documentation

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 707 | Pre-migration inventory | Available | Server and discovery reports provide a starting inventory. | [Inventory operations][src-inventory] · [Report formats][src-repformat] |
| 708 | Migration configuration | Available | Replication runbooks document the job configuration and responsibilities. | [Replication runbook][src-runbook] |
| 709 | Source and destination comparison | Partial | Comparison and validation files exist separately. Include their results and scope with the final job evidence. | [Inventory comparison][src-compare] · [Review controls][src-wizardchecks] |
| 710 | Validation results | Partial | Comparison and validation files exist separately. Include their results and scope with the final job evidence. | [Inventory comparison][src-compare] · [Review controls][src-wizardchecks] |
| 711 | Replication history | Available | Run and drive history can be exported for a selected migration. | [Timing and exports][src-hguide] · [History store][src-history] |
| 712 | Cutover timeline | Available | Recorded phase timing is available in the history report. End-user verification falls outside the four phases. | [History report][src-stats] · [Recorded phases][src-phases] |
| 713 | Estimated and actual downtime | Partial | Estimated duration and actual phase history exist. Compare the frozen forecast with actual interruption through a successful client transaction. | [Timing evidence][src-historyest] · [History report][src-stats] |
| 714 | Post-migration verification | Partial | Manual checks and errors are recorded. Link remediation, approval, retest and sign-off to each outstanding finding. | [Follow-up checks][src-post] · [History report][src-stats] |
| 715 | Exceptions and resolutions | Partial | Manual checks and errors are recorded. Link remediation, approval, retest and sign-off to each outstanding finding. | [Follow-up checks][src-post] · [History report][src-stats] |
| 716 | Rollback procedures | Available | Job-specific runbooks contain rollback or failback guidance. | [Replication runbook][src-runbook] · [Windows runbook][src-livebook] |
| 717 | Outstanding actions | Partial | Follow-up tasks exist. Generate a closeout list containing only unresolved work with owners and next steps. | [Follow-up checks][src-post] · [Windows runbook][src-livebook] |
| 718 | Client-facing completion report | Gap | Branded reports and customer-shareable verification exist. I found no complete, separate client acceptance report generated from one job. | [Report formats][src-repformat] · [Copy verification][src-verifycopy] |

### 9.2 Performance Evaluation

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 781 | Many small file modifications | Partial | Bounded small-file updates have tests. Benchmark sustained change volume, age of pending work and final convergence. | [Watch tests][src-watchtest] · [Journal watch][src-watch] |
| 782 | Large file creation | Partial | A controlled large-file mutation checks transmitted chunks. Total source reads remain unmeasured. Benchmark allocated files and initial creation separately. | [Changed file test][src-sizechunks] · [Transfer checkpoints][src-jobrun] |
| 783 | Small modifications inside large allocated files | Partial | A controlled large-file mutation checks transmitted chunks. Total source reads remain unmeasured. Benchmark allocated files and initial creation separately. | [Changed file test][src-sizechunks] · [Transfer checkpoints][src-jobrun] |
| 784 | Sparse files | Partial | Sparse-file transfer and recovery have targeted tests. Compare disk reads on equally sized allocated files. | [Sparse optimization][src-sparse] · [Range tests][src-sparsetest] |
| 785 | Renamed files | Partial | Rename and removal paths have focused tests. Benchmark both sides of a rename and verify deletion results after interruption. | [File change tests][src-ntft] · [NTFS test][src-ntfs] |
| 786 | Deleted files | Partial | Rename and removal paths have focused tests. Benchmark both sides of a rename and verify deletion results after interruption. | [File change tests][src-ntft] · [NTFS test][src-ntfs] |
| 787 | Locked files | Partial | Retry and exception handling exist. Measure delay and data integrity with application-held files. | [Copy retry tests][src-voltest] · [Windows server moves][src-wguide] |
| 788 | Journal interruption | Partial | Journal resets and incomplete history are tested. Measure the cost and accuracy of the subsequent full comparison. | [NTFS test][src-ntfs] · [Watch tests][src-watchtest] |
| 789 | Agent restart | Partial | Interruption tests exist. Restart the actual source and receiver independently and measure reconnection and reconciliation. | [Resume tests][src-rt] · [Windows service test][src-native] |
| 790 | Network interruption | Partial | Interruption tests exist. Restart the actual source and receiver independently and measure reconnection and reconciliation. | [Resume tests][src-rt] · [Windows service test][src-native] |
| 791 | Destination storage exhaustion | Needs proof | A low-space state exists. A reproducible performance run to exhaustion and safe recovery was not established. | [Drive copy state][src-pstate] · [Copy retry tests][src-voltest] |

### 9.3 Long-Term Development Objectives

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 797 | Evaluate changed-region tracking | Partial | Volume tracking, sparse range reads and changed-chunk transfers exist. Demonstrate reduced source reads for small writes to allocated files. | [Block tracking][src-track] · [Sparse optimization][src-sparse] · [Changed file test][src-sizechunks] |
| 798 | Evaluate continuous block-level replication | Gap | Round-based synchronization is available. No continuous capture of each write was established. | [Tracking issue][src-engine] · [Block tracking][src-track] |
| 799 | Evaluate replication of modified portions of large files | Partial | Volume tracking, sparse range reads and changed-chunk transfers exist. Demonstrate reduced source reads for small writes to allocated files. | [Block tracking][src-track] · [Sparse optimization][src-sparse] · [Changed file test][src-sizechunks] |
| 800 | Establish measurable recovery point objectives | Partial | Recovery point alerts and time estimates exist. Establish measured recovery point and recovery time under representative loads and failures. | [Dashboard states][src-allstate] · [Downtime model][src-est] |
| 801 | Establish measurable recovery time objectives | Partial | Recovery point alerts and time estimates exist. Establish measured recovery point and recovery time under representative loads and failures. | [Dashboard states][src-allstate] · [Downtime model][src-est] |
| 802 | Evaluate Windows driver requirements | Gap | Keep the driver feasibility, signing and independent reliability evaluation separate from migration workflow delivery. | [Tracking issue][src-engine] |
| 803 | Evaluate driver signing requirements | Gap | Keep the driver feasibility, signing and independent reliability evaluation separate from migration workflow delivery. | [Tracking issue][src-engine] |
| 804 | Establish independent reliability testing | Gap | Keep the driver feasibility, signing and independent reliability evaluation separate from migration workflow delivery. | [Tracking issue][src-engine] |
| 805 | Preserve existing replication methods | Available | Existing replication methods, periodic checks and the final comparison remain available. | [Block tracking][src-track] · [File comparison][src-jcopy] |
| 806 | Retain full reconciliation and verification capabilities | Available | Existing replication methods, periodic checks and the final comparison remain available. | [Block tracking][src-track] · [File comparison][src-jcopy] |

### 10.1 Baseline Preparation

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 816 | Record source file hashes | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 817 | Record existing shares | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 818 | Record NTFS permissions | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 819 | Record service states | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 820 | Record network settings | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 821 | Record source and destination identities | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 822 | Establish a known recovery point | Needs proof | No dated paired-host evidence package was located. Capture a common baseline before changing either disposable test machine. | [Verification record][src-v] · [Windows runbook][src-livebook] |

### 10.2 Service Management Testing

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 826 | Test named SQL Server instances | Partial | Named SQL services are recognized. Validate real SQL dependencies, job scheduling and an application transaction on a lab instance. | [Service tests][src-st] · [Service picker][src-svcui] |
| 827 | Test dependent services | Partial | A disposable Windows service test exercised a dependency, an inactive service and restart recovery. Repeat with a representative application. | [Windows service test][src-native] · [Verification record][src-v] |
| 828 | Test already stopped services | Partial | A disposable Windows service test exercised a dependency, an inactive service and restart recovery. Repeat with a representative application. | [Windows service test][src-native] · [Verification record][src-v] |
| 829 | Test protected services | Partial | Protected choices are filtered or blocked in the agent and UI. Confirm expected behavior with a representative lab service list. | [Source service fields][src-svc] · [Service tests][src-st] |
| 830 | Confirm saved selections reference the correct source | Partial | Offline testing preserved two distinct choices on submitted jobs. The wizard check still reported no services selected. | [Service tests][src-st] · [Per-source choices][src-bulk] · [Service review][src-wizreview] |
| 831 | Confirm original service states are preserved | Partial | A disposable Windows service test exercised a dependency, an inactive service and restart recovery. Repeat with a representative application. | [Windows service test][src-native] · [Verification record][src-v] |

### 10.3 Failure Recovery Testing

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 835 | Cancel during cutover preparation | Partial | Cancellation and final-pass failure cases have targeted tests. Repeat during an active transfer across two isolated machines. | [Recovery tests][src-st2] · [Final pass tests][src-finaltest] |
| 836 | Simulate final synchronization failure | Partial | Cancellation and final-pass failure cases have targeted tests. Repeat during an active transfer across two isolated machines. | [Recovery tests][src-st2] · [Final pass tests][src-finaltest] |
| 837 | Verify eligible services restart | Partial | The disposable Windows service test exercises restart order. Establish application health and client availability after recovery. | [Windows service test][src-native] · [Service restoration][src-restore] |
| 838 | Verify service dependencies recover | Partial | The disposable Windows service test exercises restart order. Establish application health and client availability after recovery. | [Windows service test][src-native] · [Service restoration][src-restore] |
| 839 | Verify failures remain visible | Partial | An incomplete service restart is reported. Confirm that failure remains visible after a console restart. | [Service tests][src-st] · [Agent recovery][src-asvc] |
| 840 | Test application restart during recovery | Partial | Agent state reload has test coverage. Interrupt the console, source agent and target service at different boundaries. | [Windows service test][src-native] · [Recovery tests][src-st2] |
| 841 | Test destination startup failure | Needs proof | The sequence has simulated failure coverage. Rehearse failed boot, delayed shutdown and network isolation on the paired systems. | [Sequence tests][src-lt] · [Shutdown request][src-shutdown] · [VM rollback][src-rb] |
| 842 | Verify conflicting production identities are prevented | Needs proof | The sequence has simulated failure coverage. Rehearse failed boot, delayed shutdown and network isolation on the paired systems. | [Sequence tests][src-lt] · [Shutdown request][src-shutdown] · [VM rollback][src-rb] |

### 10.4 Replication Testing

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 846 | Complete previously blocked NTFS integration testing | Available | The formerly blocked rename and journal reset test passed on a dedicated disposable NTFS disk in Windows CI. | [NTFS test][src-ntfs] · [Verification record][src-v] |
| 847 | Interrupt and resume transfers | Partial | Resume and service restart have targeted tests. Verify full data convergence after source interruption during a paired transfer. | [Resume tests][src-rt] · [Windows service test][src-native] |
| 848 | Restart the source agent | Partial | Resume and service restart have targeted tests. Verify full data convergence after source interruption during a paired transfer. | [Resume tests][src-rt] · [Windows service test][src-native] |
| 849 | Restart the destination agent | Needs proof | Demonstrate a receiver restart during transfer and retain before-and-after evidence. | [Resume tests][src-rt] |
| 850 | Simulate change tracking interruption | Partial | A journal gap has test coverage. Verify end-to-end reconciliation after that gap with active file changes. | [NTFS test][src-ntfs] · [Watch tests][src-watchtest] |
| 851 | Compare reconciled file hashes | Partial | Hash and security checks exist. Capture matching file hashes, shares and ACL results from the same end-to-end rehearsal. | [Integrated Windows tests][src-ci71] · [Live copy review][src-checkguide] · [Copy verification][src-verifycopy] |
| 852 | Compare shares | Partial | Hash and security checks exist. Capture matching file hashes, shares and ACL results from the same end-to-end rehearsal. | [Integrated Windows tests][src-ci71] · [Live copy review][src-checkguide] · [Copy verification][src-verifycopy] |
| 853 | Compare permissions | Partial | Hash and security checks exist. Capture matching file hashes, shares and ACL results from the same end-to-end rehearsal. | [Integrated Windows tests][src-ci71] · [Live copy review][src-checkguide] · [Copy verification][src-verifycopy] |

### 10.5 End-to-End Migration Testing

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 857 | Complete isolated migration | Needs proof | Record a complete isolated run on two updated Windows systems. Component tests do not validate the whole handoff. | [Verification record][src-v] · [Windows stages][src-live] |
| 858 | Complete test failover | Needs proof | Record a complete isolated run on two updated Windows systems. Component tests do not validate the whole handoff. | [Verification record][src-v] · [Windows stages][src-live] |
| 859 | Complete final synchronization | Needs proof | Record a complete isolated run on two updated Windows systems. Component tests do not validate the whole handoff. | [Verification record][src-v] · [Windows stages][src-live] |
| 860 | Complete cutover | Needs proof | Record a complete isolated run on two updated Windows systems. Component tests do not validate the whole handoff. | [Verification record][src-v] · [Windows stages][src-live] |
| 861 | Verify application availability | Needs proof | Verify the replacement from an isolated client, including name resolution, a real application transaction and file or database integrity. | [Follow-up checks][src-post] · [Verification record][src-v] |
| 862 | Verify DNS | Needs proof | Verify the replacement from an isolated client, including name resolution, a real application transaction and file or database integrity. | [Follow-up checks][src-post] · [Verification record][src-v] |
| 863 | Verify client access | Needs proof | Verify the replacement from an isolated client, including name resolution, a real application transaction and file or database integrity. | [Follow-up checks][src-post] · [Verification record][src-v] |
| 864 | Verify data integrity | Needs proof | Verify the replacement from an isolated client, including name resolution, a real application transaction and file or database integrity. | [Follow-up checks][src-post] · [Verification record][src-v] |
| 865 | Measure actual downtime | Needs proof | Measure from the last available source operation to the first successful client operation on the replacement. | [Timing and exports][src-hguide] |
| 866 | Complete rollback rehearsal | Needs proof | Rehearse rollback after takeover, including handling of data written after the switch. Record exclusive identity ownership. | [VM rollback][src-rb] · [Agent failback][src-reverse] |
| 867 | Retain test evidence | Needs proof | Produce a single dated test record with evidence, actual interruption, recovery decisions and a completion report. | [Verification record][src-v] · [Windows runbook][src-livebook] |
| 868 | Generate completion documentation | Needs proof | Produce a single dated test record with evidence, actual interruption, recovery decisions and a completion report. | [Verification record][src-v] · [Windows runbook][src-livebook] |

### 11. Outstanding Release Maintenance

| Line | Requirement | Assessment | Current evidence or gap | Sources |
| --- | --- | --- | --- | --- |
| 892 | Investigate post-release documentation failure | Available | Logs identify the blocked step. GitHub Actions lacked permission to create a pull request after the branch was generated. | [3.5.73 documentation job][src-oldwf] · [Documentation job][src-wf] |
| 893 | Correct documentation workflow | Gap | The workflow still attempts automatic PR creation. Use a supported review handoff and test the restricted-permission path. | [Review workflow][src-auto] · [Documentation job][src-wf] |
| 894 | Verify browser demo generation | Available | The 3.5.77 demo and 32 tour captures were reviewed and merged. The current demo page also passed a local freshness check. | [Latest documentation][src-pr897] · [Integration record][src-handoff] |
| 895 | Verify application tour generation | Available | The 3.5.77 demo and 32 tour captures were reviewed and merged. The current demo page also passed a local freshness check. | [Latest documentation][src-pr897] · [Integration record][src-handoff] |
| 896 | Verify documentation against the published version | Available | The 3.5.77 demo and 32 tour captures were reviewed and merged. The current demo page also passed a local freshness check. | [Latest documentation][src-pr897] · [Integration record][src-handoff] |
| 897 | Preserve Windows-first publication behavior | Available | The Windows release was signed, published and verified before its separate documentation update. | [Signing and updater][src-verify] · [Latest documentation][src-pr897] |
| 898 | Review older overlapping pull requests | Available | Reviewed all five open requests. The cutover and mapping work is already represented in the released source. Reconcile deltas before closing. | [Integrated wizard work][src-pr850] · [Idle check request][src-pr881] · [Mail request][src-pr869] |
| 899 | Reconcile completed work against open issues | Partial | The parent issue remains open. Reconcile older requests against released work and retain explicit acceptance tests for remaining gaps. | [Open migration initiative][src-epic] · [Integrated wizard work][src-pr850] |

[src-r77]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/tag/v3.5.77
[src-epic]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/847
[src-n864]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/864
[src-n877]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/877
[src-r74]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/tag/v3.5.74
[src-n880]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/880
[src-r75]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/tag/v3.5.75
[src-n888]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/888
[src-n895]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/895
[src-r76]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/tag/v3.5.76
[src-verify]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/48987211433
[src-n897]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/897
[src-wizreview]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L32054-L32181
[src-wizardchecks]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L31166-L31294
[src-bulk]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/allservers.go#L1599-L1615
[src-seed]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L22050-L22051
[src-ready]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L25029-L25055
[src-allstate]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/allservers.go#L694-L747
[src-review]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L27226-L27261
[src-shutdown]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_job.go#L1380-L1401
[src-sequence]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/livecut.go#L263-L338
[src-stage]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/livecut_windows.go#L241-L305
[src-safecopy]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/livecut_windows.go#L187-L216
[src-restore]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services.go#L150-L245
[src-rb]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/rollback.go#L3-L28
[src-reverse]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_reverse.go#L3-L34
[src-rolecheck]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/rolecut_gate.go#L19-L155
[src-native]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services_windows_test.go#L103-L185
[src-ntfs]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/voljournal_windows_test.go#L183-L234
[src-livebook]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_runbook_live.go#L30-L94
[src-monitor]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L23621-L23684
[src-jobstate]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_job.go#L319-L379
[src-pre]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L23255-L23443
[src-diskrule]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_disk_presence.go
[src-net]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/live_network.go#L51-L135
[src-svcplan]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services.go#L59-L148
[src-isolated]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/replicacheck.go#L3-L37
[src-teststatus]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/allservers.go#L188-L194
[src-post]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L27301-L27337
[src-confirm]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L27500-L27507
[src-dns]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_jobdns.go#L16-L55
[src-v]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/VALIDATION.md#L1-L17
[src-pr888]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/888
[src-handoff]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/DEVELOPMENT_HANDOFF.md#L1-L28
[src-shipped]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases/tag/v3.5.77
[src-svc]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services.go#L12-L62
[src-watch]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volwatch.go#L8-L86
[src-jobedit]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L8608-L8666
[src-jcopy]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volincrement_windows.go#L225-L285
[src-allguide]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L624-L643
[src-panel]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L27812-L27990
[src-compare]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/compare.go#L132-L182
[src-checkguide]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L833-L842
[src-stats]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/statusreports_history.go#L233-L415
[src-repformat]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L178-L192
[src-track]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_track.go#L3-L41
[src-sizechunks]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/voljournal_windows_test.go#L159-L181
[src-engine]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/847
[src-wizard]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L29435-L29502
[src-route]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L30069-L30161
[src-wizmap]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L31935-L32041
[src-vmact]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/cutover_actions.go#L3-L101
[src-hguide]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L645-L669
[src-targettest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L604-L621
[src-runbook]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_runbook.go#L1-L55
[src-verifycopy]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/vmverify.go#L19-L39
[src-ci77]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/48984377115
[src-oldwf]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/48939997355/job/150522486149
[src-wf]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/48988142063/job/150676308438
[src-pr897]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/897
[src-n845]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/845
[src-n848]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/848
[src-pr850]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/850
[src-n853]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/853
[src-n869]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/869
[src-mail]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L14648-L14658
[src-n881]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/881
[src-idle]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L26313-L26320
[src-pr889]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/889
[src-finaltest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services_windows_test.go#L35-L90
[src-sguide]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L576-L602
[src-ci]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/48980142905
[src-pr895]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/895
[src-profile]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/migration_profiles.go#L14-L54
[src-wizstore]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L31660-L31670
[src-wizplan]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L32321-L32336
[src-netui]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L26373-L26496
[src-wguide]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L536-L575
[src-vmvol]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L34210-L34245
[src-vmdeploy]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L398-L443
[src-live]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/livecut.go#L88-L120
[src-disc]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L32085-L32131
[src-disk]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volsync.go#L177-L262
[src-links]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_snaplinks_windows.go
[src-vmcheck]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L29598-L29641
[src-vmnetwork]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L29575-L29588
[src-roles]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/preflight.go#L3-L20
[src-volsize]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/movebatch_size.go
[src-location]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/movebatch_place.go
[src-guest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/guestdrivers.go
[src-dc]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/dcmig.go#L653-L678
[src-vmbackup]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L718-L745
[src-agent]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L22397-L22569
[src-vss]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/vss_windows.go#L240-L282
[src-journal]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volwatch_windows.go#L85-L227
[src-all]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/allservers.go#L101-L205
[src-voltest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volsync_test.go#L167-L298
[src-vsgate]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/vsgate_windows.go#L27-L130
[src-cutplan]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_cutover_plan.go#L10-L66
[src-planview]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L27182-L27206
[src-prog]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L23537-L23619
[src-history]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/migration_history.go#L3-L96
[src-pstate]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volsync.go#L30-L109
[src-est]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/cutover_estimate.go#L3-L55
[src-historyest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/cutover_estimate.go#L119-L194
[src-watchtest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/volwatch_windows_test.go#L73-L279
[src-job]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_job.go#L130-L184
[src-rt]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_resume_test.go#L13-L151
[src-resume]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_resume.go#L3-L72
[src-jobrun]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_snapfiles.go#L973-L1069
[src-rbguide]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L671-L716
[src-readyserver]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_job.go#L1337-L1354
[src-svcui]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/index.html#L22773-L22862
[src-asvc]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_job.go#L2247-L2310
[src-phases]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/migration_history.go#L182-L217
[src-control]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_job.go#L2387-L2413
[src-st2]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services_test.go#L283-L535
[src-lt]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/livecut_test.go#L37-L99
[src-rbstore]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/rollback.go#L675-L775
[src-forward]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/cutover_estimate.go#L925-L950
[src-delay]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/cutover_estimate.go#L823-L935
[src-time4]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/cutover_estimate.go#L1133-L1197
[src-inventory]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/USER_GUIDE.md#L20-L89
[src-agentcompare]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/compare.go#L21-L30
[src-sparse]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_snapranges.go#L3-L48
[src-sparsetest]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_snapranges_test.go#L22-L117
[src-ntft]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/voljournal_windows_test.go#L90-L181
[src-st]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/b272030b91a5d129f16c4471afe3f1745af92878/src/app/repl_services_test.go#L47-L244
[src-ci71]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/docs/VALIDATION.md#L34-L50
[src-auto]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/d4b234bfe62cfc2059a94f359a58dfb7596e725a/.github/workflows/post-release-docs.yml
[src-pr881]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/881
[src-pr869]: https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/869
