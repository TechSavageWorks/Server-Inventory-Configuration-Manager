# Continuous replication development handoff

The [current Windows lab results](#checkpoint-61-resumption) cover the owner-authorized continuation of checkpoint 61 after the [Cloud handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1077030edc55bc55d0c1778a2093292358b2104b). Windows testing continued after the [writer recovery handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911#issuecomment-7808100521). Keep the engine inactive and the existing replication methods and Pause unchanged.

## Writer history costs and a separate decision holder

**December 18–19, 2026 · Development only.** The owner returned `feat/continuous-replication-foundation` to Cloud at [7310c26b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/7310c26bf67a1ae9cd2be964543f5b453394e086). The eleven Go commits end at [88e7988c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/88e7988c389bd4bf993c2890b7f7e26e2f7f09a8). [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7852420464) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911#issuecomment-7852422650) track this checkpoint. Keep the engine inactive. The application does not import this package. No changes to existing replication methods, defaults, services, jobs or Pause. Keep the [Windows checkpoint](#checkpoint-61-resumption) and [earlier Cloud results](#independent-writer-decisions-and-recovery-measurements) separate.

### Checking every writer record

The control [8542051c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8542051ca08d748ea38e566b13838ecf7a199e13) adds measurements and an independent replay to the original implementation. The reader in [3716d05c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3716d05cd7e577ddc50ce8afe46d5f96b77e3458) keeps the exact verified bytes for one locked owner's lifetime. Each subsequent check rereads the bytes and probes the end. A reopen starts from the signed files again. [afd1775d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/afd1775d0f6635283229d9cb359c5bc693801379) reads up to 256 known entries at a time. At most four workers verify individual signatures before the reader checks positions and links in order. A suffix of unknown length keeps its original entry-by-entry checks.

The active copy retains at most 4,456,448 bytes. The sealed copies share an 8,913,152-byte limit. [009a4082](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/009a40829cf3f4a4be856624ed630bbaa05ea653) keeps whole files that fit, then streams the remainder through SHA-256. Both parts must agree with the signed replay between the first and last reads. A valid independent decision cannot replace a missing predecessor. This does not assume immutable storage or trust file lengths or modification times. The owner still needs private directories and cooperating processes.

**Controlled comparison.** Cloud used Linux amd64, Go 1.20.14, four Go execution slots and a 384 MiB Go memory target. Two prebuilt binaries ran twelve trials serially in this comparison. Both sides used identical workload settings. Continuation tests used the earlier test participant and the same independent replay. In the shorter comparison the control ran first in pairs one and four. The candidate ran first in pairs two and three. The candidate ran first for the single-file limit and second for the full two-file test. The previously reported 106.27 and 209.07 ms per switch came from windows that shared compute. Keep those observations separate from these matched comparisons.

| Workload | Control | [afd1775d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/afd1775d0f6635283229d9cb359c5bc693801379) | Change |
| --- | ---: | ---: | ---: |
| 16,383 switches to the original limit | 859.781 s | 129.754 s | −84.9% |
| 16 reopen checks within that run | 19.175 s | 8.124 s | −57.6% |
| 4,094 switches with two rollovers, median of four runs | 105.866 s | 55.443 s | −47.6% |
| 32,766 switches with two full rollovers and replay | 3,750.148 s | 649.449 s | −82.7% |
| CPU for that full run | 3,684.798 s | 654.381 s | −82.2% |
| Four full or child reopen checks within it | 14.129 s | 5.237 s | −62.9% |
| Two interrupted rollovers plus their resumes | 20.542 s | 7.792 s | −62.1% |
| Peak resident memory in the full run | 22.6 MiB | 41.2 MiB | +81.9% |

All four pairs favored the candidate. At the original limit one slot remained. Both implementations refused a release and a new writer without advancing. For the two full files the switch phases averaged 111.46 and 18.35 ms per switch respectively. The test process made 50,820,207 and 24,180,451 logical reads and read 1,175,129,562,409 and 1,175,129,529,027 bytes. Linux process counters include replies and the counters themselves. They exclude the child and do not measure physical disk work. The largest sampled Go heap rose from 3.0 to 17.1 MiB. The time per switch still grows with the history. Its first 1,024 switches averaged 11.81 ms and the last 1,023 averaged 23.57 ms.

A separate three-file benchmark isolated repeated byte checks after initial capture. Each method read all 13,369,592 bytes 48 times in each of four batches. Keeping the first two files within budget reduced the median check from 31.74 to 11.78 ms. The signed-history tests separately rejected changed seals, disagreement during replay and missing files on both sides of the memory boundary.

**Reversing the order.** The final reader ran first at [88e7988c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/88e7988c389bd4bf993c2890b7f7e26e2f7f09a8). The identical control binary from [8542051c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8542051ca08d748ea38e566b13838ecf7a199e13) ran second. An interrupted supplemental control has an intact log through 19,455 switches, including the first rollover. Its Cloud command session ended without an exit status. All calculations exclude it. A complete control restarted from new fixtures with the same settings.

| Two full rollovers | Repeated control | Final reader |
| --- | ---: | ---: |
| Elapsed time | 3,538.205 s | 567.131 s |
| CPU | 3,473.905 s | 587.047 s |
| Four reopens | 13.121 s | 5.353 s |
| Lost rollovers and resumes | 19.730 s | 7.836 s |
| Mean switch phase | 105.17 ms | 15.81 ms |
| Parent logical reads in switch phases | 50,815,809 | 24,175,998 |
| Logical bytes in those reads | 1,175,129,558,036 | 1,175,129,524,574 |
| Peak resident memory | 22.6 MiB | 42.0 MiB |

Elapsed time fell 84.0% with 52.4% fewer parent read calls and nearly unchanged logical bytes. Peak resident memory rose 85.5%. Both full runs independently replayed 65,537 decisions and verified 131,081 signatures. Each recorded one successful writer call and no calls during rollover.

For the original single-file limit and the shorter two-rollover case the order was final reader, control, control, final reader within each workload. The two control times at the single-file limit were 825.034 and 812.324 seconds. The final reader took 99.820 and 107.816 seconds. Median elapsed time fell from 818.679 to 103.818 seconds, including a drop from 18.446 to 7.195 seconds for the 16 reopens. Single-file process read counters were unavailable at exit. For 4,094 switches and two rollovers the medians were 94.939 and 46.371 seconds. Each of the five additional paired comparisons favored the final reader. The evidence includes each separate observation.

### Who retains the decision

[d71c6c50](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/d71c6c507692d7509551671323a2db19154b5dea) adds an opt-in [decision holder](../internal/continuousrepl/decision_store.go) and [client](../internal/continuousrepl/decision_register.go) for new stopped pairs. [0725eb02](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0725eb029f8ed1e1ebcbb7f4129661f15310235d) exercises them across a private pipe to a child test process. This holder has no network endpoint or background service. The old register and its histories keep their original format.

1. Provision a new, dedicated directory with `CreateDecisionHolder` once. Keep the holder signing key, enrollment pin and durable storage independent of both site restores. The client and role signers are distinct. The original signed enrollment marker binds the grant lineage. Starting a replacement enrollment with the same keys cannot open the original copies.
2. Use `DecisionPin.Register` from the first creation onward. Send each request once. The client verifies a response tied to its fresh challenge. The exclusive owner checks both locked file identities, all signed history bytes and the receipt. An advance must replace the exact current point. A second proposal from that point fails even if identical.
3. Flush and read back the signed append in `decisions.log` before updating `decisions.tip`. Flush, read back and check both files before replying. A lost reply conveys no writer permission. Reopen with the original identity. Read the exact independent point and compare it to both stopped applications, votes, local history and floor. A consumed reservation stays consumed. Use `RoleHistory.Resume` only for the verified committed successor. Never vote again to resolve uncertainty.
4. On restart `OpenDecisionHolder` verifies the original marker, every signature, index and predecessor, and the exact final receipt. It can complete a receipt that is exactly one entry behind after reverifying and flushing the complete signed successor. Missing, torn or conflicting evidence blocks use. Preserve the files. Nothing in the two sites can supply a missing independent decision.

The holder retains one 136-byte marker and up to 131,071 decisions, at most 17,825,792 bytes in the log plus a 136-byte receipt. The in-memory log copy has the same cap. File buffers, temporary allocations, the local writer history, and application data cost additional memory. An interval needs space for both decisions before it begins. Retain exhausted evidence for reconciliation. There is no automatic replacement or reset.

### Interrupted decisions and restored sites

The extended selection passed 40 tests and 276 subtests in each ordinary, single-CPU race and four-CPU race pass. Counts below are per pass.

- Nine interruption points covered enrollment, release, acceptance, reservation and confirmation in both directions where applicable. Of 81 cases, 54 retained the exact decision and 27 blocked. Losing confirmation after a writer invocation did not cause a second invocation.
- With one interval per file, 12 of 18 interrupted bridges across two boundaries recovered the exact successor, four blocked on torn evidence and two kept the original point. No rollover invoked a writer. [3efcd089](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3efcd0899d2cc942aec8c8973a898c108e7e900d) interrupted recovery itself at four more points. A partial receipt stayed blocked. Each other case recovered the same release and allowed one subsequent write.
- [c3177c59](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/c3177c598b4b5325eeb05cb46d87c3e0a8e87793) stopped a separate client at 34 local flush, reply and application boundaries and stopped both processes together in six more cases. Twenty-four incomplete local states refused to open. The ten expected writer markers matched the original operations. Two further holder restarts checked the exact recovered outcome.
- [88e7988c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/88e7988c389bd4bf993c2890b7f7e26e2f7f09a8) injected read, write and flush errors during recovery of a spent reservation with a current or one-step-behind receipt. Thirteen cases recovered the same reservation on two clean opens. Both opens refused the torn receipt and left the files intact. No writer ran. The separate focused runs covered these 14 cases seven times.
- Eight concurrent proposals had exactly one winner in each of three rounds. Six contests between two stopped owners had one durable decision apiece. Only the two unambiguous winners called their writers. The tests also withdrew the holder at seven application steps, during inspection and just after a reservation.
- Restoring or losing either site's application files or votes, or both sets together, produced no unauthorized call. [8c8649d6](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8c8649d6e46f04d90caa56d4b4c7d9438c9acb78) repeated the checks on stopped SQLite databases and their write-ahead logs. Twelve stale or missing combinations failed, three current backups recovered, and three authorized writes committed 48 movements. SQL replay matched all seven stops and their next movements.

**Independent storage is a prerequisite.** Restoring both sites and both holder files together revived a previously valid grant in the negative control. The control checked the grant without invoking a writer. These tests use distinct paths and process lifetimes on one Cloud computer. They cannot establish physical independence, live writer exclusion or durability across power loss.

### The separate process at full capacity

Using the same final Go revision, the separate holder completed two full rollovers and then a four-rollover test. These measurements include a different participant, private pipe requests, two durable files and restarts. Keep them separate from the matched reader comparisons above.

| Ordinary trial | Two rollovers | Four rollovers |
| --- | ---: | ---: |
| Switches | 32,766 | 65,532 |
| Decisions | 65,537 | 131,071 |
| Signatures verified in the independent replay | 131,081 | 262,155 |
| Elapsed time | 893.140 s | 4,711.964 s |
| CPU time | 905.050 s | 4,928.089 s |
| Holder starts | 4 | 6 |
| Holder open time | 4.387 s | 12.073 s |
| Holder logical bytes read on requests | 1,753,307,466,977 | 7,011,860,791,315 |
| Parent logical bytes read during switches | 1,175,098,865,950 | 4,686,584,959,391 |
| Peak individual process RSS | 43.1 MiB | 64.1 MiB |

The first four-file run lost its Cloud session after 37,886 switches and two rollovers. Keep its partial log separate. The complete repeat used the same binary, settings and fresh data. Each rollover lost its reply or the process, verified the exact successor on restart and made no writer call. The last rollover reached decision 131,069. One verified write spent the last two decisions. A further release and a further reservation both returned `ErrBudget` with no additional callback, even though the active local file still had room.

Mean time per switch was 15.40, 36.01, 63.43 and 165.74 ms by file in the complete four-rollover run. The fourth file required streaming from the sealed history beyond the retained prefix. The holder also checked a growing log. The largest heap samples were 25.58 MiB in the parent and 34.47 MiB in the holder. Samples can miss peaks. The two read counters cover different time intervals. Reaching capacity does not establish an acceptable operating limit.

The race build completed 16,383 switches with one full rollover in 2,184.050 seconds and 32,766 switches with two in 7,366.153 seconds. Independent replay checked 32,770 and 65,537 decisions respectively. The two-rollover run had the same 131,081 signature checks, four holder starts and single verified writer call as its ordinary counterpart. No race was reported. The four-rollover run used the ordinary build. The extended race selection also reached decision 131,071 in a separate test that preconstructed the prefix and used the client for the final decision.

### Comparing stopped SQLite applications

The [SQLite fixture](../tests/continuousrepl/decision_stock_test.go) used the same application histories as the earlier register, now with the decision process. The 22 combinations of 256 or 8,192 rows and a single history or rollover every one through ten intervals each matched six earlier observations. Across the ordinary and race passes, all 44 histories agreed on writer calls, outcomes, movement counts and final contents. They covered 7,040 movements, 176 switches, 264 writer grants, 1,452 reopens, 108 rollovers, 768 lost replies, 812 process starts and 88 refusals of restored state.

[ee81924b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ee81924bd601d36a58666c49df1f8cb76ae5e340) retained a single database, enrollment and history across repeated returns. The following counts are per build. Both ordinary and race builds matched independent SQL reconstruction of the balances, ordered movements and next movement at each stop. The verifier checked the expected write-ahead log at each stage and the chain of application digests across cycles.

| Cycles | Rollover interval | Stops | Movements | Writer calls | Switches | Reopens | Rollovers | Lost replies | Starts | Decisions |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 32 | 5 | 257 | 2,048 | 192 | 64 | 930 | 51 | 372 | 405 | 565 |
| 16 | 1 | 129 | 1,024 | 96 | 32 | 466 | 128 | 289 | 306 | 386 |

Each cycle included two stale-state checks and one outage. The two builds produced the same final digest chain for each workload (`f3566e33270e` and `df6bf666d95e` prefixes respectively).

Two one-hour trials rotated complete histories with 256, 1,024, 2,048 and 8,192 rows. They rolled after every interval and finished the history underway at one hour. Independent SQL reconstruction matched all 2,651 stops and the next movement at each. All 104 shared histories had identical digest chains. These endurance runs shared compute. Do not use their counts for a throughput comparison.

| Build | Seconds | Histories | Movements | Grants | Switches | Reopens | Rollovers | Lost replies | Starts | Stale states refused |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Ordinary | 3,603.53 | 137 | 21,824 | 822 | 548 | 4,521 | 1,370 | 3,425 | 3,562 | 274 |
| Race | 3,635.95 | 104 | 16,640 | 624 | 416 | 3,432 | 1,040 | 2,600 | 2,704 | 208 |

### Verification and retained attempts

The ordinary and race suites at [88e7988c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/88e7988c389bd4bf993c2890b7f7e26e2f7f09a8) retained all 1,365 earlier results by name and multiplicity. Each setting passed 1,436 results with 71 additions and no skips. The 334 engine tests and 1,001 subtests, 16 SQLite tests and 72 subtests, and eight application Pause tests and five subtests matched across the ordinary run and the two race settings. Engine statement coverage was 5,047 of 5,428. A separate comparison on the extended prior selection retained 371 cases and matched all 107 recorded outcomes. It added `TestGuardReplayBatches`. Linux and Windows amd64 vet, ordinary test compilation, layout, baseline, release notes, report renderer and application import checks passed.

Each listed revision passed all 25 hosted CI jobs and its handoff check. For the last two revisions the only extra Windows engine tests compared with Linux were `TestWindowsObservedFixtureReplay` and `TestWindowsObservationCancellation`. Application names matched the reference across all five checkpoints, with 1,974 passing tests, 567 subtests, 24 Pause tests among the passes and ten pre-existing skips. The final documentation revision and hosted results are recorded on [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911#issuecomment-7852422650).

| Revision | Hosted checks | Windows engine tests | Subtests | Engine seconds |
| --- | --- | ---: | ---: | ---: |
| [8542051c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8542051ca08d748ea38e566b13838ecf7a199e13) | [CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50382216195) · [Handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50382216248) | 304 | 966 | 559.048 |
| [afd1775d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/afd1775d0f6635283229d9cb359c5bc693801379) | [CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50393231096) · [Handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50393230683) | 311 | 966 | 526.113 |
| [009a4082](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/009a40829cf3f4a4be856624ed630bbaa05ea653) | [CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50399832997) · [Handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50399833167) | 313 | 966 | 440.048 |
| [ee81924b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ee81924bd601d36a58666c49df1f8cb76ae5e340) | [CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50405197136) · [Handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50405197214) | 334 | 998 | 497.032 |
| [88e7988c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/88e7988c389bd4bf993c2890b7f7e26e2f7f09a8) | [CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50408692233) · [Handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50408692163) | 336 | 1,001 | 540.024 |

- The [first CI attempt](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50399832997/attempts/1) at [009a4082](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/009a40829cf3f4a4be856624ed630bbaa05ea653) had 23 successful jobs, one [Linux UI failure](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50399832997/job/155499287697) and one dependent skip. The disabled-control explanation check at `scripts/test_workspace.cjs:2529` passed on the [retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50399832997/job/155510002871) of the failed set at the same merge `498108ef`. The original cause remains undetermined. No UI code or workflow changed. No earlier assertion was removed or weakened, and existing timeouts stayed in place.
- Initial test builds caught a missing SHA-256 import and a positional test initializer after the optional client input was added. The corrected tests passed. Two early evidence checks treated the rollback label as a number and counted a bridge before its stop. Correcting the checks reproduced the expected values from the original Go logs. The first GitHub update attempt for the final two tests returned HTTP 503. The remote still matched [ee81924b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ee81924bd601d36a58666c49df1f8cb76ae5e340). A normal fast-forward retry succeeded.

### Repeating the writer and holder trials

Use Go 1.20.14 on Linux amd64 with four Go execution slots, a working race toolchain and Python with SQLite. The recorded run used Python 3.12.14 and SQLite 3.53.1. Use new synthetic data for each independent trial. Start with the test selectors unset. The normal engine and SQLite suites need no selection. The application selection covers the existing Pause tests.

```sh
export GOMAXPROCS=4 GOMEMLIMIT=1536MiB
for package in ./internal/continuousrepl ./tests/continuousrepl
do
  go test -count=1 -cpu=4 -timeout=35m -shuffle=181239 -v "$package"
done
for package in ./internal/continuousrepl ./tests/continuousrepl
do
  go test -race -count=1 -cpu=1,4 -timeout=40m -shuffle=181239 -v "$package"
done
go test -count=1 -cpu=4 -timeout=12m -shuffle=181239 -v -run '^Test.*Pause.*$' ./src/app
go test -race -count=1 -cpu=1,4 -timeout=12m -shuffle=181239 -v -run '^Test.*Pause.*$' ./src/app
```

Cloud ran the two packages separately and saved an ordinary engine coverage profile. Check for skips explicitly. The Windows build check used ordinary untagged amd64 test compilation and vet. Hosted Windows ran its existing tests. No guest or volume test is part of these commands.

**Optional larger checks.** Each selector below applies to its own process. Repeat the interruption and application selections with `-race`. The extended interruption selection also used `-cpu=1,4 -timeout=40m` under the race detector.

```sh
export GOMEMLIMIT=768MiB
SIMM_DECISION_TRIALS=all SIMM_PARTICIPANT_TRIALS=all SIMM_ROLE_ROLL_TRIALS=all \
  go test -v -count=1 -timeout=35m -shuffle=181239 -run '^Test(Participant|RoleParticipant|RoleHistory|Decision)' ./internal/continuousrepl
SIMM_DECISION_CHAIN=long go test -count=1 -timeout=2h -v -run '^TestSQLiteDecisionChain$' ./tests/continuousrepl
SIMM_DECISION_STOCK=60m SIMM_STOCK_ROLE_INTERVALS=1 \
  go test -count=1 -timeout=3h -v -run '^TestSQLiteDecisionHolder$' ./tests/continuousrepl
```

Use `SIMM_DECISION_CHAIN=dense` for the other continuous SQLite history. For the 22 inputs, use `-timeout=12m` and repeat the holder test with `SIMM_DECISION_STOCK` unset and then set to `scale`. With each size, leave `SIMM_STOCK_ROLE_INTERVALS` unset once and then use each integer from 1 through 10.

**Cost measurements.** Build each engine test binary once outside the working tree with `go test -c`. Run it from `internal/continuousrepl` with `GOMAXPROCS=4`, `GOMEMLIMIT=384MiB`, `-test.v -test.count=1 -test.timeout=5h` and one exact `-test.run` selection. Run timed binaries serially. Compile a second binary with `go test -race -c` for the one- and two-rollover holder runs.

| Test | Settings and purpose |
| --- | --- |
| `^TestRegisteredRoleLimit$` | `SIMM_REGISTER_FULL=1` for the single-file limit |
| `^TestRoleHistoryCapacity$` | `SIMM_ROLE_TIMING=1` and `SIMM_ROLE_HISTORY=paired` or `twice` for the same earlier participant |
| `^TestDecisionCapacity$` | `SIMM_ROLE_TIMING=1` and `SIMM_ROLE_HISTORY=full`, `twice` or `four` for the new holder |

For the repeated file comparison run `go test -count=1 -run '^$' -bench='^BenchmarkRoleArchiveChecks$' -benchtime=48x -benchmem ./internal/continuousrepl` with the 768 MiB target. The private evidence contains the case commands, timings, per-window measurements, input hashes, independent application reconstruction and hosted inventories.

### Evidence that still needs a LAB

No LAB work was resumed here. Obtain the owner's explicit authorization and a separate plan for any new host or guest. The [Windows tests](#checkpoint-61-resumption) remain a separate record. Do not infer guest qualification from the portable or hosted runs.

- Place the holder and its enrollment on an independent, non-reverting third system outside both restore sets. Verify its power, storage and backup boundaries. Restoring all three participants together can revive an old grant. Neither site can safely select a replacement on its own.
- Test independent host restarts, network loss in both directions, competing requests and withheld replies before and after each flush. Demonstrate a way to stop and exclude the previous live writer before permitting another. A stopped-file decision does not fence a running application. Keep both sides stopped when the outcome cannot be established.
- Measure actual Windows and NTFS behavior on authorized disposable storage, including power loss at the log, receipt and rollover boundaries. Preserve the before and after evidence and verify the exact decision on cold reopen. Determine an operating limit from observed latency, read traffic, memory and storage headroom.
- For each application use an approved, isolated consistency procedure. Validate stopped contents, the next transaction and writer counts on both return paths before considering live integration. These synthetic SQLite results do not qualify another application.

Preserve the original failures, partial trials, CI attempts and both guest shutdown records. No activation, deployment, merge, promotion or release. Windows ships first.

## Independent writer decisions and recovery measurements

**December 18, 2026 · Development only.** The owner handed [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7844209052) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911#issuecomment-7844213210) back to Codex Cloud at [28037240](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/28037240440f80b35a19a2ab42e13481e6c52db9). The thirteen Go checkpoints end at [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f). The engine remains inactive. The application does not import it. Existing replication methods, services and Pause are unchanged. The [Windows record](#checkpoint-61-resumption) remains separate.

### Restoring the two sites

The [third participant](../internal/continuousrepl/copy_participant_test.go) is a child of the Go test binary on loopback. It keeps a signed decision history and enrollment record outside both synthetic restore sets. On restart it receives no hint about the latest decision. A read uses a fresh challenge. A change must replace exactly the current point and can win only once. The caller stops on an uncertain reply and reads again. A missing or unreadable record never authorizes a new enrollment.

- [a0dbb2de](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a0dbb2de9d300c968846d067f44a19bfe03f9b5e) accepted one of eight concurrent proposals in each of three rounds. Repeating a winning proposal or reusing a prior answer failed.
- [437d0915](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/437d09153a956ca7a0e3285fbc5ecfde61793ea5) exercised 36 interrupted decisions. Eighteen blocked further use and 18 retained the decision. No application writer repeated. In six two-owner contests, exactly one decision persisted per contest. Only the two unambiguous winners invoked their writers. The retained current point also rejected an earlier role after two switches returned to the same site with unchanged application data.
- [4a773773](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/4a7737730ef7d2b1068834155abc0bfc3e795613) refused ten damaged histories. **Restoring the independent owner as well as the sites can revive an old grant.** That control checked the grant without invoking a writer. A process boundary on one computer cannot establish independent durability or fence a live writer.

### Continuing a full writer history

[1c26e40d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1c26e40d63eabae65fece7d2b3dfabe19ca327a9) adds [RoleHistory](../internal/continuousrepl/copy_rollover.go). Keep the original keys, directories, lineage, interval count and independently retained decision. Setting `Intervals` to zero selects 16,383 complete handoffs or writer intervals per file. Each consumes two transitions. The original single-file API stays available for its own histories.

1. Enroll the known stopped pair once with `CreateRegisteredCopies` and close it. For continuation use the same `RoleHistory.Open` and `Check` on both stopped copies throughout. Never switch formats to get past a full or uncertain record.
2. Retain the exact full ready point independently and close the owner. `Roll` checks both applications and consumes that point with a single independent decision before sealing the file. The first new entry binds the full previous signed prefix. The second carries forward the ready grant. The application log and its cursor stay put.
3. A lost reply can hide a committed decision. Do not vote again. `Resume` requires the exact committed successor and cannot advance the independent owner. Keep every predecessor. Preserve partial or conflicting evidence and stop for reconciliation. An offline `Verify` checks the archive against a pinned key and point. Reopen and check before any further operation.

[fbfad6c8](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/fbfad6c80a961f345b940f05dbbf1e356deede0e) covers six exit points at each of two boundaries, eleven incomplete histories and three contests, including competition with the older reader. Each contest had one winner. Two histories reaching the same grant through different operations produced distinct successors. A single-file reader refused the sealed history.

**Preserve the original failures.** At [bcaf562d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/bcaf562de88968c14516f539f7638e1b507bf61f), withdrawing a predecessor during a delayed read could allow sealing before an error. Two other cases could report success after losing a predecessor or child. Reopen refused all three. [52be8005](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/52be8005bd791e3b479d02ab96eea6dc0eb98767) checks again before sealing and reopens the signed chain after the last read. On Linux, a locked handle could still read the old file after its name moved. Eight further checks accepted a missing name or a byte-identical replacement for the active file, either vote or the separate `copy.floor` record. [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) compares all four names to the locked files. The original cases passed in ordinary and race builds. No writer ran in those failing controls. The checks assume private directories and cooperating owners.

### Full writer history

The ordinary continuation test performed 32,766 switches. The race test performed 16,383. Each forced a lost response to the first rollover, restarted the participant and recovered the exact decision. The longer run also dropped the second rollover reply. Neither rollover invoked a writer. One subsequent verified write advanced the application in each completed test.

| Go inputs | Selection | Switches | Sealed files | Last decision | Test seconds |
| --- | --- | ---: | ---: | ---: | ---: |
| [4a773773](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/4a7737730ef7d2b1068834155abc0bfc3e795613) · before the two reader fixes | Ordinary | 32,766 | 2 | 65,537 | 5,465.97 |
| [4a773773](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/4a7737730ef7d2b1068834155abc0bfc3e795613) | Race | 16,383 | 1 | 32,770 | 2,381.26 |
| [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) | Ordinary | 32,766 | 2 | 65,537 | 5,267.32 |
| [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) | Race | 16,383 | 1 | 32,770 | 2,808.26 |

The earlier ordinary capacity and stock checks remained active when Cloud resumed. At 16:28 UTC the two saved log snapshots covered 23,551 switches and 81 completed SQLite histories. Both match the start of the longer logs byte for byte. Only completed trials count here.

Each full file holds 32,766 transitions in addition to its initial entries. The first seal brought the file to 4,456,440 bytes. The second file reached 4,456,576 bytes because it starts with two entries. Each new file started with 272 bytes. The current ordinary run used 25.53 s for the first 1,024 switches and 234.02 s for the final 1,023 (24.9 versus 228.8 ms per switch). Each use rechecks retained bytes. A reopen also verifies the earlier signatures. Rollover bounds one file while the amount retained and checked continues to grow. These timings include competition for CPU and file operations.

The [original limit](../internal/continuousrepl/copy_register_limit_test.go) at [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) still refused a handoff and a writer reservation when only one entry remained. Both builds stopped at 32,767 entries (4,456,312 bytes) after 16,383 switches. Ordinary and race tests took 1,319.56 s and 1,643.26 s. Reopen and check at the last point took 3.267 s and 17.477 s respectively. This is the existing behavior without continuation.

### Stopped SQLite histories

[7740551a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/7740551abc80f98bb3d8da747836e46d67d3e41d) adds a rollover option to [the registered stock fixture](../tests/continuousrepl/registered_switch_test.go). Eleven stops inspect both copies as the write-ahead log grows, is truncated, disappears and is recreated. The test commits the next movement on a private copy and reopens it. An independent Python and SQLite replay rebuilt balances and ordered movements from the initial row counts, checked the current and next digest at each stop and recomputed each cumulative history. An incorrect movement count on the second copy had to fail before the independent decision.

The matrix used 256 rows with 64 movements and 8,192 rows with 256 movements. The original file and every interval setting from 1 through 10 give 22 inputs. Each history has four switches, six writer calls, 33 reopens and two refusals of stale restored states.

| Code and test | Histories | Movements | Rollovers | Reopens | Lost replies | Elapsed |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [7740551a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/7740551abc80f98bb3d8da747836e46d67d3e41d) · two participant variants, ordinary and race | 88 | 14,080 | 216 | 2,904 | 1,536 | 47 min 57 s |
| [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) · checked-in fixture, ordinary and race | 44 | 7,040 | 108 | 1,452 | 768 | 26 min 30 s |
| [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) · sustained, ordinary, one interval | 120 | 19,200 | 1,200 | 3,960 | 3,000 | 60 min 28 s |

The earlier comparison included a private test overlay with a separate signed participant. Its 44 process-backed histories recorded 768 deliberate exits and 1,624 starts. The later matrix ran the unmodified Go test. For each of the 22 inputs, the two later histories matched all four earlier histories on movements, final balances, the cumulative digest, grants, role and application entry counts, reopens and lost replies. The independent cumulative digests start with `e701e22a8943` for 256 rows and `4933afdf8c9d` for 8,192 rows. The elapsed times include validation and differ in workload.

The one-hour run finished the current history before stopping. It covered 30 histories each at 256, 1,024, 2,048 and 8,192 rows. Independent reconstruction matched all 1,320 stopped states and next movements. The test completed 480 switches, 720 writer calls and 240 stale-state refusals. Its largest end-of-history Go heap sample was 44.0 MiB. The final cumulative digest was `ee954033a581e6156356520fa1fcfee4640ef46efeb11810af59e08faba8469b`.

The first private build stopped on a helper name collision. Go 1.20 vet could not read a virtual source path in the second attempt. The combined private test file kept vet enabled. No such overlay is required for the checked-in SQLite test.

### Comparing pacing under the same faults

[0a5ba798](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0a5ba7987c156eac6fc310006477cf301d12f1a3) adds the optional [fast recovery controller](../internal/continuousrepl/adaptive_recovery.go). With the option off, 4,128,768 rate decisions matched the earlier implementation. The opt-in took 4,500 bounded early steps in 114,688 additional comparisons. It retains the same four-turn hold after a cut. During the next eight attempts on that stream, two consecutive confirmations with more work and quiet current and smoothed delays can earn the usual step sooner. That early step cannot exceed the rate before failure. An empty queue or a delay reaching either full-rate target closes the window.

Keep the original default. The [controlled service change](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/bcaf562de88968c14516f539f7638e1b507bf61f) uses real temporary journals and a virtual clock. With one failed attempt, ordinary adaptive pacing took 631.498 ms and early recovery took 580.572 ms. When the receiver slowed again on group five, the early increase cost another retry and took 762.642 ms. Ordinary adaptive stayed at one retry and 631.498 ms. Fixed pacing took 508.813 ms and 588.813 ms respectively. These are modeled times.

[ee7b38d6](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ee7b38d671db680b5d53e5d36a8a3fdd53a2e963) keeps the [original schedule](../internal/continuousrepl/scheduled_load_test.go) and adds [reversed and matched runs](../internal/continuousrepl/scheduled_policy_test.go). One epoch covers eight streams, 48 rotations and 3,072 confirmed records. The first attempts at rotations 8, 16, 24, 32, 40 and 48 fail on all streams. Each epoch confirms 120 MiB and charges 15 MiB again. The 2.5 MiB warm-up stays in the digest and outside timed payload totals. The common logical limit is 16 MiB/s. Both adaptive settings can fall to 4 MiB/s.

For context, take a stream that stays queued with quiet service after the first failure. The cut takes 16 MiB/s down to 12. The retry and next seven successes allow the default to step up to 13.5 after confirmation seven. The opt-in can return through 13.5 and 15 to 16 on confirmations four, six and eight. Across the 54 attempts per stream, summing each group's rounded-up byte interval for all eight streams gives 8.438 s fixed, 14.104 s adaptive and 9.925 s with early recovery under those assumptions. The meter can credit service between dispatches. These sums exclude outage and idle time and do not predict elapsed time.

All functional tests finished before these measurements. The four order runs took 845.31 s and the 18 matched runs took 3,883.65 s summed across test processes. All 22 used the same ordinary Linux binary with a 384 MiB Go memory target. Independent Python replay rebuilt every payload, offset, image, cursor and cumulative digest. All 176 epochs agreed by number. The final digest was `fbba9d950517a351d05fadfb3a9b8060515dc93c97689f67c62cdef6588be052`.

The timing tables use seconds. Finish spans the first timed offer through the last confirmation, including the outage. Wait counts pacing. P95 and P99 measure delay from scheduled offer to local confirmation at the 95th and 99th percentiles. Each gap is the median of paired differences, with positive values favoring the second policy. Epochs within one run share history. The summaries describe this fixture on this Cloud instance.

#### Original and reversed order

Four consecutive runs started with adaptive, fixed, fixed and adaptive pacing. Pair the same epoch number across runs 1 and 2, then 3 and 4. The original wall clock kept generating demand through the outage. Demand at restart ranged from 20 to 57.5 MiB. Gaps are adaptive minus fixed.

| Offer MiB/s | Equal demand | Fixed faster | Finish gap | Wait gap | P95 gap |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 4 | 3/4 | 4/4 | 1.433 | 8.138 | 0.013 |
| 8 | 3/4 | 4/4 | 4.921 | 4.528 | 3.227 |
| 16 | 0/4 | 4/4 | 5.219 | 4.679 | 4.506 |
| 32 | 1/4 | 4/4 | 5.383 | 4.893 | 4.761 |

Fixed finished sooner in all 16 pairs. The median improvement was 4.721 s overall, 4.786 s when adaptive went first, 4.721 s when fixed went first and 3.888 s in the seven equal-demand pairs. At 4 MiB/s both policies caught up before the last offer in all four pairs. The 8.138 s median wait difference there translated to only 1.433 s at completion. Waiting for future offers absorbs some of the saved pacing time. Neither policy caught up early at the higher offers. The [separate Windows comparison](CONTINUOUS_REPLICATION_VOLUME_LAB.md#checking-the-pacing-order) used different machines and timings.

#### Matching demand at restart

Let F denote fixed, A adaptive and R recovery. Cloud used FAR, RAF, ARF, FRA, RFA and AFR in that order. Each letter represents one eight-epoch run. After two confirmed rotations, eight more fall due during the outage. Each stream has four held by the writer, two in capture, none in delivery and two due outside. Restart demand is exactly 20 MiB. The next offer is due one interval after restart. Pair by order block and epoch.

There were 48 comparisons of all three policies. Each policy ran first twice, second twice and last twice. All matched rounds checked each dispatch interval against the selected rate, including retries. All eight streams got 54 timed turns apiece. The table gives median finish times. The last two columns give median paired differences, **adaptive minus recovery**. These can differ from subtracting the two finish medians.

| Offer MiB/s | Fixed | Adaptive | Recovery | Recovery beat adaptive | Finish gap | P95 gap |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 4 | 30.606 | 32.001 | 31.593 | 12/12 | 0.428 | 0.045 |
| 8 | 17.089 | 22.261 | 21.503 | 8/12 | 0.774 | 0.637 |
| 16 | 15.230 | 20.052 | 20.125 | 5/12 | -0.164 | -0.155 |
| 32 | 15.363 | 19.848 | 19.358 | 6/12 | 0.134 | 0.302 |

Fixed finished sooner than adaptive in 47 of 48 comparisons (median 4.297 s) and sooner than recovery in 48 of 48 (3.957 s). In the exception, epoch seven of block five at 32 MiB/s, adaptive took 18.510 s and fixed took 19.290 s. Storage and reply time summed to 9.11 s under adaptive versus 14.90 s under fixed. Matching the work does not hold machine delays constant.

Recovery beat adaptive in 31 of 48 comparisons. The median benefit was 0.428 s to finish, 0.070 s at P95 and 0.029 s at P99. It ranged from a 2.225 s loss to a 2.796 s gain at completion. At 16 MiB/s it was slower in seven of twelve pairs. Across the matched runs, every policy caught up before the last offer at 4 MiB/s and none did so at higher offers. The worst individual offer-to-confirmation times were 14.712 s fixed, 16.929 s adaptive and 16.432 s recovery. Maximum gaps between two dispatches on the same stream after restart were 2.068, 1.322 and 1.143 s respectively.

Together the trials confirmed 540,672 records (21,120 MiB), repeated 2,640 MiB and reopened streams 11,264 times. Another 440 MiB of warm-up payload was excluded. The highest observed admitted payload was 17.5 MiB. Outstanding demand reached 100.375 MiB on the original clock and 95 MiB on the matched clock. At most 85 and 79.5 MiB respectively remained outside the admitted queues. These are separate observations. The largest sampled Go heap was 287.5 MiB and peak process RSS was 324.5 MiB. No wire throughput or production recovery guarantee follows from these numbers.

### Test coverage and earlier attempts

The ordinary inventory at [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) retained every prior Linux test and subtest by name, with 23 additional engine tests and 40 additional subtests. Race detection at one and four CPUs matched it exactly at each setting. No skips or race reports. The ordinary engine covered 4,701 of 5,054 statements (93.0%). The standard SQLite and delivery digests matched independent replays on all three passes.

| Linux amd64, Go 1.20.14 | Tests per pass | Subtests per pass | Ordinary seconds | Race seconds, both settings |
| --- | ---: | ---: | ---: | ---: |
| Engine | 302 | 966 | 71.140 | 294.349 |
| SQLite | 13 | 71 | 117.167 | 284.092 |
| Application Pause selection | 8 | 5 | 5.136 | 39.321 |

Go reported package times. The full commands took 253 s ordinary and 688 s under the race detector, including builds. The extended participant and history selection passed 17 tests and 86 subtests per pass. Functional trials shared the Cloud instance. Source manifests for all thirteen checkpoints matched the corresponding commits. Linux and Windows amd64 `go vet`, layout, baseline, embedded renderer, release-note formatting and the application dependency check passed.

The first [Windows job on the handover revision](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50313888584/job/155199101247) and the [first source job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50322809861/job/155229978901) at [a0dbb2de](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a0dbb2de9d300c968846d067f44a19bfe03f9b5e) reached the package timeout. The [handover retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50313888584/job/155211728631) and [source retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50322809861/job/155243298544) passed on their respective unchanged revisions. The second timeout occurred in a file flush in `TestVirtualOutages/overload`. The participant test had passed.

[07601494](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/07601494fea8d1409e7bd76d3be937ce4abe893a) used existing Go parallel slots for independent tests. Two orders, ABBA and BAAB, retained the same 110 names and delivery digest. Median time at four Linux slots was 16.60 s serial and 7.75 s parallel. The [Windows package](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50329198024/job/155252243882) later took 585.878 s against a 600 s limit. [8f0080d9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8f0080d911d0c6b22a7a35cf2f09571c55cfa61c) confined that extra parallelism to Linux. The next [Windows run](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50333265921/job/155266422440) took 376.402 s. Hosted machines differ, so this does not isolate the effect of scheduling. The tests, required jobs and timeouts remain in place.

At [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) the [Windows package](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50337739989/job/155282017411) passed 304 engine tests and 966 subtests in 394.243 s without skips. [All 25 CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50337739989) and [handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50337739906) passed on the first attempt. The Windows Go application shards retained 1,974 tests, 567 subtests, the same 10 skips and all 24 Pause tests. See [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7844209052) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911#issuecomment-7844213210) for the last documentation revision and its separate checks.

An early history test had an unused import. A first backlog assertion expected seven held groups per stream. The measured point before dispatch has six held and two outside. Preserve those failures along with the file-loss cases above.

### Reproducing the portable checks

Use [98788af4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/98788af4615622160a95e164be9a700945d0484f) on Linux amd64 with Go 1.20.14. Cloud used Python 3.12.14 and SQLite 3.53.1. Use only synthetic temporary files. Start with all test selectors unset. Each opt-in applies to one command. No build tags are needed.

```sh
export GOMAXPROCS=4
GOMEMLIMIT=1536MiB go test -count=1 -cpu=4 -shuffle=181239 -timeout=35m -cover ./internal/continuousrepl
GOMEMLIMIT=1536MiB go test -count=1 -cpu=4 -shuffle=181239 -timeout=35m ./tests/continuousrepl
GOMEMLIMIT=1536MiB go test -race -count=1 -cpu=1,4 -shuffle=181239 -timeout=40m ./internal/continuousrepl ./tests/continuousrepl
go test -count=1 -cpu=4 -shuffle=181239 -timeout=12m -run '^Test.*Pause.*$' ./src/app
go test -race -count=1 -cpu=1,4 -shuffle=181239 -timeout=12m -run '^Test.*Pause.*$' ./src/app
SIMM_PARTICIPANT_TRIALS=all SIMM_ROLE_ROLL_TRIALS=all go test -count=1 -v -timeout=15m -run '^(TestRoleHistory.*|TestParticipant.*|TestRoleParticipant)$' ./internal/continuousrepl
SIMM_REGISTER_FULL=1 GOMEMLIMIT=128MiB go test -count=1 -v -timeout=4h -run '^TestRegisteredRoleLimit$' ./internal/continuousrepl
SIMM_ROLE_HISTORY=twice GOMEMLIMIT=384MiB go test -count=1 -v -timeout=5h -run '^TestRoleHistoryCapacity$' ./internal/continuousrepl
SIMM_ROLE_HISTORY=full GOMEMLIMIT=384MiB go test -race -count=1 -v -timeout=5h -run '^TestRoleHistoryCapacity$' ./internal/continuousrepl
SIMM_STOCK_ROLE_INTERVALS=1 SIMM_REGISTERED_STOCK=scale GOMEMLIMIT=384MiB go test -count=1 -v -timeout=15m -run '^TestSQLiteRegisteredFailback$' ./tests/continuousrepl
SIMM_SCHEDULED_LOAD=scale SIMM_SCHEDULED_POLICY=fixed GOMEMLIMIT=384MiB go test -count=1 -v -timeout=40m -run '^TestScheduledStreamRecovery$' ./internal/continuousrepl
```

- Repeat the extended participant and history selection with `-race -cpu=1,4`. Repeat the original capacity limit with `-race`.
- For the SQLite matrix use both ordinary and race builds. Leave `SIMM_STOCK_ROLE_INTERVALS` unset for the original case, then test each value from 1 through 10. At each setting run once with `SIMM_REGISTERED_STOCK` unset and once with `scale`. Use `60m` with one interval and a two-hour timeout for the sustained check.
- For pacing, keep the ordinary binary unchanged and run one process at a time. Keep `SIMM_SCHEDULED_LOAD=scale`. For the order check use `SIMM_SCHEDULED_POLICY` unset, `reverse`, `reverse`, then unset again. For matched demand select `fixed`, `adaptive` or `recovery` in the sequence above.

The earlier private comparison overlays are outside Git. The checked-in selections above run without them.

### Remaining decisions

An owner must be able to retain the latest writer decision outside both sites and their restore paths. Define how it survives loss of a site and how to stop or reconcile a writer when the current decision cannot be read. A separately reviewed design still needs real writer exclusion, application-specific consistency and power-loss evidence. Assess the cost of retaining and rechecking every predecessor before proposing an operating limit.

The Cloud checks used no personal computer, VM, driver, private lab data, raw storage or tagged volume tests. They establish no guest qualification. Preserve checkpoint 61, both shutdown records and the original failures. Keep #911 in draft. No activation, merge, promotion or release. Windows ships first.

## Writer recovery and sustained delivery

**December 17, 2026 · Development only.** The portable work for [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7808096380) starts at [1077030e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1077030edc55bc55d0c1778a2093292358b2104b) and ends at [30a95937](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/30a959370c638c2c17754f87daf05fb8038238ec) on `feat/continuous-replication-foundation`. See the [draft #911 checkpoint](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911#issuecomment-7808100521) for the documentation head and hosted results. The application, existing replication methods, services, Pause, dependencies and workflows are unchanged. Keep the engine inactive.

[Current writer](#retaining-the-current-writer) · [Interruptions](#interrupting-a-handoff) · [SQLite](#recovering-the-sqlite-copies) · [Backlog](#measuring-time-to-catch-up) · [Intake](#comparing-intake-under-identical-demand) · [Reproduction](#repeating-the-writer-and-delivery-checks) · [Limits](#boundaries-for-the-next-owner)

### Retaining the current writer

A signed stop proves the contents of an application copy. Two switches can return the same bytes to the same site with a different writer grant. At the original checkpoint, 120 of 125 combinations of two votes and the supervisor's role record disagreed. Of the five matching combinations, two were released, one was current and two could authorize **older** grants. This comparison invoked no writer.

[0dc974a9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0dc974a95db0c75daef800b31dec17816960f433) adds an optional [role register](../internal/continuousrepl/copy_register.go) for a new stopped pair. It uses a distinct signing key, journal directory and lineage. Retain the original signed configuration, the two site public keys and an independent authority for the exact latest journal index **and digest**. The authority must supply fresh authenticated reads and a durable atomic replacement of one exact predecessor. An identical second request must lose. Keep that authority outside the restore domain of the two votes, supervisor, journals and replicas. No deployed service supplies this guarantee here.

| Point reached | Permitted next step |
| --- | --- |
| New pair with a never-used independent point | Use `CreateRegisteredCopies` once after publication and verification at both sites. |
| Lost enrollment reply | Derive `InitialGrant` from the original configuration. Reopen with `OpenRegisteredCopies` and check it against both original stopped copies. Never enroll again to recover an uncertain result. |
| Role released | Neither site may write. Only the exact proposed grant with the destination's signature can complete acceptance. |
| Writer reserved | The old grant is consumed. Never repeat the observer to resolve an uncertain outcome. A signed inventory alone is insufficient. |
| Child durably prepared | Reopen the exact child, verify its independent evidence and finish both installations before publication. Confirm separately. |
| Lost acceptance or confirmation reply | Reopen and check the independently derived proposal against the current record and both stopped copies. Never replay the external replacement. |
| Incomplete record, mismatched point or unacknowledged suffix | Retain the evidence. Stop for reconciliation. No majority, repair from a replica or forced takeover. |

The registered path checks the local records, the tip of the signed role history and the independent point around the transition. A reopen verifies the full signed chain. A release and its acceptance, or a reservation and its confirmation, each require two entries. Fresh reads and callbacks do not fence a live process. The cooperative protocol still requires both applications stopped outside the one authorized interval.

With the independent point held fixed, the [restore test](../internal/continuousrepl/copy_register_test.go) refused 624 of 625 combinations of the four local files. Only the current combination opened. A private control varied the independent point too. Of 3,125 combinations, 3,120 disagreed, two matched a release, one was current and **two revived old grants when the independent point also reverted**. Neither test ran a writer.

### Interrupting a handoff

- [1b8e4d22](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1b8e4d22b731ac268672c2e6c463d0b05d14bcdd) checks lost enrollment replies and [competing owners](../internal/continuousrepl/copy_register_concurrent_test.go). Across 100 race-detector contests on one and four CPUs just one comparison in each pair succeeded, including identical proposals. Forty winning reservations invoked the observer exactly once. There were also four enrollment and 28 transition fault cases.
- [e2e56a74](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e2e56a748a532f1bcd2a255fc2d7a19d7e935876) adds [34 child exits](../internal/continuousrepl/copy_register_process_test.go) alongside the original 19. The 24 stops between local record changes blocked reopen. Six lost the independent reply. Four stopped after the writer grant or during application recovery.
- [30a95937](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/30a959370c638c2c17754f87daf05fb8038238ec) stops the [independent record holder](../internal/continuousrepl/copy_register_keeper_test.go) before the write, after a partial entry or after durable replacement at each of five transitions. All 15 cases passed in six ordinary and six race repetitions. These are controlled process exits on synthetic files. They do not test power loss.
- Another private control combined application log rollover and interrupted cursor writes on both sites. In 240 cases, 128 blocked reopen and 80 kept both roles blocked. The remaining 32 confirmed the prepared change once despite losing the confirmation reply.

An additional private trial ran **two recovery processes** from separate closed images. Each process finished all local writes before either could compare and replace the same independently held point on disk. The tests covered identical reservations, releases, acceptances and confirmations, plus competing release and write proposals in both orders. Both sites were tested. All 252 pairs produced exactly one independent commit. In 126 of them the winning process exited after this commit and before returning success. Across the contested intervals the observer ran 44 times. The 49 write reservations whose winners exited before the observer stayed blocked. No observation ran twice. The observer counts exclude changes prepared before a confirmation contest.

A private two-version check used the same 19 original interruption scenarios at both revisions. It changed only the choice of child executable for that test. All 152 cases returned the expected outcome across both directions, both builds and both CPU settings. The earlier reader refused the registered format at enrollment, release, acceptance, return and preparation. In all 20 refusals, the four saved records were byte-for-byte unchanged.

**Keep the initial failure.** All ten new cancellation checks initially failed. A fresh lookup could finish after cancellation, leading to unnecessary inspection, a consumed reservation, a missing reconciliation error or a late observer call on either site. [66ebfd42](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/66ebfd425f14a4c3e1f5dee8ca9a79537d937084) rechecks cancellation after lookup and before the first irreversible change or observer call. Once consumed, an interrupted reservation requires reconciliation. The [regression test](../internal/continuousrepl/copy_register_cancel_test.go) passed 200 race cases and 48 ordinary and race staging interruptions.

A private comparison kept the published tests and swapped only the two implementation files from before the fix. It ran the same 12 scenarios on one and four CPUs. In each build, the old code failed 22 of 24 cases. All 24 passed with the fix in both builds. The two previously passing cases covered cancellation after the seeds were already installed.

Both full [capacity trials](../internal/continuousrepl/copy_register_limit_test.go) at [0dc974a9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0dc974a95db0c75daef800b31dec17816960f433) completed 16,383 real signed switches and stopped at 32,767 entries (4,456,312 bytes). With one free entry, neither a release nor another writer reservation could start. Reopening and checking the final occupied history took 2.71 seconds ordinary and 17.53 seconds under the race detector. The register has no rollover protocol. Retain its entire history.

A private check on the published source also used the final two usable entries for an actual writer interval. One earlier interval and 16,381 role switches brought the journal to entry 32,765. The next interval crossed an application log rollover, a lost seed reply and a lost confirmation. Both builds reopened the exact child, verified both archives and refused further changes. The second observer ran once.

### Recovering the SQLite copies

[4dcea195](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/4dcea195074a5d026c7e35fddceb1f0d29d72ee8) adds [interrupted failover and return](../tests/continuousrepl/registered_switch_test.go) on private SQLite files. Each history switches four times and starts six writer intervals, two at home and four at the peer. The test loses 15 role replies, reopens 33 times and checks both sites at 11 stops. Two complete historical permission sets fail at the same application head. The final consumed reservation cannot start an observer. Each history ends with 22 role entries and 20 application entries.

The synthetic writer contends with a second SQLite connection and exits inside the next uncommitted transaction. At each stop, the fixture reads the database and write-ahead log (WAL) together. It checks ordered movements, row contents, balances, integrity and foreign keys on fresh copies, then commits one more movement and rejects a duplicate. Truncation, retirement and recreation of the WAL are distinct. An internally consistent older ledger can still be wrong for the required stop.

| Build | Source | Seconds | Histories | Switches | Movements | Lost replies | Reopens | Two-site stops |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Ordinary | da2a77a0 | 3,615.57 | 146 | 584 | 23,232 | 2,190 | 4,818 | 1,606 |
| Race | 4dcea195 | 7,235.11 | 256 | 1,024 | 40,960 | 3,840 | 8,448 | 2,816 |
| Race, 1 CPU | 30a95937 | 3,601.40 | 93 | 372 | 14,784 | 1,395 | 3,069 | 1,023 |

Across the three trials, the reader checked 495 histories and 5,445 two-site stops containing 78,976 committed movements in total. Totals count each movement once per history, excluding the extra disposable continuations.

The two-hour race run began before the cancellation fix. The single-CPU race run uses the published source. [da2a77a0](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/da2a77a0666ea5dbe568b929b61c9c9ddbea5a99) differs from that source only in a later test for the independent record holder. An independent Python reader rebuilt balances from an in-memory SQL aggregation and matched the movement digests and continuation at every recorded stop.

Two private controls distinguished application consistency from writer permission. A stopped SQLite database survived all 48 trials with interrupted reporting. Eight durably prepared observations completed once. Forty others stayed blocked.

A separate process held the current point through 72 abrupt exits of the Go replication owner. Nine stops ran on each site with 256 and 8,192 rows in ordinary and race builds. A reservation or an incomplete observation left 24 cases blocked, even when the proposed inventory was already signed. Forty prepared or published changes completed once. Eight confirmations had already committed. All 48 eligible cases then switched sites and verified one fresh batch. No interrupted observer ran twice.

A second, private SQLite comparison kept the published implementation unchanged. It put the independent point in a separate Go process using the signed, file-backed test keeper. Only the original enrollment marker, separate key and private path were supplied at restart. The parent cleared the cached point. The new process reread its journal. It never received a proposed latest value at startup. Every deliberately lost role reply now stopped that process immediately after durable replacement.

All 72 replication-owner exits were repeated. The holder also stopped before recovery in each case, in addition to 472 exits at lost replies. All 72 outcomes matched the in-memory comparison. The 24 uncertain changes stayed blocked. The 48 eligible changes completed or were verified once and continued at the opposite site.

The race build at `30a95937` also repeated all 256 histories from the earlier two-hour race trial. It used a fixed count and the same row sizes, batch order and interruption points. All 40,960 movements and 2,816 two-site stops matched, including each disposable continuation. The separate keeper reopened after 3,840 lost replies, with 22 role decisions and 23 keeper entries per history including enrollment of the keeper itself. The repeated workload took 5,686.52 seconds. The length of the write-ahead log matched at 2,816 of 2,816 stops. The application checks compared the ordered transactions independently of that length. These repeats check the earlier results. They are excluded from the sustained totals. All directories share one Cloud host. The independent holder remains a test fixture. These process exits cannot establish storage durability after power loss.

**SQLite version changes.** A separate private comparison used SQLite 3.53.1 at one site and 3.46.1 at the other, then swapped them. Both the ordinary and race builds tested 256 and 8,192 rows. The adapter chose the interpreter for the unchanged application script. The starting site wrote the first and fourth batches. Its peer wrote the two middle batches, truncated the log, retired it and created its successor. The eight histories made 32 switches, lost 120 role replies and checked 1,280 committed movements at 88 two-site stops.

Both SQLite versions opened independent disposable copies of the same database and optional log. Across 1,016 comparisons of 56 stopped exports, both versions reproduced the same ordered contents and next transaction. Each also verified integrity, foreign keys and duplicate rejection. The unmodified fixture suite passed all 13 tests and 71 subtests on SQLite 3.46.1 in both builds. The independent reader refused eight altered copies of the results, including an older image identifier with the same log length. These are separate compatibility checks. The sustained totals above exclude them.

### Measuring time to catch up

[da2a77a0](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/da2a77a0666ea5dbe568b929b61c9c9ddbea5a99) adds [scheduled demand](../internal/continuousrepl/scheduled_load_test.go) for eight streams on one aggregate 16 MiB/s ceiling. Each larger round starts with eight changes per stream during an interrupted seed. Confirm that 2.5 MiB separately. Then offer 48 bursts of 2.5 MiB, or 3,072 updates and 120 MiB per round. Each stream encounters six interrupted exchanges with recovery after reopen. The six causes are a closed connection, a short write, a lost response, cancellation, Pause and a damaged proof. The 15 MiB repeated per round also counts against the ceiling. Check it at dispatch before receiver work. Each round includes 64 reopens.

The clock continues during an eight-interval delivery stop after two successful rotations. At 4, 8, 16 and 32 MiB/s offered, that stop lasts at least 5, 2.5, 1.25 and 0.625 seconds. Fixed pacing uses the ceiling. Feedback can reduce it to 4 MiB/s. One producer per stream retains at most one uncommitted offer. Further due work comes from elapsed deadlines. The 17.5 MiB limit covers admitted, unconfirmed payload in the three journal stages together. It excludes the oracle, SQLite, transport, memory use, file allocation and demand still waiting to enter.

| Build | Source | Seconds | Rounds | Updates | Confirmed MiB | Repeated MiB | Reopens | Worst delay (s) |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Ordinary | da2a77a0 | 7,221.22 | 212 | 651,264 | 25,440 | 3,180 | 13,568 | 38.98 |
| Race | 30a95937 | 3,609.26 | 66 | 202,752 | 7,920 | 990 | 4,224 | 47.57 |

The two shared-load runs confirmed 33,360 MiB and repeated 4,170 MiB. Independent reconstruction matched every ordered image commitment. The builds produced the same commitment at every shared round. The clocks include actual file operations and waits on this Cloud worker. The workloads overlapped and the host load varied.

Measure **prefix** from the end of the outage to local confirmation of all work due at that instant, including blocked offers. **Clear** ends at the first observed confirmation of all work then due. **Early** counts rounds that cleared before the final offer. **P95** is the median of each round's 95th percentile from scheduled offer to local confirmation. The two delay components measure the wait to enter the journal and the subsequent wait for confirmation. Do not add their percentiles. All times below are seconds. The two peaks are independent maxima sampled at delivery turns. Outside is the directly observed difference at each turn.

| Build | Pacing | Offer MiB/s | Early | Prefix | Clear | P95 to enter | P95 after entry | P95 total | Peak due MiB | Peak outside MiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Ordinary | Fixed | 4 | 23/27 | 3.06 | 6.31 | 0.88 | 4.58 | 4.70 | 25 | 9.875 |
| Ordinary | Adaptive | 4 | 9/27 | 3.44 | 26.02 | 0.86 | 4.56 | 4.62 | 38.375 | 23 |
| Ordinary | Fixed | 8 | 0/27 | 3.99 | 18.34 | 4.54 | 3.57 | 6.90 | 82.25 | 65 |
| Ordinary | Adaptive | 8 | 0/27 | 3.91 | 23.91 | 7.61 | 3.88 | 11.21 | 82.5 | 65.125 |
| Ordinary | Fixed | 16 | 0/26 | 6.42 | 17.41 | 10.36 | 3.15 | 12.21 | 99.125 | 84 |
| Ordinary | Adaptive | 16 | 0/26 | 8.52 | 24.79 | 15.18 | 3.95 | 18.84 | 105.875 | 90.375 |
| Ordinary | Fixed | 32 | 0/26 | 11.48 | 18.00 | 13.89 | 2.95 | 16.01 | 115 | 99.5 |
| Ordinary | Adaptive | 32 | 0/26 | 15.03 | 24.77 | 17.89 | 3.95 | 21.55 | 115 | 99.5 |
| Race | Fixed | 4 | 0/9 | 6.04 | 32.64 | 6.91 | 6.17 | 10.80 | 71.25 | 56.125 |
| Race | Adaptive | 4 | 0/9 | 7.22 | 44.04 | 13.31 | 6.77 | 19.68 | 68.375 | 53 |
| Race | Fixed | 8 | 0/8 | 11.50 | 32.59 | 18.77 | 6.41 | 22.30 | 94.75 | 79.375 |
| Race | Adaptive | 8 | 0/8 | 13.71 | 39.45 | 23.24 | 6.42 | 28.54 | 95.625 | 80.125 |
| Race | Fixed | 16 | 0/8 | 19.10 | 35.69 | 27.33 | 6.24 | 30.98 | 110.875 | 95.375 |
| Race | Adaptive | 16 | 0/8 | 20.32 | 40.43 | 29.38 | 6.55 | 34.76 | 108.375 | 92.875 |
| Race | Fixed | 32 | 0/8 | 30.44 | 30.44 | 26.50 | 5.41 | 30.04 | 117 | 101.875 |
| Race | Adaptive | 32 | 0/8 | 40.63 | 42.27 | 34.71 | 6.79 | 40.07 | 115.625 | 100.375 |

At offers of 8 MiB/s and above, 0 of 158 ordinary rounds cleared before the final scheduled offer. The journal bound held even as writers waited to enter. The highest measured outstanding demand was 117 MiB. A pacing ceiling alone does not predict how quickly a backlog will clear.

### Comparing intake under identical demand

The main experiment refills the source during the delivery callback. A private comparison ran eight independent producers alongside the same single delivery owner. It alternated which approach went first and checked every recovered byte and the ordered histories. Under shared load, independent producers finished sooner in 15 of 16 ordinary pairs and 8 of 8 race pairs. The median paired differences were 6.32 s faster and 5.63 s faster, respectively.

A second ordinary test ran after the other SIMM loads ended. For each of 16 histories, all four variants started from the same eight images. Each variant occupied each position once per offered rate. The reader rebuilt all 196,608 offer, admission and confirmation records and checked all 64 final commitments. Changing from serial intake to independent producers finished sooner in 30/32 pairs (median 1.60 s faster). Using fixed instead of adaptive pacing finished sooner in 32/32 pairs (median 4.79 s faster). These are observed effects of the whole fixture, including verification work, local storage and callback timing. They establish no production rate or default.

Serial callbacks could admit extra work before the outage. This happened in 18 of the 32 serial rounds, with up to 15 MiB already admitted and waiting. The independent producers each waited after two successful groups. A separate run gave serial intake the same limit. Both methods then began the outage with zero unconfirmed payload in the journals in all 64 rounds. The clock continued, so more demand could already be due outside. The reader checked another 196,608 record timings and matched each of the 64 original commitments.

With that limit, independent producers finished sooner in 31 of 32 pairs (median 1.28 s faster). Fixed pacing finished sooner in 32 of 32 pairs (median 4.95 s faster). The table shows median paired changes in seconds within this repeat. Negative values mean shorter times with independent intake or with fixed pacing, respectively. Each rate has eight pairs for each comparison. Early counts individual runs that cleared before the last offer.

| Offer MiB/s | Early | Producers faster | Finish change | P95 change | Fixed faster | Finish change | P95 change |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 4 | 16/16 | 7/8 | -0.06 | -0.19 | 8/8 | -1.47 | -0.01 |
| 8 | 2/16 | 8/8 | -1.24 | -0.92 | 8/8 | -5.14 | -2.92 |
| 16 | 0/16 | 8/8 | -1.51 | -1.56 | 8/8 | -5.59 | -4.98 |
| 32 | 0/16 | 8/8 | -2.28 | -2.33 | 8/8 | -5.36 | -4.67 |

Only two runs at 8 MiB/s cleared early in the repeat, both using independent producers with fixed pacing. Neither method caught up before the last offer at 16 or 32 MiB/s. Faster completion after an outage and keeping up with continuing demand are separate results. A separate installation of Python 3.13.5 with SQLite 3.46.1 reconstructed the same paired timing results and transaction digests from the retained logs without the Git checkout.

### Repeating the writer and delivery checks

Use Linux amd64 with Go 1.20.14 and Python 3 with the standard SQLite module. Cloud used Python 3.12.14 and SQLite 3.53.1. Use temporary files and leave opt-ins unset for normal tests. Run the long commands separately as needed. Use no build tags. The example limits are soft Go memory targets.

```sh
go test -count=1 -cpu=4 -shuffle=172017 -timeout=35m -cover ./internal/continuousrepl ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=172017 -timeout=40m ./internal/continuousrepl ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=172017 -timeout=12m -run '^Test.*Pause.*$' ./src/app
go vet ./internal/continuousrepl ./tests/continuousrepl ./src/app
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/continuousrepl ./tests/continuousrepl ./src/app
SIMM_REGISTER_FULL=1 GOMEMLIMIT=128MiB go test -count=1 -timeout=4h -v -run '^TestRegisteredRoleLimit$' ./internal/continuousrepl
SIMM_REGISTERED_STOCK=scale GOMEMLIMIT=384MiB go test -count=1 -timeout=15m -v -run '^TestSQLiteRegisteredFailback$' ./tests/continuousrepl
SIMM_SCHEDULED_LOAD=scale GOMEMLIMIT=768MiB go test -count=1 -timeout=30m -v -run '^TestScheduledStreamRecovery$' ./internal/continuousrepl
```

Use `60m` or `120m` in place of `scale` with `-timeout=3h` for the sustained tests. Repeat with `-race` for race detection. A long run finishes the current history or round before stopping. The private controls and independent readers are separate from these repository tests. The readers rejected all 60 altered result summaries and 38 changes to record timings, order, sizes or summary values in memory. The latter used recomputed checksums to test the content checks independently.

At [30a95937](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/30a959370c638c2c17754f87daf05fb8038238ec), ordinary Cloud checks passed 279 engine tests with 926 subtests, 13 SQLite fixture tests with 71 subtests and eight existing in-memory Pause tests with five subtests. The two race settings repeated the same selection. No skips. The ordinary suite covered 4,481 of 4,821 engine statements (92.9%), including 65 of 69 in the role register. Targeted private fault tests reached all 69 in that file. An offline run verified 153 tracked inputs with empty caches. The initial isolation scan also matched test files. A production-only scan and the Linux and Windows application dependency lists confirmed that the engine remains disconnected. Layout, baseline, collector provenance, renderer and release-note checks passed. Untagged compilation and static checks also passed for Linux 386, Linux ARM64 and Windows amd64. Only Linux amd64 executed in Cloud.

[All 25 CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50077707007) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50077707162) passed on the first attempt. The [hosted Windows job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50077707007/job/154389871287) on PR checkout `d717e80a` passed 281 engine tests with 926 subtests. All Cloud engine names matched, plus the two Windows fixture tests. The four hosted Windows application shards retained all 1,950 passing tests including 24 Pause tests, all 534 subtests and the same ten application skips. The engine had no skips. Preserve the earlier browser failures below.

### Boundaries for the next owner

**Next decision before integration.** Identify an owner for the current point that survives loss or restoration of either site. The single-host keeper cannot establish that property. Require fresh authenticated reads, one winner during concurrent updates and a safe stop whenever the current point cannot be verified. A successor to a full register would also need a durable link to the exact previous tip and proof that reopening the old history cannot revive a writer. Never create a replacement enrollment to work around the limit.

Preserve the history of checkpoint 61, including the stage 16 pause, shutdown records and original failures. The owner maintains the separate Windows qualification history in [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911). This Cloud work changes no lab result. It used no personal computer, VM, driver, tagged volume tests, private lab files or raw storage. No live fencing, production recovery time, power-loss guarantee or guest qualification follows from these checks. Keep #911 in draft. No merge, promotion or release. Windows ships first.

## Initial sync and recovery across private copies

**December 17, 2026 · Development only.** The eight Cloud experiments start at [40249321](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/40249321eff6d026618933e3e8b01134403ce265) and end at [e29bfd95](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e29bfd95e67f469c523d20ecb423910671471a38). Codex Cloud was the sole writer on `feat/continuous-replication-foundation`. [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7800024933) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) carry the documentation head and its final jobs. The [preceding checks](#signed-log-rollover-and-interrupted-recovery) and their failures remain intact. The engine is inactive. Application methods, jobs, services, Pause, dependency files, workflows and release inputs are unchanged.

[Block reuse](#transferring-a-signed-successor) · [Initial copy](#checking-writes-during-the-seed) · [Rollover](#crossing-the-signed-log-limit) · [Role handoff](#changing-the-writer-and-returning) · [SQLite](#checking-the-application-files) · [Outages](#replaying-an-outage) · [Pacing](#sharing-one-payload-rate) · [Endurance](#sustained-recovery-checks) · [Reproduction](#repeating-the-eight-experiments) · [Windows](#where-windows-is-required)

### Transferring a signed successor

[d94e82aa](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/d94e82aa7568dc7259e33400aae447729d9dbc05) adds [local block reuse](../internal/continuousrepl/chunk_delta.go) for a prepared, signed index. Keep the original stopped writer, its separately authorized data plan, the exact signed parent and a fresh receiver. Verify the entire parent, including blocks that will change. For reuse require the same lifetime ID, name, offset, length and digest. Recheck each reused block on read and on write. A recreated file with the same bytes has a new identity. A plan, a partial receipt or validation of the index alone cannot establish an application recovery point.

Use one delta owner. After interruption reopen both stores, check the committed prefix and rebuild the delta. Retry only the next request or the exact last receipt. A stale or corrupt parent, inconsistent read, incorrect signature or invalid progress page stops the transfer. Twelve concurrent retries shared one fetch. Finish by publishing and inspecting the exact stopped writer through `ChunkReplica`. All callback readers expire on return.

| Copy trial in each build | Unique payload | Repeated payload | Verified reuse | Receiver writes |
| --- | ---: | ---: | ---: | ---: |
| 256 MiB with one changed byte | 1 MiB | 0 | 255 MiB | 256 MiB |
| Same change with disconnect | 1 MiB | 1 MiB | 255 MiB | 256 MiB |
| 5 GiB across 4 GiB and tail | 3 MiB | 1 MiB | 5,117 MiB | 5 GiB + 7 B |

The 256 MiB counter includes the first parent verification. It counted 511 MiB of parent reads, 1 or 2 MiB of sender reads and 257 MiB of receiver reads. The extra receiver read checks a lost receipt. The 5 GiB copy counter starts **after** binding the verified parent. It counted 5,117 MiB of parent reads and 5,121 MiB of receiver reads. It excludes reopen scans. Sender reads including inventory and publication were 15 GiB plus 4 MiB. These payload counters exclude journal metadata, framing and filesystem overhead. The first private interruption fixture asked for a point after closing the guard. It now saves that point first.

[ac8a4b62](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ac8a4b62ec11516ce9dc78e9f73e6df0a8f7d6c5) requires explicit `MeasureLargeChunks` and `LargeChunks` with distinct format and signature domains. The default 8 MiB per image, two-image aggregate budget, 64-file bound and ordinary 256 MiB data limit still apply to their respective paths. Never fall back to a larger parser after an error. The opt-in maximum is 10 GiB. Full 1, 4 and 10 GiB generated inventories used one complete receiver at a time with 1,025, 4,097 and 10,241 blocks. Each store adds an 80-byte header and separate small journals.

[fd44e383](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/fd44e38374a7b77ca4070b4b6b8facf2a7532ddb) kept two complete 5 GiB stores for a single-member parent and successor. The edits were at 4 GiB minus one, 4 GiB and the final byte. The original 5 MiB miniature combined two edits in one block. Its 10 MiB replacement keeps all three distinct. Each full ordinary and race trial checked every byte twice, including unaligned reads across 2 and 4 GiB where present. An independent program regenerated all 20 GiB and matched all four hashes. The 5 GiB successor was `69935edc97a1e5cf5d7e1ca3e29e78f56f2bd8e5aa9588d71b32dd8de79e6ea3`. The 10 GiB result was `bbec7605b15f151c64abfb5a4342beecb7a893b2828e4f5a22fea9a40f17fce9`.

### Checking writes during the seed

[0dc08d2e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0dc08d2e131b3a7061f81fd9d4378cfcb5a830e6) joins the [immutable seed and ordered history](../internal/continuousrepl/initial_sync.go). Take the seed and starting cursor together. Retain a separate, complete writer trace. Allow capture while copying, release delivery only after confirmation and repeat a partial seed from zero. A lost receipt can be recovered from the verified target. The producer must retain the first blocked offer or mark history lost. Require a stopped writer, exact input release, durable receipts, matching trace and application check. Pause alone cannot establish this stop.

Ten writes actually overlapped two transfer attempts. All 51 ordered changes survived three reopens. A separate sequence survived four process exits. Omissions, substitutions and reversed updates failed even when overwritten data left identical final bytes. [00c0c6a4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/00c0c6a4106ae68aa8e1ed56d3da6999b252d6d9) addresses 19 incorrect successes with stale stored evidence on open handles, plus a read error whose cause was previously lost. Check current pages, exact lengths, capture head and stored seed.

[a7fe941b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a7fe941ba846dfd1ace2c9a274e32e98169b8e08) adds [one check around the whole application](../internal/continuousrepl/initial_group.go). The old sequence of individual inspections followed by `InspectCurrent` missed nine changes during a later group callback. Use `FrozenGroup.InspectInitial` for a stopped group from initial transfer. It binds the same handles and trace descriptors, then checks every history after the first independent pin read and again after the last one. Keep traces immutable. The application callback must be read-only. Discard its result on **any** failure, including a changed pin or lost writer log.

### Crossing the signed log limit

[2c683d1b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2c683d1b5a57e078539345e9641a33f91e8d233c) adds an isolated [supervisor](../internal/continuousrepl/guard_supervisor.go) above the existing [offline switch](#when-a-signed-log-fills). Use only one supervisor, a different key from the writer and an independently retained [cursor](../internal/continuousrepl/guard_cursor.go). Reserve room for observation, preparation and publication. If all three entries cannot fit, freshly inspect the stopped pair, save the switch intent bound to the set and operation, switch, save the new point and inspect again. Each signed advance needs its own durable acknowledgement before changing the local witness or running a writer.

A pending switch permits only its exact continuation. An unmatched signed suffix blocks recovery. Never repeat a writer interval to resolve a missing acknowledgement. A fully acknowledged preparation can resume the same child with its original signature. Keep all segments and verify the archive. This automatic switch applies to the small stopped supervisor fixture. The separate incremental SQLite inventory uses explicit handoffs with full chunk checks.

At five small capacities, seven replacements each passed with the expected segment and index at every step. Eleven cursor write and sync faults, five process exits and single-byte cursor damage were checked. Both real limit trials reached 32,768 entries after 10,922 replacements. Grant 10,923 occurred exactly once after the switch. Reopening verified entry five of segment one and the archive. Ordinary and race times were 2,061.29 and 2,545.53 seconds.

### Changing the writer and returning

[2fe95a7c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2fe95a7c59fd48e5655970d02e7a40e60e5dd6e3) models [planned switching](../internal/continuousrepl/copy_handoff.go) between stopped private copies. Enroll once against the original signed application. Require a signed release before acceptance and both copies at the exact same independent stop. The departing site loses its role first. A lost reply requires checking the exact derived proposal. Each writer receives only a private, bounded snapshot. Prepare and stage both copies, publish and confirm before another interval. Keep incomplete votes, unconfirmed tails and interrupted observations blocked.

The first test exposed spare capacity in cloned slices. The snapshot now restricts capacity to file length. A further check found that after a switch and return with no writes, restoring both votes could admit stale permits from either site. [02bf5b4d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/02bf5b4d14a10ddd612833b78efbfa2c7d5806bb) binds lineage, application head, site, revision, phase and operation to a third 64-byte record in the independently protected cursor directory. All three records must agree. [f2c0bae6](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f2c0bae6490b1d616e207b8d4abdc2712de9ae4f) covers 19 real exits following synced transitions or a grant, in addition to 36 write and flush faults. No duplicate grants occurred.

A separate private comparison combined a role change with the next automatic rollover. At each of five independent cursor updates, inject a refused write, a torn write or a failed sync. Both sites passed four ordinary and four race repetitions. Of 240 cases, 128 blocked reopen and 80 kept both roles blocked. In 32 cases the cursor could be read back and synced on reopen after preparation or publication. Only that child could finish. No replay granted another interval. A refused operation may require explicit reconciliation and retention of the original evidence.

A private check tried all 125 combinations of five states across the three records. All 120 disagreements failed. Two complete released states admitted no writer. Only the current ready state matched the current grant. **Reverting all three records together at an unchanged application head can still revive either older role.** Both matching historical states demonstrated this limit. No writer ran in that comparison. The simulation assumes independent non-reverting evidence and cooperative exclusion. It provides no live fencing.

### Checking the application files

- [3574248a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3574248a166c5c284a9efeff007ef64f88cf0cd9) exercises [SQLite return](../tests/continuousrepl/planned_switch_test.go) with 256, 2,048 and 8,192 rows. Each ordinary and race case reached 16 committed movements at the first site, 48 at the other and 64 on return. Each made 17 reopens and verified independent balances, ordered movements and signed files on both sides.
- [680f2808](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/680f2808dc2b4cb81fab9acf538f42a73112f3c8) exercises [incremental SQLite recovery](../tests/continuousrepl/incremental_stock_test.go) through 11 stops, 640 movements, five explicit log switches and 27 whole-file comparisons. A separate Python inventory predicts reusable blocks. The fixture cuts the first changed response short and drops one durable receipt per successor. Recreated write-ahead logs cannot borrow the old identity. Both 393,216-row builds verified the six-segment archive.
- In each large run the 230,678,528-byte initial set required 232,251,392 body bytes. Across ten successors totaling 2,145,433,736 bytes over time, the receiver reused 1,952,407,552 database bytes and 2,097,152 log bytes. The private TLS loopback delivered 190,929,032 unique bytes plus 4,194,304 in interrupted responses. The 195 responses carried 195,123,336 bytes excluding framing.
- [6fada349](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/6fada349976f5873aef9beb93c16a04a7c2ff2a6) overlaps [four partial transfers](../tests/continuousrepl/overlapping_seed_test.go) with real SQLite commits. Two databases and two hot rollback journals kept the same lengths. One transfer restarted halfway through. The 64-interval case advanced from two to 130 committed transactions. At copy completion 5,088 updates were in writer logs and 32 in capture. The shared link confirmed 20,534,272 bytes across 5,120 updates. Four lost receipts added 65,600 repeated bytes. Both recovery orders matched the two independent pre-exit digests. These observations describe changes between stopped inventories. They cannot attest to every SQLite system call.
- A separate SQLite check built the two databases without attaching them to each other or interrupting any writer. It set balances directly from each transaction number. Both files matched the stopped recovery hashes in 34 observations after 10 commits and four after 130. Independent row calculations reproduced both checkpoints and a total balance of 64,992 across all 131 states. The file comparison used the same SQLite 3.53.1 library and schema.

### Replaying an outage

[31c4895e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/31c4895e8338ca83422d5b29c115be8dcd454e01) uses [a virtual offer and service clock](../internal/continuousrepl/virtual_outage_test.go) with real temporary journals and ordered application writes. The producer offers 300 bytes every 15 virtual seconds. Charge 100 ms of storage per record, 250 ms per reply and one lost group of eight records. The following results matched across four ordinary and four race repetitions. An independent integer calculation reproduced the completed schedules.

| Outage | Service | Updates confirmed | Peak due | Peak in rings | Virtual seconds from resume to empty |
| --- | ---: | ---: | ---: | ---: | ---: |
| 5 min | 60 B/s | 35 | 26 | 26 | 221.05 |
| 1 h | 60 B/s | 369 | 246 | 246 | 1,934.95 |
| 6 h | 60 B/s | 2,193 | 1,446 | 1,446 | 11,294.35 |
| 10 min | 15 B/s | 80 | 65 | 36 | 1,771.55 |
| 1 h | 15 B/s | 480 | 317 | 36 | 9,824.05 |

At 60 B/s the queue emptied while arrivals continued. At 15 B/s the queue emptied only after arrivals ended. Three bounded rings held at most 36 updates in the overloaded cases. One more payload could remain with the writer. An integer schedule represented later demand. Losing that one offer forced reconciliation after 10-minute and six-hour outages, including after reopen. No wall-clock outage is claimed.

### Sharing one payload rate

[d91ef803](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/d91ef8032b1c7b6e2de5482a71f5424490dca3c3) gives one isolated [delivery owner](../internal/continuousrepl/adaptive_groups.go) a serial turn for each ready stream. Bound total logical payload including retries. Fairness is by group, so byte shares can differ. Count only disjoint service and preparation between dispatches. Charge the entire first group, discard excess credit and bound the effect of an isolated delay on feedback. Measure storage and confirmation separately. A blocked sender still has to honor cancellation.

The first trials exposed slow recovery after an outlier and a reset every fourth refill. After bounding one outlier, a short trace ended at 31 instead of 25. The extended trace reached 25. Both recovered to 100. Another trial took 47.48 seconds at the floor with fixed costs even without added faults. [2d60827b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2d60827bf7302aa0f79be9c3c39707dee5ffdd3e) scales the delay targets with group spacing. It passed 8,064 constant integer combinations and 16,384 varying charges. [e29bfd95](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e29bfd95e67f469c523d20ecb423910671471a38) also counts a refill that occurs during a successful send. The first regression stayed at 75 after 48 healthy turns despite new work at 47 confirmations. The added nonblocking sample restored 100 while the idle control stayed at 75. It cannot reverse a receipt or change any existing application setting.

A private comparison used all 64 registrations on a shared 1 MiB/s payload limit with real timers and private files. Groups varied from 5 to 65,536 bytes. Eight sources started paused and eight were temporarily busy. Every stream lost its first receipt and reopened both endpoints. Each run, ordinary and race on one and four CPUs, confirmed 14,417,760 bytes in 3,840 records and repeated 600,740 bytes. Every eligible stream ran within 64 attempts. Every stream recovered its ceiling. A separate calculation matched all 1,600 dispatches in order and all 64 final images in each run.

The [measured link](../internal/continuousrepl/adaptive_load_test.go) sent one stream at an 8 MiB/s ceiling. Each run confirmed 3,072 updates averaging 32 KiB in groups of eight. Each fault case included four 45 ms storage delays, four 15 ms response delays and four lost receipts. This required 388 attempts for 96 MiB plus 1 MiB of retries. Clean cases needed 384 attempts. Full wait charges the whole group before each send. Credit subtracts measured service and preparation only. Adaptive also adjusts the rate to measured delays and demand.

The same verified binaries ran 36 real transfers alongside other SIMM tests and 36 after they ended. The table gives elapsed seconds from start through source confirmation for the two ordinary run orders. Equal values after rounding appear once. Host load and filesystem caching were uncontrolled.

| Cloud load | Offered MiB/s | Faults | Full wait | Credit | Adaptive | Oldest adaptive offer |
| --- | ---: | --- | ---: | ---: | ---: | ---: |
| Shared | 4 | Yes | 24.23–24.28 | 24.16–24.18 | 24.16–24.31 | 0.55 |
| Shared | 8 | Yes | 20.51–21.60 | 13.55–14.27 | 14.98–16.06 | 4.09 |
| Shared | 16 | Yes | 19.73–20.00 | 13.31–13.46 | 14.17–14.34 | 8.35 |
| Shared | 8 | No | 19.13–19.93 | 12.91–13.20 | 13.75–13.79 | 1.82 |
| Alone | 4 | Yes | 24.19 | 24.15–24.17 | 24.16–24.18 | 0.49 |
| Alone | 8 | Yes | 17.57–18.79 | 12.79–12.88 | 13.44–13.84 | 1.87 |
| Alone | 16 | Yes | 18.30–18.36 | 12.65–12.83 | 13.47–13.69 | 7.71 |
| Alone | 8 | No | 17.53–17.58 | 12.57–12.63 | 12.47–12.58 | 0.61 |

The last column measures the longest time in seconds from the scheduled offer to a successful peer reply. It excludes the subsequent source confirmation. With faults and an offer of 8 MiB/s, credit alone finished fastest in all four ordinary comparisons. Adaptive pacing finished ahead of full wait in all four. It regained the ceiling during every run and ended there in three. One shared run ended at 6.42 MiB/s after three earlier recoveries. In the same order of methods, the forward race runs at that load took 24.87, 17.08 and 21.05 seconds with other tests, then 21.83, 14.28 and 15.58 seconds alone.

The [earlier 8 MiB/s controls](#measuring-pause-and-catch-up) without deliberate stops took 17.55–18.12 seconds alone and 18.72–28.21 with competing work. Grouping and timing differed. Even the new clean trials took longer than the 12-second input schedule. The cap limits attempted payload. It cannot predict how quickly a receiver will confirm it.

A separate four-stream model scheduled 24 hours of work. At 8 MiB/s the 2,764,800 groups and 3,600 retries finished at 40 h 18 min for full waits, 26 h 53 min with service credit and 28 h 33 min with feedback. At most 52 groups were resident. The rest existed on the clock only. Separate calculations matched all nine schedules at 4, 8 and 16 MiB/s, including elapsed virtual times, peak demand and the age of the oldest offer.

The day model samples demand at the beginning of a turn. A separate comparison allowed scheduled groups to become available by dispatch and again by confirmation. The two overloaded cases matched the original times and rate decisions. At 4 MiB/s, 6,597 turns first saw a waiting group at dispatch and 15,599 first saw one when the reply arrived. The later sample changed 600 immediate decisions. The oldest offer went from 2.326 to 2.301 virtual seconds. Independent integer replay matched all four repetitions at each rate. This ideal schedule has no capture lock contention.

### Sustained recovery checks

[74f0cde6](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/74f0cde6e42dac5b33fe130a0eb8f14a4a96ef03) carries a verified two-stream stop into a fresh bounded epoch. Each full round confirms 576 records totaling 13.5 MiB, repeats 2.25 MiB, fills both sets of three rings, exercises six interruptions per stream and reopens 16 times. The streams trade 16 and 32 KiB average payloads across 4, 6 and 8 MiB/s ceilings. Check the complete ordered trace and all final bytes, reuse the unchanged member of a signed two-file inventory and separately exercise the private roles and automatic rollover. Lag starts with durable admission and ends at source confirmation. It excludes the time waiting to enter the log.

[59b59482](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/59b59482dfb7639aab5e5300f728c5abbda91260) adds the separate SQLite clock. Each history uses three returns, 18 writer intervals, 51 reopens and three write-ahead log lifetimes. Rotate fresh histories of 256, 512 or 1,024 rows to bound storage. Trials overlapped one another and other Cloud builds. Do not add their durations or treat them as a server benchmark.

Times below are seconds to the last completed round or history. Source identifies the compiled revision. The first three binaries were launched with [ab921856](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ab92185662078da1e03042793828714ec4ed5f66) checked out. The two later pairs ran at the compiled revisions. The heap column is the highest sampled Go allocation. RSS is the process high-water mark reported by Linux. Both are in MiB. The lag column shows the largest delay in seconds from durable admission through source confirmation.

| Source | Build and fixture | Seconds | Completed | Confirmed records | Worst lag | Heap | RSS |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [59b59482](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/59b59482dfb7639aab5e5300f728c5abbda91260) | Ordinary streams | 5,400.47 | 539 rounds | 310,464 | 3.966 | 44.1 | 68.3 |
| [59b59482](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/59b59482dfb7639aab5e5300f728c5abbda91260) | Race streams | 3,614.92 | 314 rounds | 180,864 | 4.397 | 44.7 | 211.5 |
| [59b59482](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/59b59482dfb7639aab5e5300f728c5abbda91260) | Race SQLite | 5,420.75 | 168 histories | n/a | n/a | 17.8 | 186.4 |
| [00c0c6a4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/00c0c6a4106ae68aa8e1ed56d3da6999b252d6d9) | Ordinary streams | 3,606.47 | 357 rounds | 205,632 | 4.040 | 44.0 | 67.0 |
| [00c0c6a4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/00c0c6a4106ae68aa8e1ed56d3da6999b252d6d9) | Race streams | 3,602.58 | 311 rounds | 179,136 | 4.961 | 44.8 | 212.5 |
| [e29bfd95](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e29bfd95e67f469c523d20ecb423910671471a38) | Ordinary streams | 3,605.44 | 370 rounds | 213,120 | 4.105 | 43.8 | 67.7 |
| [e29bfd95](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e29bfd95e67f469c523d20ecb423910671471a38) | Race streams | 3,608.07 | 330 rounds | 190,080 | 6.479 | 44.8 | 213.5 |

The SQLite race run checked 504 returns, 37,632 movements and 8,568 reopens. For the final ordinary and race stream trials, the medians of the round-level 95th percentiles were 1.826 and 1.870 seconds. A separate implementation reconstructed every update and matched the commitment of every round of all six stream trials. Across 2,221 completed rounds, the six trials confirmed 1,279,296 records and reopened 35,536 times. They agreed through all 311 rounds common to the six runs. These totals count repeated workloads.

On the final source, ordinary delivery confirmed 5,237,637,120 bytes and repeated 872,939,520. Race delivery confirmed 4,671,406,080 bytes and repeated 778,567,680. The ending commitments were `ad1a2bef859eecf5c4ceb1203aa728f9076f2cbaf2ab1f0d64b4ede2cf3d7613` and `05025aea7ffc9aa006c5bee0c77bd07f3373e2a595c237de52cdc740ab051f49`. The runs completed different numbers of rounds. Their commitments are directly comparable at matching round numbers. The race detector covers Go only.

### Repeating the eight experiments

Use a clean Linux amd64 checkout, Go 1.20.14, Python 3 with SQLite and private temporary space. Keep the opt-in variables unset for routine checks. Use no build tags. Run long commands separately. The largest full and incremental trials each need more than 10 GiB free for complete receiver payloads, headers, journals and scratch files. The Go memory limit is a soft target.

```sh
go test -count=1 -cpu=4 -shuffle=171320 -timeout=25m -coverprofile="${TMPDIR:-/tmp}/initial-recovery.cover" ./internal/continuousrepl ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=171320 -timeout=25m ./internal/continuousrepl ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=171242 -timeout=12m -run '^Test.*Pause.*$' ./src/app
go vet ./internal/continuousrepl ./tests/continuousrepl ./src/app
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/continuousrepl ./tests/continuousrepl ./src/app
```

The following opt-ins exercise the larger cases. Repeat with `-race` for the race builds. Use 1 then 4 then 10 for the full transfer, 4 then 8 then 16 for the measured link and the default of 256 followed by 2048 and 8192 for the switch trial. Leave `SIMM_SWITCH_ROWS` unset for the default and for endurance. For the link compare both ordinary orders with `SIMM_ADAPTIVE_REVERSE=1` on the reverse run. Add `SIMM_ADAPTIVE_CLEAN=1` for the clean 8 MiB/s controls. The race comparison used forward order.

```sh
SIMM_DELTA_256_MIB=1 GOMEMLIMIT=96MiB go test -count=1 -cpu=2 -v -timeout=10m -run '^TestChunkDeltaTraffic$' ./internal/continuousrepl
SIMM_LARGE_CHUNK_GIB=10 GOMEMLIMIT=96MiB go test -count=1 -cpu=4 -v -timeout=90m -run '^TestLargeChunkTransfer$' ./internal/continuousrepl
SIMM_LARGE_DELTA_GIB=5 GOMEMLIMIT=96MiB go test -count=1 -cpu=4 -v -timeout=90m -run '^TestLargeChunkDelta$' ./internal/continuousrepl
SIMM_SUPERVISOR_FULL=1 GOMEMLIMIT=192MiB go test -count=1 -cpu=2 -v -timeout=4h -run '^TestGuardSupervisorCapacity$' ./internal/continuousrepl
SIMM_VIRTUAL_HOURS=1 go test -count=2 -cpu=1,4 -shuffle=171029 -v -timeout=15m -run '^Test(VirtualOutages|InterruptedWriterBacklog|PauseUnderRetainedLoad)$' ./internal/continuousrepl
SIMM_ADAPTIVE_DAY=1 GOMEMLIMIT=128MiB go test -count=2 -cpu=4 -v -timeout=10m -run '^TestAdaptiveClockStudy$' ./internal/continuousrepl
SIMM_ADAPTIVE_MIB=8 GOMEMLIMIT=128MiB go test -count=1 -cpu=4 -v -timeout=20m -run '^TestAdaptiveLoad$' ./internal/continuousrepl
SIMM_SWITCH_ROWS=8192 GOMEMLIMIT=256MiB go test -count=1 -cpu=4 -v -timeout=25m -run '^TestSQLitePlannedFailback$' ./tests/continuousrepl
SIMM_SQLITE_DELTA_ROWS=393216 GOMEMLIMIT=128MiB go test -count=1 -cpu=4 -v -timeout=45m -run '^TestSQLiteIncrementalRecovery$' ./tests/continuousrepl
SIMM_LEDGER_SEED_ROUNDS=64 GOMEMLIMIT=128MiB go test -count=1 -cpu=4 -v -timeout=18m -run '^TestSQLiteOverlappingSeed$' ./tests/continuousrepl
SIMM_ENDURANCE_MINUTES=60 GOMEMLIMIT=128MiB go test -count=1 -cpu=4 -v -timeout=80m -run '^TestMixedStreamEndurance$' ./internal/continuousrepl
SIMM_ENDURANCE_MINUTES=90 GOMEMLIMIT=128MiB go test -race -count=1 -cpu=4 -v -timeout=110m -run '^TestSQLitePlannedFailback$' ./tests/continuousrepl
```

### Checking the changes

The isolated Linux engine passed 265 tests with 814 subtests. The SQLite package passed 12 with 70. No skips. Engine coverage was 92.9%. The race runs passed on one and four CPUs. A separate offline run checked all 143 inputs against Git, used an empty module and build cache, and reproduced the ordinary and race results. The eight application Pause tests and five subtests passed normally and on both race settings. Linux and untagged Windows amd64 vet passed, along with layout, baseline, collector provenance, renderer and release-note checks. Application dependency lists matched the prior checkpoint on Linux with and without CGO and on Windows without CGO. Only the test graphs include this engine.

An early parallel run failed to reopen a journal while a child process was starting. [ab921856](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ab92185662078da1e03042793828714ec4ed5f66) keeps process starts serial and runs eight independent tests concurrently. A separate validation command used a nonexistent script name. The correct layout script passed. Linux 386 compile and vet passed. The Cloud kernel rejected execution of that binary. Count only amd64 runtime results.

Hosted Windows results come from the ordinary isolated package on the PR checkout, with no engine skips. Each row finished all 25 CI jobs and its handoff check. The hosted application shards first passed 1,948 tests with 534 subtests. The base changed, and at 6fada349 two more application tests ran on the PR checkout. None of the previous passing tests disappeared in that comparison. At the final source checkpoint, the application passed 1,950 tests with 534 subtests, including 24 Pause tests. All Linux engine test and subtest names matched the hosted Windows results at each source checkpoint. Windows also ran `TestWindowsObservationCancellation` and `TestWindowsObservedFixtureReplay`. The same ten pre-existing application skips remain.

| Last source | PR checkout | Windows tests | Subtests | CI | Handoff |
| --- | --- | ---: | ---: | --- | --- |
| [0dc08d2e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0dc08d2e131b3a7061f81fd9d4378cfcb5a830e6) | 7c9b0f9c | [227](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50014427788/job/154171954826) | 667 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50014427788) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50014427767) |
| [31c4895e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/31c4895e8338ca83422d5b29c115be8dcd454e01) | 3252b971 | [235](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50020569232/job/154192805472) | 692 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50020569232) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50020569208) |
| [2d60827b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2d60827bf7302aa0f79be9c3c39707dee5ffdd3e) | 197045e1 | [254](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50024800962/job/154207287051) | 733 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50024800962) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50024800966) |
| [ab921856](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ab92185662078da1e03042793828714ec4ed5f66) | dd668593 | [261](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50031996839/job/154232036925) | 773 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50031996839) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50031996829) |
| [00c0c6a4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/00c0c6a4106ae68aa8e1ed56d3da6999b252d6d9) | eb064d1a | [264](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50035782069/job/154245025072) | 803 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50035782069) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50035782114) |
| [6fada349](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/6fada349976f5873aef9beb93c16a04a7c2ff2a6) | 20ff9e75 | [264](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50042210260/job/154267144016) | 803 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50042210260) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50042210275) |
| [e29bfd95](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e29bfd95e67f469c523d20ecb423910671471a38) | dec1a6c1 | [267](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50048809121/job/154289794992) | 814 | [25 passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50048809121) | [Passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50048808645) |

Keep the initial browser failures. Each passed a hosted retry on the same checkout. The script changed with the PR base at 6fada349. The 52 compared lines around the timed-out checklist matched the preceding checkout exactly. The causes remain unconfirmed.

- [0dc08d2e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50014427788/job/154171954864) · Chromium did not clip a long name in a narrow column after 31 passing checks. [Retry passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50014427788/job/154183354161).
- [2d60827b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50024800962/job/154209610311) · Edge timed out on the simulated cutover dialog after 99 passing checks. [Retry passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50024800962/job/154220365037).
- [00c0c6a4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50035782069/job/154245025163) · Chromium timed out on simulated cutover read progress after 99 passing checks. [Retry passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50035782069/job/154257704299).
- [6fada349](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50042210260/job/154269853908) · Edge timed out on simulated cutover read progress after 99 passing checks. [Retry passed](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50042210260/job/154279584207).

### Where Windows is required

The remaining platform questions concern real capture completeness at the seed, a stable provider identity and independent loss signal, application quiescence and restart, actual storage behavior under interruption and external writer exclusion. No private-file result establishes live fencing, a production recovery time or a power-loss guarantee. Keep the signed archives and independent evidence. Leave the engine disconnected.

For [checkpoint 61](#checkpoint-61-resumption), local testing resumed separately. No PC, VM, driver, tagged volume tests or raw storage in Cloud. No guest qualification from CI or portable tests. Keep #911 in draft. No merge, promotion or release. Windows ships first.

## Signed log rollover and interrupted recovery

**December 17, 2026 · Development only.** Codex Cloud was the sole code writer for this scope on `feat/continuous-replication-foundation`. Work started at [f5b7ccd3](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f5b7ccd326e6443902d9708bcf760f4b0ae4e21c). The last source change is [da0b06e0](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/da0b06e0274eb9ccf1100b4e25828a0f43b2193b). [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7797865031) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) track the exact documentation head and hosted checks. No application methods, jobs, services, Pause behavior, dependencies, workflows or release files changed. The engine remains disconnected.

[Offline handoff](#when-a-signed-log-fills) · [History checks](#checking-every-retained-segment) · [Outages](#recovering-interrupted-backlogs) · [Load](#measuring-pause-and-catch-up) · [SQLite](#recovering-stopped-sqlite-sets) · [Reproduction](#repeating-the-portable-checks) · [Hosted checks](#hosted-checks-for-this-round)

### When a signed log fills

[b95f2f26](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b95f2f2621bc70922f309048f0a8f7942e66a3df) adds [an offline switch](../internal/continuousrepl/guard_rollover.go). No automatic rotation or pruning is authorized. The [earlier file and log requirements](#which-state-can-be-trusted) still apply.

1. Use one trusted supervisor for one lineage. Keep its signer separate from the writer. Retain the pinned public key and latest `GuardCursor` (segment number and signed point together) independently of every log and replica. Segment zero uses the existing `file.guard`. Never discover an authority or minimum by listing files.
2. Stop the writer. Inspect the current pair against the independently agreed set. Save the exact latest point before closing the log. Leave any observation, reservation, preparation or uncertain publication for reconciliation. An accepted handoff requires both the signed state and local witness to match the same current set.
3. Call `RollGuardLog` with the old cursor and that set. The first signature fences the parent. The successor starts with two entries binding the parent and carrying its last state. After sync and readback a second signature commits the parent to those exact entries. Keep all files. Persist the returned cursor independently **before** reopening with `OpenGuardSegment` or admitting work.
4. If the reply is lost, only the identical handoff may be repeated, before the child advances. Keep the old cursor for this purpose. Preserve a torn tail, missing committed successor or conflicting child unchanged. Never repair a bad open by trying an older minimum. Reopen checks the active chain, minimum and immediate predecessor. A valid suffix within the active log may represent a lost reply.

The initial [short-read test](../internal/continuousrepl/guard_rollover_restart_test.go) exposed a real failure. A false EOF at an old current point let the first signature overwrite part of a later reservation, although the handoff returned an error. A second read now straddles the measured end before any append. The original case passed unchanged. The [switch tests](../internal/continuousrepl/guard_rollover_test.go) also cover competing owners, exits after both signature syncs, stale cursors and lost replies.

A private sweep tried 403 write cuts. Five exact boundaries completed and 398 incomplete histories stayed blocked byte for byte. All 672 single-byte changes were refused. After each of two uncertain parent syncs, the exact retry recovered. Ordinary and race trials agreed.

A separate full protocol run made 10,922 replacements from a two-entry start, reopening at every 2,048 cycles. It independently checked all 32,768 indices, links, state commitments and signatures. Both reservation and observation stopped at capacity. The 4,456,448-byte prefix stayed intact under its 128-byte seal. Replacement 10,923 reached entry five of the successor and passed inspection after reopening. The full sequence and independent verification also passed under the race detector.

A first private comparison of earlier switches stopped at replacement 513. Cleanup in a 256-replacement subtest had closed the successor. The full trial now owns the handle. Exclude the incomplete attempt from timing and retain its failed log. The corrected comparison ran 2,048 real replacements per setting, once in each order. Without a switch the two trials took 53.70–57.54 seconds. Three switches every 512 replacements took 34.94–38.75 seconds. Seven every 256 took 32.06–34.27 seconds. Times include switches. The separate final audit took 0.37–0.42 seconds. Each additional archive cost 400 bytes in this model. These figures do not set a production threshold.

### Checking every retained segment

[da0b06e0](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/da0b06e0274eb9ccf1100b4e25828a0f43b2193b) adds [VerifyGuardArchive](../internal/continuousrepl/guard_archive.go) and [fault tests](../internal/continuousrepl/guard_archive_test.go). Use an immutable, stopped private copy, the pinned public key and an **exact** retained cursor. A single 32 KiB read buffer per open file suffices. The verifier reads one numbered file at a time, checks every entry, both signatures on each switch, inherited state and the exact end, and refuses an adjacent successor. Even a valid later suffix fails this exact comparison.

An intact copy can still describe a pending reservation. Passing the audit cannot release it, prove the meaning of a state hash or grant publication. If the independent evidence and log roll back together, freshness is unknown. The caller must supply a stable snapshot. Cancellation is observed between reads and cannot interrupt a blocked filesystem call.

In a separate scale check, the first two logs each used 32,763 signed filler entries before one real final replacement. After another replacement in the third log, all 65,541 entries verified. In a 129-file history every single missing file and every single changed file failed in turn. Both sizes passed normally and with the race detector.

### Recovering interrupted backlogs

[a99dcf3c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a99dcf3c37df4dd4e2f35d82ca63a185c43b4927) adds [an interrupted writer](../internal/continuousrepl/retained_outage_test.go). The committed test checks 493 changes through nine interruptions and ten reopens. Private overlays varied size, spacing and rate. Unequal records wrap within a frame in all three rings. At each size the test lost a receipt, disconnected before apply, wrote part of a group, cancelled, paused and damaged a receipt, twice each. Each failure led to a reopen. One final reopen checked the position and every byte of the independent 1 MiB image.

| Peak payload in the three queues | Records | Confirmed bytes | Retried bytes | Ordinary recovery | Race recovery |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 64 MiB | 4,109 | 134,643,675 | 6,193,115 | 13.54 s | 22.24 s |
| 256 MiB | 4,109 | 538,574,811 | 24,772,571 | 48.59 s | 92.64 s |
| 768 MiB | 8,205 | 1,613,168,603 | 37,158,875 | 150.40 s | 325.44 s |
| 2,163,963,648 B | 16,397 | 4,297,784,839 | 49,538,375 | 533.50 s | 1,043.00 s |

Peak payload includes synthetic offsets. The larger confirmed total includes refills. Retry traffic is charged separately. Elapsed time includes refills, deliberate pacing and interruption recovery from the initial fill through the last confirmation. It excludes setup, the final reopen and byte comparison. The longest case crossed both 2 GiB outstanding and 4 GiB confirmed. At that size, both builds attempted 4,347,323,214 bytes. The largest sampled Go heap allocation across these tests was 36,817,040 bytes. This is a sample of heap usage under a 96 MiB soft target. It excludes process overhead and the filesystem cache.

A second private case exited without cleanup six times during delivery of one group in a 128 MiB workload. It stopped while waiting, after target commit, after source Pause, after target Pause, after target Resume and after source Resume. The target held exactly 16 applied records after the first lost reply. Both earlier replies and the final retry had identical digests. All 2,048 records reached the expected image and the queues emptied. This passed ordinarily and per CPU setting under race detection.

### Measuring Pause and catch-up

The [load test and opt-in benchmark](../internal/continuousrepl/retained_load_test.go) run an independent writer, replay and paced delivery. Each benchmark trial schedules 3,072 payloads averaging 32 KiB, or 96 MiB in total, against an 8 MiB/s logical cap. The original schedule stands even while the writer waits for space. Each of 24 stops alternates between a deliberately long cancellable timer and a held reply after commit. The test holds for 50 ms after pausing both sides, cancels or releases the reply, joins, resumes and checks the exact retry. The CI case uses fewer, smaller records and checks correctness without a performance threshold.

There were 80 trials and 1,728 recorded stops. The 12 original benchmark runs and their 12 race repeats each used offers of 4, 8 and 16 MiB/s. Two more private series each used six rates plus an 8 MiB/s no-hold control. Each row summarizes four ordinary runs (two each with one and four Go CPUs). One series ran with no other SIMM tests in the workspace. The second overlapped other tests. Both used the same fixture. The shared host and file cache were uncontrolled.

| Offered | Stops per run | Offer schedule | Finish alone | Writer filled alone | Finish with other tests |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 4 MiB/s | 24 | 24.00 s | 24.00–24.02 s | 0/4 | 24.01–27.78 s |
| 5 MiB/s | 24 | 19.20 s | 19.81–20.31 s | 4/4 | 20.50–26.77 s |
| 6 MiB/s | 24 | 16.00 s | 19.40–20.99 s | 4/4 | 20.20–37.68 s |
| 7 MiB/s | 24 | 13.71 s | 19.48–20.20 s | 4/4 | 21.54–31.79 s |
| 8 MiB/s | 24 | 12.00 s | 19.44–20.71 s | 4/4 | 21.54–29.79 s |
| 8 MiB/s | 0 | 12.00 s | 17.55–18.12 s | 4/4 | 18.72–28.21 s |
| 16 MiB/s | 24 | 6.00 s | 19.51–19.83 s | 4/4 | 20.81–35.75 s |

Even without deliberate stops, offers at the cap outran confirmations. In the overlapping trials the writer also filled twice at 4 MiB/s. A full log makes the cooperative writer retain the current offer and try again. The peak number due includes scheduled but unadmitted records. Never interpret it as stored bytes. The observed maximum delay to confirmation includes the rest of a bounded drain. The original 8 MiB/s runs with stops finished in 18.86–19.51 seconds.

| Series | Stops | Source Pause p95 | Both commands p95 | Return p95 | Longest source Pause |
| --- | ---: | ---: | ---: | ---: | ---: |
| Original ordinary benchmark | 288 | 0.959 ms | 1.383 ms | 0.555 ms | 4.190 ms |
| Race benchmark | 288 | 2.663 ms | 4.082 ms | 0.385 ms | 4.899 ms |
| Other tests active | 576 | 3.827 ms | 5.706 ms | 0.904 ms | 15.531 ms |
| No other SIMM tests | 576 | 1.849 ms | 2.533 ms | 0.164 ms | 18.275 ms |

Both commands include the source time. Return measures cancellation or late-reply release to sender completion, excluding the deliberate hold. Each p95 is the observed nearest-rank 95th percentile. No service or UI timing is implied. Sampled Go heap allocations exclude the OS cache and can miss peaks. The 96 MiB Go memory limit was a soft target.

### Recovering stopped SQLite sets

[f56bccd3](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f56bccd3603a465763c92e8da1dc94a4535041e8) extends the [stopped SQLite fixture](../tests/continuousrepl/chunked_test.go) through [five switches](../tests/continuousrepl/rollover_test.go). A callback name initially conflicted with a boolean in the private transfer fixture. After the rename the original two tests passed, as did a filtered selection of the second write, fourth write and compaction. The committed test uses 16,384 rows and five batches of 48 movements.

Two contending writers, a pinned reader and an exit with an uncommitted change precede recovery. The loopback peer disconnects after committing a block and losing its reply. Part of the next block is present. Each offline reopen must request that same block and refuse handoff, publication and inspection of the incomplete set. At every switch, lose the first handoff reply, reopen from the saved cursor and inspect a fresh application copy. Two older write-ahead logs still passed structural checks but omitted the latest batch. Both the independent application model and current signed inventory rejected them. Correct copies passed integrity, foreign keys, balances, markers, movements, a further commit, duplicate rollback and reopen.

| SQLite writer → reader | Rows | Movements | Largest stopped set | Long disconnections | Go check | Shuffle |
| --- | ---: | ---: | ---: | --- | --- | ---: |
| 3.46.1 → 3.53.1 | 120,000 | 640 | 73,743,400 B | 3 × at least 30 s | Ordinary, 2 CPUs | 171017 |
| 3.53.1 → 3.46.1 | 120,000 | 640 | 73,743,400 B | 3 × at least 30 s | Race, 2 CPUs | 171018 |
| 3.46.1 → 3.53.1 | 420,000 | 1,200 | 252,508,992 B | 3 × at least 60 s | Race, 4 CPUs | 171020 |
| 3.53.1 → 3.46.1 | 420,000 | 1,200 | 252,508,992 B | 3 × at least 60 s | Ordinary, 4 CPUs | 171019 |

All 44 stops, 20 handoffs and 148 offline reopens passed. Each trial had seven reopens at stops 2, 6 and 10, and two at each remaining stop. Ordinary overlays used 32,763 signed filler entries to reach capacity on the first real update. The two race builds used early switches. Race instrumentation covers Go only. These are cooperative stopped copies over a test loopback peer. No live database transport, general application compatibility or failover is established.

Two additional 120,000-row runs checked 53 immutable archive copies in each direction between 3.46.1 and 3.53.1, covering 37 pending states, 11 current states and five handoffs per run. Each intact copy passed the pinned public-key check. Altering the oldest member failed all 106 checks. A valid pending history still refused publication. These runs are separate from the long outages.

### Repeating the portable checks

Use Linux amd64, Go 1.20.14, Python 3 with SQLite and private temporary files. The committed cases are small. The larger trials used test overlays outside Git, leaving default workloads unchanged.

```sh
go test -count=1 -cpu=4 -shuffle=171039 -timeout=20m -coverprofile="${TMPDIR:-/tmp}/archive-engine.cover" ./internal/continuousrepl ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=171041 -timeout=25m ./internal/continuousrepl ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=171043 -timeout=12m -run '^Test.*Pause.*$' ./src/app
go vet ./internal/continuousrepl ./tests/continuousrepl ./src/app
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/continuousrepl ./tests/continuousrepl ./src/app
GOMEMLIMIT=96MiB go test -run '^$' -bench '^BenchmarkPauseUnderRetainedLoad$' -benchtime=1x -benchmem -count=2 -cpu=1,4 -timeout=20m -v ./internal/continuousrepl
```

On da0b06e0 the engine passed 210 tests and 661 subtests plus nine SQLite tests and 59 subtests, normally and per CPU setting with the race detector. No skips. Engine statement coverage was 92.7%. The existing application passed eight portable Pause tests and five subtests per CPU setting under race detection. A clean copy of 109 verified inputs with empty caches, downloads disabled and CGO off passed 11 engine tests and 40 subtests plus both SQLite selections and all 18 stops.

Linux and untagged Windows amd64 vet passed. The first dependency assertion mistakenly rejected the existing test imports. Separate production graphs on Linux with and without CGO and Windows without CGO matched the prior checkpoint byte for byte. The engine is absent from all three. Layout, baseline, icon and collector provenance, renderer and release note checks passed. The seven collector negative controls passed.

### Hosted checks for this round

All 25 CI jobs and the separate handoff check passed at [f5b7ccd3](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49989276566) and [b95f2f26](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49997732020). The queue and SQLite commits were pushed together. On f56bccd3 the [first attempt](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50001418220/attempts/1) passed 23 jobs. One [Chromium job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50001418220/job/154128502663) timed out waiting 15 seconds for the moved-server checklist and action at [line 13164 on the PR checkout](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/7d0a89fe3ec3e9f29ab8787e5da81621037db46c/scripts/test_workspace.cjs#L13164). Linux completion skipped. That assertion came from the base branch. The script matched the [preceding successful check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49997732020/job/154116384233). The single [Chromium retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50001418220/job/154138625490) passed the same check on checkout 7d0a89fe. All 25 jobs, including Linux completion, finished green. No UI or workflow edits. The [f56bccd3 handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50001418073) passed.

At da0b06e0 the [Linux packages](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50006846493/job/154146345122) and [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50006846493/job/154146440002) passed on temporary PR checkout c841ad36 against 15fb6371. Windows passed all 212 untagged engine tests and 661 subtests, including all three archive tests. No engine skips. The four Windows application groups passed 1,948 tests and 534 subtests, including 24 Pause tests, with the same ten skips as the previous source. All 25 [source CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50006846493) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50006846544) passed. Track the documentation head separately in #909 and #911.

### What remains unqualified

The cursor still needs an independent, durable and non-reverting owner. Production capture needs a consistent seed, stable identities and an independent loss signal. The measurements do not establish storage durability after power loss, throughput on a server or a recovery objective. Earlier handoffs can reduce the amount of history rechecked in the active file. Keep every archived prefix. Any policy must account for handoff cost and long-term storage.

No PC, VM, driver, tagged volume test or raw storage in Cloud. No guest qualification from portable tests or CI. Keep #911 in draft. No merge, promotion or release. Windows ships first.

## Guarded capture and stopped application recovery

**Status on December 17, 2026.** The isolated package remains inactive. Use [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7792419353) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for the exact branch head and current checks. Codex Cloud worked on `feat/continuous-replication-foundation` from [df17d636](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/df17d636c9fd1bace014af3a149108304a1d5589) through source [e9242638](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e9242638a6f04f1f3cfb7901c0d77a647e22430b). Existing methods, services, application jobs, Pause, module files, workflows and release inputs are unchanged.

### Which state can be trusted

1. [15d7418b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/15d7418b53313b286b3f0a17336328f3199b9566) adds [GuardedFiles](../internal/continuousrepl/file_guard.go) and a [signed log](../internal/continuousrepl/guard_log.go). Use one supervisor and the guarded calls for the entire lineage. Enroll one trusted prepared root with a separate signer. Pin its public key and retain the latest observed `GuardPoint` independently of the log and local replicas. Never bootstrap a new log or choose a minimum from files being restored.
2. Reopen checks the complete signed chain and the retained prefix. A valid later suffix may represent a lost acknowledgement. Each live confirmation binds a fresh challenge and the requested transition. The local control accepted an older signed set together with its restored local authority. The independent log refused it. The first damaged-prefix test also caught a live handle trusting the tail after an earlier entry changed. The fix rehashes the log in bounded reads before authorizing a change. The original test passed unchanged.
3. [6693002d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/6693002d852e1da7141b8cbc880068124c0e9b62) adds [CaptureFiles](../internal/continuousrepl/file_capture.go). Mark the observation pending externally before reserving locally and before starting the cooperative writer. Submit ordered provider changes, stop the writer and drain the provider. Separately compute and sign the writer's `Replace` result. Both the history and stopped inventory must agree. Retain the first failure even if the provider ignores it. The 8 MiB live limit, 4,096 changes and 16 MiB work budget still apply to the small set.
4. Missing or reordered events, reused identities, renumbered changes, a lost start reply or an incomplete observation require reconciliation. Never repeat the writer to resolve an uncertain outcome. Only an already agreed successor can finish local preparation. Stage both paused pairs, validate on copies, commit locally and then confirm externally. Reopen after a lost reply. Inspect the exact successor before considering a new publication attempt. A prepared log with a locally committed pair requires fresh validation. [a2b8efc0](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a2b8efc01d37981d3f857645afd5a375b9e9503b) retains cancellation and uncertain local commit cases.

A private test built a signed prefix of 32,765 entries in one pass. The final real replacement used the last three slots. At 32,768 entries (4,456,448 bytes), reservation and observation refused additional work before and after reopen. Inspection remained available and a one-entry rollback failed. Only the last replacement ran through the full writer protocol. Do not discard prefixes to reclaim space. Log replacement and independent durable storage remain open design work.

In a separate private ordinary and race trial, each run exercised 22,272 temporary-file operations on 96 sets including 2,394 name reuses. All 96 changed inventories and all 96 incorrect signatures were rejected in each run. The two inputs must be independent. A shared omission or the simultaneous rollback of the log and all its trusted evidence cannot be detected by this model.

### Bounded files and the application reader

[e9a8bc4b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e9a8bc4b5c1348615e08033c200dfce3f541e3c3) adds a [compact index](../internal/continuousrepl/chunk_plan.go), [chunk store](../internal/continuousrepl/chunk_store.go) and [replica checks](../internal/continuousrepl/chunk_replica.go). The index records sizes and block hashes for up to 64 named files totaling 256 MiB. Authorize the index and its application interpretation separately. Use fixed test filenames, never paths from the index. An empty member and a missing member remain distinct. The small streams carry metadata only.

Sync and reread each block before syncing the 80-byte progress record. Reopen checks the exact logical file length, progress checksum and every committed block. Reapply only the exact last block after losing a reply. A partial uncommitted suffix may be overwritten. Preserve a torn progress record and stop. The logical length does not guarantee physical space. A block receipt cannot release the writer. Keep the complete stopped source through publication.

**A one-time bad read mattered.** With two correct full measurements, a wrong byte returned only during application validation still allowed an incorrect value to pass. [e9242638](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e9242638a6f04f1f3cfb7901c0d77a647e22430b) checks each requested block against its digest before copying any of its bytes, including when a read crosses a block boundary. Reads stop at each member's EOF. Reuse the locked 1 MiB buffer for small reads. A fresh verification invalidates the cached block. A mismatch retires the handle. The unchanged [original regression](../internal/continuousrepl/chunk_read_test.go) passed after correction and verified recovery on reopen. Readers expire at callback return. Never expose or promote a validation copy.

Private temporary-file checks complement the committed tests.

- Of 137 guard write cuts, 135 partial entries failed, one left the earlier record intact and one wrote the full reservation without granting a second writer. Of 308 block or progress failures, 64 ambiguous records were rejected unchanged, 243 resumed the exact pending block and one had fully committed. The matrix passed normally and under the race detector.
- The first read sweep counted a change to an unused length-probe byte as a failure. Four of 32 read positions check only the count and EOF. With the corrected expectation, 92 of 96 cases refused publication and four length-only controls succeeded per CPU setting. After reopen, ten were already current, including six lost confirmations, and 86 required a validated retry. Each ended with exactly one publication.
- Twelve concurrent readers checked 4,768 reads with 392 exact duplicate submissions per CPU setting under race detection. Both expired handles refused access after their callback.

| Payload | Files | Blocks | Attempted bytes | Index bytes | Largest sampled Go heap allocation |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 64 MiB | 5 | 66 | 69,731,861 | 2,895 | 12,277,160 B |
| 128 MiB | 5 | 130 | 136,840,725 | 4,939 | 12,316,752 B |
| 256 MiB | 64 | 319 | 276,299,618 | 15,244 | 12,541,448 B |

Each size passed ordinary and race trials with the corrected reader. Each trial included three short inputs, three interrupted writes, three lost replies, seven reopens and two complete comparisons. Heap values are the larger sampled `HeapAlloc` across the two runs under a 48 MiB soft Go memory target. They exclude OS caches and do not bound total process memory. No production throughput or recovery-time claim follows.

### Stopped SQLite recovery across versions

[1c0904b8](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1c0904b820258f64b04f1e2453871af79d5ea790) adds a [portable SQLite test](../tests/continuousrepl/chunked_test.go), [independent inventory](../tests/continuousrepl/chunked.py) and [private loopback peer](../tests/continuousrepl/chunk_transport_test.go). The committed test starts with 16,384 rows and three batches of 48 movements. Selecting only the second write initially omitted earlier checkpoints. A filtered run now builds its prerequisites. The original selection and a nonconsecutive selection passed.

Two contending writers commit while a reader holds a snapshot. The worker exits with an uncommitted change. Measure the stopped database and WAL independently in Python and Go. Only the synthetic index changes are submitted to the provider. No operating system change feed or live file copy is involved.

Each trial checks initialization, two writes, WAL truncation, WAL deletion on close, a write with a new WAL and compaction. At each stop the receiver rejects a short request, loses a reply after committing, reopens with a partial uncommitted block and accepts the exact retry. A materializer deliberately copies half the database and reports a short write. Publication must remain pending. Reopen and validate on a new private copy without shared memory. After publication, reopen from the earlier minimum and inspect again.

The prior WAL still passed integrity and foreign-key checks with the current database at the second write. It lacked a committed batch. Comparing the recovered balances, markers and movement history with the independent Go model caught that difference. The signed current index also refused the older WAL before application validation. Each correct recovery verified a further commit, rejection and rollback of its duplicate, and the reopened digest.

| Writer SQLite | Recovery SQLite | Rows | Committed movements | Largest stopped set | Build | Shuffle |
| --- | --- | ---: | ---: | ---: | --- | ---: |
| 3.46.1 | 3.53.1 | 120,000 | 384 | 73,640,400 B | Race, 2 CPUs | 170043 |
| 3.53.1 | 3.46.1 | 120,000 | 384 | 73,640,400 B | Ordinary, 2 CPUs | 170047 |
| 3.46.1 | 3.53.1 | 420,000 | 720 | 252,439,000 B | Ordinary, 4 CPUs | 170046 |
| 3.53.1 | 3.46.1 | 420,000 | 720 | 252,439,000 B | Race, 4 CPUs | 170042 |

All 28 stops in these four private overlays passed on e9242638. The overlays changed only the row count, batch size and Python interpreter selection. Compaction reduced the final sets to 17,620,992 and 61,620,224 bytes respectively. These are specific synthetic transactions and SQLite builds. The loopback receipt is a test aid. No production transport, general database compatibility or live failover is established.

### Checks on the corrected source

Use Go 1.20.14 on Linux amd64, Python 3 with SQLite, and ordinary untagged packages. Store the optional coverage profile outside the checkout. Equivalent suite commands follow.

```sh
go test -count=1 -cpu=4 -shuffle=170050 -timeout=15m -coverprofile="${TMPDIR:-/tmp}/reader-engine.cover" ./internal/continuousrepl ./tests/continuousrepl
go test -count=1 -race -cpu=1,4 -shuffle=170051 -timeout=15m ./internal/continuousrepl ./tests/continuousrepl
go vet ./internal/continuousrepl ./tests/continuousrepl
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/continuousrepl ./tests/continuousrepl
```

The engine passed 199 tests and 621 subtests, with 92.5% statement coverage. SQLite passed eight tests and 48 subtests. The same counts passed per CPU setting under race detection. No skips. The [reader regression](../internal/continuousrepl/chunk_read_test.go) matched the original failing test byte for byte. A separate offline run with 101 verified source inputs, empty caches and CGO disabled passed all nine chunk tests and 23 subtests plus all seven SQLite stops. Linux and untagged Windows amd64 vet passed.

The unchanged application passed eight portable Pause tests and five subtests per CPU setting using `-race -cpu=1,4 -shuffle=170032 -run '^Test.*Pause.*$'`. The Linux dependency lists with and without CGO and the Windows amd64 list without CGO match the prior checkpoint exactly. None imports this package. Layout, baseline, collector provenance and renderer checks passed.

### Hosted checks and remaining limits

The complete CI and handoff checks passed for [15d7418b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49957768147) and [e9a8bc4b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49960745022). On e9242638, the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997391) and [Linux packages](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997400/job/154071614803) passed. The [Windows source job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997400/job/154071692411) passed 201 untagged engine tests and 621 subtests with no skips, including the one-time read regression. GitHub used the temporary PR checkout d923344 against base 15fb6371. The [initial Chromium job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997400/job/154071692421) failed the long-name assertion in a narrow column at `scripts/test_workspace.cjs:2729`. The test and app matched the prior checkpoint. On the [first attempt](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997400/attempts/1), 23 jobs passed, the Chromium job failed and Linux completion skipped. All three Edge workspace groups passed. The four Windows application groups passed 1,948 tests and 534 subtests including 24 Pause tests. The same ten other tests skipped as on e9a8bc4b.

The [separately coordinated Chromium retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997400/job/154081600538) passed the same column resizing and hover test on the same temporary PR checkout d923344. The reported line number is from that checkout. The assertion is at [line 2675 on the feature branch](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/blob/e9242638a6f04f1f3cfb7901c0d77a647e22430b/scripts/test_workspace.cjs#L2675). The [source run](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49983997400) finished with all 25 jobs successful, including Linux completion. No UI or workflow edits were made.

Keep results from different commits and attempts distinct. [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7792419353) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) track the documentation head separately and preserve the [older UI timeouts](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7789375999).

Further portable work can measure recovery with larger interrupted backlogs and design a safe handoff when the independent log fills. A production provider would need stable identities, a consistent seed and independent loss reporting. Simulated errors, process exits and successful sync calls cannot establish device behavior after power loss. Keep the engine disconnected until all integration and reliability gates pass.

No personal computer, VM, driver, tagged volume test or raw storage in Cloud. No guest qualification from CI or portable checks. Keep #911 in draft. No merge, promotion or release. Windows ships first.

## Changing file sets and estimating recovery time

**Keep the engine inactive.** [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7789375999) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) track the exact head, CI attempts and next steps on `feat/continuous-replication-foundation`. The work here uses ordinary private temporary files, cooperative writers and a loopback test server. Existing fixed streams, application jobs, services and Pause are unchanged.

### Replacing a stopped file set

[406386d1](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/406386d1be35c55c8c21b3df787ec664d962de35) adds [FileSet](../internal/continuousrepl/file_set.go). A replacement starts a fresh epoch with two fixed seeds. The index binds the parent pin, operation ID, history, cursor, names, file IDs, lengths and digest of the concatenated contents. A present empty file differs from a deleted file. The trace includes overwritten bytes and changes to files later deleted.

- Obtain the sorted inventory and writer cursor independently. Labels are synthetic identifiers of up to 128 bytes. Never use them as paths. Creating a file requires a higher ID than any previously used, including after deletion. Writes zero-fill gaps. A shrink followed by growth cannot recover discarded bytes.
- The set allows 64 files and 8 MiB of live contents in total. A replacement allows 4,096 operations, 4 MiB per write and a 16 MiB cumulative work budget. Each write or resize charges the larger of payload length and positive growth. Deleting or shrinking cannot refund work.
- `Replace` requires a gap-free trace and an exact independent final inventory. If a fixed image overflows, preserve the stopped evidence. Never truncate to fit or change the existing epoch. A failed or over-budget replacement leaves the reservation pending.

[1e393603](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1e393603ddcf87281a64d5be0008c2b24a15ec65) adds [FileAuthority](../internal/continuousrepl/file_authority.go) and [staging](../internal/continuousrepl/file_stage.go). Keep one supervisor, exclusive access to both pairs and a separate non-reverting authority for the lineage. Retain the writer's full evidence and trusted Ed25519 public key independently. The tests use ephemeral keys.

1. Bootstrap once from a trusted stopped writer with `FreezeFiles`. Have the writer sign `SigningBytes` after independent verification. `CreateFileAuthority` prepares the first set. Never create on a failed open.
2. Before later activity, durably identify the operation and call `Reserve` with the current set. Only an acknowledged reservation permits writer activity. A lost reply cannot grant another writer permission. The old set is now unavailable. Keep earlier journals as evidence.
3. Stop the writer again. Verify the trace with `Replace`, persist the new anchor, exact stopped bytes and signature separately, then `Prepare` only this successor. On restart, `RestoreFiles` checks identity and signature. It cannot determine freshness.
4. Provide fresh private source and target journals for both streams. `Stage` can resume with the same journals after reopening. It restarts a partial seed, rechecks a lost receipt and confirms both pairs at Pause generation one, source first. Preserve partial allocations or torn state for reconciliation.
5. `Publish` requires both paused pairs and a successful read-only application check on copies. After uncertain publication, reopen and `Inspect` the exact successor. Only a still-prepared word allows the same publication to be tried again. Disagreement, missing evidence or failed checks block use. Keep the writer stopped throughout validation.

### What the storage checks caught

On [8713fc63](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8713fc6383b97b5b39a331e939021fe22f91edea), 28 of 34 deliberate file changes exposed reliance on cached state or an earlier read. [0df72cdd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0df72cdd3571c5cbb9c2085b5ccfc3e78558842b) rechecks stored checkpoint pages, exact lengths, the capture head and committed seed contents around staging and application validation. A further truncated target initially returned only EOF. Checking length before image loading also signals `ErrReconcile`. The initial failures are retained. All 34 original cases then passed. The [regression suite](../internal/continuousrepl/file_storage_test.go) covers 60 variants plus swapping a handle during validation and losing the first seed while copying the second.

The [process test](../internal/continuousrepl/file_restart_test.go) exits after each of 13 file syncs. Private tests simulated five I/O failures at each step and interrupted 183 read points with both a short read and an I/O error. All 366 read failures stopped the affected call. If the final authority write succeeded but its readback failed, only a fresh open and inspection could establish the exact result. These checks exercise process interruption and file views. Power-loss durability remains unverified.

A private control tested 32 selections of old and new signed evidence, sources and targets under each of four authority states. The current authority accepted only the complete new set. Reserved and prepared states accepted none. **Rolling back the authority too allowed the complete old set to pass.** The checksummed 64-byte file only models a protected store. Production needs independent rollback protection, trusted key management and reliable evidence of every writer change.

### Recovery timing under variable delays

[056e32c2](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/056e32c22b22d4875e02c7b81946badf14720df1), [8713fc63](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8713fc6383b97b5b39a331e939021fe22f91edea) and [8d1427bf](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8d1427bf5579ae8983b9185e7ac3e4a97824cc53) add [GroupSchedule](../internal/continuousrepl/group_timing.go) and [multi-run comparisons](../internal/continuousrepl/group_history.go). These calculations never change a delivery setting.

| Method | Use and limits |
| --- | --- |
| `Earliest` | Optimistic finish for up to 4,096 ordered arrivals, a fixed first retry and a constant per-group delay. It can see all future arrivals. |
| `FromSamples` | Keep observed group boundaries and disjoint reply and target storage times fixed. Exclude pacing from both. |
| `FromDrain` | For one complete fixed backlog available at Resume, also include measured timer slip and other local work. No new input or incomplete attempts. |
| `FromHistory` | Compare up to 128 complete observations of the same workload. Preserve each run's grouping, costs and original rate. Report the modeled finish range at the proposed rate and the maximum of the individual minimum rates. Any impossible run makes the common goal impossible. A malformed run invalidates the entire result. |

The ring budget counts 36 header bytes per record. Groups hold at most 64 records and at most 4 MiB plus one header including framing. Pacing rounds up to a whole nanosecond per group and includes synthetic offsets. A possible goal may need a rate higher than the proposed rate. Compare the slowest finish with the goal. If a margin is needed, reduce the goal before estimating. The caller must establish that the observations describe the same ordered workload.

For the earlier 840-record case, an optimistic 24-second goal needed 143,501 payload B/s with no service delay, 160,187 at 20 ms per group and 220,417 at 50 ms. At 130 ms no rate sufficed. Independent integer calculations matched 24,576 small cases including overflow and impossible goals.

Private TLS loopback trials each recovered 96 records containing 196,992 payload bytes in twelve groups. The first receipt was lost before Pause and reopen. Every complete trial matched the writer's final digest. A partial first log with 12 traces is retained separately and excluded.

| Experiment | Result for the 800 ms goal |
| --- | --- |
| Two series of 68 complete transfers | With reply and storage costs alone, 0 of 20 at the estimated minimum finished in time. Including local costs gave 11 of 20 in a separate series. Reserving 80 ms and 40 ms respectively gave 20 of 20 in each series. |
| 72 transfers with changing service times | With a 40 ms margin using only the previous run, all eight first attempts after an in-range slowdown missed. All eight immediately following attempts met the goal. At 70 ms per reply, twelve replies alone require 840 ms. |
| Separate range of up to 20 ms added response and 5 ms per target sync | For 60 prior observations and a 760 ms planning goal, the common minimum was 1,121,553 B/s. One B/s less missed by 8 ns. At the estimate all 60 fresh trials met 800 ms, with a slowest finish of 751.93 ms. Including all 72 earlier observations correctly made the goal impossible. |

These are fixture measurements. Keep impossible cases visible. A change of workload, network, target or rate can change the grouping and actual delays. No time or bandwidth here is a default or a recovery guarantee.

### SQLite recovery with changing files

[46366edd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/46366eddc08dfa980d6b231cdecbeb2f86031c6f) adds a [Go fixture](../tests/continuousrepl/changing_test.go) and [SQLite writer](../tests/continuousrepl/changing.py). Two writers contend while a reader holds a snapshot. A process exits inside the following uncommitted transaction. The test grows, truncates, removes and recreates the write-ahead log, then shrinks the database with `VACUUM`. The synthetic refresh compares stopped files in 64 KiB blocks. It does not capture SQLite system calls or identify live filesystem objects.

The checked-in test uses 2,048 rows, 64 committed movements and ten stops. At each stop it interrupts the copy or loses a receipt, reopens, verifies the writer signature, stages, publishes and reopens again. Independent Go calculations check every balance, marker and movement. SQLite checks integrity and foreign keys, commits one continuation and rolls back a duplicate on isolated copies.

Private race trials on the repaired engine used SQLite 3.46.1 and 3.53.1 in both directions. Twenty runs covered all eight page sizes from 512 to 65,536 bytes. The 264 stops recovered 132 short copies and 132 lost receipts. In 56 controls the earlier log passed integrity while missing a batch. Both trace and signature checks rejected it. Each 8,192-row trial reached 640 movements and 42 stops. The 12,288-row cases peaked at 8,086,480 bytes.

Two further 13,200-row controls reached 8,618,960 bytes, exceeding the limit by 230,352. The complete writer had 64 movements. The earlier signed 8,223,440-byte copy had only 32. After reopening, the reservation still blocked that older copy. No automatic fallback or clipping.

### Reproducing the portable checks

Use ordinary, untagged Go tests only in Cloud. The application fixtures require Python 3 with SQLite. These commands show the Linux amd64 runs with Go 1.20.14. The two SQLite commands passed on [0df72cdd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0df72cdd3571c5cbb9c2085b5ccfc3e78558842b). The following change added two isolated planner files. The engine commands passed on [8d1427bf](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8d1427bf5579ae8983b9185e7ac3e4a97824cc53).

```sh
go test -count=1 -cpu=1 -shuffle=162043 ./tests/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=162044 ./tests/continuousrepl
go test -count=1 -cpu=1 -shuffle=162080 ./internal/continuousrepl
go test -race -count=1 -cpu=1,4 -shuffle=162081 ./internal/continuousrepl
go vet ./internal/continuousrepl ./tests/continuousrepl
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet ./internal/continuousrepl ./tests/continuousrepl
```

The engine passed 174 tests and 535 subtests, and the SQLite package passed seven tests and 41 subtests, each normally and per CPU setting under race detection. No skips. Engine statement coverage was 92.2%. A clean build of both packages at [0df72cdd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0df72cdd3571c5cbb9c2085b5ccfc3e78558842b) passed from 85 matched inputs with empty Go caches and downloads disabled. After the timing addition, the 76 engine inputs passed the same check on two CPUs with shuffle seed 162082.

The larger private experiments used separate test overlays. In particular, 1,024 generated file replacements agreed with independent reads after 81,664 temporary-file operations. All mismatched inventories failed replay and signature verification. Independent calculations matched all 48 multi-run timing cases in ordinary and race builds. These counts are separate from hosted CI.

Nine portable Pause tests and five subtests passed per CPU setting with race detection. Application dependencies for Linux and Windows still exclude the engine. The baseline, embedded renderer, layout and eight layout tests passed. [93f1de85](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/93f1de85260f3e7161b1808dc0f4408886ea2acb) resolved a PR overlap with newer base instructions by moving the existing #909 note intact and separating the layout success messages. The validation statements stayed identical. No workflow, base merge or application change.

The first [Edge workspace-2 attempt](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49939529807/job/153925828792) on 8713fc63 timed out after 15 seconds waiting for the live-move fixture's reading progress. The script matched the base exactly. [Chromium](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49939529807/job/153923739742) passed the same assertion. The [targeted retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49939529807/job/153934911245) passed the same assertion on identical code. [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7789375999) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) retain the first failure and the latest hosted results.

### Remaining work and guest boundary

Keep the file model synthetic. Live capture would have to bind stable file identities, exact lengths and the full ordered trace to a consistent seed even during replacement. Retain the stop and refuse release if evidence, space or freshness is uncertain. Before choosing any operational rate, agree on the workload and recovery goal and test stalls beyond the measured range. Independent authority protection and power-loss durability remain open.

No PC, VM, driver, tagged volume tests or raw storage in Cloud. These checks confer no guest qualification. Keep #911 in draft. No merge, promotion or release. Windows ships first.

## Writer witness, input retention and recovery planning

**Isolated development only.** [Issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7782315618) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) track the current head and CI. The application, existing replication paths and Pause stay unchanged. No production capture or activation. All storage in these tests uses ordinary files in private temporary directories.

### Corroborating a writer record

[55fbfa23](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/55fbfa230e6b2df0a96201672701b787b71cea61) adds [WriterWitness](../internal/continuousrepl/witness.go) to [the original writer pin check](#current-writer-record). The earlier experiment restored an old recovery set together with its pin. That pair was internally consistent. Hold an additional commitment in a separate failure domain so rolling back the pair cannot make it current.

1. Start from the trusted frozen writer and bootstrap one witness in an empty private directory for this ordered group and epoch. Use the writer's own complete trace and file digests. Never initialize from the proposed recovery set or reinitialize after an open error.
2. Persist a unique nonzero 16-byte operation ID independently. Call `Reserve` against the previous frozen group before allowing any writer to resume. Only an acknowledged reservation permits release. During an uncertain update stop the writer, retain the ID and trace, and resolve the original reservation. Never let a delayed response start a second writer.
3. Freeze the same writer again. Independently derive and durably publish its new primary pin. Call `Commit` with the previous group, the new group and the original ID. The membership, order, seeds and epoch must match. The Pause generation must advance to a later paused state. No cursor may regress or silently change the image or chain at a fixed position. A higher cursor still needs the writer's verified trace to establish ancestry.
4. While frozen, supply `InspectCurrent` with a callback that calls `witness.ReadPin(primary)` on every read. Neither the old nor the new primary is usable while the witness is pending. Fail closed on missing evidence or disagreement. Recover an uncertain sync by reopening and rechecking the complete state. An unknown reservation or lost trace requires independent reconciliation.

The 64-byte test record holds a commitment and its checksum. It covers either the committed primary pin or the pending operation and previous pin. The private file exercises exclusive access, ordered sync, readback and restart. If the witness itself can roll back with the other copies, the protection is lost. Production requires authenticated writers and a durable authority that cannot revert. A process exit test does not establish power-loss durability.

[Witness tests](../internal/continuousrepl/witness_test.go) let one of 16 writers reserve, reject stale publication, restore an older primary with matching journals, interrupt both transitions at write and sync, exit after each sync and start another update inside application validation. Only the current group passed. Go 1.20.14 on Linux passed seven writer tests and 15 subtests normally. The writer and frozen group selection passed 15 tests and 41 subtests per CPU setting with `-race -count=1 -cpu=1,4 -shuffle=161903`. The expanded transition cases passed on both settings with seed 161904. Linux and Windows amd64 vet of the untagged engine and the layout check passed.

### Durable input before capture

[94031a24](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/94031a24671ffc7d5d0a3265be02673dd662729d) adds a separately bounded [RetentionLog](../internal/continuousrepl/retention_log.go) for one cooperative synthetic writer. The two source rings and target retain their existing format. The writer log has its own checkpoint page and circular frames. Keep the trusted writer position in a separate failure domain. Do not derive it from a queue that may have been restored.

- Keep one offer immutable until `Append` confirms it and the writer durably records the new position. On `ErrRetentionFull`, wait with the same offer. If the writer cannot wait, preserve an independent loss indication, call `MarkLost` and reconcile with a new epoch. A failed loss write cannot make the old file trustworthy.
- For `OpenRetentionLog` provide the independently confirmed position and either nil or exactly one outstanding offer with an uncertain response. An interrupted intent requires its exact payload. Retry the identical append after open. A missing intent leaves the offer with the writer. A committed duplicate consumes no space. Reject the history if it requires falling back to an older position.
- `Replay` transfers one bounded batch to `CaptureRetained` and releases only a matching durable prefix. The count refers to the log release. A receipt still requires separate delivery and confirmation. `ErrInputFull` means drain the source and retry. Back off on `ErrIntakeBusy`. Delivery or Pause can proceed independently of staging. Use one capture owner and keep the same delivery protocol within an epoch.
- An exit after capture but before release leaves overlap. The first replay verifies the head, fence and exact digest, then releases only the overlap. Do not count those bytes twice. A broken fence, torn release checkpoint, missing log or unprovable history requires reconciliation.

[Pressure and boundary tests](../internal/continuousrepl/retention_log_test.go) filled all three rings with one receipt missing. After Pause, reopen and Resume the same proof came back. The writer retried the eighth change and the target held each of the eight frames exactly once. A ring with 83 positions exercised every frame start. A 4 MiB payload fit alone. An undersized delivery queue left the log unchanged.

[Interrupted operations](../internal/continuousrepl/retention_interruption_test.go) stopped child processes after eight syncs. The three writer transitions, completed capture and completed release recovered one copy. The three stops between invalidating and rearming the capture head retained the input and refused the ambiguous capture. A blocked capture sync still allowed another append. The focused race run passed 17 tests and 40 subtests per CPU setting. Both extra frame-boundary tests passed with race detection on one and four CPUs.

### Calculating recovery capacity

[cf19f300](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/cf19f300e76cceadb3922a283f122406925384f9) adds [PlanRecovery and RateFromSample](../internal/continuousrepl/capacity.go). Sample the log between two matching source observations. Resolve an interrupted handoff before planning. The writer log's released position must equal the source input head. Include offered changes waiting outside all three journals separately. A busy, changing or mismatched observation supplies no estimate.

Use an observed per-stream burst with its complete logical payload, including offsets. Charge a burst at the start of every interval, including a partial one. Start that schedule again at Resume. Supply the outage, goal from Resume, expected extra retry bytes at Resume and a per-stream payload rate. Do not assign the whole job rate to every stream.

- The writer storage bound assumes no admission credit from now until the goal. Target history starts just after the confirmed prefix and reserves one copy per distinct frame. Neither repeats storage for a lost reply. Budget separately for the existing target prefix, seed, fixed rings, checkpoint pages, file allocation, temporary space and any replacement epoch. Check actual limits before allocation.
- `RequiredRate` covers both the total payload and the last burst's remaining time. Times round up to nanoseconds. `CanCatchUp` and `FirstEmpty` refer to continuing input. Equality with the incoming rate cannot clear a nonempty initial backlog. `TailIfStopped` is the extra wait beyond the goal if no further bursts arrive. A zero tail can coexist with an earlier gap in service.
- These are ideal payload calculations. `RateFromSample` estimates an adjusted pacing limit using one uninterrupted fixed backlog and the rate used for that sample. It assumes the excess elapsed time per byte stays constant. Failed or incomplete drains cannot calibrate it. A sample that leaves no time for pacing returns a budget error. Validate actual operating margins independently.

The [planner tests](../internal/continuousrepl/capacity_test.go) compared the formulas with 1,215 separate interval simulations, including a last burst one nanosecond before the deadline. They exercised real overlapping journals, refused malformed inputs, checked terminal cursors and verified that rounding never wraps.

### Timed trials with the writer log

Start with eight delivery records lacking a receipt and 64 more in capture. Reopen while paused, then Resume. Offer four 4,100-byte payloads every 125 ms starting at Resume, 192 bursts in 24 seconds. The final burst arrives at 23.875 seconds. This schedule begins one interval earlier than the [previous sustained trial](#sustained-offers). The full 768 new frames require 3,176,448 bytes of writer capacity if nothing drains. All 840 frames require 3,474,240 target history bytes. Retry the first eight without adding a second copy.

All 20 private Cloud trials reached the exact writer position and reopened image. Each rate ran normally and under race detection with one and four CPUs. The incoming payload was 131,200 bytes/s. Including the initial backlog, the ideal minimum for a 24-second goal was 143,500 bytes/s. Times below start at Resume. The tail starts at 24 seconds. The log peak excludes both source rings.

| Limit in bytes/s | Peak retained records | Ideal tail | Measured tail | First observed empty |
| ---: | ---: | ---: | ---: | ---: |
| 65,536 | 400 | 28.551 s | 29.428–29.664 s | 53.428–53.664 s |
| 131,072 | 40 | 2.276 s | 2.965–3.272 s | 26.965–27.272 s |
| 143,500 | 8 | 0 s | 0.648–1.022 s | 24.648–25.022 s |
| 147,456 | 8 | 0 s | 0.033–0.317 s | 24.033–24.317 s |
| 196,608 | 8 | 0 s | 0 s | 4.995–5.371 s |

The fastest case continued to accept bursts after first catching up. Its last confirmations arrived 23.969–23.979 seconds after Resume. The slower settings show the cost of rounding, scheduling and durable file operations. None is a production recommendation.

For the next 12 trials measure two separate 64-record drains, then use the larger of their two estimates. The resulting limits ranged from 147,128 to 154,921 bytes/s. Seven trials finished by the goal. The largest miss was 92 ms. Another 12 trials added a 5% experimental margin, rounded up to 154,867–159,279 bytes/s. Eight finished by the goal. The largest miss fell to 12 ms even though every run had first emptied within 16.120 seconds. All 24 trials confirmed all records and reopened the exact image. A sampled margin cannot bound the next scheduling delay. Set explicit workload targets and validate sustained demand, short final bursts and interruptions before choosing any operational rate.

At cf19f300 the Linux amd64 engine passed 148 tests and 430 subtests normally and on each of one and four CPUs with the race detector. No skips. Race-instrumented statement coverage was 91.7%. Use Go 1.20.14 with `go test -count=1 -cpu=1 -shuffle=161917 ./internal/continuousrepl` and `go test -race -count=1 -cpu=1,4 -shuffle=161918 ./internal/continuousrepl`. Linux and Windows amd64 vet of the untagged engine and repository layout checks passed.

All 25 [CI jobs on 87031e94](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49880730717) and its [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49880730701) passed. [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49880730717/job/153715432471) passed 137 untagged engine tests and 417 subtests without skips. The four application shards passed 1,787 tests including 18 Pause cases. Ten other tests skipped. GitHub tested the temporary PR checkout f45afca against base aded3cef.

### Interrupted SQLite recovery

[628e2dcf](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/628e2dcfb3983a95ee5b7902d888272aca9c4e12) combines the [writer and recovery test](../tests/continuousrepl/endurance_test.go), [loopback replies](../tests/continuousrepl/interrupted_http_test.go) and [SQLite fixture](../tests/continuousrepl/ledgers.py). Only stopped, synthetic files enter the test. The writer commits two transfers across the attached databases. The fixture saves independent digests and stops the next writer mid-transaction with `os._exit(42)`. The test requires changes to both databases and two hot rollback journals. Before committing two more transfers, the next writer must recover and verify the previous balances and events.

1. Build changes from the stopped files. Retain each of the four streams, reopen one with an uncertain final append and repeat that append. Check planned records, payload and frame storage before replay. Reopen the writer log to confirm that capture released exactly the intended prefix.
2. Rotate the interrupted stream. Send a group over a private TLS loopback connection. The receiver applies it, returns a valid receipt and closes one byte short of the declared response length. The sender must reject the incomplete response. Cancel the second attempt after receiving the same proof. Pause every source and target during the third reply.
3. Reopen all four pairs. Alternate between interrupting the first group and the last group. In the latter case the target alone passes its check. Both cases must fail group inspection before the application runs. Keep the primary and witness in separate test directories. A pending reservation permits neither primary. A completed reservation rejects the previous primary.
4. Resume and require the identical cumulative receipt. Pause and reopen again. Verify history size, writer position and exact contents. Recover private copies in both database opening orders. Require integrity checks, the original committed file digests, all balances and events, one successful continuation and rejection of its duplicate.

| Per completed run | Committed test | Extended Cloud test |
| --- | ---: | ---: |
| Writer exits | 16 | 124 |
| Committed transfers | 32 | 248 |
| Loopback requests | 48 | 372 |
| Reopened source and target pairs | 128 | 992 |
| Last Pause generation | 63 | 495 |
| Confirmed records | 1,280 | 9,920 |
| Confirmed payload bytes | 5,133,568 | 39,785,152 |
| Attempted payload bytes including retries | 5,681,056 | 44,088,112 |

At 628e2dcf, Go 1.20.14 on Linux amd64 passed all five fixture tests and 41 subtests with `go test -count=1 -cpu=1 -shuffle=161921 ./tests/continuousrepl`. With `-race -count=1 -cpu=1,4`, both SQLite 3.53.1 and 3.46.1 passed separately and in both writer-to-reader directions. Seeds 161922 through 161925 covered those four configurations. The private cross-version overlays selected the writer for initialization and advances and the reader for recovery. The extended overlays also raised the round count to 124. Both directions passed on one CPU. The commands ended during the four-CPU cases without reporting a result for them. Separate four-CPU runs passed with the original seeds 161926 and 161927. The incomplete logs are preserved separately.

The application selection `-run '^(TestContinuousReplication.*|Test.*Pause.*)$' ./src/app` passed 18 tests and nine subtests per CPU setting with `-race -count=1 -cpu=1,4 -shuffle=161928`. A second build using 71 verified Git inputs, empty caches and module downloads disabled passed both isolated packages with `-race -count=1 -cpu=2 -shuffle=161929`. No skips in these Cloud checks. Linux and Windows amd64 vet, application dependency, baseline, renderer and layout checks passed. The application still has no dependency on the engine.

### Additional Cloud checks

Private tests used temporary ordinary files and Go overlays. These exercises do not simulate physical power loss.

- Of 130 interrupted witness writes, 126 left a torn word that refused to open. The four unchanged or completed writes allowed only their recorded state. All 1,536 single-bit corruptions were rejected.
- Across 14,053 partial retention writes, 2,496 torn checkpoints required reconciliation. The other cases reopened at the original, held or released position. Repeating the original offer with the independent position and replaying it never advanced the source twice.
- With varying payload sizes, all 1,021 changes reached the exact last representable cursor. The test included 61 uncertain appends, 27 lost receipts, 27 cancellations and 26 pauses. The final image matched, the next append failed and planning another burst failed. The one- and four-CPU race runs agreed.
- An independent calculation used rational service times and searched for the first empty interval. The planner matched 16,384 cases including 9,327 budget refusals and 2,639 cursor refusals. A further 16,384 calibration cases agreed, including 7,398 budget refusals.

A separate control started two chains at the same seed. Different first writes were hidden by an identical second write. Both histories now had the same image and cursor, but different chain digests. Given a higher cursor, the witness accepted the caller's assertion of continuity as documented. The next check addresses that gap.

### Verifying writer continuity

[fe2774b4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/fe2774b4e009590621c75bad6b4f308c40d3803e) adds [WriterPinFromTrace](../internal/continuousrepl/trace.go). After the initial trusted bootstrap, use this operation to derive the pin to publish for each new frozen boundary. Hold the independent evidence until publication and commitment are confirmed.

1. Reserve the last committed boundary with its own operation ID. Keep its original image, position and every subsequent change for each member in the original order. Obtain the next stopped image digests independently.
2. Pass the prior group and ordered traces to the next group's `WriterPinFromTrace`. A receipt-only retry has no new changes and still needs the prior images. The verifier checks the prior image digests, extends each prior chain and applies each synthetic offset to a private image. Both the final chain and the final file digest must match the independent evidence.
3. On success persist the returned pin before calling `Commit`. On failure leave the reservation pending. Resolve the same operation using the original evidence. Never substitute a candidate replica, omit a missing write or fall back to the unchecked pin. The first boundary and the writer trace still need independent trust. The witness alone cannot establish the writer's honesty.

The [regression tests](../internal/continuousrepl/trace_test.go) cover an overwritten fork at the last possible cursor and 17 altered inputs. The SQLite test now verifies every transition after the first, including the retry that only advances the Pause generation. In a private process test the writer exited after syncing the primary and before committing its witness. Reopening rejected an altered byte hidden by a later write. The original trace allowed exactly one commitment. For 256 generated groups of two to eight streams, each race run rejected 1,274 altered writes, 1,274 wrong final digests and 3,044 swapped trace pairs.

At fe2774b4 the Linux engine passed 151 tests and 447 subtests with `-count=1 -cpu=1 -shuffle=161935` and on each CPU setting with `-race -count=1 -cpu=1,4 -shuffle=161936`. Race-instrumented statement coverage was 91.7%.

All five SQLite tests and 41 subtests passed with the verifier enabled. Use `go test -count=1 -cpu=1 -shuffle=161944 ./tests/continuousrepl` for the ordinary run. The race runs used seeds 161945 through 161948 for the two native versions and both cross-version directions on one and four CPUs. Each of four separate extended runs (seeds 161940 through 161943) passed and matched the table above. A fresh build from 73 verified Git inputs with empty caches and downloads disabled passed both packages under `-race -count=1 -cpu=2 -shuffle=161949`. No skips. Untagged Linux and Windows amd64 vet passed. Application dependencies were unchanged on both platforms.

All 25 [CI jobs on fada3f7f](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49885738998) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49885738995) passed. [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49885738998/job/153733846659) passed 150 untagged engine tests and 430 subtests without skips. The four application shards passed 1,787 tests and 417 subtests, including 18 Pause tests. Ten other tests skipped. GitHub tested the temporary PR checkout 3b6739c against base aded3cef.

The first [Linux Chromium job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49892835963/job/153758389911) on 37f7218a saw an empty SQL detail field instead of Payroll during Practice migration. The [previous passing job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49885738998/job/153733846842) used the same test script and base. The [targeted retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49892835963/job/153774908069) passed on the same temporary checkout. The cause remains unconfirmed. No application or browser test changed. All 25 [CI jobs on 37f7218a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49892835963) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49892835927) passed. [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49892835963/job/153758422011) passed 153 untagged engine tests and 447 subtests without skips. The four application shards passed 1,787 tests and 417 subtests, including 18 Pause tests. Ten other tests skipped. GitHub tested the temporary PR checkout 045936f against base aded3cef.

### SQLite checkpoint and log reuse

[2dfdc7ad](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2dfdc7ad7762c7bad02086ad9e9c6ff25cf3ecc6) adds a [stopped inventory test](../tests/continuousrepl/wal_checkpoint_test.go) using [SQLite](../tests/continuousrepl/catalog.py). Freeze three streams together. The database and padded write-ahead log (WAL) hold the bytes. A separate nine-byte record holds presence and logical length. Check both on the reconstructed private files before SQLite can change them. At every accepted stop require the exact events, integrity checks, a successful continuation, duplicate rejection and a reopen.

| Verified stop | WAL present | WAL bytes | Committed rows | Pause generation |
| --- | :---: | ---: | ---: | ---: |
| Initial writer exit | Yes | 107,152 | 24 | 1 |
| Restart checkpoint and two commits | Yes | 107,152 | 26 | 3 |
| Truncate checkpoint | Yes | 0 | 26 | 5 |
| Normal close, after receipt retry | No | 0 | 26 | 9 |
| Recreated log | Yes | 4,152 | 27 | 11 |

After reuse the header salts changed and the last 4 KiB stayed identical. Pairing the new database with the old log passed SQLite integrity but showed only the original 24 rows. The writer trace rejected the old log digest. During close, the database and padded log stayed identical. Only the presence record changed. Losing its receipt left 13 payload bytes unconfirmed, including the offset. Inspection at generation 7 failed before SQLite ran. Retrying after reopen reproduced the same proof without growing target history.

On Linux amd64 with Go 1.20.14, `go test -count=1 -cpu=1 -shuffle=161958 ./tests/continuousrepl` passed six tests and 41 subtests. The race runs used `-race -count=1 -cpu=1,4` and seeds 161959 through 161962 with SQLite 3.53.1 and 3.46.1 individually and in both writer-to-reader directions. All passed with no skips. A fresh offline build of the fixtures from 74 verified Git inputs passed with `-race -count=1 -cpu=2 -shuffle=161971`. Untagged fixture vet passed for Linux and Windows amd64. Private overlays added 1, 2 and 8 KiB pages to the 4 KiB case. Across the 22 runs all 110 accepted states matched.

**Additional private controls.** A second fixture used two padded 128 KiB images and a separate 112-byte record with lengths, presence, digests and checkpoint identity. Its first run compared a 32-byte field with two concatenated digests. The failed log is preserved. Checking the two fields individually fixed the fixture. Eight runs of 40 stops and four cross-version runs of 200 stops then passed. Each extended run recovered 720 commits across 160 writer exits, 600 loopback requests and 1,200 pair reopens. It rejected each of 520 substitutions in which a member actually changed.

On separate copies at those 200 stops, substitute the previous log, substitute the previous database, omit the log or trim the last byte where possible. In each extended run, 478 of 800 copies passed integrity with stale data, 320 returned the expected data and SQLite rejected two. Some substitutions left the original bytes intact. These are comparison cases, never recovery candidates.

**Growth past the image boundary.** Update one value repeatedly until a restarted WAL grows by one frame. Compare a complete copy with cuts one byte before, at and one byte after the old capacity, and one byte before the new end. The 16 private race runs covered all four page sizes and both version directions on one and four CPUs. All 64 shortened copies passed integrity and returned 24 rows with a stale value. All 16 complete copies matched. For 4 KiB pages the old capacity yielded 368 instead of 369 for row 14. The length check and the out-of-bounds trace both failed. The reopened witness refused both the prior and proposed pins while the reservation was pending. This test depends on an independent record of the full writer change.

### Estimates during Pause and interrupted log reads

[bed97bf9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/bed97bf9b624174a4d300506f21b60a15da8d614) adds two regressions. The [planner test](../internal/continuousrepl/capacity_test.go) holds the middle observation while the source pauses and resumes. The producer head, counts and paused flag still match. The change of generation must produce `ErrBacklogBusy` and an empty result. A new sample returns the original two-record estimate.

The [retention test](../internal/continuousrepl/retention_interruption_test.go) cuts the last byte of the second payload during staging and again during verification of an already captured prefix. The failed handle refuses further reads. Reopen with the independently held writer position. Both records must remain in the log, with zero or two in capture respectively. Replaying releases exactly two and the target stores only two frames. The fault affects the returned bytes. A persistent error on disk still requires reconciliation.

In private overlays, the tests caught an ignored generation, a partially staged batch after a read error and a suppressed verification error. Another four tests and 46 subtests passed normally and in nine race runs across one, two and four CPUs. Those trials interrupted every one of the 32 header and payload reads around an eight-record transfer. Each recovered the exact image once. Cancellation at any of the eight staged payloads left capture empty. A different history at the same released cursor was refused.

At bed97bf9 the Linux engine passed 153 tests and 449 subtests with `go test -count=1 -cpu=1 -shuffle=161985 ./internal/continuousrepl` and per CPU setting with `-race -count=1 -cpu=1,4 -shuffle=161986`. Race-instrumented statement coverage reached 91.8%. An offline engine build from the refreshed 74 inputs with empty caches passed on two CPUs with `-race -count=1 -cpu=2 -shuffle=161987`. No skips. Untagged engine vet passed for Linux and Windows amd64.

### Continuing the work

Keep the fixed-length model isolated. If a file outgrows its image, preserve the stopped evidence and leave the reservation pending. Do not clip the file or accept an earlier boundary. Establish a separately authenticated procedure for replacing the entire frozen group before supporting changes of size or membership. A live provider still needs safe capture of names, identity, lengths and ordered writes across a consistent seed, an independent authority that cannot revert, and durable loss detection. Agree on workload, outage, Pause latency and recovery targets before using any measured rate.

No PC, VM, driver, tagged volume tests or raw storage in Cloud. Cloud evidence supplies no guest qualification. Keep #911 in draft. No merge, promotion or release. Windows ships first.

## Independent writer verification and cooperative intake

**Keep the engine inactive.** These checks use synthetic files and one cooperative writer. No service, existing replication method, Pause command, storage format or release input changed. The application dependency list on both Linux and Windows amd64 excludes the engine except in tests.

### Current writer record

[ca840938](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ca8409382f690064254a95338ec724c4ae550058) adds [WriterPin and InspectCurrent](../internal/continuousrepl/writer_pin.go). Before recovery the writer must stop and construct the ordered group from its own trace and file contents. Publish its 32-byte SHA-256 digest independently of the files being recovered. The digest covers membership and order, each stream identity and seed, absolute cursor, chain digest, Pause generation and image digest.

Read the latest pin from an authenticated authority that cannot move backwards. Keep the writer stopped, supply the same source and target handles and use a read-only application check. Both reads must match, one before the existing group checks and one after they finish. Treat `ErrWriterPin` as a failed inspection. Never fall back to a pin recovered from a candidate. The fixture uses a separate temporary file to model the authority. It supplies no independent storage service or authentication. Restoring the authority and the group together can still hide rollback.

The [rollback test](../internal/continuousrepl/writer_pin_test.go) reopened three complete histories with zero backlog. Each passed the original inspection against its own record. Only the current one passed the independent check. The older one and a fork with identical balances, cursors and Pause generations stopped before application validation. A missing, truncated, extended, changed or unreadable pin at either check also prevented success.

In a separate Cloud trial a Python implementation reproduced five writer digests. A temporary SQLite authority recorded an update as pending **before** releasing the writer, then made the new boundary readable only on commit. Interrupting eight updates immediately before and after commit blocked 32 concurrent inspections during pending updates and rejected 16 stale changes. Restoring an older authority together with its matching files still admitted that history. Qualify the authority and its update order separately from the recovery files.

### Retained input

[62db7d47](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/62db7d47914e8650c7305009ecf2957424269b4f) adds [CaptureRetained](../internal/continuousrepl/retained.go) for immutable, durably retained synthetic changes. Supply the independently calculated positions before and after the batch. The source checks capacity and sequence before reading, copies at most one batch outside the journal lock and verifies the entire chain. It checks admission again under the lock and uses the same fenced publication as `CaptureBatch`. The original synchronous paths still arm their fence before the writer runs.

- Keep every offered change in the writer log through confirmed capture, including through restart. A read must honor cancellation and have no side effects. A missing log requires reconciliation. Do not use this path for live capture. Backlog counts exclude staged and unadmitted changes.
- On `ErrInputFull` the reader has not run. On `ErrIntakeBusy` it may already have run. In either case keep the same range, back off and retry. Cancellation before publication leaves the original head intact. Once publication starts, wait for its result. A disk failure still requires the existing recovery checks.
- Pause continues to stop delivery while permitting intake. Cancel the delivery context and start a fresh exchange after Resume. In the [concurrency test](../internal/continuousrepl/retained_test.go) a stalled second read allowed an earlier group to apply, lose its reply across Pause and return the identical receipt on retry. Both cancellation and completion during a second Pause survived reopen. An interrupted data write blocked reopen.

[227d5281](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/227d528195ee84bf95316c4ddb8fa2dcfe6b2e2f) adds [process exits at five points](../internal/continuousrepl/retained_test.go). A child stopped during the second retained read. Reopening exposed the original head and the entire persisted input could be retried. Exits after invalidating the fence, syncing data or syncing the checkpoint all required reconciliation. After the final fence sync the complete group survived, a stale retry caused no read and only three records reached the target. The initial test incorrectly checked for a duplicate during the child's first publication. The corrected test separates publication from the parent's retry. No engine change was needed.

A private Cloud comparison exercised all 64 batch widths, the last possible cursor and 64 lost replies. Against the original `CaptureBatch` from c1955d86, all 768 file comparisons and 191 refusal cases matched on each CPU setting. Cancelling a blocked read at each of 64 positions together with a pacing wait recovered all 8,192 records after restart.

### Cloud workload limits

These provisional engineering targets were set before the measured synthetic trial. They do not change [guest targets](CONTINUOUS_REPLICATION_VOLUME_LAB.md#application-recovery-and-backlog-targets) or define production recovery objectives. Use 4,096 data bytes plus a four-byte offset per change, eight delivery slots, 64 capture slots and a 64 KiB/s payload limit. Hold one reply for two seconds across Pause, reopen and Resume. For continuing input offer 64 more records in groups of four on a fixed schedule. Keep unadmitted changes in the separate writer log.

| Offered records/s after Resume | Longest scheduled offer to capture | Outstanding after the initial 72 confirmations | Longest offer to confirmed receipt | Resume to all receipts |
| ---: | ---: | ---: | ---: | ---: |
| 0 | No further offers | 0 | 8 s | 6 s |
| 8 | 1 s | ≤ 48 | 8 s | 12 s |
| 32 | 3 s | ≤ 64 | 8 s | 12 s |

Allow 250 ms each for source Pause and cooperative cancellation with a stalled reader. Measure the oldest record through durable confirmation, including the initial hold. Never exceed 72 admitted outstanding records or 295,200 payload bytes. Require no gaps, duplicate storage, premature release or image mismatch. With the writer stopped, pacing alone needs 4.50 seconds from Resume. With 64 further records it needs 8.51 seconds. The 32/s workload exceeds sustained delivery capacity and must eventually throttle. The test stops after a finite number of offers.

### Measured Cloud workload

[3c3d5248](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3c3d5248b333aad3aeac89abfe0ab5601f038350) adds the [recovery benchmark](../internal/continuousrepl/retained_benchmark_test.go). From the repository root run `go test -race -run '^$' -bench '^BenchmarkRetainedRecovery$' -benchtime=1x -cpu=1,4 -count=5 ./internal/continuousrepl`. Use one iteration per sample. The benchmark checks the exact head, receipt, stored history and reopened image. Compare every sample with the limits above. A timing miss calls for investigation. Ordinary CI has no wall-clock performance gate.

The producer keeps its original offer schedule across retries, including changes waiting outside the rings. Capture delay includes that wait. The observer checks the source after each group, before the next pacing wait and at the end of a pass. Receipt age includes the outage and can include preparation of the next group. Recovery time begins after both ends Resume and ends on confirmation of the full scheduled history. It excludes the final close, reopen and inspection.

All 30 Linux amd64 race trials met the limits, five per CPU setting at each offer rate. All six additional trials without the race detector also passed. The table reports the worst measurement in the ten race trials per row.

| Offered records/s | Longest scheduled offer to capture | Left after the first pass | Longest offer to confirmed receipt | Resume to all receipts |
| ---: | ---: | ---: | ---: | ---: |
| 0 | No further offers | 0 | 6.846 s | 4.650 s |
| 8 | 0.025 s | 36 | 6.635 s | 8.684 s |
| 32 | 2.322 s | 64 | 6.877 s | 8.752 s |

In the original trials the longest source Pause took 2.892 ms with a retained read stalled for two seconds. The slowest cancellation of that read took 9.606 ms. At 32 records/s the writer retried full-ring refusals 370–382 times with a 10 ms retry delay. Completing a finite burst does not establish sustainable throughput. A continuously busy writer at that rate would accumulate records outside these rings.

### Sustained offers

[f59e3824](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f59e3824279bc43e88eacd36db6a143b4e78c1be) adds an opt-in run with 768 additional offers in batches of four. Use `go test -race -run '^$' -bench '^BenchmarkSustainedOffers$' -benchtime=1x -cpu=1,4 -count=1 -timeout=20m ./internal/continuousrepl`. The short trial limits apply only to the original finite burst. All six additional short race trials met those limits. Across the six, the longest source Pause took 8.478 ms and the longest offer to confirmed receipt took 6.916 s. At 32 offers/s up to 40 scheduled records waited outside the rings.

Each row shows the highest values across two longer runs, one on a single CPU and one on four CPUs. All ten runs confirmed 840 records apiece and matched the reopened image. The two rings held at most 72 records. The `peak-outside` metric counts scheduled records without a durable capture position. The `peak-all` metric adds the outstanding records in both rings. These are sampled maxima and can occur at different times. The last column measures from the last scheduled offer through the final source confirmation.

| Payload limit | Offers/s | Outside rings | Total outstanding | Offer to capture | Offer to receipt | Last offer to empty |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 64 KiB/s | 8 | 4 | 72 | 0.832 s | 6.649 s | 0.268 s |
| 64 KiB/s | 16 | 32 | 96 | 1.828 s | 6.667 s | 6.153 s |
| 64 KiB/s | 32 | 408 | 472 | 26.010 s | 30.610 s | 30.490 s |
| 128 KiB/s | 32 | 52 | 116 | 1.670 s | 4.450 s | 3.887 s |
| 192 KiB/s | 32 | 8 | 72 | 0.276 s | 3.659 s | 0.096 s |

At 32 offers/s the payload alone is 131,200 B/s or 128.125 KiB/s. With a 64 KiB/s limit, 408 waiting records needed 1,672,800 payload bytes of separate retention. Even 128 KiB/s falls short before syncs or retries. Budget for the peak offered load and time to catch up. None of these rates is a production recommendation.

### Repeated SQLite recovery

[6f0a1123](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/6f0a1123dfc2ad6ae5d3e73a25ca44057f0f024b) adds [four-stream recovery](../tests/continuousrepl/history_test.go) to the [stopped-file SQLite fixtures](../tests/continuousrepl). Use `go test -count=1 -v ./tests/continuousrepl` with Python 3 and its standard SQLite module. On the current branch require four tests and 41 subtests without skips. Two attached databases commit eight transfers at a time. A child writer exits during the following transaction, after both databases and hot rollback journals have changed. Preserve the independent pre-exit digests. Reuse the original source after rollback and replay the differences between stopped files in four separate streams.

- Each of eight stops withheld a final group before apply. The next attempt lost its receipt after apply through a simulated disconnect or cancellation. All 16 incomplete observations blocked application inspection. On the next Resume, the exact receipt returned without the target storing another copy. Rotate the interruptions through both databases and both journals.
- On each complete observation, both database opening orders recovered the expected committed bytes on private copies. Every copy continued with the next transfer, refused a duplicate and reopened with the expected accounts, markers and event rows. The last stopped writer had committed 64 transfers. The private copies committed 65.
- The original run at 6f0a1123 reopened 96 source and target pairs and reached Pause generation 47. It confirmed 640 records and 2,566,784 payload bytes. The total including failed attempts was 2,669,376 bytes.
- Both SQLite 3.46.1 and 3.53.1 passed all four tests under race detection with one and four CPUs. Private Go overlays also passed both cross-version directions. Extending the original test in those two directions to 248 transfers produced 31 writer exits, 372 pair reopens and 2,480 confirmed records per run. All four extended runs confirmed 9,946,288 payload bytes from 10,347,408 attempted.

A separate Cloud test overlay repeated both SQLite directions through the paired loopback handler at 192 KiB/s. Each run sent 184 requests with 2,618,080 payload bytes. Four connections dropped after apply and the sender cancelled four other calls before confirming their replies. The eight deliberate failures before send counted against pacing but contributed no network payload. The final histories matched the direct trial.

The overlay preserved all eight complete four-file histories and their writer records. Each passed against its own archived pin. All 56 combinations with another pin failed. With the final pin only the newest complete set passed. Selecting each of four source and four target handles independently from the last four histories gave 65,536 combinations. Only the current eight handles passed. The other 65,535 stopped before application inspection in each run. All these copies share the same Cloud machine. This exercises the comparison logic, without qualifying independent storage.

[5fd10911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/5fd10911071470136b28f9f50e73fee88da6b1fe) adds a check for missing input at each stop. One retained read stalls halfway through while the other three streams finish. Before cancellation and after reopening, all four sources showed zero admitted backlog. The locally consistent group still omitted the stalled member's latest input. The independent record rejected that group with `ErrWriterPin`. The writer's actual group failed with `ErrSequence` against the incomplete source. Both errors stopped application inspection. Resume and replay the same retained bytes before testing the missing group and missing receipt.

The eight stops now reopen 128 pairs through generation 63 with the same 640 confirmed records and byte totals. The two SQLite versions passed separately and in both cross-version directions on one and four CPUs under race detection. Each extended run reached 31 stops, 496 pair reopens and generation 247 with the same 2,480 records. The paired loopback test passed in both directions on one and four CPUs. Each run verified 184 requests and 65,536 handle combinations.

### Validation and next steps

At 62db7d47, Go 1.20.14 on Linux amd64 passed 17 focused tests and 43 subtests normally and on each of one and four CPUs under the race detector. Use `-count=1 -cpu=1 -shuffle=9160` or `-race -count=1 -cpu=1,4 -shuffle=9161` with `-run '^(TestRetained|TestCaptureBatch|TestPacedGroupConcurrentIntake|TestPacedRollingOutages|TestWriterPin)' ./internal/continuousrepl`. No skips. Formatting, Linux and Windows amd64 vet of the engine, application and SQLite test packages, layout and baseline checks passed. The starting revision c1955d86 passed all 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49586612540) and its [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49586612503).

At 227d5281, the full Linux engine suite passed 131 tests and 413 subtests with `-count=1 -cpu=1 -shuffle=161231`. The focused exit and retained input selection `-run '^(TestRetained|TestCaptureBatchProcessExit)'` passed seven tests and 26 subtests, then repeated them four times with `-race -count=2 -cpu=1,4 -shuffle=161230`. The four SQLite tests and nine subtests passed with `-count=1 -cpu=1 -shuffle=161215` and in all four writer and reader combinations with `-race -count=1 -cpu=1,4`. No skips. Formatting, vet on both platforms, dependency isolation, layout and baseline checks passed again.

All 25 [CI jobs on b1fabd90](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49805963720) and its [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49805963738) passed. [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49805963720/job/153450175816) passed 132 untagged engine tests and 408 subtests without skips. The four Windows Go shards passed 1,749 application tests, including 17 Pause tests. Nine others skipped there. [Linux](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49805963720/job/153450021938) passed the application, engine and SQLite packages.

At 7aa6ed65 the Linux engine passed 131 tests and 413 subtests normally and on each of one and four CPUs under race detection. Statement coverage was 91.1%. The application selection passed 18 tests and nine subtests per CPU setting. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49809884801) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49809884827) passed. [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49809884801/job/153463958848) passed 133 untagged engine tests and 413 subtests with no skips. The Windows Go shards passed 1,749 application tests including all 17 Pause tests. Nine others skipped. [Linux](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49809884801/job/153463814767) passed the engine, application and SQLite packages.

At 5fd10911, the focused engine selection from 62db7d47 included 18 tests and 48 subtests. All four repetitions passed with `-race -count=2 -cpu=1,4 -shuffle=161286`. The updated SQLite suite passed with `-count=1 -cpu=1 -shuffle=161270` and `-race -count=1 -cpu=1,4 -shuffle=161271`. No skips. Linux and Windows amd64 vet, application dependency checks, formatting, layout and baseline verification passed.

Before integration, qualify independent writer storage and its update order through outages. Establish a provider's frozen seed and durable capture trace for overlapping, mapped and cached writes and flushes. Demonstrate backpressure or durable loss detection at the actual workload rate. A stalled synchronous producer can still delay Pause. Keep the engine inactive, the existing methods and Pause unchanged and the PR in draft.

Follow [issue #909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7771701919) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for head-specific results. No guest qualification, driver or tagged volume tests in Cloud. No merge, promotion or release. Windows ships first.

## Portable application recovery and integration readiness

**Keep the engine inactive.** Ordinary Go tests use temporary files. The SQLite cases replay changes to stopped file contents with fixed-size, zero-padded seeds. The application checks run against disposable copies. No capture provider, live filesystem metadata, production service or Windows volume is exercised.

### Application checks

[9786b531](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9786b531bbf60ace99c2cf9d7523dcc6aeb3d3e4) adds [two standalone tests](../tests/continuousrepl). Run `go test -count=1 -v ./tests/continuousrepl` and `go test -race -count=1 -cpu=1,4 ./tests/continuousrepl`. They use Python 3 with standard `sqlite3` and skip if the interpreter is missing. Check for all three test passes after the journal-loss follow-up. The engine has no Python dependency.

- **Catalog.** A reader stayed at transaction 8. Two writers on separate copies differed only in transaction 14 and each exited during 25. All eight combinations of the two write-ahead logs, event streams and seals passed SQLite integrity through 24. Comparing events and seals refused the six mixed sets. The original writer's independently retained record also ruled out the coherent alternate history. SQLite recovered the expected transaction at each of 16 commit boundaries and the preceding transaction when one byte short. Ten uncommitted frames did not advance the result. A copy continued to 32 and rejected a duplicate.
- **Attached ledgers.** A writer stopped during transfer 5 with changes on both databases and two hot rollback journals. The sender lost the last reply for each journal. Reopening all four pairs at Pause generations 1, 3 and 5 blocked inspection until both replies were confirmed. Each retry repeated the same proof for two records and 4,624 payload bytes without growing the target. Opening the databases in either order recovered the byte digests from commit 4. Private copies then committed 5 exactly once and verified both ledgers after reopening.
- The tests passed with race detection on Linux amd64 using SQLite 3.53.1 and 3.46.1. A separate Cloud run wrote with each version and recovered with the other in both directions.

[eaaa2848](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/eaaa28489470332499ea70ee8e624e2ffd5391f4) adds [a third test](../tests/continuousrepl/ledgers_test.go) for loss **before** capture. Each journal is intact, missing or has a damaged signature. All nine pairs have zero outstanding records. The original writer record rejects the eight incomplete combinations before inspection. When the test derives new records from the available files, SQLite integrity succeeds for all nine but only the intact pair recovers both expected database digests. Require all nine subtests of `TestPacedSQLiteIncompleteRollback` to pass.

A wider Cloud check outside Git tested ten variants of each replayed journal. It included omission, partial writes, changed bytes and exchanged journals. SQLite 3.53.1 and 3.46.1 each reported clean integrity in all 100 combinations in both opening orders. Only nine recovered the exact committed contents. In a separate comparison the trusted writer record blocked all 255 mismatched combinations of four source and target journal handles at unchanged cursors.

A private Linux race run sent all three fixtures through the paired loopback handler at 192 KiB/s per drain. The 82 group requests included two connection drops after journal apply. After reopen, the exact retries returned the same receipts without growing either history. The catalog, both ledger opening orders and the nine journal combinations passed their respective checks. This combined test used generated SQLite files and a temporary loopback server.

### Long target histories

[0d502260](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0d5022606b4cdcfbf29a3c9f9272ddeaf2dc2e7d) buffers [full target verification](../internal/continuousrepl/journal.go) for histories longer than the 64-entry recent index when frames average under 32 KiB. The 32 KiB buffer ends at the committed byte count. The scan still verifies the seed, every frame and the final chain, and rebuilds the index. No disk format, receipt, source ring, visitor, partial lookup or Pause change.

The [interrupted append regression](../internal/continuousrepl/restore_read_test.go) read the same 70,515 bytes in five calls instead of 262, excluded the pending frame and rejected 12 injected corruptions and short reads. A separate warm-file trial with 32,896 five-byte payloads reduced reads from 65,793 to 43. Across three runs of 11 timed opens the median of the run medians was 40.43 ms before buffering and 13.24 ms with the 32 KiB candidate. The final code measured 13.40 ms. Full verification still grows with history. These are Linux fixture measurements. Large records and physical storage need separate measurements.

### Recovery under pressure

Cloud race trials outside Git used ordinary temporary files and the test-only loopback transport.

- Three concurrent streams at 192 KiB/s, 4 KiB/s and 128 B/s completed 192 rounds. All 576 delayed receipts matched on replay. Six fully applied sets were blocked until the source confirmed the receipts. Backlog sampling returned 18,228 complete sets and 877 busy results. It never returned a partial set.
- The paired loopback test confirmed 3,120 records across 48 disconnects after apply, 48 replies held through Pause and Resume, and 144 reopens. The largest of 192 JSON requests used 193,820 of 196,608 bytes. Attempts cost 8,645,760 payload bytes, including retries. Confirmed payload was 4,377,312 bytes.
- A separate 512-interruption test with full-width groups reached 32,896 records and 513 reopens. It charged 328,320 payload bytes and confirmed 164,480. Pause generation reached 1,024.

Three more four-file histories ended with identical stream identities, cursors, Pause generations and file contents. Only an earlier transaction differed. Of 19,683 source, target and writer combinations, the three exact matches passed. All 19,680 mismatches stopped before inspection. As a control, choosing verification records from the selected copies themselves admitted all 81 combinations, including 78 mixed histories.

Additional Go 1.20.14 race measurements in Cloud, outside Git, gave the following results.

- After the read change the 512-interruption test repeated the same totals and Pause generation. Mean time to close and reopen both ends over 513 samples fell from 94.56 to 53.58 ms. Twelve different frame distributions up to 4 MiB used 784 reads instead of 3,022. Both versions rejected all 252 injected faults and stopped exactly at 36 requested prefixes.
- The 192-round concurrent rerun repeated the same 576 proofs, with 18,277 complete backlog observations and 1,006 busy results. Elapsed time was 544 seconds versus 523 previously. The reopen measurement gives no general throughput guarantee. The 48-round authenticated loopback rerun matched the prior payload and request totals.
- With 12 identifiers including JSON escapes and Unicode, every width from 1 through 64 filled the delivery ring. The in-memory test handler accepted 864 requests including 96 exact retries. The largest used 193,885 bytes. All 24,960 records reached the expected images. Oversized input stopped before 768 reads. At the last representable cursor, all 24 single and batch attempts to advance again were refused before reading.

### Continuing writes during catch-up

The private Linux race fixture held a reply for two seconds across Pause and reopened both ends with eight records awaiting confirmation and 64 more captured. Each record carried 4,096 data bytes and a four-byte offset. Seven runs per row used a logical limit of 64 KiB/s. The two active writers each offered 64 additional records in batches of four and waited when the ring filled. Every run confirmed the full history and reopened with the exact expected image.

| Offered records/s | Left after confirming the first 72 | Intake retries after Resume | Median time from Resume to empty |
| ---: | ---: | ---: | ---: |
| 0 | 0 | 0 | 4.65 s |
| 8 | 36 | 0–1 | 8.77 s |
| 32 | 64 | 132–140 | 8.74 s |

These rates describe the requested pace. Waiting for space reduces the actual intake rate. Both active workloads ended after a fixed count. The fastest producer left the entire additional workload queued at the first pass. The greatest observed age of an outstanding record at send was 6.73 seconds, including the outage. These figures cannot establish an application recovery point.

With the writer stopped, 295,200 payload bytes required 328,000 attempted bytes. After seeding and excluding open and final inspection, the journal interfaces reported 2,906,456 source bytes read, 726,784 written and 47 sync calls. The target read 412,800 bytes, wrote 379,712 and made 29 sync calls. These counts include verification reads and checkpoint traffic. No physical storage was measured.

### Integration decision

| Area | Evidence and remaining work |
| --- | --- |
| Ordered recovery | In a two-volume rollback test the two matching sets passed and 30 mismatches failed. A complete old set still passed with its old verification record. Keep the latest ordered writer record in an independent failure domain. Require source, target and application agreement at the same frozen boundary. |
| Admission and Pause | A blocked producer held source Pause for 2.00 seconds on a two-second read. A separate one-second pacing wait allowed Pause in 2.5 ms but returned only when the timer expired. Cancelling the context with Pause ended that drain in 5.4 ms without a send. Require bounded cooperative input or a durable loss signal and full reconciliation. A delivery owner needs cancellation and a fresh exchange after Resume. |
| Transport and retention | The JSON budget is conservative and specific to the test schema. Define authenticated production framing and refusal before reading input. Preserve whole pending groups, reserve both rings and target history, and verify a replacement epoch under supervision before retiring any old copy. |
| Provider and qualification | An independent write trace must establish the seed boundary and ordering for mapped, cached and overlapping writes and flushes. Agree on workload-specific backlog, Pause and recovery targets. The [lab targets](CONTINUOUS_REPLICATION_VOLUME_LAB.md#application-recovery-and-backlog-targets) apply to the stated guest trials only. Cloud tests establish no guest or physical power-loss qualification. |

### Validation and next checks

At 0d502260, Linux amd64 Go 1.20.14 passed all 123 tests and 386 subtests in `./internal/continuousrepl` both with `-count=1 -cpu=1 -shuffle=90966` and with `-race -count=1 -cpu=4 -shuffle=91166` and a coverage profile (90.9% of statements). The separate application race selection `-cpu=4 -shuffle=61176 -run '^(TestContinuousReplication.*|Test.*Pause.*)$' ./src/app` passed 18 tests and nine subtests. No build tags or skips. Formatting, Linux and Windows amd64 vet of all three packages, repository layout and baseline checks passed.

At eaaa2848, `go test -count=1 -cpu=1 -shuffle=613 ./tests/continuousrepl` passed three tests and nine subtests. The race runs used `-count=1 -cpu=1,4 -shuffle=716`. Each of the four writer and reader combinations on SQLite 3.53.1 and 3.46.1 passed six invocations and 18 subtests without skips. The cross-version runs used private Go test overlays. Linux and Windows amd64 vet, formatting, layout and baseline checks passed again.

All 25 [CI jobs on 397eb508](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49575532401) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49575532268) passed. [Windows source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49575532401/job/152652561063) passed 124 untagged engine tests and 386 subtests without skips. The four Go shards passed 1,749 top-level application tests including 17 Pause tests. Nine others skipped.

All 25 [CI jobs on aaa4e259](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49581970142) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49581970036) passed. [Windows source on aaa4e259](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49581970142/job/152675714278) passed all 125 ordinary engine tests and 386 subtests. The four Go shards passed 1,749 application tests, including 17 Pause tests. Nine others skipped. The [Linux job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49581970142/job/152675561677) passed the engine, application and separate SQLite package.

Follow [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7739775337) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for head-specific CI. Before integrating a provider, define acceptable producer delay, backlog age and time to confirmed recovery for each workload. Preserve the pre-crash application evidence independently of the captured files. No driver or tagged volume tests in Cloud. No merge, promotion or release. Windows ships first.

## Transport admission and repeated outages

[89b94a0a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/89b94a0a48a83d1330408d791e277abd17bee16f) applies the [test-only JSON bound](../src/app/continuousrepl_admission_test.go) when sizing a delivery ring. The [handler](../src/app/continuousrepl_test.go) retains its 192 KiB limit. Use the encoded identity and seed for the stream, the widest sequence and digest fields, and separate base64 padding per record. For each group width from 1 to 64, subtract the metadata and take the number of complete four-character blocks that fit. For `n` records and `b` such blocks, allow at most `3*b + 2 - 2*n` payload bytes plus 36 stored header bytes per record. Use the smallest resulting capacity. Check the format and limits again for any other transport.

- At the widest possible metadata, all 64 widths fit a 45,354-byte ring. At width 64 one more stored byte can exceed the limit. The measured seed and escaped names in the admission test allowed 46,134 stored bytes and an individual payload of 46,098. The input ring had twice that storage. Oversized records and batches stopped before any read, even behind a lost receipt. Both rings filled during Pause. After reopen the first request and receipt matched exactly. Resume confirmed 66 records and 136,026 payload bytes. Never split a group already awaiting a receipt.
- The [rolling outage test](../internal/continuousrepl/pacing_outage_test.go) kept a backlog through eight interruptions on the same wrapping rings. Each group contained seven records. It alternated failure before apply, a lost reply, cancellation and a reply after Pause and Resume. It refused eight extra reads at capacity and reopened both ends after every outage. The target stored 70 records exactly once. Attempts cost 630 payload bytes, including retries, with 350 confirmed. The final Pause generation was 16.
- Linux amd64 Go 1.20.14 ran the three transport tests and the rolling outage test normally. The same tests passed with `-race -cpu=1,4`. The race selection with the new outage test and the existing interruption and concurrent intake cases passed six invocations and 20 subtests. `go test -race -count=1 -shuffle=40909 -run '^TestContinuousReplication' ./src/app` passed 10 tests and four subtests. No build tags or skips. Linux and Windows amd64 vet of both packages, formatting, layout and baseline checks passed.

Follow [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7739775337) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for head-specific CI and the [application checks](#application-checks). The test handler and synthetic files provide no production or guest qualification. See the [Windows continuation](#checkpoint-61-resumption). Preserve the rejected run, timeout and all shutdown evidence.

## Portable grouped delivery

[5121997](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/51219978417e5d56447023c54f7ab6d72c6c01d9) adds `BufferedSource.DrainGroupsPaced` to the isolated [pacing code](../internal/continuousrepl/pacing.go). Use one delivery owner and one protocol per epoch. A rate is positive logical payload bytes per second for one drain. It includes the synthetic offsets and excludes journal headers, framing and network overhead. Concurrent streams have separate budgets. There is no initial burst or accumulated credit.

Each group waits for its entire charge before the send. The wait and sender run outside the journal lock. Use a cancellable context for long waits. Pause changes the generation and invalidates outstanding confirmation, but does not itself wake the timer. Each fresh attempt pays again. Only a durable source receipt counts toward confirmed bytes. If storage fails, discard incomplete statistics and reopen to establish the actual backlog.

### Portable checks on Linux

Go 1.20.14 on amd64 ran without build tags. The results directory was private and outside Git.

- `go test -count=1 -shuffle=6117 -cpu=1 ./internal/continuousrepl` and `go test -count=1 -race -cpu=2 -shuffle=911 -coverprofile="$results/final.cover" ./internal/continuousrepl` each passed 120 tests and 386 subtests without skips. Race-instrumented statement coverage was 90.8%. Linux and Windows amd64 vet of the package, formatting, layout and baseline verification passed.
- The focused race run with one and four CPUs passed eight invocations and 38 subtests. The separate application race run passed 12 tests and nine subtests across paired loopback, sender restart, group protocol, switch and Pause regressions. The application and the existing delivery protocols are unchanged.
- [Pacing tests](../internal/continuousrepl/pacing_test.go) held both 64-record rings full during a wait and during a delayed reply. After Pause, Resume and reopen, each case confirmed 128 records and 640 payload bytes at 3,200 bytes per second. The measured waits were 201.47 and 201.13 ms in the ordinary run. These are synthetic timer observations. A prefix receipt freed nothing. A failed checkpoint write left the group queued, a failed sync left a complete page that reopen verified and flushed, and a torn page required reconciliation.
- The [four-member fixture](../internal/continuousrepl/pacing_recovery_test.go) rejected all six partial combinations of a debit, credit and audit update with matching individual witnesses and zero backlog. The fourth member retained the opening balance. In each of three late-reply cases the target alone passed inspection, but the missing confirmation blocked joint inspection. Completing the omitted writes or retrying the exact group and freezing again passed after reopen. The old Pause generation was refused.

### Separate SQLite rehearsal

A temporary Cloud harness outside Git used SQLite 3.53.1 with two attached synthetic databases, 64 accounts per file, full synchronization, DELETE rollback journals and a three-page cache. A child exited during transfer 5 after both files had spilled dirty pages. The harness compared the stopped files with fixed-size seeds and supplied changed 4 KiB chunks as synthetic records. Each journal started from a zero-filled image of its observed length. This models file contents after writer exit, without live capture or filesystem metadata.

The two databases and two hot journals accounted for 152 records, 22 confirmed groups and 616,048 payload bytes. Each member lost its first seven-record reply after apply, reopened both endpoints and charged 28,700 bytes again at 4 MiB/s. The receipt check rejected missing and exchanged journal members. All four reconstructed files matched the stopped originals. In each opening order SQLite recovered byte-identical copies of commit 4. Private copies passed integrity, balance and event checks, continued to 5, rejected a duplicate and passed after reopening.

### Receipts delivered to the wrong volume

[2d36155](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2d36155575cddb56ef9f464f17a0fbb1f7c938b6) adds [a concurrent test](../internal/continuousrepl/pacing_recovery_test.go) with identical seeds, cursors, writes and final images on two volumes. Each sender received the other volume's valid receipt. Both reported `ErrPayload`, charged 10 bytes and confirmed none. Both delivery rings retained two records across reopen. Even with full receiver histories, retrying each request returned its original receipt and freed only the corresponding queue.

On Linux amd64 with Go 1.20.14, `go test -count=1 -shuffle=90961 -cpu=2 ./internal/continuousrepl` and `go test -count=1 -race -cpu=4 -shuffle=91117 -coverprofile="$results/receipt.cover" ./internal/continuousrepl` each passed 121 tests and 386 subtests without skips. Statement coverage under race detection remained 90.8%. The focused race check passed on one, two and four CPUs. Linux and Windows amd64 vet of the package, formatting, layout and baseline verification passed.

### Interrupted catalogs and uneven streams

These were separate Linux fixtures outside Git. They used synthetic files and the same isolated package.

- With a reader held at transaction 8, the SQLite 3.53.1 writer committed through 24 and exited during 25. Replay retained ten uncommitted WAL frames. A private copy recovered through 24 and continued to 33. All 16 complete commit boundaries and 16 cuts one byte short recovered the expected prefixes. The first harness run incorrectly expected seven records for a one-record digest. Only the corrected run supplies this result.
- Two other catalogs shared an initial database and differed at transaction 14. All eight combinations of WAL, event log and digest replayed byte-for-byte and passed SQLite integrity through 24. Comparing the rows, events and digest rejected six mixed sets. An independently retained digest rejected the other coherent history. The intended private copy continued to 25 and refused a duplicate. The fixture performed these application checks after replay. A zero backlog alone cannot identify the intended history.
- After 24 sender exits before or after apply, all 128 additional writes survived. In a separate 48-round race test, three concurrent streams replayed 144 delayed receipts with identical proofs. Six complete target sets remained blocked by missing source confirmations. Backlog sampling returned 7,046 complete sets and 170 busy errors, with no partial sets.
- The paired test route limits JSON to 192 KiB. It twice refused a 384,244-byte request for 64 records of 4,100 payload bytes each. All 64 stayed queued. Five bounded queues each delivered 65 records. At that same payload size a 16-record queue peaked at 100,783 encoded bytes. Budget for encoding before the first attempt. Never shrink an unconfirmed group.
- In six synthetic histories only part of the next group fit. Each retained the entire group and capture tail. A supervised replacement from the stopped writer recovered on a new epoch and rejected the old request. A check for space for one record cannot establish room for an entire group.
- In six more trials a synthetic sender exhausted one history while the other volume's last reply crossed Pause and Resume. The supervisor stopped the writer and staged both replacements. A child process exited after selecting one member. Both backlog sampling and frozen group construction refused mixed epochs in either selection order for groups of 2, 7 or 64 records. After both selections, the new pairs refused 12 stale groups and 12 old receipts. Fresh retries and application inspection after reopen confirmed balanced ledgers.

#### Sizing the test-only JSON requests

Two groups of 64 records with 950-byte payloads differed only in their stream identifiers and the resulting digests. Plain 128-byte job and volume names produced 132,759 encoded bytes. With 128 ampersands in each name, JSON escaping raised the request to 216,005 bytes. The test handler refused it twice and all records stayed queued.

For this test schema, the conservative upper bound for `n` records and `p` total payload bytes is `2206 + 2138*n + 4*floor((p+2*n)/3)`. The first terms allow for the widest metadata and JSON escapes. The last term bounds separately padded base64 strings. With at most 64 records and 36 stored header bytes per record, a 45,354-byte delivery ring bounds the request at 196,606 bytes. It delivered the escaped case in two groups and a mixed-size case in three. This is a sufficient bound for this fixture. Each record must still fit in the ring. Existing groups keep their original retry boundaries.

### Scope and next checks

[CI on b27970c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49559566729) passed all 25 jobs after a [single Chromium retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49559566729/job/152610089074). The [first attempt](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49559566729/job/152595372846) could not find the Tasks pane for `#vmMoveCopy`. The same scenario then passed on the unchanged commit. The [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49559566790) passed. The [Windows source job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49559566729/job/152595372520) passed 122 ordinary engine tests and 386 subtests without skips. Those counts precede the receipt routing test.

The prior pause commit [9a4368b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9a4368b5fabdcbafbb31c1a9487f22cb1b56413b) passed all 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49555282183) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49555282164). Its [Windows source job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49555282183/job/152580209723) passed 114 ordinary engine tests and 364 subtests without skips. See [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for checks on the grouped change.

Before considering a transport, define how to refuse an individual record that cannot fit its encoded request limit. Preserve existing queue and receipt semantics. These results confer no Windows guest qualification. No driver, VM, tagged volume tests or raw storage in Cloud. Keep the engine disconnected, preserve existing methods and Pause, and keep #911 in draft. No merge, release or promotion. Windows publication and verification precede related guide or demo changes.

## Volume capture lab

### Checkpoint 61. Server 2016 application recovery with an isolated SQLite writer

After [42e7955](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/42e7955f29b7e127537fcbc0b435109b3d0fcd2e), Server 2016 used only the [pinned private SQLite library](CONTINUOUS_REPLICATION_VOLUME_LAB.md#server-2016-fixture) for the lab writer. Both its runtime and its files reported 3055000.

The disposable Server 2016 (14393.693) source passed 96 RAW and control cases, three paired RAW captures and nine NTFS checks under Verifier. Only the two scratch volumes had active lab filters. The sender rejected ten overloaded captures and recovered 360 records across 18 full-queue cycles with 54 journal reopens. The driver was removed before private delivery.

The four histories had 2,552 driver entries, 714 trimmed pages reread under lock and eight final markers. The highest sampled backlog on a member was 27 records. The eight holds took 14.821–17.216 seconds with 9 stable writers. Both interrupted transactions rolled back to commit 16. Both member orders advanced to 24. Each catalog excluded 9 unfinished frames.

The boot audit initially expected the later Windows Verifier flags. The [Server 2016 fixture](CONTINUOUS_REPLICATION_VOLUME_LAB.md#server-2016-fixture) and an independent earlier run on 14393.693 both recorded 0x000209bb. The audit now requires that exact value on this build. It rechecked the original binding and the signed, RAW, NTFS and application records, including both active stacks and the single test driver. No Verifier setting changed to satisfy the audit.

The first Server 2016 trial remains rejected. On its third export, the Server 2025 guest logged two [System disk 51 warnings](https://learn.microsoft.com/en-us/troubleshoot/windows-server/backup-and-storage/event-id-51-information) outside the earlier-point trace window. The warnings appeared 4.0761 ms after VHDMP logged removal of the read-only ledger disk. Both were reads. The earlier handoff counted the warnings and missed a third failed read in ClassPnP.

A separate review of all 607 retained events found three failed read completions of 512 bytes each with status `0xc000000e`. The first and last sectors of the 224 MiB partition were 49,152 and 507,903. An ordinary read and a paging read addressed the first sector. A second paging read addressed the last. Each completion had a corresponding failed [READ(16)](https://www.t10.org/lists/op-num.htm) command. The [event timings](CONTINUOUS_REPLICATION_VOLUME_LAB.md#rejected-receiver-reads) do not identify the initiating program. The detached files still matched their saved hashes. Neither guest had the lab driver installed during export.

The repeat uses fresh disks, new identifiers and a bounded check for stable read counts and empty queues before each pair is detached. Both the earlier-point and export sessions now collect receiver storage traces. All original deadlines and the guest health gate remain in force.

All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49519347002) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49519347301) passed on 42e7955. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49519347002/job/152454489233) ran all 114 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,747 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI.

One read-only inspection on the repeat reached the 12-second idle limit. The cause remains unknown. Its log and the two diagnostic passes are separate from qualification. The revised check discovers the disk counters before inspection, then requires three or more fresh samples spanning at least one second with stable, nonzero reads, empty queues and no writes on either member. The first three histories passed nine paired observations. A quiet interval cannot prevent later I/O.

All four histories reached the receiver. Each guest verified 192 continued SQLite images. The original files and both rollback orders matched exactly. Only the independently checked SQLite writer version differed after new receiver writes. In the fourth history the receiver withheld the incomplete pair and passed the publication checks, including competing publishers and interrupted writes.

#### Checkpoint 61 resumption

The [December 15 pause](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9a4368b5fabdcbafbb31c1a9487f22cb1b56413b) preserved the fourth history after publication at stage 16. On December 17 the owner resumed testing after [1077030e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1077030edc55bc55d0c1778a2093292358b2104b). Both shutdown receipts, guest identities, private switch, firmware, disk bindings and the publication log matched. The final receipt had not yet been created. The same trial continued at stage 17 without regenerating a seed or replaying an acknowledged transfer. Secure Boot stayed on. Neither guest had the lab driver during these tests.

**Forward and return transfers.** All 12 disk-idle checks passed across the four initial read-only inspections. Each required stable nonzero reads, no writes and empty queues. No receiver storage warnings were reported in this phase. The original rejection, the later 12-second timeout and the two diagnostic passes remain outside these measurements.

The Server 2025 receiver confirmed 418 seed records and 3,274 changes in 3,712 attempts. The senders retried all 20 requests whose replies were deliberately discarded. The eight streams caught up in 5.782–17.223 seconds after the two- or five-second hold. All four initial receipts and inspections passed. Across the four histories the receiver accepted 68 matching positions and refused 1,088 mixed pairs, 68 reversed pairs and four altered histories. All four reconstructions matched.

Each history passed five offline steps with the peer off, including independent cold restarts. Original databases stayed at commit 24. Private receiver copies reached 32 and private source copies reached 33. The longest gap between supervised confirmations was 331.168 seconds, including guest changes and an interruption of the supervising session. No automatic failover time was measured. The private reverse transfers confirmed 64 files in 68 attempts and rejected 128 substitutions and four incomplete pairs.

**Independent cold checks.** The original startup limits stayed in place. Each guest reopened all four ledger returns with its peer off. The receiver rechecked the closed receipts. The source verified 64 returned files and 32 joined transaction histories. Cold inspections in both mount orders took 45.94–58.52 seconds. With five inputs withheld, the four earlier recoveries reached commit 8 and refused 24. The four exports then verified 24. All 44 paired idle checks passed across initial, cold, earlier and export work. The [trace review](CONTINUOUS_REPLICATION_VOLUME_LAB.md#server-2016-repeat-with-traced-receiver-exports) distinguishes unsuccessful device commands from successful data reads, writes and OS flushes. No new System disk warnings appeared. The first rejection and the separate timeout remain unexplained.

**Application checks.** Four private transfers returned 241,766 bytes in 24 records and 28 attempts. Whole reports exceeded the 32 KiB request budget. All four oversized requests left the target unchanged. Eight event replays survived 64 controlled worker exits. Four local relocations succeeded. Server 2016 sent 56 native ESE files with one deliberately lost reply per archive. Server 2025 imported all four sets on each of two cold boots with the writer paths absent. Every import verified the clean checkpoint at 8, recovered 24 and continued a private copy to 32. Event 25 was uncommitted at interruption. The [cross-version measurements](CONTINUOUS_REPLICATION_VOLUME_LAB.md#cross-version-application-results) separate boot, recovery and transfer timing.

**Backlog and Pause.** Both guests passed the original 114 tests and 364 subtests in isolation. In 24 interrupted replacements the observer refused 48 mixed inputs and checked 96 complete groups. The longest busy probe took 0.0728 ms. The longest Pause wait after releasing the read was 38.296 ms. A producer that never returns can still delay Pause indefinitely. The separate pacing checks confirmed 1,536 records in 12 full trials.

**Restoration on December 18.** During the pause between return transfers and cold checks, Windows had too little remaining memory commitment for the next boot. The original startup checks stayed in place. Both guests later shut down normally. Each regained its original boot order and two original disk attachments. Secure Boot was on, assigned memory was zero and all four disk hashes matched the pretrial records. The trial files remain separate. The [later storage observations](CONTINUOUS_REPLICATION_VOLUME_LAB.md#later-boot-for-windows-tests) include unexplained counter increases.

The original checkpoint uses its saved binaries. Separate, untagged Windows builds from [1077030e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1077030edc55bc55d0c1778a2093292358b2104b) and [30a95937](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/30a959370c638c2c17754f87daf05fb8038238ec) each matched a second build byte for byte. The expected lists come from hosted Windows runs of [1,081](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50055658213/job/154326929264) and [1,207](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/50077707007/job/154389871287) tests and subtests. Both builds passed on each isolated guest, one VM at a time, with no name differences or skips. The four runs gave 4,576 passing entries with overlapping coverage. The [Windows engine checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#windows-engine-checks-on-private-files) include the 10 GiB full and 5 GiB incremental transfers and both signed history limits. The [sustained tests](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sustained-delivery-on-windows) completed 859 rounds with 1,023,936 measured records and 33.37 GiB confirmed across four hour-long runs. Every cumulative digest matched an independent replay. The [order comparison](CONTINUOUS_REPLICATION_VOLUME_LAB.md#checking-the-pacing-order) used a separate private test build on Server 2025.

**[SQLite recovery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sqlite-recovery-inside-each-windows-guest).** Each guest separately passed all 13 application tests and 71 subtests. The two hour-long planned tests completed 747 away-and-back cycles. The two hour-long registered tests checked 1,568 writer changes, 5,880 lost replies and 784 older-role refusals. Independent reconstruction matched all 4,312 checked positions and their continuations. Both simulated sites ran within the same guest in these tests. No live failover or physical power-loss timing was measured.

Keep Cloud tests confined to synthetic fixtures. Existing methods and Pause stay unchanged. Keep the engine inactive, #911 in draft and the driver inside disposable VMs. Follow the Windows-first release rule.

### Checkpoint 60. Server 2019 application recovery and backlog checks

After [b599ed5](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b599ed5b81dbd93554dbfde59a90224e88ed8f15), the Windows SQLite writer on Server 2019 reported version 3023002.

The disposable Server 2019 (17763.3650) source passed 96 RAW and control cases, three paired RAW captures and nine NTFS checks under Verifier. Only the two scratch volumes had active lab filters. The sender rejected ten overloaded captures and recovered 360 records across 18 full-queue cycles with 54 journal reopens. The driver was removed before private delivery.

The four histories had 2,487 driver entries, 698 trimmed pages reread under lock and eight final markers. The highest sampled backlog on a member was 34 records. The eight holds took 16.310–18.916 seconds with 9 stable writers. Both interrupted transactions rolled back to commit 16. Both member orders advanced to 24. Each catalog excluded 9 unfinished frames.

The clean guests passed all three paired RAW transfers. The Server 2025 receiver confirmed all 3,571 seed and application records in 3,591 attempts. The eight change streams caught up in 9.277–20.530 seconds after the holds. Both restart orders refused partial histories. Each guest checked 192 continued SQLite images. New receiver writes differed only in the independently validated SQLite writer value. The original files and both rollback orders matched exactly.

Five offline sessions advanced private copies from 24 to 32 and 33. The guests verified 64 returned ledger files and rejected 128 substitutions. The original transaction histories stayed unchanged.

With five transfer inputs unavailable the receiver recovered 8 and refused 24. All four full histories recovered at 24. Four catalogs, event logs and reports returned in 24 records with four lost replies. All eight independent reopens and four oversized request controls passed. The 12 application files totaled 241,758 bytes. The largest encoded request was 22,741 bytes.

A separate Windows race check repeated eight untagged user-mode backlog, admission and concurrent observation tests 12 times with shuffle seed 90960. All 96 invocations and 108 subtests passed without skips. The check excluded both the application and the volume lab.

The first native transfer setup used the report directory in a VM identity lookup. The guard stopped it before a guest worker ran. The empty report directory was retained. Separate variables, new stream identities and a new source boot were used for the measured trial. No VM identity checks changed.

During recovery from Server 2019, four [receiver traces](CONTINUOUS_REPLICATION_VOLUME_LAB.md#storage-observations) showed 45 OS disk counter increments, 45 unsuccessful copy offload commands and 80 unsuccessful cache syncs on the read-only attachments. No recorded data read, write or OS disk cache sync failed. The traces covered 145,730 data operations and 6,484 OS disk cache syncs. The separate 32 MiB write, flush and readback control recorded 0 OS counter increments.

Each of the eight independent Windows ESE replays verified 32 returned events. The 64 deliberate worker exits left no extra rows. Replay took 2.334–3.283 seconds. Both clean guests passed 114 ordinary engine tests and 364 subtests each. The observers refused 48 mixed samples and gave an explicit busy result in 24 blocked reads. The longest observed wait for Pause after release was 8.118 ms. An input that never returns can still delay Pause indefinitely.

The driver-free Server 2025 receiver also [recovered all four ESE databases with the original paths unavailable](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovering-an-ese-database-without-the-writer-paths). The test renamed only its private input folder and checked the original files again before removing its temporary directory. The checks refused 184 altered file sets and eight mixed checkpoints. The seed at 8 and the interrupted database at 24 reopened correctly. Private copies advanced to 32. Each pair of recoveries and associated checks took 0.5480–0.6243 seconds. This was a single-volume rehearsal.

The Server 2019 guest also [sent the original ESE database and log files](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovering-older-windows-ese-files-on-server-2025) for four histories. Server 2025 recovered all four twice with the writer offline. Each clean copy held eight events. Each interrupted copy kept 24, discarded unfinished event 25 and continued to 32. The four private transfers delivered 163,093 compressed bytes in 12 records and 16 attempts. Recovery and verification took 0.9667–1.0797 seconds on the first boot and 0.8952–1.0775 seconds on the next. These were private application files on one disk in each guest.

The four original disk hashes and both VM configurations matched after restoration.

See the [application measurements](CONTINUOUS_REPLICATION_VOLUME_LAB.md#cross-version-application-results) and [backlog observations](CONTINUOUS_REPLICATION_VOLUME_LAB.md#backlog-observations-on-clean-guests).

All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49498360914) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49498360990) passed on b599ed5. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49498360914/job/152382246123) ran all 114 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,747 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI.

Repeat this qualification with the separate Server 2016 writer. Existing methods and Pause stay unchanged. Keep the engine inactive, #911 in draft and the driver inside disposable VMs. Follow the Windows-first release rule.

### Checkpoint 59. Observing backlogs across busy and recovering volumes

After [63cf7d4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/63cf7d47fbcf569940787123c541db42ae795b6a), the experimental engine can [observe several source queues](CONTINUOUS_REPLICATION_VOLUME_LAB.md#observing-several-backlogs-during-a-blocked-read) without waiting for a blocked producer. TryBacklogs rechecks the same journal handles in reverse order. A busy or changing journal returns ErrBacklogBusy and no partial sample. The observer preserves the individual Pause states. It does not change admission, acknowledgments or Pause and cannot authorize a recovery point.

The [two clean guests](CONTINUOUS_REPLICATION_VOLUME_LAB.md#backlog-observations-on-clean-guests) refused all 48 mixed requests across 24 interrupted replacements. They verified 96 complete observations, including a pending page, a pending digest and empty groups on separate reopens. All 24 probes during a held callback reported busy. The longest took 0.0367 ms, including the observing goroutine. The longest wait for Pause after releasing the read was 8.059 ms. A blocked input can still delay Pause indefinitely.

On Server 2022, all 12 initial observations correctly returned busy, but the elapsed times were zero. The timing audit rejected that series. The timed rerun records the difference between two [Windows performance counter](https://learn.microsoft.com/en-us/windows/win32/sysinfo/acquiring-high-resolution-time-stamps) readings and the guest frequency. It uses the same five-second deadline. Only the tagged timing code changed.

The Windows race run and both ordinary guest runs passed 114 tests and 364 subtests each, with no skips. Five focused race runs passed 30 tests and 35 subtests. The Windows Server 2022 and 2025 lab runs used the same engine sources as this commit. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49495100120) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49495100139) passed on 63cf7d4. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49495100120/job/152371105730) ran all 111 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,747 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI.

Next, qualify the additional applications and backlog checks on Server 2019 and 2016. Keep the driver inside disposable VMs, the experimental engine inactive and #911 in draft. Existing replication methods and Pause stay unchanged.

### Checkpoint 58. Cross-version catalog and Windows event index recovery

After [dcc038c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/dcc038c4cf2793cf8835a9a7491c9c6f9697e686), the lab now checks a closed [catalog continued on another Windows build](CONTINUOUS_REPLICATION_VOLUME_LAB.md#comparing-a-catalog-continued-on-another-windows-version) using each guest's independently verified SQLite writer. It changes only the in-memory expected last-writer value on the originating guest. The captured and returned files retain full byte comparisons. A new [Windows ESE consumer](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovering-a-windows-event-index) reads the actual returned events and the original export separately. It exercises unfinished inserts, missing confirmations and a full input ring. This additional database is built downstream of capture.

A fresh Server 2022 Standard Evaluation source on build 20348.587 passed 96 RAW and control cases, three paired RAW captures and nine NTFS cases. Both rings recovered from full capacity in 18 cycles covering 360 records and 54 journal reopens. All ten overloaded captures were refused. Only the two scratch volumes were bound.

The four application histories included two writer exits. Both rollback orders reproduced 16 and advanced to 24. Replay matched the locked partitions and both shadow boundaries. The 3,400 records included 2,753 driver entries, 639 pages reread after trim and eight final markers. The highest observed backlog on a member was 40 records. The eight holds took 17.017–18.520 seconds with nine stable writers at each check. All four catalog recoveries excluded nine unfinished frames each.

During receiver setup the Hyper-V inventory changed. A fresh check confirmed that only the two lab adapters used the private switch before preparing the new disks. The first local results check asked for a cold mount before the restart. The initial check now requires the first mount. The final check still requires both and refused a missing cold result in a negative control.

The same-version diagnostic was also run on the first interrupted history on the mixed-version pair. It failed when the receiver repeated the remaining writes. Both files differed at offsets 98 and 99. The independently measured SQLite writers were 3029000 and 3051001. Both rollback orders matched commit 16 exactly before the writes. The separate cross-version check verified all 64 newly written images per guest against every commit in that history. Only the receiver’s last-writer field differed. The strict failure is retained.

All four [paired histories](CONTINUOUS_REPLICATION_VOLUME_LAB.md#cross-version-application-results) reached the clean Server 2025 receiver. The sender delivered 3,858 records in 3,878 attempts. The eight change streams caught up in 8.491–20.183 seconds after the holds. After each restart between volumes, the receiver withheld the pair until the second member arrived. Each guest verified 192 continued database images. All captured and rolled-back files matched exactly. New receiver writes differed only in the independently measured SQLite writer field.

The receiver recovered the earlier point at 8 with five transfer inputs unavailable, then checked 24 and continued private copies to 32. The clean guests completed five offline sessions. They returned 64 ledger files and rejected 128 substitutions and four incomplete sets. The four catalogs, event logs and reports totaled 241,751 bytes. They took 28 attempts for 24 records. Both roles reopened independently. The largest encoded request was 22,738 bytes. Four whole-report controls exceeded the 32 KiB limit and left the target unchanged. The originating guest continued private copies to 33.

During the earlier-point checks Hyper-V counted 60 errors on the receiver OS disk and none on the scratch disks. On a new boot with the peer off, [four traces](CONTINUOUS_REPLICATION_VOLUME_LAB.md#earlier-recovery-from-server-2022) showed 55 unsuccessful copy offload commands and 80 unsuccessful attachment cache syncs. No recorded data read, data write or OS disk cache sync failed. The original 60 errors remain unattributed.

The driver-free Server 2025 receiver also [recovered all four ESE databases with the original paths unavailable](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovering-an-ese-database-without-the-writer-paths). The test renamed only its private input folder and checked the original files again before removing its temporary directory. The checks refused 184 altered file sets and eight mixed checkpoints. The seed at 8 and the interrupted database at 24 reopened correctly. Private copies advanced to 32. Each pair of recoveries and associated checks took 0.5515–0.6066 seconds. This was a single-volume rehearsal.

The [Windows ESE index](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovering-a-windows-event-index) replayed the same 32 exported events on each side of all four histories. The eight independent runs took 2.282–2.738 seconds each. Across 96 attempts they recovered from 64 deliberate worker exits, reopened both journals 72 times and rejected 32 duplicate substitutions. The final indexes contained no unfinished or duplicate rows. These runs build the index after delivery. They do not capture a running ESE database.

The clean guests passed 111 ordinary engine tests and 357 subtests apiece. They refused 24 interrupted group replacements. In 24 blocked-read trials the longest wait for Pause after releasing the read was 32.199 ms. A stalled read can still delay Pause indefinitely. The lab driver was removed before network testing. The four original disk hashes and both VM configurations matched after restoration.

All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49473649024) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49473648996) passed on dcc038c. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49473649024/job/152299958656) ran all 111 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,747 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI. The ten additional Windows passes were present in [PR #1029](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/1029) on the main branch tested by CI. All earlier passing cases remained in the test list.

Repeat the full application and recovery tests on Server 2019 and 2016. Exercise an ESE database and logs on separate volumes on a new Server 2025 pair. Keep the driver inside disposable VMs, #911 in draft and the engine inactive. Existing replication methods and Pause remain unchanged. Keep the Windows-first release order.

### Checkpoint 57. Paired application delivery, recovery and return

After [273ef50](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/273ef504e8c523258e34fdced15c4929679e8397), the clean Server 2025 guests completed [paired delivery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#paired-delivery-and-restart-results) for all four application histories and all three RAW pairs. The 3,835 application records took 3,855 attempts. Twenty deliberate lost replies accounted for the difference. Both boot orders passed with only the first volume present. The eight paced catch-ups took 8.609–19.801 seconds. The five offline sessions confirmed the stopped ledger at 24 and private copies at 32 and 33.

The [initial cold recovery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#read-only-inspection-after-a-failed-exit) passed three cases and stopped on a failed inspection process in the fourth. The logs cannot determine why it exited. The revised helper verifies the two attachments in a single Windows storage session and rejects incomplete output or an unsuccessful exit. Both time limits remain unchanged.

The [receiver traces](CONTINUOUS_REPLICATION_VOLUME_LAB.md#storage-observations) reproduced unsuccessful copy commands during creation of a blank Windows VHD and failed cache synchronizations on the read-only attachment without SIMM. All recorded data reads and writes succeeded. Do not treat these observations as proof of physical durability.

On a fresh boot all four cold histories passed in 43.22–55.06 seconds. The original source [verified 64 returned ledger files](CONTINUOUS_REPLICATION_VOLUME_LAB.md#earlier-recovery-and-archive-results-on-server-2025) and refused 128 substitutions and four incomplete sets. With five transfer inputs unavailable, the receiver recovered all applications at 8 and rejected 24 from each partial history in both mount orders.

The [first application return](CONTINUOUS_REPLICATION_VOLUME_LAB.md#bounded-application-return) stopped at an oversized 50,180-byte report. The receiver returned HTTP 400 and the transfer never completed. The sender now splits files at 16 KiB, keeps the 32 KiB request limit and checks complete files against an independent replay.

The 12 returned files arrived in 28 attempts for 24 records. The largest encoded record measured 22,739 bytes. Both guests reopened all four transfers after separate restarts with the peer off. The original source also withheld every record acknowledgment once in private replays. All 24 retries matched exactly. Four whole-report controls still returned HTTP 400 with the target unchanged.

Across both clean guests the [three-member replacement and Pause trials](CONTINUOUS_REPLICATION_VOLUME_LAB.md#interrupted-replacement-and-pause-results-on-server-2025) rejected 24 mixed groups and confirmed 1,632 changes in 1,656 attempts. A blocked read delayed local Pause. After release the longest additional wait was 92.736 milliseconds. The longest replay took 7.010 seconds. All 111 ordinary engine tests with 357 subtests passed on both guests without skips.

The new [backlog assertions](CONTINUOUS_REPLICATION_VOLUME_LAB.md#backlog-during-grouped-delivery) cover eight interrupted group transfers and 24 simulated I/O failures. The Windows race run passed all 111 tests and 357 subtests. Five additional focused runs passed 55 tests and 235 subtests. No case skipped. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49440159204) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49440159183) passed on 273ef50. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49440159204/job/152187361552) ran all 111 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,737 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI.

The four original disk hashes and both configurations matched after restoration. Both guests are off. Extend these application and recovery checks to fresh Server 2022, 2019 and 2016 sources with a clean Server 2025 receiver. Check private writes across SQLite versions and test a downstream database consumer after process exits. Retain the separate signing, failure-domain, operator recovery and Windows-first release gates. Keep #911 in draft and the engine inactive.

### Checkpoint 56. Recovering uneven volume backlogs after sender exit

After [570aa5d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/570aa5dd3aa3476ab6303415740051f9805c15a4), the [uneven backlog test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#uneven-volume-backlogs-after-a-sender-exit) passed 24 sender process exits in the disposable Server 2025 receiver with its peer off. The test uses ordinary files. One member had both source journals full, a second carried a single digest and the third remained idle. In four cases the target already had complete images. A lost receipt still blocked joint recovery until the retry returned the original receipt. The longest measured local recovery was 2.199 seconds.

The companion 12-cycle outage test retained 96 writes added during catch-up. The clean receiver separately ran all 111 untagged engine tests and 357 subtests in 75.645 seconds with no skips. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49432581545) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49432581561) passed on 570aa5d. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49432581545/job/152161393810) ran all 111 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,737 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI.

The new application histories from checkpoint 55 still require two clean guests on the private switch. The receiver is ready. Resume the source only on the verified temporary disks when DESKTOP has capacity. Recheck the boot order at partial delivery, recover the two application boundaries and verify the offline continuation, cold return and original disk hashes. The driver has been removed. Preserve existing replication and Pause, keep the new engine inactive and leave the PR in draft.

### Checkpoint 55. Backlog recovery and application capture on Server 2025

After [17f6f63](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/17f6f63cf18af57d5b40aa942441c74b6ef719a3), the disposable Server 2025 source passed [four application captures](CONTINUOUS_REPLICATION_VOLUME_LAB.md#server-2025-application-capture-results) with the catalog, event log and SIMM report profile. These results cover the source. Keep them separate from the 17 earlier ledger histories and verify delivery independently.

All 96 RAW controls, three paired RAW captures and nine NTFS cases passed. The [live backlog runs](CONTINUOUS_REPLICATION_VOLUME_LAB.md#measured-backlog-after-a-lost-receipt) recovered 360 records across 18 full-queue cycles and 54 paired journal reopenings. Each run held 40 more records in the driver during Pause. The ten loss cases invalidated the window as required. The in-guest receiver used for pressure testing was a local file journal.

The eight locked replays matched the full partitions and both VSS boundaries. Each needed the reread of trimmed pages. The 3,377 records comprised 2,730 driver records, 639 page rereads and eight final markers. The four catalog exits left nine uncommitted frames each. All recovered at 24 with the correct report and log. For both interrupted ledger writers, either rollback order recovered 16 before continuing to 24.

The new ordinary assertions check backlog after a real process exit, a missing receipt on one of four members and a lost seed confirmation on an idle member. The shuffled race run passed all 111 engine tests and 357 subtests. Five additional focused runs passed 30 tests and 45 subtests. Neither run skipped a case. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49422047820) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49422047742) passed on 17f6f63. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49422047820/job/152124808543) ran all 111 ordinary engine tests without skips and verified the archive. The Windows app groups passed 1,737 cases including 17 Pause tests. Nine cases skipped there. Four image cases and the LocalDB test passed separately. The tagged guest tests stayed out of CI.

The source passed its final Verifier and volume stack checks. After removal and restart, cleanup confirmed that the service, test certificate, test signing and active Verifier entry were gone. There were no dumps or disk health issues. The source shut down and its original attachments and firmware were restored. The original pair was off before the next phase.

Continue with the verified, driver-free temporary disks on the private switch. Deliver the three RAW pairs and four application histories independently. [Stop between the volume deliveries](CONTINUOUS_REPLICATION_VOLUME_LAB.md#restart-between-application-volume-deliveries) in two histories and verify both boot orders. Measure the paced catch-up and the receiver validation separately. Recheck both boundaries with the source off before accepting a result. Keep the prototype inactive and the draft open. Existing replication and Pause remain unchanged. Follow the Windows-first release order.

### Checkpoint 54. Measuring backlog and defining application recovery tests

After [82d7a08](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/82d7a08a1322bbf7f69cfb4c5c52658c8e91dc2b), the [source backlog](../internal/continuousrepl/backlog.go) now reports the capture and delivery rings under one lock. It distinguishes logical payload from stored bytes and counts a record until a durable receipt releases it. It excludes seed data. A failed handoff between the two rings returns an error until the journals can be reconciled. This observation is local to the experimental source. It cannot establish that a target is ready for use.

The shuffled Windows race run passed all 111 ordinary engine tests and 357 subtests without skips. Five more shuffled runs of the selected Pause, lost-reply, handoff and backlog checks passed 45 top-level cases and 50 subtests. These tests use ordinary files.

The new [disposable workload profile](CONTINUOUS_REPLICATION_VOLUME_LAB.md#application-recovery-and-backlog-targets) combines the existing attached ledger databases with a WAL catalog, a synced event log and the SIMM inventory report generated from fictional data. The source deliberately exits with uncommitted pages. At each of the two held boundaries the shadow supervisor must independently verify the application files. The receiver must validate both boundaries from its own partition journals and continue only private copies.

The lab budgets are 90 seconds per change stream for paced catch-up and 180 seconds per local recovery check. They apply to these small fixtures. The two deliberate lost replies on each application change stream are additional to the seed package's separate single retry. Earlier profiles retain their existing retry count. Keep the original 17 histories separate from this profile.

At this checkpoint the guest cases are pending. All four original disk hashes and both VM configurations matched the earlier restoration before provisioning the new disposable disks. The host capacity check deferred the source boot. Resume only on the verified children, use the driver on the source alone and retire it before paired delivery. Keep the engine inactive, the PR in draft and the existing replication methods and Pause unchanged. Windows publication still precedes any release documentation.

### Checkpoint 53. Interrupted two-volume writers on Server 2025

After [b3c6d20](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b3c6d204ed9d8cc5cc24459b6fac7628a4ef284b), two fresh [Server 2025 histories](CONTINUOUS_REPLICATION_VOLUME_LAB.md#interrupted-writers-on-fresh-server-2025-disks) passed the paired writer exit, recovery and return checks. All four source builds have now passed two exits during transfer 17. The driver ran only in the disposable source. Both guests ran the transfer and receiver replay checks after driver removal. The shipping app still excludes this engine. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49364284519) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49364284505) passed on b3c6d20. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49364284519/job/151919817604) ran all 107 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

With Driver Verifier enabled for one boot, the driver appeared on exactly two of the eight volume stacks. Sixteen RAW and control cases passed six times, followed by three paired RAW captures and nine NTFS cases. The launcher stopped before the cached write case because the separate writer was missing. We compiled it from the tracked source and verified it in the guest. The [runbook](CONTINUOUS_REPLICATION_VOLUME_LAB.md#two-isolated-volumes) now includes the writer in the setup checks.

An initial audit expected ten PnP names. Hyper-V reused only the two names in the matching 2025 slots across runs. All ten disk IDs and ten GPT partition IDs were distinct. Reconstructing the ordered build targets from each guest record matched all five header digests.

Both interrupted writers recovered commit 16 and finished at 24. Both shadow sets for each history agreed with the frozen writer.

The clean receiver verified 212 seed records and 1,363 changes in 1,581 attempts. It withheld the incomplete deliveries and recovered both interrupted pairs in either order using its own reconstructed files. Both publication interruption checks passed. The 34 matching positions were accepted. All 544 mixed positions, 34 reversals and two altered histories with correct totals were rejected. Both sets of private journals rebuilt exactly. The five offline sessions took 472.082 seconds for both histories, with only one guest running at a time. The longest time between completed batches was 121.031 seconds. The separate return confirmed 32 files in 34 attempts. The source originals stayed at transfer 24.

Across the five isolated runs on four builds, all 15 paired RAW deliveries confirmed 1,875 records in 1,905 attempts. The 17 application histories used ten distinct source partitions. The counts exclude three unsuccessful diagnostic runs on the original 2025 source, covering concurrent flushes, an incomplete launch and premature closure of a capture. The successful captures used fresh trial IDs. [All 34 locked rereads](CONTINUOUS_REPLICATION_VOLUME_LAB.md#what-the-two-volume-capture-required) found differences from write-only replay. The full replay of each partition matched after the reread. The two snapshot holds per trial took 12.515 to 19.918 seconds each, including checks. These times measure the cooperative writer's hold. They cannot predict Pause latency or recovery time.

The 17 application histories confirmed 12,810 records in 12,861 attempts. All 289 matched positions passed. The receiver rejected 4,624 mixed positions, 289 reversals and 17 balanced substitutions. Rebuilds rejected 51 stale combinations and 34 damaged inputs, then reproduced all 34 journals. Each offline rehearsal advanced copies to transfer 32 and then 33 and refused reordering. The 272 archived files arrived in 289 attempts. The archive checks accepted 136 pairs and refused 544 substitutions and 17 incomplete deliveries. The offline and archive rechecks used 35 distinct sessions with the peer off.

For the 13 histories with complete [process totals](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-a-paired-transfer), 39 sender stages read 2,037,402,680 bytes and wrote 214,795,081 in 141.018 seconds. The corresponding receiver stages read 28,180,052,795 bytes and wrote 6,298,181,640 in 232.610 seconds. The roles overlap. The receiver totals include waiting and verification. The counters include cached and network activity. Server 2019 lacks the counters. The incomplete 2016 interval remains excluded from comparisons between individual operations.

The new [idle volume test](../internal/continuousrepl/frozen_group_test.go) drops the seed receipt for a third member that never changes. After restart, the receiver could verify its local copy. The combined check refused to proceed without source confirmation. Neither an unfinished Pause nor an obsolete generation reached application validation. With all cursors and bytes unchanged, only the complete new generation passed. A shuffled Windows race run passed the expanded 108 ordinary tests and 357 subtests. Five focused runs each passed all 12 pair and group tests with 42 subtests. The clean Server 2025 source independently passed the expanded suite with its peer off. The other three builds ran the earlier 107 cases. The tagged volume tests ran only in the disposable guests.

Both guests are off with their original disks, private adapters, firmware order and Secure Boot restored. The four original disk hashes agreed before and after both series. Cleanup removed only the 120 verified temporary files from the two series, including 21 disposable disk files. Private reports were retained. The host had no driver service or installed image.

The driver covered two isolated partitions at a time. The larger groups used ordinary file journals only. The tests used one supervised SQLite workload, one Hyper-V host and selected x64 Server Core builds. They cannot establish consistency for arbitrary writers, independent physical failures, other storage stacks or a production cutover. No installation or support claim applies to Server 2012 or 2012 R2.

Keep the engine inactive, existing methods and Pause unchanged and the PR in draft. Before any integration decision, define recovery and backlog targets, qualify additional writers, storage and separate failure domains, and resolve production driver signing and support. Keep Windows first for any future release.

### Checkpoint 52. Cold recovery and return on four Windows Server builds

After [27a125b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/27a125b5670029bea2d59ac3f3b03e5811bea0fe), all four disposable source builds passed the same 107 ordinary engine cases with 357 subtests. The driver had been removed, Secure Boot was on and the peer was off. Each guest then passed the same 22 untagged application tests with nine subtests, including immediate Resume, stale work, durable Pause, rollback and authenticated pairing. The runner compared every case name with the branch and checked for skips and lingering processes. The 14 selected Pause and rollback tests came from this branch. The separate CI count below uses the PR merge revision. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49349336429) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49349336511) passed on 27a125b. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49349336429/job/151866103443) ran all 107 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

Four Server 2016 histories survived the [offline rehearsal](CONTINUOUS_REPLICATION_VOLUME_LAB.md#offline-continuation-of-a-paired-transaction-history). Server 2025 used SQLite 3.51.1 to continue from transfer 24 through 32. Server 2016 used the verified 3.55.0 fixture to reject every reordered history, reproduce the expected one and verify the next transfer after a restart. The originals stayed at 24. The separate archive delivery confirmed 64 files in 68 attempts. All 32 pairs passed. The receiver rejected 128 mixed or swapped pairs and four incomplete archives. Both roles reopened the journals after separate cold starts.

The three original Server 2025 deliveries carried 5,568,640 initial bytes in 342 records, followed by 1,954 changes. There were 2,296 confirmations in 2,305 attempts. The receiver first withheld each incomplete pair. Both attachment orders and the independent read-only SQLite checks passed. Each matching-runtime continuation produced byte-exact database copies. The three archive returns carried 48 files in 51 attempts. After an independent receiver boot, the lab verified all 15 original application receipts again with the source off.

Across the [first four builds](CONTINUOUS_REPLICATION_VOLUME_LAB.md#cold-recovery-results-for-the-first-series), the 12 paired RAW deliveries confirmed 1,500 records in 1,524 attempts. The 15 application histories include six exits before commit. They used 24,323,637 initial bytes, 1,494 initial records and 9,741 changes. Those changes comprise 7,637 driver events, 2,074 pages reread under the final locks after TRIM and 30 end markers. There were 11,235 confirmed records in 11,280 attempts on 90 TLS connections. The sender sockets wrote 110,646,941 bytes and read 2,512,802.

Independent SQL checks accepted all 255 matching positions. They rejected 4,080 mixed positions, 255 swapped pairs and 15 altered histories with matching balances. Rebuilds reproduced 30 journals after rejecting 45 stale combinations and 30 damaged inputs. Every offline return rejected the reordered transfers. The 15 archive deliveries confirmed 240 exact files in 255 attempts. The receivers validated 120 joined pairs and refused 480 substitutions and 15 incomplete archives. Each role independently reopened the results with its peer off. All original account files stayed at transfer 24.

For the 11 histories with complete [process totals](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-a-paired-transfer) from Server 2016, 2022 and 2025, the 33 sender stages read 1,713,418,229 bytes and wrote 180,938,293 over 118.344 seconds. The corresponding receiver stages read 23,842,854,954 bytes and wrote 5,328,573,761 over 196.084 seconds including waits. Their closed journals held 5,240,635,642 logical bytes. The times overlap. These measures include caching, network activity and independent checks. On the second Server 2025 pair the sender wrote 7,590,669 socket bytes while the receiving process read 2,170,522,411 bytes. The latter includes verification rereads. Neither figure establishes physical disk traffic. Server 2019 ran before this instrumentation. The incomplete Server 2016 stage detail described in checkpoint 49 remains excluded from interval comparisons.

Across 20 isolated boot sessions the longest time from one completed offline batch to the next was 150.552 seconds. The [timing table](CONTINUOUS_REPLICATION_VOLUME_LAB.md#cold-recovery-results-for-the-first-series) includes restarts and supervision. The same-host experiment gives no production recovery guarantee. The lab restored both disposable guests to their original disks, boot order and Secure Boot settings. All four original disk hashes matched. Both VMs are off. Only verified temporary child disks, newly obtained evaluation media, temporary access files and build outputs were retired. The host had no driver service or installed image.

Keep the engine inactive, the PR in draft and all existing replication methods and Pause unchanged. The three Server 2025 captures preceded the paired writer exit test. Use fresh disposable 2025 disks to cover that gap. The Windows-first release rule still applies.

### Checkpoint 51. Ordered volume groups and Server 2019 return checks

After [79b65f0](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/79b65f0651f3c183c124708fc72eab58f90f51c3), the [frozen group check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#checking-larger-groups-of-journals) extends the two-member check to an ordered list supplied by a cooperative writer. It copies that list, requires unique volume IDs and checks one job, seed epoch and nonzero Pause generation. Cursors may differ. It revisits earlier members in reverse order on the same handles. It inspects independent reconstructions outside the journal locks, checks their hashes again and rechecks the sources. The pair interface keeps its existing signature and order. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49344085568) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49344085685) passed on 79b65f0. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49344085568/job/151847201871) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

Tests used two, three, four and eight ordinary file journals. They dropped each of four final confirmations in turn, reopened the files and required exact retry before accepting a new generation. Four simultaneous inspections all caught a source write or a receiver Resume. Closing and replacing a handle or changing a temporary image invalidated the result. Reconstruction still allows 8 MiB per member and 16 MiB overall. Receipt checks can cover larger streams. Only the two-volume experiment uses the actual Windows filter.

Two four-member histories had the same final bytes, cursors, generations and balances. Only the earlier writes differed. After reopening all journals, each of two independently supplied witnesses admitted one of 256 combinations of sources and targets. The other 255 combinations per witness failed before the application callback, including the complete alternate history.

All 107 ordinary replication tests and 357 subtests passed in a shuffled Windows race build. Five more runs of the 11 group and pair cases passed with 210 subtests in total. No ordinary test skipped. Static checks covered the ordinary package and tagged guest suites. The host did not execute a volume lab binary.

With Secure Boot enabled and the opposite VM off, the same ordinary Windows amd64 test executable passed all 107 named cases and 357 subtests on each clean source. Server 2019 took 66.664 seconds and Server 2022 took 65.218 seconds for execution and remoting. Both runs used shuffled order. No driver, active or pending Verifier module, new dump, disk warning or relevant event was present afterward.

The four Server 2019 histories completed the offline rehearsal with the opposite guest off throughout each role. Starting with both accounts at 24, Server 2025 added eight transfers to each private pair. Server 2019 rejected the reordered histories, recreated the correct sequence and checked transaction 33 after a fresh start. The original files stayed at 24. The five boot sessions took 543.943 seconds from the first test start through the last result. The longest interval between the end of one batch and completion of the next was 149.627 seconds, including shutdown, boot, staging and verification. This is a supervised lab time.

The separate return of 786,432 archived bytes confirmed all 64 files in 68 attempts over eight temporary TLS connections. The sender wrote 1,212,192 socket bytes and read 23,340. The receiver accepted 32 pairs and rejected 128 substitutions and four incomplete archives. Each guest separately reopened all four returned archives after a cold start with its peer off. Server 2025 also rechecked all four original deliveries. Server 2025 used SQLite 3.51.1 and Server 2019 used 3.23.2.

The private supervisor found a duplicate name when filing a second Server 2019 restoration receipt. The disk and firmware checks had already passed. A second check verified both off states, the original attachments and firmware, and detached trial disks. Both receipts were preserved. The supervisor now reserves a distinct name before changing attachments.

Continue the offline and return rehearsal on Server 2016. Complete the three Server 2025 deliveries in both directions, recheck all 15 original receipts on a fresh boot and verify the original disks before retiring disposable files. The new engine stays inactive. Existing methods, Pause, signing and Windows-first release gates remain unchanged.

### Checkpoint 50. Offline two-database recovery and a return transfer to Server 2022

After [dfe3306](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/dfe3306deacaa7fd23eb32a43e2360d695992aa8), the driver-free Server 2025 receiver rechecked the four earlier Server 2019 deliveries. Across 136 independently reconstructed files it accepted all 68 matching positions. It rejected 1,088 mixed positions, 68 reversed pairs and four altered but balanced histories. Rebuilds from intact inputs took 6.19 to 6.66 seconds per pair, including independent verification. All eight new journals matched the originals after the receiver rejected 12 stale combinations and eight damaged seeds. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49334305965) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49334306135) passed on dfe3306. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49334305965/job/151811913331) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

All three paired RAW deliveries from Server 2022 after driver removal confirmed 375 records in 381 attempts. The four application transfers carried 6,898,973 initial bytes in 424 records and 2,700 changes. The source confirmed 3,124 records in 3,136 attempts over 24 TLS connections. Its sockets wrote 30,287,436 bytes and read 697,461. The receiver withheld each incomplete pair. Both interrupted writers recovered commit 16 in either rollback order. The 192 new database comparisons per guest passed with SQLite 3.29.0 on the source and 3.51.1 on the receiver. Both held VSS boundaries, the full partitions and original databases matched exactly.

For all four pairs, both NTFS mount orders passed without changing either backing file. The receiver accepted 68 matched SQL states and refused 1,088 mixed states, 68 reversals and four balanced substitutions. The private rebuilds took 6.29 to 6.64 seconds for reconstruction and final verification. They reproduced all eight journal files exactly and refused all 12 stale combinations and eight damaged seeds.

Across the twelve [measured processes per role](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-a-paired-transfer), sending read 633,695,279 bytes and wrote 67,062,118. Receiving read 8,673,159,023 and wrote 1,938,695,875. The closed receiver journals held 1,906,001,178 logical bytes. Sender intervals summed to 43.646 seconds and receiver intervals to 72.300 seconds including waits. They overlap. Each paired check after credit reread 472,914,080 to 473,178,712 bytes and wrote none. Process counters include verification, network and cached activity. They cannot establish device throughput or a recovery objective.

The [offline rehearsal](CONTINUOUS_REPLICATION_VOLUME_LAB.md#offline-continuation-of-a-paired-transaction-history) used one powered guest at a time. Each role began with the same two databases stopped at 24. On private copies, the Server 2025 guest chose eight new transfer amounts and committed them through 32. A primary-key conflict after a partial debit rolled back without changing either file. After a restart the receiver replayed the new history independently. During this phase only eight amounts and a 32-byte digest went back through the supervisor. The original proof remained pinned separately.

Before advancing, the source swapped two valid amounts on separate temporary copies. The balances still agreed. The same admission check refused that order, left the temporary history at 32 and published nothing. The intended order then reproduced the receiver's comparison series before a source-only transfer of 256 units at 33. A second source boot reproduced all nine new transfers. Both guests retained every raw file digest. The supervisor independently recalculated the sixteen new member digests for each return. Across runtimes it compared every byte after substituting the original SQLite writer number at offsets 96 through 99 in memory. Every original and every same-guest replay remained byte-exact.

All four handoffs passed across five distinct boot sessions. From verification of the last stopped source pair through the first and last private receiver results took 102.798 and 149.284 seconds. From the last receiver verification to the first and last returned source results took 63.729 and 104.180 seconds. The complete set took 541.508 seconds from the first source test through the last source verification. These observed intervals include guest shutdown, startup, setup, the supervisor's checks and the other trials in each group. They are not service guarantees.

For the [separate return transfer](CONTINUOUS_REPLICATION_VOLUME_LAB.md#return-of-the-archived-database-files), the original receiver on Server 2025 sent all 64 archived files back to Server 2022 in four new streams. The 786,432 file bytes took 64 confirmations in 68 attempts over eight TLS connections. The sender wrote 1,212,234 socket bytes and read 23,345. Each first reply was deliberately lost after verification. The sender reopened its queue, retried once and finished paused at generation 3. The guest on Server 2022 checked the exact sender bytes and its own independent receipts before opening 32 joined pairs read-only. Recalculating the outer hash could not make any of 128 substitutions valid. Four incomplete pairs were also refused.

The first private launcher reused the PowerShell process variable for a trial ID. The launcher stopped before either guest created a return journal. Both guests had no remaining listener, firewall rule or test process. A new epoch and separate variable resolved the collision. PowerShell wrapped three returned strings in remoting metadata on the first successful transfer. The report reader checked the originating guest before reading those values. The later supervisor records plain strings. All four original results count exactly once.

After shutdown and separate clean starts, the sender reopened all four new journals. It checked every original receiver result again. With that guest off, Server 2022 reopened all four returned archives, verified the frozen receipts and rechecked the SQL and rejection results. The source had no active or pending Verifier module, driver, test mode, new dump, relevant event or disk health warning. It was stopped and returned to its original attachments.

Repeat this offline and return sequence on the driver-free 2019 and 2016 guests. Finish the three Server 2025 deliveries and both directions of the matching-runtime rehearsal. Recheck all fifteen original application receipts after a fresh receiver boot and restore the disposable pair.

These tests exercise stopped, cooperative data and a separate archive. They cannot promote a replica, capture new production writes or grant permission to expose a target volume. Preserve the existing job methods and Pause behavior. Leave the new engine inactive, keep the PR in draft and make no release changes.

### Checkpoint 49. Paired restart after a writer exit and mixed database checks

After [ce97b6e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ce97b6ed378fd4d3d41a7a13682c4eddca277988), the isolated Server 2016 source and Server 2025 receiver ran the four paired transfers with Secure Boot on and the source driver already removed. For one interrupted trial they [restarted between volumes](CONTINUOUS_REPLICATION_VOLUME_LAB.md#restart-between-volume-deliveries). Both recorded the same 96-patch baseline receipt before and after the two new boots. Debit had 377 confirmed records. Credit had none. The receiver could reopen the first history but withheld the pair. Only the 300 credit records then resumed, with one exact duplicate. The two now-complete receipts still referred to the original baseline. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49327910453) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49327910206) passed on ce97b6e. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49327910453/job/151788907507) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The four transfers carried 6,253,972 baseline bytes in 384 patches and 2,577 change records. The source confirmed 2,961 records in 2,973 attempts over 24 TLS connections. Its sockets recorded 29,229,637 bytes written and 662,593 read. The source and receiver agreed on 128 clean local observations. The two interrupted trials recovered the exact committed transfer 16 in either rollback order. The original data remained byte-exact. On private copies after new commits, Server 2016 used SQLite 3.55.0 and Server 2025 used 3.51.1. All 192 database comparisons per guest passed the separate [continuation check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#new-sqlite-writes-across-windows-versions), with only the validated writer-version field differing on the receiver.

Across four [receiver state checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#checking-all-observed-database-pairings), the receiver independently reconstructed 136 member files. The SQL inspector accepted 68 matched pairs. It rejected 1,088 mixed pairs, 68 reversed pairs and four pairs with shared, substituted amounts that still balanced. It took 9.05 to 9.09 seconds per trial, including replay. The separate read-only NTFS inspections succeeded in both mount orders on all four trials. Neither VHD changed in any trial. Only the held VSS boundaries remain candidates.

On private receiver copies, the [rebuild checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#rebuild-from-an-intact-reference) refused all 12 combinations of one or two older receipts and all eight damaged seeds. Rebuilding both journals from intact controls, initial images and changes took 6.17 to 6.50 seconds per trial including final verification. Both journals matched byte for byte at generation 3 with Pause set. These timings apply to the small lab histories only.

The three paired RAW deliveries confirmed all 375 records in 381 attempts across 12 TLS connections. Each delivery checked both source journals before and after, verified the exact duplicate on each connection pair and withheld the incomplete receiver result.

[Process counters](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-a-paired-transfer) totaled 602,554,015 bytes read and 63,706,313 written on the source and 8,658,194,049 read and 1,935,412,101 written on the receiver. The 12 sending stages totaled 42.177 seconds. The receiving stages totaled 70.190 seconds including listener waits. These intervals overlap. They exclude the reboot, held snapshots and separate recovery trials. They measure whole processes including verification, caching and network activity. The closed receivers held 1,904,699,088 logical journal bytes in total.

The first two transfers measured totals. In the third trial the listener supervisor consumed the installation log line during setup. The three other intervals survived. No missing interval was inferred. The fourth retained all four named intervals by delaying the installation report until cleanup. Its two reopens read 236,715,312 and 236,417,192 bytes. Checking the incomplete pair reread the first journal, and checking both after credit read 473,132,504 bytes. Those verifications wrote zero bytes. Retain the independent checks.

Next, run the same receiver state checks and private rebuilds on the retained 2019 deliveries. Finish the clean 2022 and 2025 transfers. Rehearse an offline continuation using copies and only one powered guest at a time. Preserve the held VSS boundaries. Keep the engine inactive, the driver confined to the disposable lab and the PR in draft. Existing methods, Pause and the Windows release path are unchanged.

### Checkpoint 48. Server 2016 volume capture and two-database consistency

After [192126f](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/192126f92131edb9c8b984bdbe55b770e4b88454), the [Server 2016 source fixture](CONTINUOUS_REPLICATION_VOLUME_LAB.md#server-2016-fixture) ran on disposable Server Core 14393.693 with KMDF 1.19. The initial 32 MiB reserved partition overlapped the fixed test offset. The supervisor stopped before installing the filter. It verified the two new virtual disk identities and used a 16 MiB reserved partition on each. It retained the same 224 MiB payload at offset 24 MiB as the other images. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49323344042) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49323344035) passed on 192126f. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49323344042/job/151772513045) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The original stack check stopped on a different Server 2016 Verifier layout. The revised check requires both wrappers in exactly the observed order on this build. The guest signed the binary locally, discarded the signing key and ran standard one-boot Verifier `0x000209bb` on SimmVolLab alone. RAW and NTFS inspections saw exactly two active bindings across eight stacks and refused a wrong hash. All 96 control and RAW cases, three paired RAW captures and nine NTFS cases passed. The mixed writer acknowledged 330 records during live intake with a sampled backlog of 24.

The image lacked the Windows SQLite library. A separate tagged fixture loaded the verified x64 SQLite 3.55.0 DLL from a fixed private path in this guest. TestVolumeLegacySQLite refused a short image and three single-byte changes in memory and verified the exports and runtime. The filter itself has no SQLite dependency.

Two normal trials and two interrupted writers produced 2,005 driver records, 564 locked rereads and eight end markers. Independent replay matched both complete partitions and the two VSS snapshot sets per trial. The nine writers were stable before and after each set. Both competing writes were refused at the two holds. Every one of the 16 transfers after the seed appeared at local flushes in order on both volumes in all four trials. This does not make arbitrary intermediate positions consistent.

Both interruptions left uncommitted changes on both volumes. Both rollback orders restored transfer 16, then reproduced both database files at transfer 24 byte for byte. Corrupt, reversed and mixed inputs were refused. The 2,577 paused records split into 1,425 debit and 1,152 credit.

Before retirement, the supervisor verified all eight live stacks again. It found no outstanding shadow copies, storage associations, writers or listener. After detaching the two devices and restarting, it removed the driver, service and temporary trust, and turned off test signing. There were no active or pending Verifier modules, crash dumps, unhealthy disks or relevant errors. It restored the original attachments and firmware while the guest was off. The retained disposable child and journal inputs are separate from those original disks.

The driver-free Server 2025 receiver also reopened all four previous Server 2019 results after a cold boot. Each pair again passed both receipt checks, SQLite integrity, balance and transfer validation. The next transfers will [measure each test process](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-a-paired-transfer) separately from socket bytes and logical journal size. Confirm the 2016 inputs on the driver-free Server 2025 guest, including a reboot with only the debit stream delivered. Repeat the delivery checks for the clean 2022 and 2025 sources. Keep the driver confined to the disposable source VM, leave the engine inactive and keep the PR in draft. Existing methods, Pause and release behavior are unchanged.

### Checkpoint 47. Restart between volumes and read-only recovery of both databases

After [dcdc02a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/dcdc02a6147c10a22807041dfb394ad50ae4327d), a [restart between deliveries](CONTINUOUS_REPLICATION_VOLUME_LAB.md#restart-between-volume-deliveries) passed on the isolated Server 2019 and Server 2025 pair. The source had confirmed all 336 debit records. Credit had no confirmations. The receiver could reconstruct the debit partition, refused the incomplete pair and had no published application result. The supervisor stopped both roles, retired the source driver and restored its original attachments and firmware while off. After cold starts on the same disposable child disks, both guests reported new boots, Secure Boot on and no lab driver. The source's cleanup check showed no Verifier module, pending flags, dump, disk issue or relevant event. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49315474839) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49315474822) passed on dcdc02a. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49315474839/job/151744359060) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

Both sides reopened the same original 86-record baseline journal before and after the restart. Debit remained complete and credit remained paused. Sending only the 264 credit records then produced an independently verified pair at transfer 24. The baseline receipts still agreed after publication. Another interrupted trial sent both baselines and all 648 changes from the clean source boot. Both rollback orders on each guest restored transfer 16 exactly.

The [read-only examination](CONTINUOUS_REPLICATION_VOLUME_LAB.md#open-both-recovered-ntfs-volumes-by-name) used temporary fixed VHD files inside the receiver. The two guest scratch partitions remained unformatted. Windows located both databases by NTFS name, SQLite confirmed both schemas were read-only and a joined transaction verified 24 matching transfers and a total of 200,000. Fresh copies continued to 32 and rolled back both tentative balance changes after a duplicate insert failed. Both mounts remained at 24. Inspection in the opposite attachment order gave the same result.

The [coverage table](CONTINUOUS_REPLICATION_VOLUME_LAB.md#windows-server-coverage) now includes all four Server 2019 application transfers. They exercised 1,938 driver records, 564 locked rereads and eight end markers. The four baseline packages totaled 5,602,052 bytes and 344 patches. In 2,866 attempts the private connection confirmed 2,854 records, including all 2,510 changes. The senders recorded 28,412,750 bytes out and 639,705 in over 24 TLS connections. This includes retries and protocol overhead. The 45.274 seconds across sending roles and 77.831 across receiving roles overlap and exclude the intentional downtime. They are not an end-to-end recovery time.

All eight partition hashes, the eight shadow sets and 128 ordered local flush observations matched. Each trial repeated the six publication exits, six conflict checks and competing publisher. All 192 subsequent database images on the source matched exactly. Each receiver image differed only in the validated SQLite writer version after new writes. Keep the cross-version byte difference from checkpoint 46 open. These trials cover a cooperative SQLite writer and two synthetic NTFS partitions on one physical host.

All three paired RAW transfers also passed, two from the clean boot. They confirmed 375 records in 381 attempts across 12 connections, separate from the SQLite totals. The receiving guest showed no lab service, test mode, active or pending Verifier module, crash dump, disk-health issue or relevant event after the four read-only trials.

Across four trials, the two attachment orders gave eight successful joined inspections and eight private continuations. The two-order inspection took 17.43 to 74.57 seconds per pair. The complete mount tests took 27.57 to 84.74 seconds, including reconstruction, temporary disk creation and cleanup. The two ranges exclude capture and transport. No VHD digest changed. These measurements do not define a recovery objective.

[Chromium shard 1](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49315474839/job/151744359128) first failed the narrow-column name assertion. The script and application HTML on the tested merge ac83002c were identical to its main parent 75b0ce84. The retry was limited to that shard and its dependents. No UI change.

Continue with Server 2016 and the clean 2022 and 2025 children. Keep the driver inside disposable source guests only, the new engine inactive, the PR in draft and existing replication and Pause behavior unchanged. No activation, production writes or release.

### Checkpoint 46. Direct two-volume transfers from Server 2019 to Server 2025

After [4556546](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/455654675d555e093640a39f81fd5d00b8428ba8), the disposable Windows Server 2019 Standard Core source (17763.3650, KMDF 1.27, SQLite 3.23.2) passed six runs of 16 RAW and control cases, three locked 12-transfer pairs and all nine NTFS cases. The mixed replay matched every byte of the 224 MiB partition after 318 records. Driver Verifier covered only the lab driver. Both stack inventories found the two expected bindings. The first paired RAW delivery to a driver-free Server 2025 receiver confirmed 125 changes in 127 attempts across four TLS connections. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49307606612) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49307606607) passed on 4556546. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49307606612/job/151716320063) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

[Two direct baseline transfers](CONTINUOUS_REPLICATION_VOLUME_LAB.md#transferring-both-initial-images-on-the-private-switch) sent both original compressed images, a common proof and 24 pairs of writer hashes across the private switch. The supervisor passed only lengths, digests and trial IDs for the payload. Each run exercised three lost replies and three exact retries over six TLS connections. Both guests refused ten damaged packages per trial. The four VSS sets had nine healthy writers before and after. Replay matched all four 224 MiB partitions and the transfer 8 and 24 database hashes. Both guests independently found all 32 post-seed observations per run at the same ordered, uncontested local flushes. A local flush cannot certify a transaction across two disks.

| Server 2019 to Server 2025 | Seed package bytes | Debit and credit records | Confirmed with seed patches | Attempts | Sent and received bytes at sender |
| --- | ---: | ---: | ---: | ---: | ---: |
| Normal writer | 1,395,922 | 341 and 262 | 689 | 692 | 6,929,301 and 154,682 |
| Interrupted writer | 1,400,866 | 369 and 290 | 745 | 748 | 7,338,090 and 166,667 |

The 1,262 change records included 976 driver records, 282 locked rereads and four end markers. After a supervisor variable collision stopped a transfer before either role launched, a new transfer epoch succeeded. The first target replay left an inspection handle open until test cleanup. Windows refused the next exclusive open and no result was published. Closing each handle before checking receipts fixed that test without relaxing journal exclusivity. The normal trial then passed five exits before directory publication and one after, six conflicts and a competing publisher. SQLite reopened both snapshots, checked balances and history, and refused mixed or reversed accounts.

The interrupted writer left recoverable journals on both volumes. Both guests restored transfer 16 exactly in either order. The original byte-for-byte test passed on Server 2019. On Server 2025 it failed **after new writes**. Only offsets 98 and 99 of each new final database changed. These bytes are part of SQLite's [last-writer version](https://www.sqlite.org/fileformat.html#write_library_version_number_and_version_valid_for_number). The original test still fails on this combination and reports the first differing positions.

A separate [continuation check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#new-sqlite-writes-across-windows-versions) validated the versions in the original images, the loaded library and every subsequent write. On the source, 96 new database images matched the complete original hashes. On the receiver, SQLite 3.51.1 wrote 96 images that matched the source outside its verified version field. This check used private copies from transfer 8 and from both rollback orders at 16. It never changed a file or relaxed a receipt, partition, snapshot or recovery hash. Publication interruption and conflict checks also passed for the interrupted trial.

Next, restart the guests after only the first volume has arrived and verify that no pair can be published. Extend the same checks to Server 2016 and the retained, cleaned sources. Keep the driver inside disposable source VMs, the new engine inactive and #911 in draft. Existing replication paths and Pause stay unchanged. Single-host results cannot establish independent storage fault tolerance or physical power-loss behavior. Driver signing, production objectives, integration and authorized cutover remain open. No release.

### Checkpoint 45. Interrupted two-volume writes on Server 2022

After [896c768](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/896c768a43e33407d1ec03f34ee69d01464c573f), the disposable Windows Server 2022 Standard Core source passed the driver and filesystem checks on build 20348.587 with KMDF 1.33 and the guest's SQLite 3.29.0. All six bad install requests failed before registration. Verifier tracked only the lab driver for one boot. All 16 RAW and control cases passed six times, then three separate 12-transfer captures reopened at 60 and 65 records. All nine NTFS cases passed. The parallel run observed 77 overlapping flushes and the mixed run replayed 329 records against a complete 224 MiB partition. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49299412434) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49299412430) passed on 896c768. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49299412434/job/151687540043) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

This was a freshly installed, isolated OS child. Setup preserved the original EFI entry but changed the device order. The lab verified every firmware path before restoring their order. The two unpartitioned data disks arrived offline and read-only. The supervisor verified each disk ID, SCSI slot, size, role and empty layout before bringing only those disks online. The global storage policy stayed unchanged. The first strict PowerShell inspection tried to read a missing property on an unfiltered volume. The [guest check](../tests/volumelab/driver/guest.ps1) now distinguishes an empty registration from an unreadable one. It rejected a wrong build hash and verified exactly two live bindings across eight present volume stacks.

Four fresh [paired captures](CONTINUOUS_REPLICATION_VOLUME_LAB.md#interrupted-paired-transfers-and-receiver-publication) closed at 361/276, 398/298, 390/303 and 379/295 records. The middle two included an interrupted transfer. Each trial held both databases in one VSS set at transfers 8 and 24. Both competing writes were refused during each hold. All eight sets had nine stable writers before and after. All eight full partition replays matched the locked images and both database snapshots. Their 2,700 records included 2,144 driver records, 548 pages reread under lock and eight end markers. The rereads changed every image. The highest sampled backlog was 36 records.

The writer exited after changing both accounts but before committing transfer 17. The incorrect amount still conserved the total. The first interruption left the two histories at 138/97 and the second at 138/93. Each captured the two changed databases and their two 9,728-byte rollback journals before SQLite reopened either file. The writer recovered both commit 16 hashes and continued through 24. A separate process replayed each interrupted prefix and rolled back private copies in both orders. It rejected dirty or one-sided recovery and reproduced both final database hashes after resuming. These are writer process exits on one Hyper-V host. Physical power loss and arbitrary application recovery remain open.

After reboot the lab verified removal of both bindings, the driver service and image, temporary trust and test mode. No active or pending Verifier module, dump, unhealthy disk or relevant event remained. Original attachments and firmware were restored with the VM off. The detached child retains the paused journals. Start the receiver only when the host can sustain both guests. The receiver publication and retry checks are built and still need that run. Continue with Server 2019 and 2016 on separate children. Keep the engine inactive, the driver confined to disposable source guests, existing methods and Pause unchanged, and the PR in draft. No production cutover or release.

### Checkpoint 44. Two-volume SQLite snapshots and replay

After [085c4d1](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/085c4d19528fbf73ac1bfc58de0fb2cd4bc0daba), the [two-database procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#two-databases-in-one-shadow-set) passed three times on the disposable Windows Server 2025 Standard Core source, build 26100.32230. All nine separate NTFS cases passed, including parallel flushes, three bounded control shapes, cached, mapped, overwrite and mixed I/O. The mixed replay matched all 224 MiB after 333 records. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49294646784) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49294647188) passed on 085c4d1. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49294646784/job/151671595869) ran all 100 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,737 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

- Each trial created one SQLite account per scratch volume, issued 24 committed transfers and exercised one-sided rollback. At transfers 8 and 24 a single attached writer reserved both files, both competing writers received SQLITE_BUSY, and one VSS set covered both volumes. The six accepted sets each had nine healthy writers before and after. Both snapshots matched the writer, including integrity, account roles, history and total. Swapping sides or mixing versions failed.
- The three captures had independent final journal positions of 361/274, 366/280 and 379/294. Their 1,954 records comprise 1,550 driver records, 398 pages reread after TRIM and six logical end markers. On all six volumes the reread mattered. A separate process reconstructed every byte from the original seed and journal and matched the locked partition and both application snapshots. All six journals remained paused, awaiting delivery. There was no dump, unhealthy disk or relevant event under the one-driver Verifier session.
- Preserve the diagnostic failures. An initial private launcher omitted the capture environment and was refused before arming. Closing immediately after SQLite exited reached a rejected point request. Both windows were discarded. A fresh capture kept draining for an additional 25 seconds and still required actual nonempty maps, both exclusive locks and a later clean flush per volume. PowerShell 5.1 initially wrapped the saved JSON arrays. Checking the original two-member records directly fixed inspection. Neither the timer nor a single successful member proves a joint point.

This is a source-side result with a cooperative, stopped application. The paired receiver tests are built and await a safe two-guest window. Keep the 2025 trial disks detached for that check while using a fresh child for each additional Server build. Preserve the original images and private switch. Keep the engine inactive and the driver out of the host, runners, normal app, current methods and release. Existing Pause behavior is unchanged. After a guest reboot, both bindings, the stopped service and its driver file, test trust and test signing were cleared. Verifier reported no loaded or pending test driver. Both original attachments and the original firmware order were restored with the VM off.

### Two-volume RAW capture on Server 2025

After [aed5741](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/aed574191871d11dab64805b2b19ebf179a625a8), the owner extended the scope to broader Windows compatibility and multi-volume consistency. Follow the [two-volume procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#two-isolated-volumes). Restrict driver installation and execution to the disposable source. Use fresh identities and per-release OS children on the private switch. The original disks of both guests were off and matched all four prior SHA-256 values before starting. The older evaluation media are staged. There is no qualification claim for those releases yet.

- The x64 filter now targets KMDF 1.19 with the WDK's down-level zeroed NX pool wrapper. It retains the single-target build and adds an optional pair of exact bindings. Each has its own ring, owner and control device. Duplicate, partial, wrong GPT, swapped PnP, wrong OS and wrong hash attempts all stopped before registration.
- Windows Server 2025 Standard Core 26100.32230 booted under one-boot standard Driver Verifier with only the lab binary selected. The guest signature was valid. Eight present volume stacks were inspected and only X and Y carried the driver. The service, signing key and trust entry are guest-only.
- All 16 control and RAW cases passed, then five more repetitions of all 16 passed, with no skips. These included a distinct owner per device, reversed write order, ring loss on either side, continuation of local I/O and refusal to accept a surviving leg. Three fresh trials recorded 12 application transfers each. Both durable paused inputs reopened at the independently derived positions 60 and 65 in every trial. The extra credit opening statement makes the cursors intentionally unequal. All 375 records matched. The post-run check found no dump, unhealthy disk or relevant guest event.
- [FrozenPair](../internal/continuousrepl/frozen_pair.go) checks a common job, epoch and Pause generation, distinct volume identities and exact individual positions. Hold the writer frozen throughout the source, target and repeated source observations. The caller must also validate both image digests and the application invariant. One lost reply, a new write under Pause or a changed generation invalidates the pair. All 100 ordinary Windows replication tests passed with the race detector, including four new paired cases. Vet passed. The tagged driver binaries were built on DESKTOP and ran only in the disposable lab.

The first NTFS invocation reused a file fixture for both flush cases. The second correctly rejected the occupied path. Require a new trial ID per file test. Record the separate NTFS, receiver and older Windows results before extending any claim. Leave the receiver free of the filter. Keep the existing replication methods, Pause semantics and Windows release gates unchanged. Do not activate, cut over or release the prototype.

### Concurrent Pause and delayed replies

After [e736390](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e73639090335ab9c716ad6ac85469821d1d74a24), a separate Windows race-detector run held replies while another goroutine issued Pause and Resume. The [committed receipt checks](#receipts-that-arrive-after-pause-and-resume) also cover a restart and the [two-guest exchange](#two-guest-receipt-checks). The experimental engine remains inactive. All original job types and their Pause behavior are unchanged. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278688182) passed on e736390. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151615619977) ran all 96 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The [separate-process sender](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151618084330) and [paired loopback and recovery tests](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151618084534) passed in the Windows application groups. Their nine skips included four QEMU cases and a LocalDB migration that passed in the [disk tests](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151615619554) and [SQL job](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151615619615). Two optional sample writers were off and the headless printing case had no Chromium executable. The [striped-volume case](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151618084301) skipped when Windows declined the virtual disk conversion. It remains outside the single-partition qualification.

The SQL practice case that failed twice on the prior revision passed on the first attempt in both [Chromium](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151615619624) and [Edge](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49278687975/job/151618084371). Each browser completed all 96 checks in that group. The PR merge included the same UI and practice test files as the base branch.

A temporary Go test overlay outside the checkout ran identical scenarios with the earlier sender at 2e119e9 and the corrected sender at e736390. These are supplemental results, separate from CI. The producer queued 17 records and held the first, fourth or eighth reply. Each hold spanned one, two or four Pause and Resume cycles. Each Pause admitted two more records while the delivery callback waited. The 27 scenarios on each revision used the three senders with all nine combinations. The corrected run covered 63 Pause and Resume cycles and 585 changes.

| Sender | Earlier revision | Corrected revision |
| --- | --- | --- |
| Single record | All nine attempts confirmed the original 17 records across Resume. | Nine passed. Only earlier replies counted. |
| Rate limited | All nine attempts counted the held record before stopping. | Nine passed. The held bytes counted as attempted only. |
| Grouped | Nine passed. | Nine passed. The retry preserved the group boundary. |

The corrected sender withheld each late receipt, reopened both journals and retried the same record or group. Each retry returned the original receipt. The reconstructed image and cursor matched, the source had no remaining backlog and a further reopen sent nothing. Neither comparison reported a race or a skip. This is a delivery-order check on synthetic data. No volume driver or production listener was involved.

Both Server 2025 guests on DESKTOP remain off with the original disks verified and Secure Boot on. No test disks are attached. The next production decision requires workload-specific recovery objectives, independent storage and broader Windows and application qualification. Keep [#911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) in draft. No release or cutover. Verify Windows publication and the updater before any release documentation or media.

### Receipts that arrive after Pause and Resume

The [single-record sender](../internal/continuousrepl/pump.go) could accept an old reply when a complete Pause and Resume occurred during the exchange. By the time it checked the current state, the source was running again. Both regular and rate-limited delivery reported success. The grouped sender already checked the Pause generation.

The single-record sender now compares the generation it started with under the journal lock when selecting each record and again when committing the receipt. A changed generation returns `ErrPaused`. The source retains the unconfirmed record for a new delivery attempt. The receiver can confirm a duplicate without appending it. The sender holds no journal lock during the exchange. The driver, stored data, wire format, manual queue API, scheduled jobs and existing product Pause behavior are unchanged.

#### Reproducing the late reply

- The [ordinary and rate-limited regression](../internal/continuousrepl/pump_test.go) failed on both old paths. The target committed one record. Both endpoints paused, another record arrived during Pause and both resumed before the reply reached the sender. After the fix the rate-limited sender charged five attempted bytes, confirmed none and kept both records outstanding. Both endpoints reopened at generation two. Retrying the duplicate and the captured write reproduced the expected image.
- The [paired loopback test](../src/app/continuousrepl_test.go) held a real reply from the authenticated test receiver. A local Go overlay using the prior sender and queue files from 2e119e9 reproduced the erroneous one-record confirmation. The new sender reported zero confirmations. Reopening left the source at 95, the receiver at 96 and captured input through 97. The retry returned the same receipt without changing the receiver. After sending the next record and reopening again, both ended at 97 with no remaining backlog.

#### Verification on DESKTOP

Windows Go 1.20.14 with race detection passed 96 ordinary core tests, eight pairing and protocol tests and 11 existing Pause or rollback tests in each of two shuffled orders (909 and 911). None skipped. The two focused tests also passed ten times each with race detection, five runs at each of one and two logical processors. The untagged Windows core covered 89.7% of statements, including every statement in the new generation checks. Go vet passed for both Windows amd64 and Linux amd64.

The guest tests used a separate Windows user-mode test executable. No driver or tagged volume test ran on DESKTOP. The earlier volume-driver measurements below predate the sender change.

#### Two-guest receipt checks

Each of the four trials used [the paired process test](../src/app/continuousrepl_process_test.go) with [independent receiver verification](../src/app/continuousrepl_lab_test.go). The source sent 64 overlapping 256-byte changes to a 4 KiB synthetic image, starting at cursor 500. The first sender exited after the receiver committed record 16. The receiver reopened and dropped the first duplicate reply. The next attempt recovered it.

The restarted source sent a batch of eight. It confirmed 17, held the receipt for 18 and paused the source and then the receiver. It resumed the receiver first. The old delivery attempt returned `ErrPaused` with one confirmation. A rate-limited retry required the identical receipt for 18 and confirmed the seven outstanding records. Both endpoints reopened at generation two, with the source caught up to the last receipt. A separate reconstruction used each sequence number as the byte value and wrote it at 61 times the sequence modulo 3,841. All eight reports matched its SHA-256 and cursor 564.

| Trial | Start | Source process | Receiver process | Paired trial |
| --- | --- | ---: | ---: | ---: |
| 1 | Fresh disks | 24.182 s | 24.939 s | 27.254 s |
| 2 | Same boot | 10.032 s | 10.715 s | 11.502 s |
| 3 | After both guests shut down and restarted | 28.294 s | 28.499 s | 31.102 s |
| 4 | Same second boot | 38.270 s | 38.905 s | 39.721 s |

Paired time runs from setup of the temporary guest firewall rule through both result checks. It excludes guest startup, cleanup and disk hashing. These times describe the fixture only. Every trial used new journals and fresh pairing. The second boot reran the experiment with fresh inputs. During each trial the restart checks independently reopened the existing journals.

PowerShell initially returned the two original disk records as a nested array. The preflight stopped while both machines were off. Reading the original array directly preserved the exact slot and identity checks. An early PowerShell Direct connection to the destination failed during startup. It succeeded on retry without an access or network change.

Both disposable guests kept Secure Boot on, one private adapter and no driver. Each test wrote its journals to a disposable OS disk. The separate data disks remained RAW. After checking that the temporary receiver was closed and its rule removed, both machines shut down cleanly. All four original disk identities, slots and hashes matched. The two temporary OS children and two empty disks were removed after detachment. Keep the engine inactive. This trial covers the sender and receiver. It does not extend the filter measurements to a new workload.

### Offline SQLite replay and guest restoration

After [2e119e9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2e119e9f597165ec70933ee5bf05f1a84d95bee3), the [offline SQLite handoff](CONTINUOUS_REPLICATION_VOLUME_LAB.md#offline-sqlite-handoff-rehearsal) passed on both database layouts. Both disposable guests are now restored and off. Production SIMM continues to use the existing scheduled, file, journal and disk methods and their original Pause behavior. Only the disposable source ran the experimental volume filter. The paired transfer, durable queues and replay run in user mode. The receiver needs no filter for this exercise. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472142) passed on 2e119e9. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151566679125) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The [first Chromium run](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151566679280) and [second attempt](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151578072195) read empty SQL details in the practice migration test. That case passed in [Edge](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151569296297) and on the [third Chromium run](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151586924806) at the identical merge revision. The test, application HTML and practice files matched the base branch. The focused case passed 11 times on Windows Chrome. Two attempts to reproduce the problem locally stopped before the practice case. First the display used Eastern time for a fixed UTC expectation. Then the browser used UTC while Node read the scheduled hour in Eastern time. With UTC confined to both test processes, all 96 checks in group 3 passed on Windows using Node 22, Playwright 1.58.2 and Chromium 145. No UI sources or browser assertions changed. The cause of the empty SQL details remains unconfirmed.

Before the late-reply fix, the Windows Go 1.20.14 race detector on DESKTOP passed all 95 ordinary stream tests, eight paired or protocol tests and 11 Pause and rollback tests. Both packages ran in two shuffled orders with seeds 909 and 911, no lab tags and no skips.

| Layout | Source stop to verified 96 | Receiver restart check | Receiver stop to verified 97 | Source restart check |
| --- | ---: | ---: | ---: | ---: |
| Contiguous | 142.700 s | 13.935 s | 87.579 s | 6.778 s |
| Fragmented | 159.763 s | 11.089 s | 100.336 s | 5.829 s |

The application committed transfer 65 after the frozen point at 64. Every continuation used a private database on the guest OS disk. Each guest ran alone with no driver, test signing, active Verifier or listener. No service or boot target was switched.

The directional times include the previous shutdown request, guest startup and verification. Each direction had a 600-second limit. Both layouts used the same shutdown clock and ran sequentially. The separate restart check columns measure the verification operation on a freshly booted guest, excluding that startup.

#### Boundary and failure checks

- The first receiver preflight stopped because PowerShell Direct carried a digest as a value with remoting metadata. The original record was preserved. The supervisor required the source guest identity and compared the returned value with the recorded stop log, retained seal and both guests’ inventories. Subsequent steps used the locally measured seal digest. The receiver had not opened a writable copy. The original stop clock continued through the correction.
- With the source off, the receiver recreated 65 from 64 and required exact stopped-source bytes before committing 66 through 96. After a separate cold boot it replayed all 31 transfers and matched the saved database.
- Only a 2,108-byte sequence of numbers and digests per layout came back. Independent comparisons verified the binding to the original seal, each sequence number, every cumulative hash and the final database digest at 96. It contained no database pages or SQL.
- With the receiver off, the source started from an untouched 65. It matched every intermediate digest on its copy before committing 97. Following another shutdown and boot it reconstructed the complete private state and matched 97. All 35 source and 22 receiver application files kept their original hashes after continuation and after independent restart verification.

The fixed application knew how to repeat the transactions. Transfer 65 required explicit application replay. The test cannot recover unknown writes from digest records. Neither zero loss nor a production recovery time has been established.

#### Scope of the qualification

The Windows app groups skipped two sample writers, four QEMU cases, a Chromium print case, LocalDB migration and one [striped dynamic volume test](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151569296102). The Windows runner declined conversion of a virtual disk to dynamic. [LocalDB migration](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49264472062/job/151566679295) passed in its own job. No claim about striped dynamic volumes follows from the marked NTFS partition.

| Check | Observed result | Limit |
| --- | --- | --- |
| [One hour with a delayed receiver](#one-hour-of-delayed-receipts-and-repeated-pressure) | 28,800 writes and 7,200 flushes. Receipt age was 0.971 s at p95 and 9.641 s at worst. Local Pause took 1.6 ms, paired Pause 4.665 s and drain 734 ms. | The fixed rate and disk placement matter. Earlier trials that missed limits or logged storage errors remain excluded. |
| [Source guest power interruptions](#recovered-bytes-after-three-power-interruptions) | Three fresh starts rejected the stale receipts. Verified local recovery took 92.465 to 95.678 s. | The lost operation history still required a new baseline. The host and physical storage stayed powered. |
| [Cold verification](#recovery-file-publication-and-separate-cold-starts) | Both sides matched 399 distinct retained files. All 11 NTFS replacements stayed paused at zero. | Earlier exclusions and disputed flushes still stand. Correct final bytes cannot validate an unknown intermediate write. |
| [Application recovery](#direct-transfer-after-a-gap-and-sqlite-recovery) | Contiguous and fragmented SQLite files each matched the initial and frozen snapshots. The receiver independently checked 49 states and next commits per layout. | One cooperative application, one marked source partition and a supervised single-writer handoff. |

#### Restored state on DESKTOP

On December 14 the operator rechecked the three installation records and all six source volume stacks. The source still had no filter, test signing or Verifier on the last boot. All 38 source writer files matched again after the return. Both guests shut down cleanly. The extra source OS layer was detached only after verifying its parent. All four original disk identities, controller positions and SHA-256 values matched the pre-test inventory. Both guests have Secure Boot on, one private adapter, automatic startup disabled, no attached media and no checkpoints. Only the five detached test disks were discarded after verification. BUILDVM01 stayed up. No driver service or installed driver file was present on DESKTOP.

Keep [#911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) in draft and the engine inactive. Use fresh media in the disposable guests for future driver work. Before integration, agree on production backlog and recovery objectives. Test independent storage failure, additional supported Windows versions and multi-volume applications, and qualify distribution and signing for the provider. A real cutover needs separate authorization. Keep the Windows build, validation, signing, publication and updater verification ahead of any related README, tour, screenshots or demo.

### Recovery file publication and separate cold starts

After [92852f5](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/92852f5ba6092709c4c295742c9e3419cf6ae149), the [receiver publication test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#receiver-exit-during-recovery-file-publication) closed a gap in staging. The old code created the final directory before writing the first of four files. An interruption could leave an incomplete set at the intended destination and block a retry. The receiver now writes a unique sibling, syncs and closes the files, checks the exact inventory and bytes, then renames the directory once. The [Windows move](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-movefileexw) uses write-through without replacement or cross-volume copying. The [first UI group](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49258684886/job/151546954604) failed the existing Follow log assertion in scripts/test_workspace.cjs. That test, the application HTML and the CI workflow were unchanged from the preceding green revision. The equivalent [Windows Edge check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49258684886/job/151549043349) passed. The [retry](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49258684886/job/151558036864) passed the same navigation and clipboard case on the same PR merge revision. There was no UI or test change. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49258684886) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49258684798) passed on 92852f5. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49258684886/job/151546954404) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

#### Process exits during publication

Only the driver-free receiver ran this test. The source was off. Each run began with a copy of one of the four closed transport journals and the independent pin. No files from the previous reconstruction or replacement were needed. The paired executable compiled and passed static checks. The updated publication path ran against the saved received histories, without retransmitting them.

| Paused records | Exit after each file | Exit after rename | Conflicts refused | Test time |
| ---: | ---: | ---: | ---: | ---: |
| 206 | 4 | 1 | 3 | 6.41 s |
| 213 | 4 | 1 | 3 | 4.23 s |
| 214 | 4 | 1 | 3 | 4.13 s |
| 218 | 4 | 1 | 3 | 4.81 s |

Every exit before rename left the final path absent. Retrying from the journal recovered all four inputs without touching the abandoned subset. A completed directory survived a process exit and refused replacement. Changed descriptor bytes, extra files and competing paths all stopped publication. The competing file survived. No test produced a new seed receipt. All 28 original files, 981,331,327 bytes, retained their hashes. Physical storage power loss remains untested.

#### Independent reopens

The source filter and temporary trust were removed. All three installation records and six volume stacks were checked. Both guests shut down cleanly. The receiver started first with Secure Boot on and its data disk still RAW. The source then started with no test signing, Verifier or filter. Each ran alone. There was no active listener or shadow storage association on either boot.

| Guest | Distinct retained files | Bytes | Result before and after replay |
| --- | ---: | ---: | --- |
| Receiver | 108 | 3,413,167,288 | All matched |
| Source | 291 | 244,260,601 | All matched |

The 402 inventory entries covered 399 distinct files. Three rejected source writer files also appeared in the independent file check. All three repeated entries agreed. The comparisons used path, length and SHA-256 before shutdown, on the new boot and after inspection.

- The 14 ordered trials reopened through 69,120 records with the original chain per stream. This includes the rearm, pressure, one-hour and excluded timing trials. All earlier timing and storage errors still count against qualification.
- All three interrupted power cases kept their 13 evidence files. The two interrupted batches reopened on copies. Their two replacement streams retained final Pause and distinct identities. There was no use of an old receipt to resume a failed capture.
- All seven original NTFS replacements and all four paired recoveries reopened at zero. Source receipt checks rejected the old identities. All four file transport journals remained paused at their separate final cursors. All 38 original marked files matched the expected byte patterns. Two excluded mixed writers retained 51 and 302 unsealed records. The conflicting cached writer still had no journal or seal.
- In each SQLite layout the receiver opened 49 independent database states at transfers 16 through 64 and checked each next commit through 65. Both read-only NTFS images detached with unchanged hashes. Reopening the recovered databases reproduced 48 after rollback of the interrupted transfer 49. Both frozen copies ended at 64 and both original writers at 65. Both sides retained Pause generation five at their respective final cursors. Three disputed flushes remain excluded.

Next rehearse a supervised offline continuation and return on separate database copies, verify each direction after another boot and restore the original guest configurations and disk hashes. Keep the draft inactive. Neither these tests nor the fixture thresholds qualify independent hardware, physical power loss, general application consistency, production recovery objectives or cutover.

### Direct transfer after a gap and SQLite recovery

After [28b68c9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/28b68c9607f7ddd087b66548a00c5e249c8c83bb), four new NTFS replacements reached the isolated receiver through the [paired Windows test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#direct-transfer-of-ntfs-recovery-files). Only the disposable source ran build 027 under targeted Verifier. The driver stayed off the receiver, DESKTOP and CI. All four capture gaps were deliberate. Each old journal remained unsealed and unusable. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49254291322) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49254291252) passed on 28b68c9. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49254291322/job/151532003983) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

#### Recovery after a lost transport receipt

The supervisor shared the expected lengths and SHA-256 values. The source sent the four files themselves over the private authenticated connection. Both sides refused movement while paused. The sender discarded the first verified receipt, forced a reconnect and reopened with zero records applied. Each receiver recognized exactly one retry. Both sides reopened at final Pause generation three with matching order and content. A transport receipt confirms only the file transfer.

| Source exercise | Old cursor | Pages reread | File bytes | Records | Attempts | Socket bytes sent | Socket bytes read | Sender seconds | Receiver seconds |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Withheld intake | 6 | 53 | 3,372,053 | 206 | 207 | 4,764,409 | 46,496 | 24.229 | 24.847 |
| Interrupted admission | 3 | 54 | 3,479,924 | 213 | 214 | 4,919,016 | 47,994 | 27.134 | 27.840 |
| Forced saturation | 3 | 51 | 3,493,131 | 214 | 215 | 4,938,689 | 48,207 | 24.798 | 25.527 |
| Stopped consumer | 3 | 53 | 3,568,105 | 218 | 219 | 5,042,485 | 49,063 | 26.525 | 27.051 |

The four trials delivered 13,913,213 bytes in 851 records over eight connections. No scratch disk I/O or virtual storage errors occurred during file transport. Each guest refused 27 malformed identities or input descriptions, a reversed chain that produced the same bytes, each of 160 individual header edits, changes to each file and two wrong sizes. After the first two trials the [size check](../tests/volumelab/transfer_windows_test.go) gained a minimum of two records so the reconnect must precede the final delivery. Both guests passed the added boundary cases and repeated the paired test with the final code for the last two rows.

The receiver independently rebuilt each 234,881,024-byte partition and its marked file. All four digests matched the locked source. Eight altered reconstruction inputs failed per trial. Omitting the last marker produced no receipt even after reopen. Only then did the supervisor return the 36-byte volume proof by PowerShell Direct. It matched only the fresh seed. The new journals stayed paused at zero.

#### Application recovery on the same build

A separate [SQLite exercise](CONTINUOUS_REPLICATION_VOLUME_LAB.md#exiting-with-a-retained-delivery-group) used contiguous and fragmented files on the source. An application write reservation and VSS established both the seed at 16 and the frozen state at 64. All four snapshots reported nine stable writers. In both trials a dirty transfer 49 was interrupted. The paused receiver recovered exactly 48 before the writer could restart. Both queue owners exited with code 79 at their respective interruptions. The witness was checked before repeating the complete withheld group. All nine invalid final witnesses failed.

| File layout | Paused prefix | Pause | Receiver verified before restart | Held records | Final cursor | Clean database states observed | Disputed flushes excluded | Age of 64 at confirmation |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Contiguous | 355 | 383 ms | 3.520 s | 14 | 697 | 48/48 | 2 | 13.406 s |
| Fragmented | 385 | 363 ms | 3.020 s | 16 | 745 | 48/48 | 1 | 13.439 s |

Both sides resumed at generation four and reopened paused at five. Each recovered database matched the frozen image at 64. The original source continued through 65 after thaw. Delivery excluded 65. The database comparisons do not certify the disputed flushes. Both fresh application runs kept the receiver scratch disk unwritten. The two snapshots per trial and the temporary guest shadow storage association were removed.

#### Evidence before shutdown

The four transfers and reconstructions retained 84 files. All corresponding inputs and proofs matched across both guests. The two application trials retained 57 files. The independent [source inventory](CONTINUOUS_REPLICATION_VOLUME_LAB.md#final-writer-inventory) compared all 38 marked files, 4,980,736 bytes, including excluded writers. No excluded attempt becomes a success because its local data survived.

Next remove the guest driver, temporary trust, test signing and Verifier settings. Check all retained evidence on separate cold starts. Complete the offline SQLite rehearsal on copies only, then verify both original VM configurations and all four original disks. These are opt-in lab results. Production activation, real cutover, release, independent hardware and general application recovery remain unqualified. Existing methods and Pause are unchanged. Follow Windows release verification before any tour, README, screenshot or demo work.

### Disk attribute reads and rejected capture windows

After [b7e7bd9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b7e7bd9f459c8506e497d8c272efee31c5b839fc), a mixed NTFS recovery run on lab driver 026 stopped on a disk attribute read after 51 acknowledged records. The writer finished locally. No final image, replacement or receipt was published. The [new query check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#disk-attribute-query-during-ntfs-capture) reproduced the loss on 026 and verified a narrower rule on 027 in the disposable source. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49248919975) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49248919927) passed on b7e7bd9. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49248919975/job/151513852175) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

#### What stopped the original run

The ordinary file check reported a mismatch. An independent comparison found one 4 KiB page at offset 4,096. The recovery writer deliberately sets this page before the mixed workload. The [recovery-specific check](../tests/volumelab/marked_loss_windows_test.go) located the unique marked fixture in the measured seed. Replaying the 51 records recovered that first marker. All 131,072 final file bytes matched the interrupted workload. Neither the ordinary file nor a completed recovery file matched. The paused input refused publication and all five files kept their hashes. This trial remains excluded.

On 026, Windows returned the expected 16 bytes with version 16 and the filter reported unsupported control 0x700f0. Build 027 forwards the [documented read](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ni-winioctl-ioctl_disk_get_disk_attributes) without affecting capture only for minor function zero, no input and one SDK result buffer of exactly 16 bytes. It never inspects returned data. The test did not issue a setter. Only the disposable source's marked volume had the test filter. Driver Verifier targeted that driver alone.

- All 32 exact queries left the log unchanged across four modes. All seven unexpected requests stopped capture, including five accepted by Windows.
- In three fresh full-ring trials, 273 file writes produced 294 observed volume writes each. The exact query preserved the map under lock. An oversized result buffer made it unusable at the same count. The original loss remained visible.
- Two complete sets of cached, mapped and overwrite writers passed the query check. Each run reproduced all six intended states at flushes, the entire 224 MiB partition under lock and the reopened file. No transient overwrite value appeared in the block trace.

#### Two excluded cached trials

One monitored seed saw a delayed 4 KiB paging write after two quiet intervals. The reader exited before the writer started. Its file was unchanged and it had no journal, receipt or seal. All file modes now wait for three consecutive quiet intervals while disarmed. Both monitored scans still have to pass on the first attempt.

Another cached run passed that preflight and the query but a paging write arrived during one unfinished flush. The filter stopped after 15 reserved slots with zero acknowledged. The [independent check](../tests/volumelab/ntfs_windows_test.go) matched all 131,072 final file bytes and verified no journal or seal. Reads, acknowledgment, marking, sealing and restart failed. The original conflict remained until reset. A fresh trial used a new file and seed.

#### Change maps and remounts

Both builds passed the independent invalidation, owner exit and reset checks. The stale command failed even when both epochs recorded the same number of attempted writes. A real remount after [locked recovery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#limits-of-a-locked-ntfs-restart) still invalidated capture. Each case compared all 234,881,024 bytes under lock, refused further consumption after remount and required a fresh monitored baseline before starting the short writer. No old history could be published. The two builds gave the same counts in these six successful trials.

| Build and writer | Changed pages | Unrecognized controls on remount | Writes after new seed | Paging writes | Payload bytes | Volume flushes | Matched file states | Transient overwrites |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 026 and 027 cached | 29 | 4 | 35 | 28 | 217,088 | 16 | 6/6 | 0 |
| 026 and 027 mapped | 29 | 4 | 27 | 20 | 180,224 | 16 | 6/6 | 0 |
| 026 and 027 overwrite | 29 | 4 | 35 | 28 | 217,088 | 16 | 6/6 | 0 |

No Hyper-V storage error counter increased during the six repeat map and remount checks. These totals cover both OS layers and both virtual scratch disks.

#### Replacement after loss on the mixed writer

A strict live run on 027 acknowledged 302 records before the writer exited. It never encountered the required fault. The reader exited unsealed. [Owner loss](CONTINUOUS_REPLICATION_VOLUME_LAB.md#inspect-an-excluded-live-reseed) prevented receipt, restart and publication. The 302 records and all file bytes were verified separately. This attempt does not count as recovery.

The separate [delayed reader](../tests/volumelab/resync_windows_test.go) waited for the first writer page at offset 16,384 to reach durable input. It then stopped consuming at five acknowledgments. Outstanding records rose from one to 256. The driver refused the next read before the independent writer exited. All 108 writer updates finished locally. A separate live trial permitting concurrent ordinary flushes stopped on a paging write during a flush after 276 acknowledgments.

| Driver build | Source workload | Loss | Last slot consumed | Last durable input | Observed writes | Changed pages | Reread bytes |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: |
| 026 | Filled ring | Full | 3 | 3 | 487 | 53 | 217,088 |
| 026 | Interrupted journal | Full | 3 | 3 | 489 | 51 | 208,896 |
| 027 | Filled ring | Full | 3 | 3 | 487 | 53 | 217,088 |
| 027 | Interrupted journal | Full | 3 | 3 | 492 | 55 | 225,280 |
| 027 | Live with parallel flushes | Conflict | 276 | 276 | 213 | 53 | 217,088 |
| 027 | Stopped reader | Conflict | 3 | 3 | 213 | 53 | 217,088 |
| 027 | Live, consumer held | Full | 5 | 5 | 213 | 51 | 208,896 |

Each of the seven [replacements](CONTINUOUS_REPLICATION_VOLUME_LAB.md#replacement-after-a-capture-gap) reconstructed all 224 MiB. The source reread 369 pages in total and compared every byte to an independent full read under lock. PowerShell Direct relayed four checked inputs for each trial. The driver-free receiver independently matched each partition and file, rejected eight invalid inputs per trial and refused a receipt for a missing marker before and after reopening. Only the 36-byte seed receipt returned. The old stream could not use it and the new one stayed paused at zero. The two interrupted inputs remained unrecoverable. The host recorded 119 files before the cold checks. No virtual storage error count rose during the repeat recovery series.

Next, test a paired transfer of the reconstruction inputs without using the host to relay volume bytes. Exercise a real SQLite freeze with a terminated writer, preserve the interrupted receiver group and check the application history. Require independent cold checks of all evidence, removal of the driver and temporary trust, and restoration of the original guests. The engine stays inactive and existing methods and Pause remain unchanged.

### Recovered bytes after three power interruptions

After [67852fd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/67852fd5f396788cc8f643dd7260cc2f308cb7af), the three [interruption cases](CONTINUOUS_REPLICATION_VOLUME_LAB.md#partial-receipts-and-interrupted-admission) all reached verified local recovery within ten minutes. The receiver stayed off. Each restarted source had a fresh, empty driver instance. It refused the previous receipt even with the current sequence and epoch. The first case also refused the previous instance at a matching dirty-write count. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49245537064) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49245536733) passed on 67852fd. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49245537064/job/151502504803) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

| Interruption | Withheld driver receipt | Time to verified guest recovery | Original evidence files | Result |
| --- | ---: | ---: | ---: | --- |
| One flushed block | 1 | 94.101 s | 1 | Pass |
| Group committed with two driver receipts | 3 | 92.465 s | 6 | Pass |
| Third callback of the next group | 6 | 95.678 s | 6 | Pass |

The host verified the temporary disk chain, the process, driver and witness hashes and the withheld command before each interruption. The times include Hyper-V startup, identity checks and verification of the recovered bytes. Both group times include creation of the new paused stream. Each original five-record prefix stayed unsealed. An interrupted second group had a zero publication head and was unusable even though the first five frames remained readable.

A prior attempt stopped before any interruption. PowerShell had serialized a remote boot time with session metadata. The shutdown guard rejected the record. Its process then exited. The guest stayed on the same boot and the checked command was retained. The supervisor now requires the UTC timestamp to round-trip exactly. We rebooted the disposable source under the same targeted Verifier and used a fresh trial. No recovery time or pass is credited to that attempt.

All 54 earlier source files kept their hashes after the first power interruption. The five files of the first paused replacement also kept their hashes across the next interruption. This measures guest power loss on one physical host. It cannot demonstrate physical storage power-loss durability.

#### Fresh delivery from the recovered source

Each [replacement](CONTINUOUS_REPLICATION_VOLUME_LAB.md#replacing-the-interrupted-range) used the actual 16 KiB read under lock before any control write. The same local bytes were independently checked after recreating the withheld slot. The reader reset the flush counter, used a fresh stream and sealed four new writes and a flush in one group. Either stale baseline would have produced a different final image. The missing operation history could not be restored.

| New stream after interruption | Source delivery time | Receiver time | OS VHDX writes in bytes, source and receiver |
| --- | ---: | ---: | ---: |
| Partial driver receipts | 0.774 s | 1.157 s | 303,104 and 233,472 |
| Interrupted input commit | 0.791 s | 0.974 s | 1,933,312 and 286,720 |

After another boot all ten paused files retained their original hashes. In each case the receiver verified a fresh seed over the authenticated connection. The sender lost the first receipt, reopened without advancing and received five confirmations in six attempts. Both sides reopened with final Pause at generation three. The two final images and starting seeds were identical across the runs. The two chains were distinct. The seeds, seals and input heads stayed unchanged through delivery. Neither guest wrote to its scratch disk during transfer and no virtual storage errors were recorded. Delivery time is separate from local recovery.

#### Offline SQLite rehearsal

The paired [handoff test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#offline-sqlite-handoff-rehearsal) and the volume reader compiled for Windows x64 and passed static analysis. Both disposable guests ran the return-record checks. Each rejected 2,108 individual byte edits with recomputed file hashes, all 31 incomplete prefixes, reordered records, a different binding, wrong length and 21 invalid histories even after recomputing both the inner chain and outer digest. The return record carries only sequence numbers and digests. It cannot regenerate unknown transactions.

The rehearsal still needs a fresh, fully verified SQLite point and verification that only one guest can run the rehearsal at a time. Require exact agreement at 65 before advancing a private receiver copy through 96. Then replay only known test transactions in a private source copy and verify 97. Preserve the original 64 and 65 images. A digest comparison alone cannot establish that the other guest is off.

Next, check the NTFS remount, rebuild after a capture gap and verify the SQLite history. Require cold checks on both guests, removal of all temporary driver trust and restoration of the original disk hashes and firmware. Keep the existing replication methods and Pause behavior unchanged.

### One hour of delayed receipts and repeated pressure

After [111c40e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/111c40e60b9662cc003974cfad779f918dde3c74), the one-hour workload delivered 36,000 records in the disposable pair. Receipt age was 0.971 s at p95 and 9.641 s at worst. The writer took 3,610.169 s. Final drain took 734 ms. The sampled peaks were 92 unconfirmed records and 6 occupied driver slots. Both [pressure runs](CONTINUOUS_REPLICATION_VOLUME_LAB.md#temporary-pressure-and-an-hour-of-intake) and the hour run met the published lab limits and reopened at final Pause on both guests. This covers 42,000 records including the previously reported run 10. Cold checks remain separate. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49241015479) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49241015447) passed on 111c40e. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49241015479/job/151487352361) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

Run 11 used a 1 MiB input journal and retained a full hour on the receiver. Run 12 repeated run 10 with the shared group commit code. Its 320 KiB journal refused 40 attempts before the callback. Each delivery used two connections, with the held receipt discarded and an exact retry after Resume. All twenty delivery attempts during paired Pause were refused in each trial.

| Run | Confirmed records | Sampled peak backlog | Records admitted while paused | Local and paired Pause | Receipt age p95 and max | Drain | Result |
| --- | ---: | ---: | ---: | --- | --- | ---: | --- |
| 10 | 3,000 | 84 | 25 | 2.3 ms and 4.622 s | 0.912 s and 9.628 s | 450 ms | Pass |
| 11 | 36,000 | 92 | 37 | 1.6 ms and 4.665 s | 0.971 s and 9.641 s | 734 ms | Pass |
| 12 | 3,000 | 92 | 25 | 1.1 ms and 4.618 s | 0.899 s and 9.560 s | 585 ms | Pass |

| Run | Intake batches | Delivery groups | Socket bytes sent and received | OS VHDX write bytes, source and receiver | Pending driver slots at busiest sample |
| --- | ---: | ---: | ---: | ---: | ---: |
| 10 | 611 | 597 | 18,631,314 and 130,444 | 122,570,752 and 38,062,080 | 17/256 |
| 11 | 7,266 | 7,186 | 223,146,248 and 1,540,492 | 1,146,657,840 and 3,867,884,448 | 6/256 |
| 12 | 602 | 587 | 18,627,604 and 128,302 | 129,894,400 and 36,481,024 | 17/256 |

| Run | Physical bytes written on source SSD | Source HDD | Receiver HDD | Peak test private MiB, source and receiver | Virtual storage errors |
| --- | ---: | ---: | ---: | ---: | ---: |
| 10 | 166,946,816 | 508,219,392 | 59,557,888 | 78.13 and 48.16 | 0 |
| 11 | 1,636,886,528 | 1,696,894,976 | 6,750,564,864 | 80.31 and 47.08 | 0 |
| 12 | 167,598,080 | 18,067,456 | 58,939,392 | 73.89 and 47.39 | 0 |

| Run | Records over 5 s | Held through | Observation of paired Pause | Refused attempts | Blocked intake time | Writer time |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 10 | 66 | 102 | 4.001 s | 48 | 1.613 s | 302.927 s |
| 11 | 65 | 102 | 4.012 s | 0 | 0 s | 3,610.169 s |
| 12 | 62 | 103 | 4.010 s | 40 | 1.233 s | 300.033 s |

| Run | Samples | Lowest free MiB on host and commit reserve | Lowest free guest MiB, source and receiver | Confirmed history bytes |
| --- | ---: | ---: | ---: | ---: |
| 10 | 50 | 1879 and 3794 | 766 and 527 | 12,412,800 |
| 11 | 323 | 1482 and 3507 | 794 and 465 | 148,953,600 |
| 12 | 50 | 5813 and 7963 | 745 and 503 | 12,412,800 |

The p95 and maximum measure from the writer call through observation of the committed receipt on the same guest. Scanning and scheduling time are included. The hour run's slowest record was 98. Its first and last records above five seconds were 98 and 162.

The source scratch accepted exactly 28,800 writes and 7,200 flushes plus the initial seed and flush during the hour. The target scratch had zero writes. The source and receiver OS disks read 7,542,272 and 3,804,078,080 bytes. The receiver's OS disk wrote 3.87 GB while retaining 149 MB of history. These guest disk totals include Windows background I/O. They do not isolate the cost of replication. Physical disk totals include other activity on DESKTOP.

Samples during the hour averaged 11.223 s apart. The largest interval was 13.016 s. Over 3,602.744 s of active source samples the test processes used 176.78 CPU seconds. The receiver used 17.56 CPU seconds over 3,602.744 s of active samples. These process counters exclude the kernel filter's work in other contexts. Sampling can miss short peaks. These results apply to the single, locked 16 KiB fixture with a cooperative writer.

#### Next recovery checks

The reader and paired tests for [fresh delivery from the recovered range](CONTINUOUS_REPLICATION_VOLUME_LAB.md#replacing-the-interrupted-range) and [NTFS remount](CONTINUOUS_REPLICATION_VOLUME_LAB.md#limits-of-a-locked-ntfs-restart) compiled and passed static checks. Neither recovery path has a runtime result at this checkpoint.

- With the receiver off, interrupt the source at the single outstanding receipt and both group boundaries. The original histories must stay unsealed. Compare local bytes before and after the stale-receipt control under the same lock. Measure and save new paused seeds, then deliver both as fresh streams. Include the new paused source in local recovery time and report delivery time separately.
- Do not format the marked scratch partition until the RAW trials are finished. Remount can invalidate a strict NTFS window even after the locked comparison succeeded. Require the old acknowledgment, seal and restart to fail. Verify the independent writer only after a new monitored baseline. Then exercise the full recovery and SQLite cases.
- Keep the filter confined to the disposable source, preserve the existing Pause controls and leave the engine inactive.

### Preparing the source interruption tests

After [2f615f7](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2f615f7d6b717e89afa56b959b6484864d9b1947), the [additional power trials](CONTINUOUS_REPLICATION_VOLUME_LAB.md#partial-receipts-and-interrupted-admission) compiled for Windows x64 and passed static analysis with Go 1.20.14. This checkpoint prepares the tests. At that point the paired hour workload was still running on the preceding build. The new tests had no runtime result yet. The ordinary Windows app suite skipped its striped dynamic-volume shadow-copy case. This qualification covers a single synthetic partition. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49238046827) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49238046768) passed on 2f615f7. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49238046827/job/151477646073) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

Both new cases use the actual paused input journal and a ten-record local workload. A kernel receipt means the reader consumed a driver slot. It cannot stand in for a receiver acknowledgment. The first interruption leaves three records from the committed group unacknowledged in the driver and five more outside the journal. The second interrupts the next group inside its third callback. Require a zero head and refused reopen in the second case even if all five original frames are readable. Preserve the first journal and its missing seal in both cases.

Each trial leaves the Windows journal handles open. The host must verify the guest, process, command and exported comparison record before interruption. Capture the original file hashes after recovery, reopen only disposable copies and repeat with the peer off after a clean boot. Keep this code confined to the tagged tests.

Finish the ongoing run and repeat the pressure workload with the extracted commit helper. Then verify the single outstanding receipt, partial acknowledgment and interrupted callback on separate source boots. Do not advance to NTFS until the RAW work is finished.

### Temporary pressure on the input journal

After [9d85ac8](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9d85ac879d36abb06b6e5ed24ac7d98478b0891b), a [320 KiB input journal](CONTINUOUS_REPLICATION_VOLUME_LAB.md#temporary-pressure-and-an-hour-of-intake) forced 48 actual reservation refusals over 1.613 seconds of blocked intake. This count includes retries of the same group. Each refusal occurred before the first callback and left the committed head and next driver record unchanged. On admission the reader checked every original slot again and held all receipts through the group commit. In a separate reader-exit check a full journal rejected both records, neither received a driver acknowledgment and the paused prefix remained at one. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49234227146) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49234227303) passed on 9d85ac8. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49234227146/job/151465607448) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The volume driver ran only on the disposable source under Driver Verifier. The same delayed-reply test now had additional sample limits of 200 unconfirmed records and 128 occupied driver slots. Run 10 met those and the earlier timing and storage limits. Both guests independently reopened the exact image and chain with the final Pause in effect. The delivery queue was still 64 KiB. The receiver used no driver and its scratch disk remained untouched.

| Run | Confirmed records | Sampled peak backlog | Records admitted while paused | Local and paired Pause | Receipt age p95 and max | Drain | Result |
| --- | ---: | ---: | ---: | --- | --- | ---: | --- |
| 10 | 3,000 | 84 | 25 | 2.3 ms and 4.622 s | 0.912 s and 9.628 s | 450 ms | Pass |

- The writer took 302.927 s. The reader admitted 611 batches and sampled up to 17 of 256 driver slots in use. The receiver committed 597 groups with 12,412,800 history bytes. The exact retry reached record 102. All twenty Pause attempts spanned 4.001 s. There were 66 records over five seconds. The slowest was 98.
- The source socket sent 18,631,314 bytes and read 130,444 bytes over two connections. Peak private memory was 78.13 MiB on the source and 48.16 MiB on the receiver. In 50 samples the host had at least 1,879 MiB available and 3,794 MiB of commit headroom. Guest minima were 766 and 527 MiB respectively. Shorter peaks between samples may be missed.
- The counters include OS and other physical disk activity. No virtual storage errors were added. The first 16 KiB write and flush initialized the scratch window. A dash indicates no physical flush measurement.

| Run | Counter | Read bytes | Written bytes | Reads | Writes | Flushes |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| 10 | Source OS | 5,017,088 | 122,570,752 | 62 | 12,882 | 6,727 |
| 10 | Source scratch | 41,984 | 12,304,384 | 14 | 2,401 | 601 |
| 10 | Receiver OS | 481,280 | 38,062,080 | 21 | 4,088 | 1,872 |
| 10 | Receiver scratch | 0 | 0 | 0 | 0 | 0 |
| 10 | Source SSD | 6,144 | 166,946,816 | 5 | 20,351 | — |
| 10 | Source HDD | 13,818,368 | 508,219,392 | 567 | 6,374 | — |
| 10 | Receiver HDD | 80,244,224 | 59,557,888 | 2,206 | 6,829 | — |

The next profile uses a one-hour workload with the 1 MiB journal, 160 MiB of retained target history and the same individual receipt limits. Require independent checks after startup. Also require refusal of a stale restart command after source power loss even when its count and current epoch match. No qualification of production workloads or activation follows from this small pressure run.

### Source journal on separate storage

After [3e242c4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3e242c40c16abd576f5491a6989b6491b38241ea), a third physical disk held a new private OS child for the source. Its Windows writes and journals used the SSD. The observed source partition stayed on its original HDD, the receiver wrote to a separate HDD and the parent OS disks still shared storage. The source retained the same filter under one-boot Driver Verifier, and all 15 source files from the five earlier runs matched after startup. Both guests kept their original CPU and memory allocations. The existing build guest stayed up. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49229696107) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49229696148) passed on 3e242c4. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49229696107/job/151450535240) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The [same timing limits](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sustained-delivery-with-a-delayed-receiver) apply to all these runs. Run 8 used immediate admission. The other runs used bounded intake. Both schedules used the same executables and the fixed Pause observation clock. The profiles reused no trial IDs. Both guests reopened each 3,000-record chain independently and all final images matched. Physical counters include other activity. The storage comparison measures these runs together with their OS activity and cache state. It cannot isolate the effect of a single change.

| Run | Confirmed records | Sampled peak backlog | Records admitted while paused | Local and paired Pause | Receipt age p95 and max | Drain | Result |
| --- | ---: | ---: | ---: | --- | --- | ---: | --- |
| 6 | 3,000 | 97 | 40 | 1.8 ms and 4.625 s | 0.936 s and 9.745 s | 639 ms | Excluded |
| 7 | 3,000 | 95 | 40 | 2.6 ms and 4.635 s | 1.294 s and 9.606 s | 1275 ms | Excluded |
| 8 | 3,000 | 102 | 41 | 1.1 ms and 4.882 s | 5.004 s and 10.218 s | 739 ms | Excluded |
| 9 | 3,000 | 95 | 40 | 1.7 ms and 4.696 s | 1.259 s and 9.654 s | 705 ms | Pass |

| Run | Intake batches | Delivery groups | Socket bytes sent and received | OS VHDX write bytes, source and receiver | Pending driver slots at busiest sample |
| --- | ---: | ---: | ---: | ---: | ---: |
| 6 | 624 | 607 | 18,622,698 and 132,583 | 152,104,144 and 41,080,832 | 6/256 |
| 7 | 613 | 594 | 18,609,180 and 129,801 | 421,881,904 and 36,513,792 | 6/256 |
| 8 | 2946 | 663 | 18,678,689 and 144,569 | 1,107,347,456 and 38,860,888 | 6/256 |
| 9 | 628 | 607 | 18,632,569 and 132,581 | 114,557,488 and 38,326,320 | 6/256 |

| Run | Physical bytes written on source SSD | Source HDD | Receiver HDD | Peak test private MiB, source and receiver | Virtual storage errors |
| --- | ---: | ---: | ---: | ---: | ---: |
| 6 | 256,180,224 | 778,682,368 | 69,806,080 | 72.8 and 47.15 | 1 |
| 7 | 510,871,552 | 176,136,192 | 110,221,312 | 77.4 and 46.88 | 2 |
| 8 | 1,439,471,616 | 331,763,712 | 177,833,984 | 77.4 and 45.18 | 0 |
| 9 | 165,065,216 | 989,540,352 | 112,349,184 | 70.14 and 46.87 | 0 |

| Run | Held receipt through | Pause observation | Records over 5 s | First and last late sequences | Slowest sequence | Writer time |
| --- | ---: | ---: | ---: | --- | ---: | ---: |
| 6 | 101 | 4.015 s | 66 | 97 and 162 | 97 | 304.909 s |
| 7 | 101 | 4.005 s | 67 | 97 and 163 | 97 | 300.537 s |
| 8 | 102 | 4.008 s | 151 | 97 and 1311 | 97 | 310.924 s |
| 9 | 103 | 4.010 s | 64 | 99 and 166 | 99 | 306.668 s |

The guest's Storport event 549 recorded opcode 0x83 on LUN 0 during run 6. During run 7 both LUN 0 and LUN 4 reported opcode 0x4D with sense 5/20/00. The [T10 operation table](https://www.t10.org/lists/op-num.txt) identifies the two codes as third-party copy out and log sense. The [T10 additional sense table](https://www.t10.org/lists/asc-num.txt) identifies 20/00 as an invalid operation code. The events do not identify the caller. Keep both exclusions even though both application chains matched.

The same commands appeared on the driver-free receiver at about five and eleven minutes after startup. The first source boot also showed both patterns. These similar times do not explain their origin. Run 8 missed the five-second p95 limit by 3.924 ms. Run 9 cleared all short-run requirements, including zero new storage errors and no writes to the receiver scratch disk. Only one of the first nine runs met all the limits. The successful run still had 64 records over five seconds and a sampled backlog of 95. The timing result applies to this workload and disk arrangement only.

#### Restarting capture with a verified seed

The [new source driver command](CONTINUOUS_REPLICATION_VOLUME_LAB.md#restart-after-a-locked-raw-replacement) compares the full change-map sample with the current count and starts a fresh strict capture while holding the same lock. It requires the same live reader, device instance, epoch and a usable gap, with no unfinished I/O. It cannot verify the reader's copy or the volume lock. The original history always stays invalid after a gap.

Only the disposable source used this build, on its synthetic partition under Driver Verifier. The nine direct regressions, read-ahead and owner-loss checks passed. Each of 101 trials observed a real conflict between two 128 KiB writes. All 101 matched the exact changed range and two full rereads, rejected the old receipt and captured the next write and flush in a new epoch.

In 160 separate races after ring exhaustion, 72 writes arrived first. Each invalidated the sampled count even though it changed the same marked page. The other 88 restarts won. Each subsequent write matched the first new record. All final flushes and page reads matched. Ten additional controls forced the two orders five times each.

Two independent paired trials kept an unsealed paused prefix at record 1 and forced loss by filling the ring. In each, the source rejected a changed count with the same bitmap, checked all 16 KiB under the volume lock and restarted at a verified new seed after 259 writes. The measured interval from the start of the changed-page check through rearming was 53.8 and 45.9 ms. The interval excludes overflow and subsequent delivery. Each case captured 48 new writes and 12 flushes. After an interrupted acknowledgment the sender needed 61 attempts for 60 records. Both ends independently reopened paused at 60 with the same chain in that trial. The final bytes agreed across the two fresh epochs. The earlier prefix remained unsealed and non-deliverable. Delivery added no errors to the guest storage counters.

Recheck the evidence after separate cold starts. Exercise real input pressure with a smaller journal, followed by an hour of bounded intake and an interruption while a receipt is outstanding. Keep the experiment inactive outside the isolated tests. All existing replication modes, Pause and release gates are unchanged.

### Bounded intake on two hard disks

After [8b41f5b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8b41f5bd2969048e5810bbb2c6d8fd99c0c8d8fe), the lab reader tried [bounded admission](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sustained-delivery-with-a-delayed-receiver) on the same two HDDs. Each of three fresh epochs delivered all 3,000 records with an exact retry of the delayed group. Both guests independently reopened at the same final digest and Pause. The receiver scratch disk still saw no writes and there were no new virtual disk errors in these three runs. All three missed the receipt age limit. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49226687621) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49226687641) passed on 8b41f5b. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49226687621/job/151440743796) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,715 top-level passes including 8 paired cases and 17 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

Run 3 waited a fresh 200 ms before each Pause check. The twenty checks took 10.570 s including time spent waiting on the queue. Runs 4 and 5 scheduled the same checks from one start time. Both still required at least four seconds of Pause. The grouping rules, timing limits, writer and independent checks were unchanged. A late record below means its sender observed the committed receipt more than five seconds after issue.

| Run | Confirmed records | Sampled peak backlog | Records admitted while paused | Local and paired Pause | Receipt age p95 and max | Drain | Result |
| --- | ---: | ---: | ---: | --- | --- | ---: | --- |
| 3 | 3,000 | 196 | 103 | 151.4 ms and 4.938 s | 15.777 s and 20.964 s | 3723 ms | Excluded |
| 4 | 3,000 | 130 | 43 | 714.1 ms and 4.976 s | 9.633 s and 14.372 s | 1693 ms | Excluded |
| 5 | 3,000 | 128 | 46 | 255.6 ms and 5.213 s | 10.788 s and 14.112 s | 5139 ms | Excluded |

| Run | Intake batches | Delivery groups | Socket bytes sent / received | Peak private MiB, source / receiver | OS VHDX write bytes, source / receiver | Physical disk write bytes, source host drive / receiver host drive |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 3 | 355 | 277 | 18,398,006 / 61,966 | 80.79 / 45.69 | 538,733,288 / 78,412,336 | 866,077,184 / 218,528,256 |
| 4 | 388 | 317 | 18,419,421 / 70,524 | 74.66 / 48.13 | 533,743,736 / 33,478,656 | 681,613,312 / 86,194,176 |
| 5 | 364 | 289 | 18,360,392 / 64,533 | 72.58 / 48.63 | 702,175,624 / 25,802,752 | 1,464,600,576 / 139,094,016 |

| Run | Held receipt through | Pause observation | Records over 5 s | First and last late sequences | Slowest sequence | Ring occupancy at busiest sample | Writer time |
| --- | ---: | ---: | ---: | --- | ---: | ---: | ---: |
| 3 | 113 | 10.570 s | 664 | 97 and 2991 | 97 | 18/256 | 303.310 s |
| 4 | 105 | 4.489 s | 298 | 92 and 1741 | 92 | 16/256 | 300.838 s |
| 5 | 102 | 4.243 s | 569 | 30 and 3000 | 103 | 22/256 | 303.756 s |

These columns include guest and host OS activity. The source journal and observed scratch disk shared one physical disk. To separate those writes, the next comparison will put only new source OS writes on a third drive, an SSD, with a private differencing disk. Keep the workload and the thresholds fixed and recheck the original journals after startup. Native application jobs and existing Pause behavior remain unchanged.

### Delayed receiver and in-flight Pause

After [a8462be](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a8462be1ceb7fc5b40ef10065f1a92a90859aede), both Windows Server 2025 guests started a new [slow receiver trial](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sustained-delivery-with-a-delayed-receiver) on DESKTOP. The four original disk hashes matched before the run. Separate physical host disks hold each guest's new OS writes and scratch disk. Reads of both OS parents still share a disk. Only the temporary source uses test signing, with one-boot Driver Verifier limited to its X filter. Windows reused the earlier device instance, so the fresh partition GUID check matters. Two partial identities failed cleanly. Both series of nine direct checks passed. A separate 100 repetitions preserved all 1,600 disjoint pairs and flagged all 1,600 overlapping pairs as gaps. An ambiguous order still requires a new baseline. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49212872582) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49212872560) passed on a8462be. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49212872582/job/151397201298) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

The first profile matched the final image and chain at both ends, including a separate journal inspection. The measured 95th percentile missed the [five-second limit](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sustained-delivery-with-a-delayed-receiver). Hyper-V also counted one error on the source OS disk. The source guest's Storport event 549 reported opcode 0x83 on LUN 0 at trial start. It identifies neither the caller nor the cause of the delay. The observed LUN 4 had no new storage error. Retain both reasons to exclude the trial.

| Run | Confirmed records | Sampled peak backlog | Records admitted while paused | Local and paired Pause | Receipt age p95 and max | Drain | Result |
| --- | ---: | ---: | ---: | --- | --- | ---: | --- |
| 1 | 3,000 | 144 | 73 | 294.9 ms and 5.046 s | 6.738 s and 14.894 s | 772 ms | Excluded |
| 2 | 3,000 | 226 | 123 | 357.6 ms and 5.312 s | 21.979 s and 25.829 s | 1981 ms | Excluded |

There were 12,288,000 bytes of synthetic writer data per run. Each receiver needed 12,412,800 bytes of record history, excluding its header and seed. Socket totals include the handshake, encryption, headers and repeated delivery. Hyper-V measured 12,304,384 bytes written to the source scratch VHDX with the baseline and 601 observed flushes. The receiver scratch disk saw no writes. Guest memory figures are sampled aggregate private bytes of the test processes. Counters are observations on the same workstation and include unrelated OS activity.

| Run | Intake batches | Delivery groups | Socket bytes sent / received | Peak private MiB, source / receiver | OS VHDX write bytes, source / receiver | Physical disk write bytes, source host drive / receiver host drive |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 873 | 386 | 18,456,824 / 85,294 | 68.39 / 44.89 | 145,368,128 / 68,072,744 | 332,505,600 / 192,369,152 |
| 2 | 302 | 231 | 18,271,233 / 52,121 | 77.78 / 47.28 | 520,901,496 / 208,753,376 | 820,043,776 / 804,306,944 |

The repeat had no counter error. Both runs reached the last cursor through a reconnect and an exact retry of the group ending at 101. Independent replay checked all offsets, payloads and flushes. Peak driver occupancy was 15 and 42 of 256 slots. The second run had higher total disk activity, including 825,071,616 bytes read from the source guest's OS disk, up from 47,665,664. Both the five-second p95 limit and the twenty-second maximum failed in that run. The numbers do not isolate a cause. Compare bounded intake batching under the same limits before considering integration. Both guests are on temporary disks. Follow the [rollback procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#rollback) before reusing their original configuration.

### Previous campaign

After [3f59274](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3f5927414be2217f5a561e25888b1320eb53c340), the earlier two-guest run and rollback were complete. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49210003556) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49210003459) passed on 3f59274. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49210003556/job/151387323896) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### What is active

SIMM's existing scheduled, file, journal and disk methods and their Pause behavior are unchanged. No normal job loads the filter or starts this engine. The durable stream, the seed and acknowledgment checks, receiver replay and SQLite inspection run in user mode. This prototype depends on the source kernel filter to observe volume writes and flushes. The receiving machine needs no SIMM kernel driver for the tested path. A missing or invalidated capture cannot silently fall back to a local copy and claim continuous coverage.

The lab reader assumed a contiguous file and stopped before capture on two [fragmented SQLite seeds](#recovery-with-fragmented-sqlite-files). Reading the allocated pages in logical order matched the frozen digest of each file. The two later restart-test assumptions concerned a sender still awaiting seed confirmation and a provisional receiver one record ahead. The checks now distinguish these cases and still reject incomplete delivery.

### Verified laboratory result

- The [separate restarts](#delivery-and-refusal-after-separate-restarts) reproduced 39 complete partition images from 21,545 records. The record stream was delivered live in 29 cases. Ten were offline replays. Five other streams had no final point and stayed unusable. All 900 original evidence files retained their recorded hashes.
- The [application checks](#opening-earlier-committed-images-with-sqlite) covered 25 ledgers, including six fragmented databases and 13 interrupted transactions. Each of 1,225 standalone copies reproduced the writer's next commit. The receiver repeated these checks after another boot. Only final locked images were opened as NTFS volumes.
- The mixed workload had [1,507 of 1,512 states at clean flushes](#file-states-outside-clean-flushes). The remaining five appeared only at overlapping flushes. Exclude those boundaries. The [live measurements](#live-timings-for-the-reopened-sqlite-trials) give no service guarantee.
- Both disposable guests are off with their original disk identities, hashes, private adapters and Secure Boot restored. The filter, signing trust and four temporary disks from this run are gone. Follow the [lab preparation and rollback instructions](CONTINUOUS_REPLICATION_VOLUME_LAB.md) on a new trial.

On DESKTOP, WinDbg 1.2612.1001.0 reported Ok. The three Microsoft SDK and WDK 10.0.26100.6584 packages passed [NuGet signature verification](https://learn.microsoft.com/en-us/dotnet/core/tools/dotnet-nuget-verify) with the .NET 8.0.428 SDK. For each package the archive SHA512 matched its sidecar and the installed NuGet content hash matched packages.lock.json. The matching kits and debugger remain available. No lab driver service or driver file was present on the workstation.

### Remaining qualification

- Keep this work in [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) under [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909). Continue with fresh synthetic media only inside the two authorized disposable guests. Do not reuse an interrupted trial or install the filter on DESKTOP, a runner or an existing workload.
- The [latest campaign](#offline-sqlite-replay-and-guest-restoration) measured backlog, physical I/O, transport, memory use and Pause with a delayed receiver. It exercised loss detection, fresh seeds, interrupted publication and offline recovery. These thresholds apply to the synthetic fixtures. Define production recovery time, recovery point and backlog objectives before integration. Keep every disputed flush outside a certified recovery boundary.
- These machines share a host. They cannot establish physical power-loss behavior or independent storage fault tolerance. Broader Windows and application coverage, multi-volume coordination, driver signing and release qualification, and a separately authorized cutover remain open.
- Keep the existing product and release gates in place. Build, validate, sign as required, publish and verify Windows and the updater before related README, tour, screenshot or demonstration work.

After [f2f1bc6](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f2f1bc6770af283520f64c9595221efd3517b8a7), the [per-transfer SQLite checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#independent-checks-at-every-application-transfer) exercised each earlier image independently. This change shares a branch push with the sender restart checks.

### Opening earlier committed images with SQLite

The [history inspection](CONTINUOUS_REPLICATION_VOLUME_LAB.md#independent-checks-at-every-application-transfer) is an explicit opt-in for the bounded SQLite fixture. The driver-free destination first checks its retained target, seed, final receipt, complete partition, application log, rollback evidence and reconstructed files. It uses the first clean observation of each successive digest, excluding hot databases, contested markers, final locked page corrections and the post-thaw transfer. A missing step refuses the optional history check.

A separate guest process receives 602,112 bytes over a local pipe, with the original image at 16 followed by 48 independently captured images. It verifies the entire sequence against the writer log before starting SQLite. It rejects an altered byte in each image, a duplicate, short and long input and a missing post-thaw entry.

For each image at 16–64, the application opens a fresh private file and verifies integrity, exact amounts, balances and epoch. It makes one new transfer, rejects a duplicate primary key, rolls back, closes and reopens the database. Results through 64 must match the next observed file byte for byte. All 49 results must match the corresponding independent SHA256 through transfer 65. Every new attempt starts from the original reconstructed bytes at that step.

On the isolated receiver, 25 series passed, eight using PERSIST and 17 using DELETE. Each of 1,225 standalone database images opened at the expected transfer, reproduced the next commit, rejected a duplicate primary key, survived rollback and reopened with the expected hash. The tests rejected a changed byte at every step, repeated and mis-sized inputs and missing post-thaw evidence. There were 1,200 direct byte comparisons with the next captured image and 25 digest comparisons with the separate source continuation at 65. The timed application process took 4.67–21.84 s per 49-image series, median 9.35 s. These timings cover local checks and negative controls. Throughput and outage duration require separate measurements.

The combined check ran again on the next receiver boot while the sender remained off. The reader from the [source restart check](#delivery-and-refusal-after-separate-restarts) and the same application executable repeated the partition match, read-only NTFS open, continuation at 65, checkpoint validation and standalone file checks. The same 1,225 images passed again. The history step took 7.40–23.07 s per series, median 9.98 s. Distinct temporary VHDs had unchanged hashes across each attachment. The complete partition digests, application file and continuation hashes, and final receipt chains agreed with both earlier passes. The supervised SQLite checks including setup and teardown took 22.90–47.93 s per series, median 26.76 s. The repeat used the original streams and adds no new live trials. When the receiver finished, the 314 retained files matched their original sizes and hashes again. The independent comparison still matched all 254 cross-guest pairs.

The 25 completed trials included 19 contiguous databases and six fragmented databases. All six split layouts used increasing physical offsets. One of the two originally stopped seeds had its second extent earlier on disk. Its independent mapping and seed checks are recorded [with the other fragmented cases](#recovery-with-fragmented-sqlite-files). Neither original stop ran live. A reversed mapping is covered by the stopped-seed and synthetic tests only.

Both guest programs used the Go 1.20.14 Windows amd64 build. The first history reader SHA256 was B1DFDE305EE50FCF0FA4F6B121A499B851717ED91C0999FFCFC2742DF3CDA70B. The paired application test SHA256 was 5032CA347E12017A2210AB56DDD98203FCE0BEB67B20392F0486F7A0616524D6. The executable files, trial data and private supervisor remain outside Git.

This evidence covers complete, committed application files in a cooperative single-volume workload. The standalone intermediate checks use neither an intermediate journal nor an intermediate NTFS mount. Only the locked final partition was opened through NTFS. No earlier volume, arbitrary writer, physical power outage or production cutover is qualified.

After the last replay the destination passed its stack, trust, verifier, mount and process checks and shut down at 04:02:11 UTC. The source had been off since 03:41:33 UTC. Both guest identities, private adapters and original disk identities matched. The four original VHDX files matched their pre-test SHA256 hashes after reattachment. With those checks complete, the supervisor removed only the two detached differencing disks and the two detached scratch disks. At 04:05:42 UTC on December 14 both guests were off with Microsoft Windows Secure Boot on, one private adapter each, no checkpoint, no mounted media and no remaining lab disk. The existing build VM was running with its original eight processors and 24 GiB allocation.

Next, verify the branch checks and preserve the remaining qualification limits. Keep wider workloads, longer runs, application coordination, recovery objectives and release qualification open.

After [042b9e4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/042b9e4973a434d874fd152461b2c1580581e27e), the [restart checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#separate-cold-starts) distinguished local capture, confirmed delivery and interruption with only one guest running at a time. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49205689707) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49205689684) passed on 042b9e4. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49205689707/job/151374964480) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Delivery and refusal after separate restarts

The [separate cold starts](CONTINUOUS_REPLICATION_VOLUME_LAB.md#separate-cold-starts) used ordinary shutdowns on DESKTOP. After the live trials, the signed filter was detached from the source scratch stack and removed. The disposable certificate, service, binary and temporary snapshot storage association were removed in the source guest. Targeted Driver Verifier on the last build recorded nine loads, nine unloads, 18 successful pool allocations and no allocation failures. Each independent restart ran without test signing or a driver. There were no new bugcheck events or dumps.

The destination booted independently at 03:00:01 UTC on December 14. The source was off, test signing was disabled and Driver Verifier reported no active drivers. No receiver driver was installed. The original scratch device remained RAW throughout.

| Receiver evidence | Cold result |
| --- | --- |
| 25 SQLite streams | 16,811 total records. All 1,200 live committed database images matched at uncontested markers. An additional 98 disputed flushes were excluded. |
| 8 PERSIST and 17 DELETE images | All 25 recovered database files matched the source snapshot at 64. All eight persistent journals matched. The mounted file by NTFS name stayed at 64. The continued private file matched the source's retained file at 65. |
| 13 interrupted writers | Transfer 49 rolled back to the independently recorded transfer 48. The later locked image matched 64. Eleven streams also had confirmation before source restart. |
| 5 unsealed streams | The receiver refused reader loss at 2, provisional receipts at 30 and 0 and unconfirmed generation-three receipts at 361 and 391. None had a final seal or a recovered database. |

The 25 read-only checks with TestReceivedPoint took 6.53–12.60 s, median 7.39 s. The supervised case including process setup, evidence controls, independent SQLite recheck and teardown took 13.32–22.98 s, median 14.79 s. The guest was already running and journals and compressed seeds were local. These figures exclude boot and live transfer and do not establish a recovery objective.

The mixed streams cover four paired and ten offline runs. Together with the 25 application streams they account for 39 full partition comparisons and 21,545 records. The [disputed markers](#file-states-outside-clean-flushes) stay outside the count of clean recovery points.

With the receiver shut down, the source booted independently at 03:27:22 UTC. Its six volume stacks had no test driver, the expected NTFS scratch binding matched and no disposable trust remained. The source cases opened only private copies and had no peer.

| Source evidence | Observed result |
| --- | --- |
| 29 live deliveries | All 18,168 records accounted for at the same final cursors and chain digests as the paused target. No backlog or outgoing calls. Both ordinary and grouped drains stayed paused. Every altered seed and re-encoded wrong final digest failed. |
| 10 offline captures | 3,377 records remained in the input journals. Every delivery queue was paused in seeding phase at generation one with no records sent. Each deferred position matched the entire sealed input. The changed head required reconciliation. |
| Reader loss | Input stopped at 22, the sender queued through 4 and both peers retained the receipt at 2. The paused prefix and the interruption marker could not certify a final image. |
| Two unconfirmed early stops | The paused source and target matched at 361 and 391. Each passed the earlier generation-three transport check only. Neither could satisfy generation five, restart confirmation or final publication. |
| Two provisional ledgers | One had three queued records and no acknowledged changes. The other had input through 173, a zero independent head and a capture header requiring reconciliation. Both the input decoder and journal refused that invalidated stream. |

Two assertions in the new audit were wrong. The offline sender never confirmed the seed. Its final receipt check must reject the phase, even though a drain reports Pause. A previous interrupted sender had persisted the receipt through 29 and queued through 35. The provisional receiver had stored 30. Never advance the sender just because a target leads it. Check the committed range and any deferred position instead. The source tests recomputed the chains, rejected changed digests and checked every nonempty buffered range again with a split frame header.

The receiver booted again at 03:41:45 UTC with the source off. TestUnsealedLedger remeasured both provisional seeds and recalculated each chain from its start. The receiver digest at 30 matched the exact source position between the acknowledged 29 and buffered 35. The other receiver stayed at the original boundary and matched the sender there. Neither received a seal or exposed an application file. The discrepancy establishes what each side retained. It cannot identify why the reply was missing or justify a retry after capture loss.

The pre-shutdown, reboot and first replay inventories agreed on lengths and SHA256 for all 900 files. There were 550 source case files, 36 additional source artifacts and 314 receiver files. Across 254 matched pairs, each file agreed with its counterpart, including the 25 final database images and eight PERSIST journals. The source was checked again after the corrected test run. The second receiver boot started with the same 314 files. The revised Windows amd64 test binary on both guests had SHA256 35763B9C00B03A8B2427E7551831568D05ADEB9365C9B1E78A4A69E59358B5DC. Neither the test binaries nor the filter ran on the host.

### Live timings for the reopened SQLite trials

Each of the 25 retained source reports has a successful receiver report, a repeated final receipt and the same cursor and digest as the independent restart. These observations come from the original live runs. The boot checks measured separate local replays.

| Delivery in the live run | Trials | Records | First confirmed file fragment, median s | Outstanding after locking, median records | Age of transfer 64 at sender verification, median s | Range of ages, s |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Individual records | 4 | 2,571 | 8.72 | 607 | 164.70 | 153.65–182.29 |
| Groups without an early verification stop | 10 | 6,562 | 2.75 | 295.5 | 21.92 | 15.17–30.07 |
| Groups with an early verification stop | 11 | 7,678 | 2.08 | 213 | 17.20 | 13.61–21.69 |

The outstanding count subtracts the last confirmed cursor from the final local position after the lock and any page rereads. In all cases the receiver confirmed at least three file fragments during the writer run. The highest sampled occupancy was 86 of 256 driver slots. The 25 final Pause handshakes after delivery took 14.44–133.96 ms, median 73.21 ms. The 11 earlier Pause handshakes took 349.31–577.10 ms. Completing the interrupted prefix check through Resume took 2.71–13.68 s, median 8.73 s.

Age runs from the writer's committed transfer 64 to the sender's final check, including the separate snapshot, post-thaw controls, acknowledgment retry and local reopen. All 25 ages ranged from 13.61 to 182.29 s with a median of 20.55 s. The builds, external load, scenarios and delivery schedules differed. Do not attribute a causal speedup, infer a maximum interruption duration or set a recovery objective from these observations.

The original paired journals also give a logical byte count. Each source allocated 5,316,640 bytes for the two fixed journal files and the independent head. Subtract the 4,096-byte target header and 234,881,032-byte baseline from each target file for its record bytes. Each record adds 36 bytes to its payload.

| Reopened delivery | Records | Compressed seeds, bytes | Target record bytes | Payload bytes | Median record bytes per stream |
| --- | ---: | ---: | ---: | ---: | ---: |
| 25 SQLite streams | 16,811 | 45,886,792 | 85,291,448 | 84,686,252 | 3,542,040 |
| 4 mixed streams | 1,357 | 5,523,591 | 4,150,104 | 4,101,252 | 1,038,452 |

The payload includes control records and final page corrections. The compressed seed was staged separately. These file lengths exclude protocol overhead, retries, filesystem allocation, repeated reads and writes, temporary disks and verification work. Collect device and transport counters separately before sizing a deployment.

Next, check each committed application image on an independent copy. Recheck the receiver's original evidence before restoring guest firmware and disks. Keep the new engine inactive and the draft outside the release queue.

After [ab4884c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/ab4884cbf751d7ec20bcb6ef60ff99530f625b88), the [file replay diagnostic](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-intermediate-file-states) accounted for both disputed observations while retaining the existing checks.

### File states outside clean flushes

The [mixed replay check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#accounting-for-intermediate-file-states) retains the original independent ordered scan and all final hash checks. A second reader follows just the writer file after every overlapping fragment. Its bytes must match the original partition replay at every clean flush. Disputed markers and matches found only between flushes remain diagnostic.

| Driver | Final cursor | Disputed flushes / all | Clean file states | Outside clean flushes |
| --- | ---: | ---: | ---: | --- |
| 023 | 335 | 0 / 122 | 108 | None |
| 023 | 337 | 2 / 122 | 107 | Step 102 at disputed record 283 |
| 023 paired | 342 | 1 / 124 | 108 | None |
| 024 | 336 | 3 / 121 | 107 | Step 27 at disputed record 77 |
| 024 | 341 | 2 / 123 | 108 | None |

All five final 224 MiB images matched the original independent locked hashes. None of these runs had steps seen only between flushes or absent from the admitted stream. The two 107 totals stand. An in-flight write overlapped each disputed flush. Matching bytes in the admitted order cannot establish the completion order or the durability of those intermediate versions.

TestPointObservation passed three times in the driver-free guest. The controls include edge and spanning writes, adjacent nonintersecting ranges, duplicate observations, a step seen first under dispute and later at a clean flush, missing and data-only steps, file divergence and a regression. No capture policy or production code changed.

The later independent cold check included all 14 mixed streams, including ten offline captures. Across 4,734 ordered records it found 1,507 of 1,512 expected file states at clean flushes. The only other five were at disputed records. They include the two in the table and three earlier results. Step 44 appeared at 128 of 334 on a paired stream. Steps 61 and 54 appeared at 170 of 336 and 150 of 333 on two offline streams. None appeared only after a data record or remained absent. All 26 disputed markers stayed excluded.

Next, verify the associated delivery and refusal states on the isolated source. Confirm original disk hashes before removing temporary disks.

After [a9e9b49](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a9e9b49676c438500f25116e15cf6bb517b5c226), the [independent NTFS check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#independent-ntfs-and-sqlite-recovery) used only new temporary files inside the driver-free guest.

### Verifying recovery by NTFS name

Follow the [independent recovery procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#independent-ntfs-and-sqlite-recovery) inside SIMM909-DST. After verifying the entire reconstructed partition, build a temporary fixed VHD with a fresh, nonboot MBR and embed only the checked partition. Attach read-only without a drive letter. Require Windows to resolve the NTFS label, trial directory, live.db and any persistent journal through the new volume GUID. This supplies a second check independent of the earlier physical file offsets.

The [SQLite checks](../src/app/continuousrepl_volume_windows_test.go) reject the wrong epoch and neighboring transfer counts. The read-only connection verifies integrity, all amounts and both balances through transfer 64 and excludes 65. A private file copy made only from the mounted database and any cold journal commits transfer 65 locally. Require the exact [primary key conflict](https://www.sqlite.org/rescode.html#constraint_primarykey) on a duplicate. Roll it back, close and reopen. Compare against the source's independently recorded post-thaw SHA256. Verify the mount at 64 again and compare hashes of both the entire temporary disk file and its partition after detaching.

| Final cursor | Ledger | Recovery evidence |
| ---: | --- | --- |
| 737 | Split database, fragmented 12,824-byte PERSIST journal | Original at 64, private 65 matched after duplicate rollback |
| 707 | Split DELETE database | Interrupted prefix at 398, original at 64, private 65 matched |
| 657 | Contiguous DELETE database | Interrupted prefix at 362, original at 64, private 65 matched |
| 641 | Contiguous PERSIST database | Lost connection, same durable receipt for records 1–3, original at 64 and private 65 matched |

For 657 the receiver rolled back the interrupted transfer 49 in a 13.68 s round trip before source restart. Both journal owners exited at the expected points. The source confirmed 206 of 213 outstanding records while the writer was reserved, retained seven through verification and reopened paused with no backlog. Of 173 flushes seven were disputed. The lock covered 68 discarded pages. The receiver measured transfer 64 at 34.99 s old. For 641 the first confirmation repeated after reconnecting, and the final group of 20 repeated separately. The receiver saw transfer 64 at 26.84 s old. Neither elapsed value is a service guarantee.

All four cases retained every one of the 48 live committed images at clean flushes and the whole partition matched. No temporary attachment remained and the receiver scratch disk stayed RAW. This tests file recovery and a single deterministic continuation on the guest OS child. It grants no automatic failover, writable disk restore, machine boot or cutover.

Next, account for the two missing intermediate mixed writer values without relaxing the clean-flush requirement. Then repeat the retained trials after independent cold starts.

After [878426a](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/878426a2fb42a1b482e47e4ee2f839bfc736eb76), the [guest-only query tests](CONTINUOUS_REPLICATION_VOLUME_LAB.md#read-only-storage-information-query) covered two complete read-only request shapes on the bound disposable volume. Keep the filter out of any product, build runner or host execution. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49202195854) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49202195803) passed on 878426a. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49202195854/job/151362424188) ran all 95 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Guest storage inquiry under capture

The SDK and [Microsoft's control description](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/ntddstor/ni-ntddstor-ioctl_storage_firmware_get_info) identify 0x2d1c00 as IOCTL_STORAGE_FIRMWARE_GET_INFO. This is an information query. Neither the filter nor the [isolated probe](CONTINUOUS_REPLICATION_VOLUME_LAB.md#read-only-storage-information-query) selects a firmware slot or requests a change. The old loss log did not establish the caller or the buffer shape.

- Build 023 stopped on 16/56, 16/88, 20/56 and 16/60 input/output lengths, while Windows returned the same successful 56-byte response armed and disarmed. The test with the full single-slot header checks repeated this result.
- Build 024 had SHA256 08CA4A3D57F196906A4ED9F890166F76DB401D8CD3B51EF5A3E8E223D667CED5 unsigned and 138127F36FFDCAAF87537AF2E7E80C64791E908885C6F10BE0A1FC2A9523D50A after signing only inside the source guest. The earlier binding and trust were removed. Targeted Driver Verifier flags were 0x001209bb. Only the scratch stack carried the filter.
- The new check accepts the fixed buffered device information query with no options, a whole number of slots and the matching input fields. The 20/56 and 16/60 probes still lost capture on both repetitions. The out-of-contract four-byte volume-type probe also remained on the loss path twice. None could read or seal a valid point.
- Both complete output sizes kept their original epoch and replies through two fresh mixed runs. At 336, the receiver checked 215 writes or fragments, 121 flushes, three disputed and 107/108 ordered file states. At 341, there were 218 writes or fragments, 123 flushes, two disputed and 108/108 states. Each whole locked partition matched the independent offline replay. The missing intermediate observation remains unresolved.
- A live split database recovered at 398 before restarting the source writer. The driver recorded 464 writes or fragments and 173 flushes, five disputed. The locked check reread 69 discarded pages. Provisional delivery confirmed 126 of 133 outstanding records. Both journal-owner exits were observed. The same retained seven records were recovered before final delivery at 707. The receiver matched the full partition and all 48 committed transfers since the seed. Transfer 64 was 27.91 seconds old at the independent check.

Next, independently locate recovered files through Windows NTFS in a temporary read-only guest image, then check the original evidence after cold boots. Keep the destination scratch device RAW. Do not attach either VHD on the host.

After [a07051c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a07051c115694a424bfddde87b6dc99aa251a86b), the [journal owner exit test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#exiting-with-a-retained-delivery-group) exercised both journals while the paired coordinators stayed connected. This and the preceding receipt change share one branch push.

### Exiting during a journal handoff

The [journal exit procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#exiting-with-a-retained-delivery-group) transfers ownership of each actual guest queue to a short-lived helper. The helper exits with code 79 while the journal is open. It has neither network nor driver handles. The original TLS coordinators and OS caches remain running. This tests interrupted ownership in addition to loss of the SQLite child.

One attempt stopped at record 391 because the receiver reader was missing at the early handoff. The receiver rejected the unconfirmed prefix. The source held the 9,728-byte journal and 48 committed transfers with no completion marker. The subsequent driver query reported loss, 391 acknowledged and 399 observed with detail 0x2d1c00. It refused further reads, marking, sealing and acknowledgment before reset. That observation does not explain the missing executable. The private supervisor now verifies both application and capture test executables on both guests before starting a new stream.

| Observation | Contiguous database | Split database |
| --- | ---: | ---: |
| Early receiver exit and verified recovery at 48 | 358 | 393 |
| Round trip before source writer restart | 11.01 s | 7.43 s |
| Writes / flushes / disputed | 415 / 171 / 2 | 467 / 169 / 2 |
| Discarded pages reread | 72 | 88 |
| Outstanding at lock / confirmed during reservation | 145 / 143 | 231 / 216 |
| Provisional receipt / retained group | 657 / 2 | 710 / 15 |
| Final cursor / Pause 5 | 659 / 68 ms | 725 / 73 ms |
| Age of 64 at sender / receiver | 15.40 / 24.14 s | 15.99 / 26.65 s |

The paused target rejected a one-bit change to its claimed digest before exiting. The independent reader recovered the same prefix and SQLite rolled back the incomplete debit. After the final driver window closed the source helper exited inside the delivery callback. The head, durable progress and all retained bytes matched before, during and after that exit. Nine invalid final application witnesses failed without publishing a seal or moving the queue. A new check rejects incomplete or inconsistent point descriptors before sending the last group. It rejected six negative controls. Both valid cases repeated the final proof, matched all 48 new committed images, verified the full partition and SQLite through 64, excluded 65 and reopened with no backlog.

The paired mixed file regression broke the connection after record 6, retrieved its same durable receipt and ended at 342. The two paused chains, 108/108 ordered file states and the full partition matched. One of 124 flushes was uncertain.

Next, identify and reproduce the observed read-only inquiry on the synthetic source. Keep all unrecognized controls on the loss path. Keep both successful and failed epochs for driver-free reboot checks.

After [9801962](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9801962892752fed6e69ccb05127e7bce1325533), a [bounded delivery trial](CONTINUOUS_REPLICATION_VOLUME_LAB.md#delivery-during-the-final-snapshot) confirmed provisional groups while the application was still reserved. Only the guarded Windows lab uses this path. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49199866262) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49199866030) passed on 9801962. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49199866262/job/151354986069) ran all 94 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Paused receipts and overlapping final delivery

Before Resume 4, the reopened target checks the held receipt under the journal lock. The original stream, nonzero absolute position, chain digest and exact Pause generation must agree. A matching position does not establish a consistent application. The separate dirty-file and SQLite rollback checks still apply. The driver-free guest ran five ordinary frozen fixture cases twice, including the new receipt checks for nil, closed, stale, resumed, replaced and mismatched state. All ten top-level runs passed, 32 with subcases. The tagged mapping and [snapshot delivery checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#delivery-during-the-final-snapshot) also passed twice each.

Only the opt-in live-hold capture drains delivery groups during the final reservation. Count progress only after the sender has made a durable confirmation and observed the matching reservation still open. Withhold the group containing the terminal marker. The source still compares shadow data, unchanged history and post-thaw transfer 65, repeats the final group after proof loss and independently checks its paused queue before publishing a seal.

| Observation | Contiguous database | Split database |
| --- | ---: | ---: |
| Receiver rollback at 48 before writer restart | 357 | 387 |
| Pause 3 / whole rollback round trip | 366 ms / 2.77 s | 349 ms / 2.71 s |
| Driver writes / flushes / disputed | 409 / 169 / 4 | 451 / 166 / 4 |
| Pages reread / backlog at lock | 108 / 234 | 109 / 161 |
| Group delivery under reservation | 228 in 5.08 s | 150 in 0.91 s |
| Final reservation held | 13.29 s | 11.85 s |
| Provisional / final position | 681 / 687 | 716 / 727 |
| Repeated final group / Pause 5 | 6 / 82 ms | 11 / 39 ms |
| Age of 64 at sender / receiver | 16.78 / 25.34 s | 13.61 / 21.70 s |

No early seal appeared. Both receivers observed all 48 new committed images, excluded 65 and verified balances, SQLite integrity and the whole locked partition. Both senders reopened paused with no backlog. One other required-split trial returned a single extent and stopped before arming with the frozen seed intact. A separate ordinary PERSIST run on a contiguous database and journal completed at 639 with 48/48 committed images, two disputed flushes, matching whole-volume replay and no backlog. These snapshot delivery trials are two observations on a shared host. Neither the measured receipt ages nor the snapshot times are service guarantees. Next, force exit with a retained delivery group and verify that missing or altered final evidence leaves the point unavailable.

After [f3b2e6f](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f3b2e6fd196c2f215c4920e7cf60cb12b114d104), the [SQLite mapping tests](CONTINUOUS_REPLICATION_VOLUME_LAB.md#fragmented-sqlite-files) cover databases and journals split across NTFS allocation runs. This checkpoint shares a branch push and CI with the preceding volume-type change.

### Recovery with fragmented SQLite files

The [file mapping procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#fragmented-sqlite-files) bounds each SQLite database or journal to 32 allocated 4 KiB clusters. Reconstruct in virtual cluster order, including the partial last journal page. The receiver checks exact coverage, canonical encodings and overlap on every page. It protects every live database page from a TRIM reread. Original contiguous descriptors stay unchanged. Mixed binary fixtures still require a single extent.

On build 023 the two stopped 12 KiB seeds were readable from the locked partition at physical byte positions in logical file order of 10174464, 10063872, 10067968 and 10035200, 10039296, 10096640 respectively. Each assembled database matched its independent frozen SHA256 and reopened layout. A single contiguous read failed both comparisons. The first diagnostic had to reopen the volume handle before asking NTFS for the post-lock mapping. Neither epoch was armed or retried. The receiver rejected malformed retrieval data and persisted maps, short reads, overlaps and TRIM on later pages, and accepted valid nonmonotonic runs and a partially filled final page.

| Fresh ledger | Physical byte positions in file order | Early recovery at 48 | Live images | Uncertain / flushes | Final cursor | Age of 64 at receiver |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Contiguous control | 10072064, 10076160, 10080256 | 375 | 48/48 | 3/173 | 692 | 31.29 s |
| Split PERSIST | 10084352, 10088448, 10121216 | No exit | 48/48 | 4/211 | 737 | 24.67 s |
| Split with writer exit | 10113024, 10117120, 10125312 | 396 | 48/48 | 2/170 | 728 | 27.75 s |
| Separate split with writer exit | 10141696, 10145792, 10932224 | 388 | 48/48 | 4/173 | 718 | 27.55 s |

During the three writer exits the receiver independently reconstructed the interrupted files, rolled back transfer 49 to the exact balance and bytes at 48 and reported success before the writer restarted. The three locked checks reread 87, 88 and 80 distinct discarded pages respectively. The PERSIST receiver verified the fragmented 12,824-byte cold journal at byte positions 10092544, 10100736, 10104832 and 10108928. The final 536 bytes occupy a partial page. All four full partitions matched, SQLite accepted 1–64 and excluded the independent post-thaw transfer 65, and the reopened sender matched the receiver with no backlog. Disputed flushes remain excluded. A separate requested split yielded one contiguous run. It stopped before arming with the seed intact and does not count as a pass.

The split attempts used ordinary allocations. They cannot force a particular NTFS layout. Fresh paired runs covered split databases. The reversed ordering also passed a locked seed read. A live split cold journal and synthetic split sidecars passed. The two 9,728-byte hot journals in the required split runs were contiguous. These observations do not establish all Windows layouts, application types or power-loss behavior. Next, bind the recovered pause receipt under the reopened target lock and measure provisional delivery during the final writer reservation.

After [1b67a6f](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1b67a6f78004087e280a307286e2504a54957337), the [volume-type checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#basic-volume-query-during-capture) narrow the source failure on a read-only control. Only the disposable Windows source has the module. The application and the receiver remain driver-free. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49197899690) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49197899770) passed on 1b67a6f. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49197899690/job/151348268533) ran all 94 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Read-only volume-type query

The SDK's ntddvol.h defines IOCTL_VOLUME_IS_DYNAMIC (0x560048) as taking no input and returning one BOOLEAN. The original lab module stopped on a one-byte request and on a four-byte request. Windows answered both with exactly one byte indicating a basic volume. The incident trace identified only the control number. It did not identify the caller or the buffer length.

The [new check](CONTINUOUS_REPLICATION_VOLUME_LAB.md#basic-volume-query-during-capture) exempts only the documented request shape. Internal, widened and unclassified requests still lose capture. On the source, build 023 had SHA256 17C938280908DBAF44F34355D84C58CD4072A0C2F182252A8554E6229CAB3D4B before signing and 3C3E8954CC76CE2EDFED5E48386C848D9C01377B862F87C235B05F89B1D7DC87 after guest signing. The previous trust entry and driver were removed before this installation. Driver Verifier was active with flags 0x001209bb. The module was in only the selected disposable stack.

- TestNTFSVolumeTypeSize passed three times by detecting loss, refusing reads and sealing and leaving the driver disarmed after explicit abandonment.
- TestNTFSVolumeTypePoint returned the documented result and kept the same active epoch twice. The first locked image contained 213 write fragments and 122 flushes. The receiver matched 108/108 ordered file states and the 224 MiB partition at 335. The repeat had 215 write fragments and 122 flushes, two uncertain. The receiver matched 107/108 intermediate states and the final locked partition at 337. The missing intermediate state remains unqualified.
- The ordinary deletion test stopped on two TRIM ranges totaling 655,360 bytes without a seal. The independent opt-in test matched the 80 expected deleted pages, reread each under lock and verified the entire partition at 53.

Two further SQLite attempts stopped before capture. The second reported the single-extent requirement. NTFS returned two extents for each database. Their logical run lengths were one then two clusters, and two then one. The first pair ran in decreasing physical order. Both files were unchanged from their frozen transfer-16 seeds and neither had an input journal. Preserve the failed evidence. Next, support disjoint physical runs for the controlled SQLite files and check all later extents against the captured bytes and TRIM maps. Recheck the live workload with fresh epochs.

After [8d515f8](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8d515f88a670aa31d047fca81a7af7e9366e90a0), the [held-writer test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#receiver-rollback-before-source-restart) verifies independent recovery before allowing the source to restart. The two related application exit commits share one branch push and its combined CI run.

### Recovery while the source writer stays down

The [held-writer procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#receiver-rollback-before-source-restart) checks what the driver-free guest can recover before the source application restarts. No later records, final seal, source application files or writer log are available. The supervisor supplies an epoch, extents, an exact record position and hashes. One receiver process reconstructs the dirty database and hot journal from its installed seed and its own paused journal. Another process checks that the dirty file alone fails and rolls back a private copy with SQLite. The source waits for confirmation while retaining the original driver window.

The first inspection hit the target's exclusive handle. The writer stayed down with only 48 committed, the 9,728-byte hot journal remained and neither peer issued a seal. The unconfirmed receiver test rejected the 361-record paused prefix. A later source check reported lost capture at 361 acknowledged and 368 observed with detail 0x560048. This observation came after the failed inspection. It does not explain the sharing failure. The owner refused further reads, marking, sealing and acknowledgment before reset. A new epoch and baseline were required.

The revised paired test closes the target only after durable Pause 3. It hashes the closed journal, permits only Resume 4 for the same stream, then checks the confirmation, whole file hash and persisted state on exclusive reopen. The existing grouped protocol and paired loopback passed again. The protocol test also rejected out-of-order controls while the handle was closed.

| Observation | First checked handoff | Fresh repeat |
| --- | ---: | ---: |
| Admitted / confirmed before the crash | 340 / 218 | 334 / 300 |
| Identical Pause 3 and Resume 4 cursor | 363 | 360 |
| Early Pause response | 360 ms | 424 ms |
| Drain, pause, independent recovery and resume | 3.63 s | 5.10 s |
| Admitted / confirmed by second exit | 532 / 453 | 530 / 436 |
| Driver tail / TRIM pages reread | 586 / 88 | 582 / 120 |
| Backlog at lock / final cursor | 212 / 675 | 257 / 703 |
| Last snapshot reservation / final Pause | 12.51 s / 82 ms | 11.78 s / 18 ms |
| Transfer 64 age at sender / receiver | 20.17 / 29.69 s | 16.49 / 25.23 s |

Both guests rolled back the interrupted debit to the exact committed bytes and balances at 48. After Resume, the receiver confirmed additional database writes. Both full replays matched the saved early files, all 48 committed images after the seed, transaction 64, the entire locked partition and the absence of 65. A final duplicate of 16 or eight records was required. Each side reopened at Pause 5 with the same chain and zero backlog. The final generation remains 3 in all older trials. The early check is diagnostic and cannot authorize a restore or promotion.

Next, isolate the volume-type query in the disposable source, keep unknown controls on the loss path and independently recheck retained results after cold boots.

After [d79bda9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/d79bda9987582842a1b7fbbae88c41b925e6db11), the [application crash tests](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovery-after-writer-termination) kept the driver armed while an independent SQLite writer exited mid-transaction and restarted. This is a controlled two-guest lab, with no production integration. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49195346307) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49195346267) passed on d79bda9. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49195346307/job/151339926626) ran all 94 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,644 top-level passes including 8 paired cases and 16 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Application rollback on both guests

The [interrupted writer procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#recovery-after-writer-termination) deliberately exits only the independent SQLite process. After committing transfer 48, it debits one account, adds an invalid transfer 49, flushes dirty pages and exits with status 78 before credit or COMMIT. Windows, its filesystem cache and the driver stay running. Before reopening SQLite, record the changed database hash, journal extent and hash, and capture position. Neither application file crosses the supervisory channel. A source restart of the child must restore the exact committed bytes at 48 before transferring 49–64 normally, all on the same stream.

| Observation | First run | Fresh repeat |
| --- | ---: | ---: |
| Acknowledged / confirmed before writer exit | 339 / 192 | 337 / 311 |
| Interrupted prefix | 366 | 360 |
| Acknowledged / confirmed by second exit | 528 / 292 | 529 / 427 |
| Locked driver tail / distinct TRIM pages | 581 / 80 | 579 / 92 |
| Outstanding at lock / final cursor | 364 / 662 | 234 / 672 |
| Uncertain / total flushes | 4 / 169 | 3 / 170 |
| Final snapshot reservation | 12.46 s | 12.47 s |
| Final Pause | 73 ms | 60 ms |
| Age of 64 at sender / receiver | 23.75 / 36.36 s | 20.55 / 29.24 s |

The driver-free receiver reconstructed the dirty database and the 9,728-byte hot rollback journal from its own recorded prefix. The dirty database alone failed the transfer checks. SQLite recovered the exact original bytes, balances and integrity at 48 on a private copy with the journal. Both final images matched the locked volume, all 48 new committed images were observed at uncontested flushes and both databases excluded 65. New negative checks covered missing evidence, wrong cursors and chains, overlapping or undersized extents, stream substitution, altered bytes and journal truncation.

In these two trials the receiver examined the interrupted prefix after the full stream arrived. Next, verify the rollback before restarting the source application and prove that paired Pause and Resume surround a single, unchanged cursor. No application exit proves power-loss recovery.

After [0f12583](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0f1258393d45f6b932417aa12396f1b3eb681724), the isolated sender and receiver gained [grouped delivery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#grouped-delivery). Only the paired lab selects it. No live application job, UI or service uses the package. Keep the draft open and retain all existing replication and Pause semantics. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49191437558) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49191437563) passed on 0f12583. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49191437558/job/151327394865) ran all 86 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,622 top-level passes including seven paired cases and 15 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Grouped receipts across interruptions

The [bounded group procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#grouped-delivery) preserves each record's bytes and checksum. One cumulative receipt covers up to 64 frames that fit an empty delivery ring and the encoded payload limit. A retry keeps the same boundary across new capture and peer restart. The sender checks Pause generation after network I/O. The receiver persists a group intent, checks every record and verifies the synced bytes and checkpoint before answering. The ordinary single-record path is unchanged.

The driver-free guest passed all eight new package tests (55 passes including subtests), the new paired group protocol test and the original paired loopback. Coverage includes 24 journal write, sync or tear faults, eight abrupt process exits, a retained suffix change, byte limits and nonzero seed cursors. An intervening Pause/Resume invalidates an in-flight reply.

| Trial | Admitted while writing | Confirmed / DB fragments | Outstanding at lock | Exchanges / last group repeated | End | Pause ms | Transfer 64 age at sender / receiver |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| PERSIST | 598 | 334 / 26 | 302 | 57 / 20 | 648 | 101 | 22.50 / 45.25 s |
| PERSIST with disconnect | 588 | 339 / 27 | 289 | 55 / 20 | 642 | 76 | 27.66 / 37.71 s |
| DELETE | 513 | 264 / 24 | 374 | 64 / 12 | 648 | 103 | 30.07 / 40.92 s |
| PERSIST repeat | 591 | 441 / 35 | 190 | 57 / 20 | 642 | 76 | 21.34 / 31.75 s |
| DELETE repeat | 515 | 208 / 19 | 411 | 63 / 12 | 631 | 17 | 22.67 / 34.60 s |

In the disconnect trial, the receiver committed records 1–3 and dropped the connection before returning the receipt. The source admitted 41 additional records during the delay. A new authenticated connection repeated 1–3 after two seconds and obtained the same receipt. In every trial, a separate test withheld the last successful proof and required an identical repeat before either end paused. Both queues reopened with matching chains, generation 3 and no outstanding delivery. The receiver verified all 48 new committed database images at uncontested flushes, transfers 1–64, the correct journal state, exclusion of transfer 65 and the entire 224 MiB volume. The DELETE runs checked 80 and 60 distinct pages under lock.

The first database receipt took 2.43–7.67 seconds. The independent writer took 32.52–38.82 seconds and the final snapshot reservation took 13.21–14.41 seconds. The longest sampled Pause here was 103.38 ms. Independent receiver age includes supervisory and verification overhead. Sequential receiver observations were 172–205 seconds. The load, record counts and timing varied. These runs establish neither a latency bound nor a guarantee of improved writer throughput.

Next, interrupt an uncommitted debit, reconstruct its dirty pages and hot journal on the receiver and require independent SQLite rollback before considering the final state. Keep release and activation gates closed.

After [9e59d36](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9e59d3673e33e053fb7cd0d27dbaf63b7541d043), the [deleted extent trials](CONTINUOUS_REPLICATION_VOLUME_LAB.md#deleted-extents-in-the-sqlite-trial) checked ordinary NTFS deletion and SQLite DELETE mode. Only the disposable source used the driver. Keep the receiver driver-free, the new engine inactive, #911 in draft and existing replication, Pause and Windows-first release rules unchanged. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49187659563) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49187659562) passed on 9e59d36. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49187659563/job/151315148905) ran all 86 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,622 top-level passes including seven paired cases and 15 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI. The Ubuntu UI 2/3 job passed on retry after HTTP 403 during package setup on the first attempt. No workflow changed.

### Locked rereads after NTFS deletion

The first diagnostic could not classify a 48-byte storage request because it required an additional buffer flag. For the documented buffered IOCTL, the revised observer reads the bounded system buffer of a kernel request below dispatch level. Two new trials in ordinary point mode reported action 1, flags 0x80000000, one range and 655,360 bytes after the four known files were removed. Both captures stopped. A later ordinary trial reported two ranges and the same byte total. It still stopped. A control number alone does not identify an action, and these later observations cannot retroactively classify the original failed trial.

A separate opt-in starts strict and permits a bounded map only after a quiet baseline. Both controlled deletion trials independently computed all 80 pages from file extents before deletion. Both maps contained those 80 pages exactly. The last TRIM completed after 11 records. A locked flush ended both captures at 46. Reading every selected page and comparing the whole locked partition succeeded twice. Nothing in these tests relies on discarded regions returning zero.

The signed module on the source was B46D946131BFAA1C01BA48C7E0EBFE1C95B6A7CF25B8A0F706F400B6EA422C05 (unsigned 0B4AE8C0381C2AC516E2CB7E233BBFFE50E4B27B6AFC071A0763672B5B2F40E3). It was present only in the selected stack under one-boot Driver Verifier. No additional trust or driver was installed on the receiver or DESKTOP.

The initial test actor still expected a persistent journal in DELETE mode. Its owner exited with three acknowledged and ten observed records. The unpaused receiver had zero applied and no seal. TestUnsealedLedger refused it. Separate per-mode checks now require the correct sidecar state both during the snapshot and on independent restore.

- With fresh evidence the source admitted 513 records while the application committed transfers 17–64 over 28.43 seconds. The receiver confirmed 51 records including four database fragments. The 563 driver records included 399 data fragments and 164 flushes, three disputed. Four TRIM requests submitted 132 pages, 74 distinct. The last completion was after 507. All selected pages were read back under lock. These bytes already matched the write-only replay, so this run did not demonstrate a device changing the discarded bytes. The source still appended and authenticated all 74 and the logical end at 638. The full locked image, transaction history, all 48 intermediate committed database images, balances, absent journal and exclusion of transfer 65 matched at the destination. Both sides reopened paused with the same digest.
- The two writer reservations lasted 11.78 and 11.86 seconds. All nine VSS writers were stable at both checks. The sampled driver ring peaked at 47 and the delivery backlog at lock was 586. Pause took 134 ms. Transaction 64 was 154 seconds old at sender verification and 172 seconds old at the independent receiver check. An independent temporary-file test also used destination storage during the later catch-up interval.

The second DELETE trial used a new seed and epoch. The initial and final reservations lasted 12.21 and 12.43 seconds. The writer committed 48 transfers in 28.61 seconds. Before writer exit 509 records had entered the source journal and 35 had reached the receiver, including three database fragments. The sampled ring peaked at 42. Four requests covered 124 page submissions, 84 distinct. Rereads again matched the original replay. A clean locked point at 560 followed 397 data fragments and 163 flushes including six disputed. The final chain ended at 645. All 48 database images and the full partition matched independently, with no journal or transfer 65. Pause took 16 ms. The backlog at lock was 609 and the last included transaction was 173 seconds old at the receiver check.

After [e42dfad](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e42dfad5a86f6ba0b8a04b81403deb079b619ece), the private guests added an independent [SQLite workload and two snapshots](CONTINUOUS_REPLICATION_VOLUME_LAB.md#sqlite-transaction-boundaries) to the live test. The engine remains inactive. Existing application jobs, services and Pause are unchanged. Keep driver installation and all driver tests in the disposable lab, the destination driver-free, #911 in draft and Windows first for any release. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49185078608) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49185078601) passed on e42dfad. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49185078608/job/151306941070) ran all 86 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,622 top-level passes including seven paired cases and 15 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### SQLite recovery under a competing writer

A separate Windows process committed 16 transfers, held an immediate transaction and verified that a competing writer got SQLITE_BUSY. A scoped VSS snapshot supplied a database witness on the source only. The mounted seed had to match it. With the driver armed, the process committed transfers 17 through 64 and synced a separate history of transaction numbers, times and database hashes on the disposable OS disk. Capture ended with an exclusive volume lock, an uncontested flush and a complete partition comparison. After disarming, the writer took a second reservation at 64. The second snapshot had to match the locked database and rollback journal before the test could accept a result. Transfer 65 had to commit after release and be absent at the receiver.

- In the first trial SQLite deleted rollback journals. The driver stopped at storage control 0x2d9404 with 173 records acknowledged and 184 observed. The control number alone cannot establish the requested action. The application continued through 64. The receiver had only 30 unpaused records at generation two. Independent checks rejected the incomplete prefix. No image was extracted and no recovery marker was issued.
- A new seed and epoch used SQLite PERSIST and FULL synchronization during updates. The first 48 live commits took 32.15 seconds. The source admitted 596 records before writer exit. The receiver confirmed 38 during writing including three database fragments, the first after 9.61 seconds. The final 644 records included 432 data fragments and 212 flushes, five disputed. The sampled ring peaked at 53 of 256. There were 605 records outstanding at lock. The two reservations lasted 12.17 and 13.20 seconds. VSS reported nine stable writers and no writer errors at both checks. A withheld final proof was reproduced after reopen. Pausing both peers took 96 ms.
- The driver-free destination reconstructed the locked 224 MiB partition, the database and its invalidated 12,824-byte rollback journal from the seed and its own received records. It matched all 48 committed database images at uncontested flushes. SQLite verified integrity, the epoch, both balances and every transfer amount through 64. The last included transaction was 182 seconds old at sender verification and 205 seconds old at the independent receiver check. Separate tests rejected changes in each of 50 history entries and all 28 journal header bytes.

The snapshots bracketed capture. Neither the database copies nor a precomputed result were supplied to the receiver. The receiver got the writer history and marker only after both peers paused. This is a cooperative synthetic workload, with measurable lag. It does not establish arbitrary workload consistency, safe replay through a live snapshot transition, a continuously usable replica or a production recovery time.

The repeat again reached 644 and matched all 48 committed images, the 12,824-byte journal and the full partition. It had six disputed flushes. While the writer ran for 32.75 seconds the source admitted 547 records and the receiver confirmed 34, including three database fragments. The sampled ring peaked at 86 and the backlog at lock was 609. The reservations lasted 11.98 and 13.00 seconds. Both sets of nine writers were stable without errors. Pause took 81 ms. The final transaction was 176 seconds old at sender verification and 189 seconds old at the receiver check. Both sides reopened paused with the same chain and no outstanding receipts.

After [e2bc7d5](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e2bc7d5265a46036a33b23fa86ad133c11cfe4ba), the disposable pair tested [live delivery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#live-private-delivery) while the source writer was still running. The application, service, deployment and built-in Pause behavior are unchanged. Leave the new engine inactive. The destination holds a provisional journal only. It cannot infer a recovery point from a receipt or interrupted prefix. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49182236872) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49182236911) passed on e2bc7d5. The [Windows source check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49182236872/job/151298331887) ran all 86 ordinary replication cases without skips and verified the source archive. The four Windows app groups on the PR merge revision reported 1,622 top-level passes including seven paired cases and 15 Pause or rollback checks. Nine other cases skipped. The tagged volume tests stayed out of CI.

### Live delivery while the writer runs

Only a compressed seed and its descriptor went to SIMM909-DST before the trial. The capture reader held the filter and source queues in its own process. A separate test sender used a pinned TLS connection on the private switch. The receiver had no final cursor, writer output or seal in advance. Acknowledged records had to include bytes in the fixture's allocation before the writer exited. The final marker travelled separately after both paused, the sender reopened and the missing receipt was recovered.

- The first mixed writer ran for 16.87 seconds. The target confirmed 113 records during writing, including 40 file fragments. The first file confirmation took 355 ms. At the locked point 220 records remained outstanding. The recovered chain ended at 334. Both guests reopened paused. Independent replay matched the locked partition, final file and 107 of 108 ordered file states at uncontested flushes.
- A delayed 4 KiB write invalidated a monitored seed. A separate check confirmed the original file, zero receipts and no journal or marker. Point mode now requires three quiet intervals before the two monitored reads. Any write during either monitored read still rejects the run.
- On a fresh stream the receiver confirmed one file fragment by record two. The capture process closed its driver handle before writer exit. The filter had observed 25 records and the journal had admitted 22. The receiver remained paused at two. The writer completed correctly. The next reader verified loss and could neither read, mark nor seal. The destination independently rejected the prefix and its data tail.
- In the next trial the receiver aborted its connection after committing record six and before sending its reply. During the interrupted request 36 more records entered the source journal. Two seconds later the sender retried on a fresh connection. The receiver returned the original proof. The final receipt was withheld separately. The paused sender and receiver reopened at 341 with the same chain, zero backlog, 108 observed states and the same 224 MiB image. The writer had finished before full catch-up. Source verification took 61.87 seconds from writer start, including intake and final replay. The paired Pause took 18.15 ms.

- The repeat connection drop admitted 34 records while awaiting proof six. Both guests reopened paused at 340. The complete locked partition and 108 file states matched. Delivery verification took 68.40 seconds from writer start. Pause took 55.00 ms. The source journal had 309 outstanding records at lock, down from 316 in the first connection-loss trial.

Across the three complete mixed runs the source admitted 296, 298 and 300 records before writer exit. The receiver confirmed 113, 24 and 30 by that time, including 40, 9 and 12 fixture fragments. These counts cover concurrent delivery, followed by catch-up after the workload stopped. No production throughput, latency, continuously mountable image or cutover guarantee follows. Each receiver checked the chain, the initial seed, the complete final image and multiple malformed records. The operator removed the temporary private rule and checked that no listener remained after every trial.

After [836cc08](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/836cc080a8807b2db16dc72258c44c842e50e987), the approved guest work resumed on fresh disposable disks. The engine is inactive. Existing replication and Pause are unchanged. Keep the driver out of DESKTOP, runners, CI, the destination and releases. Keep [#911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) in draft and the Windows-first release sequence intact. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49176280475) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49176280470) passed at 836cc08. Windows CI ran all 86 ordinary replication tests without skips.

### Recovery points after overlapping writes and flushes

All four original disk hashes matched before both disposable Server 2025 guests on DESKTOP received new OS children and disposable disks. The destination retained Secure Boot and a RAW scratch disk. A restored source reused a PnP name at the original offset. The new source uses a 24 MiB offset and a fresh GPT ID. Setup refused two partial identities. The filter checks the GPT identity, start and length against the lower stack before accepting control requests. Only one of six volume stacks contained SimmVolLab.sys. The guest used targeted one-boot verification with flags 0x001209bb.

The [point experiment](CONTINUOUS_REPLICATION_VOLUME_LAB.md#candidate-recovery-points) keeps flushes racing a write as diagnostic records. Neither arrival order proves a boundary. It requires a subsequent uncontested flush and refuses overlapping data ranges. An early locked RAW trial encountered stack flag 0x02. The revised RAW operation checks that exact combination and the NTFS operation rejects it. The original two arm modes are unchanged.

- All 195 checks in the final 15 RAW rounds passed. They included 464 write-first and 480 flush-first collisions in 960 attempts, with 960 later clean points and local readback. All 480 disjoint pairs succeeded and all 480 overlapping pairs stopped capture across the strict and point tests. The earlier ten rounds covered write-first only.
- The first mixed NTFS run stopped after 338 records. Its tail was a 4 KiB write. There was no seal and the next reader verified the lost epoch before reset. On the next fresh run NTFS added 32 records at lock time. An explicit volume flush while locked supplied record 343. Extended scans used a read-only duplicate. The independently reconstructed partition matched SHA-256 `864df898b6e3d6931b8892c1b51e9a30402c1ddcd2416bf35bd4ced309d89b18`. Three of 123 flushes were uncertain. The guest-only driver’s unsigned SHA-256 was `0868191992256f552c654d6beaecfb772ddfbcc191ed972c80400950db5b3893`.

Six subsequent fresh mixed trials produced 2,028 records, with 1,787 acknowledged by the input journal before writer exit. The driver-free destination independently reconstructed all six locked 224 MiB images from the closed journals. The chains contained 1,296 data fragments and 732 flushes, including 13 disputed flushes. At clean flushes the replay observed 646 of 648 expected file states in order. Two trials each lacked an intermediate state at those boundaries. Every final file and full partition digest matched. These checks used offline transfer. They cannot establish transaction history, live recovery or application consistency.

At [af4fc83](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/af4fc837505b11c9a059688fdbdabbeda29224e3), the guest-only prototype was unqualified. The source filter observed block writes and flushes. The journal and receiver also worked with a test writer and no driver. No live SIMM job uses the experiment. Existing replication and Pause are unchanged. The two guests were off on their verified original disks. See [rollback](#guest-rollback-on-december-13).

All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49174500644) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49174500741) passed on af4fc83. [Windows source validation](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49174500644/job/151272813490) passed all 86 ordinary replication tests without skips and rebuilt the extracted archive.

The four Windows application shards reported 1,613 top-level passes including seven paired cases and 14 Pause or rollback checks. Nine other cases skipped in those shards, including the [striped dynamic disk test](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49174500644/job/151273531307) because the runner could not convert virtual disks to dynamic disks. None of the 42 guest-only tests ran in CI.

### Next consistency check

Choose a recovery point that can be checked independently. A volume filter can observe the bytes the filesystem submits. It cannot recover an overwritten value that never reached the volume. If a workload needs every application transaction, plan for its application log or a cooperating writer. Keep the existing snapshot and file methods available.

| Question | Observed in the lab | Evidence still needed |
| --- | --- | --- |
| Can a separate writer generate reproducible changes? | The [SQLite trial](#sqlite-recovery-under-a-competing-writer) matched 48 database images and two independent snapshot witnesses. | More application types, workloads without a cooperating writer and longer runs with measured recovery times. |
| Can the receiver trust an ambiguous prefix? | [Reader loss](#live-delivery-while-the-writer-runs) stopped delivery at two. The initial SQLite storage request blocked acceptance at 30. | Repeat both failures after cold restarts. Never infer completion order from request arrival. |
| Can recovery preserve a final state? | [Ten checked replacements](#verified-replacement-after-loss) and one [later trial](#concurrent-ordinary-flushes) matched a full locked read. A separate run modified its old queue during inspection and was excluded. | A validated new recovery point while work continues, with proof of which transactions it contains. Each replacement begins a new stream. |

For the next disposable trial, use fresh overlays, a new scratch identity and an independent transaction log outside the observed volume. Record a durable sequence before requesting a supported application freeze. While the application is frozen, record its last committed transaction and take a snapshot. Identify the first transaction after thaw. Check that the snapshot includes the former and excludes the latter. Test a write racing a flush and a lost final receipt separately. Recover in the driver-free guest and compare both application invariants and the full image after a restart. A missing committed transaction, uncertain boundary or failed writer must block acceptance. A separate full comparison remains mandatory for the experimental change map.

Report the freeze interval, longest Pause wait, backlog, time since the last verified transaction and time to a checked recovery. The lab has no agreed production limits for these measurements. Do not use an ordinary Pause, a matching cursor, a clean CI run or an image hash alone to authorize a cutover.

### Lab scope and setup

On December 13, 2026 the owner [approved Windows volume driver development](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909#issuecomment-7676932287) following ffaf188. Only the disposable SIMM909-SRC and SIMM909-DST guests may install or exercise a driver. This experiment narrows attachment to one new 224 MiB volume on a 256 MiB scratch VHDX in SIMM909-SRC. Keep the other guest independent. Never enable test signing, install the driver or execute its tests on the host, CI, a runner or another machine. Leave the app, existing replication, Pause and release workflows alone.

DESKTOP has WinDbg 1.2612.1001.0 and workspace-local WDK and SDK NuGet packages at 10.0.26100.6584. The [initial x64 KMDF 1.31 prototype](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2365d4366d2e7a4e13b904a9c53b1c6ea0344618) 2365d43 compiled with MSVC 14.44 and warnings as errors. [CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49142062878) and the handoff check passed. The exact volume identity is supplied at compile time. It starts disarmed. The kernel ring is volatile and a new instance requires a fresh baseline.

Follow the [guest-only procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md). The first isolated trial is complete. [Concurrent ordinary flushes](#concurrent-ordinary-flushes) and [verified rollback](#guest-rollback-on-december-13) contain the first session’s results. Both guests returned to their powered-off state on their original disks. Use new disposable overlays and scratch disks for any future trial. Never reuse the former attachment identity.

### First device checks

Guest signing used a temporary nonexportable key, deleted after signing. Windows reported the signature valid and showed the filter only on X among six present volume stacks. The initial volume control path missed consumer cleanup. After the owner handle closed the window still reported active. A subsequent mount manager query caused an unrelated loss. The revised driver uses an admin-only control device with its own cleanup callback and exempts known read-only mount queries. The raw filesystem check now precedes opening the direct handle.

One boot with standard Driver Verifier limited to SimmVolLab.sys reported flags 0x001209bb. The unsigned driver SHA-256 was 11842e002b506a31b82e8f3e96a7824d0aeaff1fb03b7f0435f13d2e285df356 and the Go test executable SHA-256 was 708930f4f69e49f24ff50ef18c6fce61d0876c4aa626f036dbecb1f2a4a1dc90. The seven tests passed once and then four more times on Server 2025 build 26100. Two tracked pool allocations peaked at 4,210,808 bytes. The module unloaded after removing the binding and restarting the scratch node.

- Each trace checked six writes and six flushes across 17 records. The writer, replay and disk readback agreed. Duplicate receipts, truncated output, stale epochs, missing privilege and a second reader were checked.
- Across five runs, 80 disjoint asynchronous pairs matched direct reads. All 80 ambiguous overlapping pairs invalidated the window. Each wrap test acknowledged 1,011 records from 785 writes. With one slot free, a two-slot request poisoned the window without publishing a prefix. Local writes and a new baseline still worked.
- Closing the owner or exiting its process without cleanup invalidated the session. The next reader could only abandon the old window. No production listener, replication job or Pause behavior changed.

The [control and raw I/O checkpoint](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e6bc492a6e49169f156e965dbd417b81f50b36e8) e6bc492 passed all 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49144146949) and the handoff check. The filter did not attach automatically after reboot even with an unchanged per-device upper-filter entry. Deferring the guest integration registry checks until control open passed reader-exit, control and trace tests but did not resolve attachment.

### Attachment during boot

An instrumented guest-only build recorded stage 12 on boot. The expected computer name was available and the firmware description check failed. It succeeded after boot. The temporary build was removed. The new candidate checks computer name and PnP identity on attachment, then requires both firmware values and the Hyper-V guest and host names on every reader open. Its unsigned SHA-256 is e7794389b03dcd6d5213dd0f4d297c78ca37af12baa1eb2d07ff9017d3d2ba8a. The driver was signed and staged in the source overlay with targeted one-boot verification. DESKTOP memory fell below the lab startup threshold after shutdown. Both test guests were off at this checkpoint. No workload was stopped to make room.

The [startup change](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/2e189e2587e94ec4650e532101cd07ac092e9632) 2e189e2 passed 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49146156935) and the handoff check. CI does not install this driver or run its tests. The [sealed source and receiver trials](CONTINUOUS_REPLICATION_VOLUME_LAB.md#paused-capture-and-independent-replay) and separate NTFS writer were compiled for Windows amd64. Layout, baseline, release notes, renderer, ten layout and sharding tests and whitespace passed. Windows application dependency checks excluded both experimental packages with no tags and with both guest tags. The [cold boot](#cold-boot-and-live-capture-on-server-2025), [private replay](#grouped-capture-and-private-replay) and [NTFS](#ntfs-baseline-and-independent-replay) results follow separately.

After [b234520](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b234520fd800ee33720600310e480c6027d1857c), the [live intake and pressure checks](CONTINUOUS_REPLICATION_VOLUME_LAB.md#live-intake-and-journal-pressure) compile with the same guest tags. TestCaptureWhileWriting uses an independent paced writer and requires a complete ordered chain beyond a ring wrap. TestCapturePressure checks an unread head under journal pressure, continued local writes and refusal to publish a valid but incomplete journal prefix. Run both on RAW before formatting. The Windows and Linux app dependency checks passed. No guest claim is based on host compilation. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49148252139) for b234520 and its handoff check passed.

### Cold boot and live capture on Server 2025

The [live intake checkpoint](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/5c5082658bffe1bd0734907ba67f28003027d633) 5c50826 passed all 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49150077502) and the handoff check. The first Linux Chromium shard initially failed a narrow-column assertion. A failed-job retry passed on the same commit without changing UI code or assertions.

When memory recovered, SIMM909-SRC booted with the signed candidate already running. No manual node restart was needed for cold attachment. The guest signature was valid and exactly one of six volume stacks contained SimmVolLab. Driver Verifier confirmed the selected module with flags 0x001209bb. It tracked two pool allocations totaling 4,210,808 bytes.

The nine RAW cases passed once. Repetition exposed a zero-byte count on a 256 KiB asynchronous read despite success. An explicit wait alone still produced pending completion status on iteration 45. Go 1.20.14 compiler diagnostics showed the completion structures could be on a movable goroutine stack. The revised guest reader constructs each packet on the heap out of line, waits on its own manual-reset event, retrieves a separate completion count and keeps the request and buffer alive through the wait. No driver code changed for this fix.

The diagnostic compilation confirmed heap placement. Its test executable SHA-256 was be71bf779990d0e3d40468605e8bd969d37d7abf1d42878d9fbcdccec85ea6ad. The corrected reader passed 100 consecutive concurrency runs and all nine cases ten times. All 1,760 disjoint pairs replayed exactly and 1,760 ambiguous overlaps invalidated capture. A 1 MiB transfer published 64 slots. Each 2 MiB transfer completed locally with a size gap and no partial publication. A full input journal refused record 2 before invoking the callback. After the kernel ring filled, the local write still succeeded. The paused prefix reopened at 1 of 257 and the sender refused both missing and prefix-only seals.

A live timed run committed all 240 writes and 60 flushes while delivery remained paused. The writer never waited on the journal. Only 100 admissions completed before it finished. The largest sampled backlog reached 199 of 256 slots and total intake took 73.334 seconds. The independent chain and direct readback matched. This result leaves little room for a sustained writer on this storage. Measure grouped admission against the same trace before drawing performance conclusions.

A separate run captured 48 writes and 12 flushes in 0.733 seconds. Committing individually took another 18.908 seconds. The source reopened paused at 60 and published a seal. Its chain was ba07b27a4a1e76ba21934dc46bdb395c5dd3fc430195efeb0726f4b467d4de57. The volume window SHA-256 was e2093632deea766fe11c4f538ef0b3e77ae8d13f5768851fb13834d66080771e. Four synthetic files were exported through PowerShell Direct with matching hashes.

The normal Go build (SHA-256 6235e1872b1bff560635c1b4aac5f3c4486f3e0e0804ddc621d851c95108c09b) passed another 130 concurrency runs under the same verifier settings. All 2,080 disjoint pairs replayed correctly and all 2,080 ambiguous overlaps reported loss. After rechecking the selected guest, scratch, process and outstanding command, the operator interrupted power to the disposable source alone at epoch 7784. Windows reported a new boot and the driver attached to the same one of six volumes. The independent executable and receipt file survived intact. The flushed block matched. The new instance started disarmed at epoch zero and refused the previous receipt even when presented with the current epoch and sequence. All four sealed trial files were byte-identical by SHA-256 after the power cut. One-boot verification ended as expected.

### Grouped capture and private replay

After [f7a9151](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f7a915135bc0e75cffd40bd0019cc2f2c0807353), the driver gained bounded look-ahead for the current owner. The [group read procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#bounded-group-reads) keeps kernel and journal capacity independent. The owner can inspect at most 64 contiguous, ready records. The journal commits the group before any member can be acknowledged by the test reader. Driver receipts and receiver proofs still advance per record. Reader exit between two peeks and durable admission invalidates the window.

The unsigned driver SHA-256 was c0c8e1b919bdd1e8c64a46f9a0b302fbe8b232273a13d42ab355d33ab8bab790. The capture and independent decoder executable was f6821b106d2a404cb2182bf8434a45bd5781509f08b1ad9de4488cd0d4e9e177. The double-tagged paired executable was b1be3c8519d5f263780bcb5565249edf8caf94387a55fb4aa262873974952f30. Both guests ran Server 2025 build 26100. Only the source scratch node had a filter. The receiver kept Secure Boot on and its new 256 MiB disk RAW. None of four destination volume stacks contained the driver.

The first input journal survived the supervised power cut. The second used a single 60-record group. The destination verified four copied artifacts per trial. Its separate decoder rejected edits to the seed, seal, independent head, journal page and payload in each trial. It replayed both traces into file-only targets and reopened each paused at 60. Full readback of each 16 KiB data window matched the source SHA-256 e2093632deea766fe11c4f538ef0b3e77ae8d13f5768851fb13834d66080771e.

Pinned TLS over the private switch delivered both traces from the source journals. Each started paused and resumed on the destination first. The sender discarded the first valid proof, reopened its journal at zero confirmed and repeated the same record. Each receiver returned the identical proof without applying the change twice. Both sides reopened paused at generation 3 with 60 records confirmed from 61 attempts. The listener and guest firewall rule were gone after each run.

| Input | Ordered chain | Offline replay | Source process | Destination process |
| --- | --- | ---: | ---: | ---: |
| Individual | ba07b27a4a1e76ba21934dc46bdb395c5dd3fc430195efeb0726f4b467d4de57 | 9.87 s | 12.872 s | 13.923 s |
| Grouped | 1776a207dfc96de666fea43d1da94e3d5b5b9e6339ffcec37a0ac962341251a8 | 6.61 s | 13.880 s | 13.956 s |

The chains include different trial IDs. The two data images were identical. These elapsed times include setup and reopen. The paired replay tests cover sealed data and a test-only flush trailer. They do not stream an open volume or establish durable hardware ordering.

### Matched driver intake trials

After shutting down the destination, the grouped driver attached automatically on a clean boot. Driver Verifier confirmed SimmVolLab.sys alone with flags 0x001209bb. All ten RAW and reader tests passed ten times. Of 160 overlapping pairs, 159 ambiguities invalidated capture and one pair completed serially with correct readback. All 160 disjoint pairs matched. Another 100 runs each of the concurrency and bounded read tests passed. All 1,600 additional disjoint pairs matched and 1,600 conflicting pairs reported loss. An input journal with space for either member of a pair but insufficient space for both rejected the group before the callback. Neither slot changed. Reader exit invalidated the window.

The comparison used the same source boot, signed module, storage, journal sizes and test executable, in individual, grouped, grouped, individual order. Each run used a new trial ID. For an already sealed window of 48 writes and 12 flushes, the 60 individual commits took 15.718 and 15.343 seconds. Each grouped run committed all 60 in one operation, taking 0.222 and 0.203 seconds. The independently read data matched in all four.

For live capture a writer issued 240 writes at 125 ms intervals with one flush per four writes. The reader took only completed records, without waiting to build larger groups. Delivery remained paused. Each run committed 300 records, matched the independent chain for its epoch and reproduced the same 16 KiB image SHA-256 7ecd092930fef6cdfb1e499710431dde440055dc149de18585066d3bf75edd47.

| Intake | Commits | Largest group | Records acknowledged before writer exit | Largest sampled backlog of 256 | Total seconds |
| --- | ---: | ---: | ---: | ---: | ---: |
| Individual | 300 | 1 | 83 | 216 | 85.276 |
| Grouped | 163 | 4 | 296 | 4 | 30.364 |
| Grouped | 116 | 5 | 295 | 5 | 30.370 |
| Individual | 300 | 1 | 103 | 196 | 72.204 |

These are two trials per mode on shared lab storage. Sampling can miss short peaks. The workload is deliberately paced. No claim about production throughput, lossless outage duration, Pause latency or recovery objectives follows from it.

All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49162027218) and the handoff check passed on f7a9151. After all RAW tests, the lab operator verified the host and guest scratch identities and formatted only that partition as NTFS with 4 KiB clusters. The first locked baseline stopped 4,096 bytes short of the 224 MiB partition before arming the driver. The filesystem reported 234,876,928 bytes. The remedy and the limits of the mounted baseline follow.

### NTFS baseline and independent replay

After [036e800](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/036e8009b1bd304ef3c2195f51bac9095534a99c), the [NTFS procedure](CONTINUOUS_REPLICATION_VOLUME_LAB.md#ntfs-file-and-mapped-writes) used read-only access to verify the complete partition, including the last 4,096 bytes. The locked preflight and mounted seed differed. Opening NTFS also triggered private controls. The observer now recognizes only three additional documented operations that leave volume contents unchanged. For a control-related gap, the owner can inspect up to sixteen distinct control codes. No control buffers are returned.

All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49163818925) and the handoff check passed on 036e800. The source guest loaded the filter on one of six volumes with targeted Driver Verifier flags 0x001209bb. Two tracked allocations peaked at 4,210,880 bytes. SHA-256 values for this run follow.

| Input | SHA-256 |
| --- | --- |
| Unsigned x64 driver | c906402c85ec0476fc20f7dc67eadcbf1d6f38ee5d5901a60162b427a6d19ee1 |
| Signed copy in the source guest | 935b1e5de099b1c8ac2ec8f615c74718a130dc1b17f8074cff3a36dd03c6ccd4 |
| Independent x64 writer | e596ff179397ddc58a84c182adccf16b564488e51d44e77141b69e4a05ea79ae |
| Initial capture executable | e69eb4fe903cbb16ea13d53a94f3166952a5edc3755081f2ab02fab593d7d253 |
| Remount tests and destination decoder | 0c8c53e8541daf40eb92c189c932eeb3776015b6912893fc6220a6565a3283da |

TestNTFSRemountGap deliberately armed before unlocking. All three trials encountered 0x2d1190 first and then observed 0x66001b, 0x700f8 and 0x70214. The local file matched after all six writes. Each window stayed unusable, including after owner exit. A second reader could neither retrieve the list nor take over the window. Ten repeats each of the control, handle close and reader process exit tests passed.

The positive trial discards the locked preflight and primes the reopened volume. The driver must cover two identical full reads with no observed writes before the independent writer may start. One repeat detected a 4 KiB paging write at offset 75,927,552 during this check. It stopped before the writer and published nothing. The operator recorded the failure, restarted only the scratch node and rechecked the single binding. Two fresh rounds then passed in all three modes. Never accept a moving baseline.

Each mode passed three in-memory replays and one [sealed input journal trial](CONTINUOUS_REPLICATION_VOLUME_LAB.md#full-partition-replay). The table covers the three sealed trials. The source compared every partition byte under the final lock, reopened the test file and reopened the source journal paused. Four synthetic files per trial crossed PowerShell Direct with matching hashes. The destination had no driver on any of its four volumes. Its independent decoder rejected an altered payload for each trial, applied the changes to an ordinary temporary file and reopened exactly 234,881,024 bytes with the matching source digest.

| Mode | Data records | Paging records | Payload bytes | Flushes | Writer states at flush | Reopened partition SHA-256 |
| --- | ---: | ---: | ---: | ---: | ---: | --- |
| Cached | 35 | 28 | 217,088 | 16 | 6/6 | 356beca94dcdbc96b1b9efab313f6cf46633de8b222d005067ad207b131d1d9f |
| Memory mapped | 27 | 20 | 180,224 | 16 | 6/6 | a2818ba6dfadd38b65351b04608a820e05eaf8560928c7bd9836d50da253b5b5 |
| Same-offset overwrite | 35 | 28 | 217,088 | 16 | 6/6 | fcc2d53c95b7bf0889a91058187de07184f418961982069b050c6e0cce91b27b |

None of the six transient versions in any successful overwrite trial appeared in volume replay. The observed flush states and final bytes provide no guarantee of every application write. Both earlier 60-record RAW trials also passed again after sharing the journal decoder. Tagged Windows vet, compile-only builds, Windows and Linux application dependency exclusions, layout, baseline, release notes, renderer, ten Python tests and whitespace passed.

### Mixed NTFS workload across a ring wrap

After [3312cf7](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3312cf7103801271c3a2821512c20f68b8df11d3), the [mixed test](CONTINUOUS_REPLICATION_VOLUME_LAB.md#live-ntfs-intake) added an independent 108-change workload with 36 changes per write path and one flush per change. The reader consumes while the process runs. It rechecks each contiguous group at admission, validates storage fragments across groups and acknowledges each record only after the group commits. Delivery stays paused. All six trials used targeted one-boot Driver Verifier. The first two used the earlier observer. The remaining four used an added diagnostic for the conflicting requests. No ordering check was relaxed. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49165635888) and the handoff check passed on 3312cf7.

**One of six mixed NTFS captures passed.** These are development trials across reader revisions. They demonstrate a repeatable ordering problem and do not estimate a production success rate. Five failed trials had no seal. Each new run used a new volume baseline.

| Trial | Last driver receipt | Driver tail | Input journal | Result |
| ---: | ---: | ---: | --- | --- |
| 1 | 106 | 115 | 110 verified | Flush during unfinished I/O |
| 2 | 230 | 237 | 232 verified | Paging write during unfinished I/O |
| 3 | 8 | 15 | Interrupted group, zero head | Paging write during an unfinished flush |
| 4 | 337 | 337 | 337 verified | Complete source and independent replay |
| 5 | 234 | 243 | 238 verified | Paging write during an unfinished flush |
| 6 | 272 | 275 | 272 verified | Paging write during an unfinished flush |

The first two runs cancelled the fixture process on test failure. They establish no final writer result. Starting with trial 3 the reader waits for the independent writer under its own deadline, even after capture fails. All three later failed trials reproduced the writer's final local file. Operations on a lost window were refused. Detail 0x00010e11 in each case identified one unfinished flush when a paging write arrived. The third trial interrupted a group while its contents were being rechecked. The independent decoder and OpenBufferedSource on a copy both refused the zero head. The revised callback returns an I/O error to CaptureBatch so it can record reconciliation before stopping.

In trial 4, 298 records were acknowledged before the writer exited. Live intake took 23.260 s. The 85 commits covered 216 data records, 209 of them paging writes, and 121 flushes. Payload totaled 1,028,096 bytes. The largest group and sampled backlog were each 36. The 256-slot driver ring wrapped. The full ordered chain was f3253dc1a1c457d08cd742d6bbb4518efa8d3293989d10bffafc8c23cf1d2052. The locked source and the destination's reopened 224 MiB temporary file matched SHA-256 b02535d6ab2e2ea5379ef8476e6fd6a0e992cfcf174b163a3def4e13859d9900. Both readers matched 108 of 108 file states at flushes. No intermediate overwrite was observed. The independent decoder also rejected seven invalid inputs per trial for this run and the three earlier short images.

A separate short run detected different bytes in the two monitored reads. Disarmed preflight now takes bounded samples until two adjacent reads agree. All samples are discarded. There is still exactly one attempt at two identical, monitored reads. All three short modes then passed with the revised reader, including the reopened journal check. The control, handle and process exit cases passed ten times each. Tagged Windows vet, builds, application dependency exclusions, layout, baseline, release notes, renderer, ten Python tests and whitespace passed.

The unsigned diagnostic driver SHA-256 was 05be2624f94c000cec383f7e0a4ba5bf7eacff5496680b69e1c085490f9033c6. Only the source scratch volume used the guest-signed module 174e2099f02a20c8db58d3e3f22ec46fa0b5ef654f2fee7400ee79d13a3e2a8d. The writer was acf904fd15d5d29a34525f2d362350db2f479c7eb1377e9d814531cb633808b1. Trial 4 used reader 1daf56abd1e32a522324e9cdef83f255d41c47d2996648a0ed545a90e7ddc504. The last two trials used ecd811dabc6fe91af5cf69de1899d3f2f4ac10987882bfcc83a21b89f4a1c6d1.

### Private NTFS delivery from sealed journals

After [bfe5ff3](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/bfe5ff3372542352fb6efe83f04c6e4a284ace6a), [private NTFS delivery](CONTINUOUS_REPLICATION_VOLUME_LAB.md#paired-ntfs-delivery) used the existing test transport and the real buffered source and target journals. All four inputs had already passed the complete locked partition comparison. Only a compressed starting baseline and a seal were staged in each destination input directory. No source record file was used by the network receiver. PowerShell Direct verified the hashes. The seed confirmation and changes used pinned TLS over the isolated private switch. The source worked on a copy of its paused queues. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49167423496) and the handoff check passed on bfe5ff3. The Linux Chromium assertion for Revert choices failed initially and passed unchanged on a failed-job retry.

The first paused drain sent nothing. The receiver resumed first. Each sender discarded the first proof and reopened at zero confirmed. The receiver returned an identical proof on the retry. Both ends reopened paused at generation 3. Independently reading the receiver's own closed target journal verified the complete chain and each state below. The decoder rejected header edits, first and last history edits and truncation. The resulting file was exactly 234,881,024 bytes in all four trials. No volume was attached to it.

| Mode | Confirmed / attempts | Flushes | File states | Reopened partition SHA-256 |
| --- | ---: | ---: | ---: | --- |
| Cached | 55 / 56 | 17 | 6/6 | f3161e7c55f1ea272d6171bbb891deb622aca5f2569f487212e05bdd35f52bb8 |
| Memory mapped | 44 / 45 | 17 | 6/6 | 79343e709780f7afae0cf3333a222f7c756339c8ed701b264cc0774b642eded7 |
| Same-offset overwrite | 51 / 52 | 16 | 6/6 | e20de7efa4c4f2a2bd644ff098f084aca1dc1da4b6dbebb22f6feedf24df0d72 |
| Mixed trial 4 | 337 / 338 | 121 | 108/108 | b02535d6ab2e2ea5379ef8476e6fd6a0e992cfcf174b163a3def4e13859d9900 |

The paired test executable SHA-256 was 03a29bc9df8c9de87e3308e26739d7bc55bb0e708f26d056a15331e0c469202a. The independent reader was f5215e7956f109cb52eaf08ee893ecfddc0457826a43a2b20a8cc992d423e212. The earlier RAW paired path also confirmed 60 records in 61 attempts with the expected SHA-256. All five temporary rules and listeners were gone after their runs. Four prior offline NTFS images and two prior RAW inputs passed again. Two concurrent PowerShell Direct session opens failed. Serial retries succeeded without a configuration change. Use one management session per guest at a time.

Both tagged Windows test builds and vet passed. The app dependency checks still excluded both experimental packages on Windows and Linux. Layout, baseline, renderer, release notes, ten Python tests and whitespace passed. No app route, package, queue limit or Pause behavior changed. These results qualify only the specific sealed transfers. They do not resolve live capture conflicts. Never deliver the failed epoch or represent a replacement as recovery of missing intermediate writes.

### Verified replacement after loss

After [f8e3e2c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f8e3e2c10325c4006ac32fdfe8f5e0d30d2adfc6), [recovery tests](CONTINUOUS_REPLICATION_VOLUME_LAB.md#replacement-after-a-capture-gap) on the Server 2025 pair used one 224 MiB NTFS partition. A handoff to the new epoch was never automatic. This experiment leaves the old journal unpublished and both new sides paused at zero. A fresh proof cannot advance the old stream or bypass Pause. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49170619568) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49170619567) passed on f8e3e2c.

The KMDF observer now counts write attempts and marks 4 KiB ranges from Arm through a full ring or concurrent I/O gap. The 7,168-byte bitmap includes acknowledged changes and local file writes made after the loss. Only the same reader may sample it with no I/O pending. A later remount or loss of the owner invalidated a previously readable map. Two saturation trials on consecutive epochs retained only the new file's page. All of these tests used 273 synchronous unbuffered writes per burst and verified local readback. The first failure remained visible after invalidation. A remount with no previous gap refused map access too.

For each trial the source journaled a marker before the gap and flushed a second one afterward. The independent mixed writer still finished all 108 changes. With the source exclusively locked, the reader patched a copy of the original image from the indicated pages. It independently compared every byte against a full read and verified a second identical counter and bitmap. The destination received the old compressed image, count and bitmap, pages and a separate manifest by PowerShell Direct. Its independent page scan and reopened file matched the entire source. No receiver mounted an image or wrote a disk device.

| Trigger | Driver acknowledged / tail | Attempted writes | Pages reread | Rebuilt SHA-256 |
| --- | ---: | ---: | ---: | --- |
| Stopped reader, conflict | 4 / 176 | 213 | 49 | a829a2cfc29ba1abd7db8b6d092adf019f0c0cd64e4f1610c8c5a228f5018fda |
| Stopped reader, full | 4 / 260 | 213 | 49 | 6a11edfd07534de3937d65ee2fc6eb23e58900a83fc71cbde1222c18733db462 |
| Forced full | 3 / 259 | 489 | 53 | da6891c13071f5777b563e644837ad3c65e546ea0cfeadb4601dcb81a5ca7b72 |
| Forced full | 3 / 259 | 487 | 53 | 38aa1d4998c50ea4c12545296394f3767a6eeb6ef9cd0bfda54345c1fa67bf77 |
| Stopped reader, conflict | 6 / 213 | 215 | 52 | b8fd85c217af1373de6a7458a02cc8852eede6653e756903f64b374237c894f4 |
| Forced full | 4 / 260 | 487 | 51 | e357aa7444860c7b3705961208bc58fc93748fdba4f53ecb2575b39730e047bb |
| Live conflict during admission | 72 / 76 | 215 | 53 | 1a99b1bc9bcf23a3bea4fc5591722b8d7314422919b7bdc360591bcc821b688d |
| Forced full during admission | 3 / 259 | 489 | 49 | 282391e95f653e5bb08fe0464b45fe3db68f39f1f6e4c38ac38456157e519591 |
| Forced full, checked on copies | 3 / 259 | 486 | 53 | 066c12c9508ae59c4ea94a75e129cc6871e1536dc994b332a8f2762e11f4e3fc |
| Live conflict after wrap | 263 / 269 | 216 | 51 | 4be9ff05c88d2e754522eb549e43b46e38b33575af836f3989c7abe4d9ef6868 |

The first three trials rejected seven altered inputs each. The fourth added an eighth case with a correct checksum and a reused epoch. Substituting one old 4 KiB marker page in a separate receiving journal required reconciliation and withheld a seed receipt. From trial five this also had to hold after reopening. The two interrupted admissions left a zero head. Neither the independent decoder nor an ordinary journal reopen on a copy could resume them. The first live case had committed six records before the writer started and 72 by the conflict. Its original three journal files were byte-identical after the separate receipt came back.

One further live trial reached 281 driver receipts, tail 287 and 283 journaled records. A flush collided with an unfinished flush. Both full hashes matched, but the old journal comparison failed. The test had invoked ordinary recovery on the original files. Reopen legitimately recorded the deferred boundary of 283 in the paused queue. Its digest matched the captured head, with zero queued or confirmed records. Exclude this trial. The revised checks reopen only disposable copies of abandoned journals. Both reruns compared the three originals successfully. In the live rerun a paging write arrived during an unfinished flush after ring wrap. The journal held 266 records, three beyond the driver's last receipt. The driver made no subsequent record available. The rebuilt partition matched despite the interruption.

The strict path remains separate. In a later live trial an incoming flush raced a paging write (0x11d02). At 122 receipts and tail 126, 124 records were independently readable. No seal or delivery was permitted and the local writer's final bytes matched. Another strict trial stopped at 244 receipts and tail 247 on two concurrent flushes (0x10e02). It verified the 244-record prefix and local file and refused publication. These two additional failures are separate from the original one success in six mixed trials. A fresh cached capture on the revised reader reproduced 51 records, 16 flushes, six file states and the full SHA-256 a79158aa626601e8c842dcbf455f59e25a5f84ff089fd41f36eab5329f40f96c on the driver-free receiver. The short cached, mapped and overwrite runs each matched all six flushed states. Three changing baselines caused early stops before the overwrite, live recovery and forced saturation writers. Each left the fixture unchanged with zero acknowledgments, no journal or seal and no map access. In two cases a 4 KiB paging write was seen at offset 75,927,552 after one quiet interval. Disarmed preflight now requires two consecutive quiet intervals and the monitored reads must still pass on the first attempt. Subsequent trials used new IDs and new baselines.

The x64 driver was 0b5459e46dc0fed34bbcd565c5ed3634a74a56c29894a986f96cc643b10b4ae7 before guest signing and 0764982469c3558bf1957897e91968cd85957b7a3e23caff7f077d7535287d61 in the source guest. The last reader was ae840dc5f77ab1abf0fc01d82034c048c23a8e9374a10157ed10435cfabd792f. With targeted one-boot verification at 0x001209bb, two pool allocations peaked at 4,218,064 bytes. Attachment was one of six volumes at source and zero of four at destination. The three reader lifecycle cases passed ten times each. Tagged builds, vet, Windows and Linux dependency exclusions, layout, baseline, renderer, release notes, ten Python tests and whitespace passed.

This does not qualify ordered capture. Full comparisons and starting images remain necessary and the bitmap cannot recover intermediate versions. No live handover, automatic recovery, application-consistent snapshot, production storage or real target volume has been qualified. Keep the app and Pause unchanged.

### Concurrent ordinary flushes

After [5db78d4](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/5db78d457d138478deaa12c72165774998ac77bd), the [separate experiment](CONTINUOUS_REPLICATION_VOLUME_LAB.md#concurrent-ordinary-flushes) retains every flush and never admits a write past an unfinished flush. A second ordinary flush can refer to the same volume bytes if the observer has admitted no intervening write. Only the new opt-in mode permits this. It requires a normal flush with no extra stack flags or paging I/O. The driver checks all unfinished slots and validates every completion. The ordinary Arm behavior is unchanged. The final seal counts flushes admitted while other flushes were unfinished. This is not a measurement of controller persistence. Tagged compilation and vet, Windows and Linux app dependency checks, layout, baseline, renderer, release notes, 13 Python tests and whitespace checks passed. All 25 [CI jobs](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49172742020) and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49172742019) passed on 5db78d4.

An eight-handle trial completed all 96 file flush calls in each mode. Strict capture stopped at the second overlapping request with loss 3 and detail 0x10e02. The other mode retained 127 records including 106 volume flushes, 83 admitted concurrently. The complete replay matched SHA-256 fc5bc7b00563623a1fe24ea3ed1720a3226e7961e25c83d12bceacd41f0012c4. Both local files remained unchanged. In the separate 108-change mixed workload a paging write overlapped a flush (0x10e11). The opt-in observer stopped at 54 receipts with tail 57. The 54-record prefix and writer's final local file verified. There was no seal.

The following short trials added the 96 file calls after each independent writer. Each image passed a separate offline reconstruction and a pinned TLS transfer using only a staged seed and seal on the receiver. After losing the first receipt each sender reopened at zero confirmed and retried. The receiver acknowledged the retry without duplicating the first record. Both sides reopened paused at generation 3. Independent replay of the target journal matched all six flushed file states and all 234,881,024 bytes per trial.

| Writer | Admitted overlaps | Volume flushes | Confirmed / attempts | Reopened SHA-256 |
| --- | ---: | ---: | ---: | --- |
| Cached | 82 | 112 | 147 / 148 | a66f9b6de3a0e900ad40c30b1aaac0ca70c4f52a7a4c55e216457886470a8ff1 |
| Mapped | 83 | 112 | 139 / 140 | 4d3f5b42e1464bf8a5e2573114199e44c259d77317b69e2182278d0d45c93c54 |
| Overwrite | 78 | 112 | 147 / 148 | cf499e7eaf56e12a79e0abc7414449426646c0106fef0cc3b6ce4078ebc23a86 |

Each destination replay saw 97 adjacent flush pairs. The seal identifies which arm was used and the observed overlap count. Each offline reader rejected nine invalid inputs, including two properly checksummed but inconsistent counts. The receiver journal reader rejected four alterations in each run. There were 433 confirmations from 436 attempts. All three temporary rules and listeners were gone after use. As before, none of the six transient versions in the overwrite run was observed.

The unsigned driver was 04a40a5f02473131f35704f2772ee2f542db0fb7fdea20b044080fe6ac7114f3. The guest-signed copy was ca21ecca9b6d9704422e62049d4a4a51e3e7c83aac78c7533764353aa215b37a. The paired test executable was 13fc39da887d01c021e5d3a4ec65ff179ddcf283f8375159945b7931786f4efe. The cached and mapped runs used reader 0de33fa51c3990426594e2aa8798c57b317f2d2840c097702269da40d9e844a1. The overwrite reader was 03c889ef4ad27ba82744e34e3e006fb9515acecae4e8d5d4bc656c27de19a061.

The opt-in recovery test started with three journaled records. It reached 279 receipts with tail 281 when a paging write arrived during a flush. It counted 213 attempted writes, reread 49 pages (200,704 bytes) and compared the resulting image with a separate complete locked read. The driver-free receiver rebuilt SHA-256 99267e24a8dd8af5d8413959ae8f8645dd11c723d1ebbecb7b89041d3d4388f4. The incomplete target still refused a receipt after reopen. The replacement proof could neither advance the old stream nor bypass Pause. The original journal was byte-identical at 279.

The source reported one matching volume stack out of six under targeted one-boot Driver Verifier with flags 0x001209bb. The two pool allocations peaked at 4,218,080 bytes. Ten repetitions each of the control, owner close and reader exit cases passed. The destination had zero matches among four volumes.

Both disposable guests shut down normally. They then started one at a time. The driver-free destination booted at 22:21:48 UTC on December 13. The source was off. TestReceivedNTFS independently replayed all seven actual target journals including the four older seals, with 920 records, 144 flushed states and seven exact 224 MiB hashes. TestPausedRebuiltTarget reverified five replacement seeds and kept them paused at zero. No source records or seeds were retransmitted.

The destination was off when the source booted at 22:25:03 UTC. The signed driver was attached to the single expected scratch volume and started disarmed at epoch zero with no pending requests, entries or receipts. TestDeliveredNTFS reopened copies of all seven sender queues at generation 3. All matched their sealed chain and the receiver position with zero pending, deferred or undelivered data and no attempted delivery. The five returned replacement proofs were still refused for their old streams and blocked by Pause on the new ones. Original journals were unchanged at 72, 3, 3, 266 and 279. The first two interrupted admissions remained unusable. The post-restart reader SHA-256 was b12743675c8c59e6210f9b1a3d785e32cfdcdf1ec4abc4821b59d8e90cc45862.

After the normal source boot, strict mode again rejected a second outstanding flush. The opt-in check observed 84 overlapping ordinary flushes among 106 volume flushes. All 127 records replayed to SHA-256 b79c7296655a2ea6df654658f8d8003999327aa5a29b075ab4222d507bbf795b. Both sets of 96 local calls completed.

Eight Go package listings checked both Windows and Linux amd64 with neither build tag, either one or both. Only Windows with simm_volume_lab included the volume lab. Only Windows with both tags selected the paired test. The layout guard reads names and source headers only. It rejected synthetic examples of untagged tests, generated attachment identities, driver binaries, certificates and disk images. The layout check and its eight tests also passed in a Git archive of the staged lab and required application paths without checkout metadata.

### Guest rollback on December 13

The one-boot verifier selection expired on restart. The source guest reported no active verified drivers and no configured flags. Detach removed only the scratch-volume binding. The device restarted, the stopped service and installed image were removed, its temporary trust entry was deleted and no test certificate remained in the guest stores. The final stack count was zero of six. Test signing was set back to No in the disposable source. Both guests had zero recorded bugcheck events and no minidumps in the final sessions.

The DESKTOP audit at 22:32 UTC found both disposable guests off with automatic start disabled, Secure Boot enabled, two vCPUs and 2 GiB startup memory apiece. Each retained one adapter on SIMM909-Private with no installation media or checkpoints. All four original VHDX identifiers, paths and SHA-256 values matched their pre-test records. Only then were the detached OS children and scratch VHDX files discarded. BUILDVM01 was still running with 24 GiB and eight vCPUs. No host driver registration or active driver image was present. The pinned tools and private test logs remain outside the repository.

The new engine remains inactive. These trials do not recover unobserved writes between flushes or prove an application-consistent boundary. Keep production jobs, Pause, release files and the draft state unchanged. Further work should distinguish a validated point-in-time copy from a requirement to recover every intermediate change. Test a documented consistency boundary with an independent writer before considering any integration. Use fresh isolated overlays and new scratch identities for any driver work. The lab certificate is unsuitable for distribution. Plan [Windows Server driver qualification and signing](https://learn.microsoft.com/en-us/windows-hardware/drivers/dashboard/driver-signing-offerings) separately. Keep the Windows build, signing, publication, download and updater checks ahead of any related release material.

## Windows guest qualification for #909 (development only)

[Draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) on feat/continuous-replication-foundation resumed at b31a47a827ef878ca06b07d67a36a761793df817. The new [NTFS restart test](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/cda93b8df150a75dac09dae02cccf626ec21dfbd) cda93b8df150a75dac09dae02cccf626ec21dfbd is limited to Windows test builds with simm_repl_lab. The ordinary application still excludes the engine. Keep existing jobs, replication methods, pairing, Pause and release files unchanged. Leave the PR in draft.

- Verified execution on DESKTOP, Windows 11 Pro build 26300. BUILDVM01 was the only guest, running with eight vCPUs and 24 GiB static RAM on the Default Switch. Both existing switches were internal. No existing guest, switch, build service or runner was reconfigured.
- The host had 61.6 GiB usable memory. Windows reported 10,351 MiB available and 20,256 MiB of commit headroom before provisioning. The balancer counter reported 63,120 MiB, about the entire host, so sizing used the lower Windows number. The separate NTFS lab disk had about 2,689 GiB available. Local media included Server 2022 and 2025 evaluation images and Server 2025 volume media. The existing Hyper-V ISO contained Standard Core at index 1, build 26100.32230.
- Before provisioning, free NTFS space in GiB was 53.44 on C, 5,699.59 on D, 1,744.17 on E, 2,689.08 on G and 170.53 on H. BUILDVM01 used E. The lab used G. The Default Switch and WSL (Hyper-V firewall) were internal. The Server 2025 volume ISO on E matched SHA-256 cf96e924b4e7551169e09ef2a42d81340cdef11eaadf4bd4ac7bf1cdad5178a4. Each test guest also received a separate 3 GiB NTFS workload disk and a temporary 96 MiB NTFS scratch disk.
- Created only SIMM909-SRC and SIMM909-DST on SIMM909-Private. Each has two lower-weight vCPUs, 2 GiB static RAM, a separate dynamic 48 GiB system disk, Secure Boot, no automatic start and one private NIC. Management uses PowerShell Direct. Keep guest setup files, lab accounts and one-time pairing codes out of Git and logs.
- Go 1.20.14 windows/amd64 built the tagged package test binary with SHA-256 6f85ae14c56c1242b95dada852e71647996976070ef6e0a8c82982c6936ed28e. Tagged package vet, layout, release notes, renderer, original baseline, five layout tests, five sharding tests and whitespace passed. Both NTFS tests skipped without explicit lab settings. An intentional launch on a normal TEMP failed the volume guard before any fixture was created.
- The isolated DESKTOP tests passed for checkpoints 13–15. The [checkpoint 16 comparison](#checkpoint-16-measurements-on-desktop) and [group interruption trials](#group-publication-across-guest-power-loss) also passed. Read [the remaining limits](#limits-and-next-work) before continuing. Do not enable integration, promotion or publication. Build, sign, validate, publish and verify Windows and its updater before release-related README, tour, screenshot or demo work.

Final audit on DESKTOP at 05:23 UTC on December 13, 2026 found both test VMs shut down with automatic start disabled. BUILDVM01 remained running on the Default Switch with eight virtual processors and 24 GiB. The private switch and the two pairs of OS and data disks remain available. Their four VHDX files occupied 18.29 GiB in total. All three temporary scratch disks, including the first discarded case, were detached and removed after checking the evidence and disk identities. Use new scratch disks for any destructive retest. No installation media is mounted. Windows reported 11,799 MiB available.

### Checkpoint 16 bounded cooperative intake

[Source](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0f4a7c64c7a9cd81031ba8922921aa6c21379585) 0f4a7c64c7a9cd81031ba8922921aa6c21379585 follows the [DESKTOP evidence](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/39658181dd61773d1f6877831e7a9c9eb8305232) 39658181dd61773d1f6877831e7a9c9eb8305232. The existing Capture path and all delivery and Pause operations are unchanged. CaptureBatch is a separate method on the inactive BufferedSource. Only tests call it. The experiment asks how much of the observed flush cost can be removed without changing an individual event, frame, on-disk version, chain position, replay or durable receipt.

- Admit one to 64 records after checking every declared length, the previous head, cursor overflow, per-record queue capacity, complete input space and a total encoded limit of 4 MiB plus one frame header. An invalid or full group cannot call the reader. The callback must wait for admission, supply one exact result at each index and stop on error. It may reuse its data buffer.
- Sync the invalidated independent head before invoking the producer. Write all ordinary frames into free input-ring space, including wrap, sync and read back the data, publish one input checkpoint, then sync the final independent head. The zero head is the durable interruption marker for this input-only operation. On any uncertain read or write stop using that handle. A zero or inconsistent head requires a new baseline. Never silently accept a partial group.
- Pause still stops delivery and permits capture. A callback runs under the existing producer lock. Group size and byte count bound admitted work but do not limit a stalled callback. A concurrent Pause can wait for the current group. This is a cooperative writer experiment, unsuitable as a default for a live producer.

Windows amd64 Go 1.20.14 passed all seven TestCaptureBatch tests four times with -race. They cover split headers, exact file identity including slack before and after replay, a reused callback buffer, altered size instructions, pre-admission refusal, pressure and overflow, concurrent Pause during a send, lost receipts, callback error and panic, partial writes, sync errors and five abrupt child exits. The first four exit points refused recovery. The final published group reopened with its complete chain. The two-record wrapped comparison needed four input and head flushes instead of ten. The tagged application fixture separately matched both methods at cursor 519 with a short final group, and the marker fixture passed. Without guest settings the manual entry skipped. Tagged vet, layout, formatting and whitespace checks passed.

    go test -buildvcs=false -race -count=4 -run '^TestCaptureBatch' ./internal/continuousrepl
    go test -buildvcs=false -tags=simm_repl_lab -count=1 -run '^TestContinuousReplication(CaptureComparison|TrialGate)$' ./src/app

Use the [private guest instructions](#request-loss-receipt-loss-and-sustained-replay) with TestContinuousReplicationRecoveryLab. The tagged test executable SHA-256 was 0087461456da6464a15aab3f3176d3c19f11588e9cf79535fd3878847d0505bb. For each run use a fresh epoch and fresh pairing. Run compare-single, compare-group, compare-group and compare-single in that order. Each run writes, flushes and reads back 512 overlapping 4 KiB changes, with 16 of each 64 arriving during drain. Hold the logical rate at 256 KiB/s and keep the same disks and VM settings. The group size is eight. Require 512 separate receipts, no outstanding input, a reopened paused cursor of 1012, matching independent bytes and a checked chain on both guests. Observe the longest capture call, the per-disk and adapter counters and confirmation age separately. These runs do not inject a link outage.

### Checkpoint 16 measurements on DESKTOP

Each of the two passes used single writes, groups of eight, groups of eight and single writes in that order. All eight runs had distinct epochs. Both guests retained their disk and memory settings, and all runs used the same workload, logical rate limit and delivery format. Source elapsed time covers setup through verification. Each batch added 16 changes while draining the first 48, so ingest and drain times overlap. The oldest measurement spans the first admission through completion of the batch. A capture call can delay concurrent Pause, but these timings measure neither Pause latency nor a production recovery point objective.

The data disk error count rose from 3 to 4 on the source in run 1 and the target in run 2. On December 13, 2026 at 04:48:02.885 UTC on the source and 04:50:00.584 UTC on the target, each guest recorded Storport event 549 on all three disks, including idle scratch, within 659–660 seconds of its own boot. Each event reported zero data bytes, command 0x4D ([LOG SENSE](https://www.t10.org/lists/op-num.htm)), [SRB status 0x06](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/srb/ns-srb-_storage_request_block), SCSI status 0x02, sense key 5 and [20h/00h](https://www.t10.org/lists/asc-num.htm) for an unsupported command. The events identify a query. There was no matching read, write or flush error. The issuer is unknown. Four additional zero-byte events mapped to the two empty DVD drives on each guest, SCSI locations 1 and 2. The OS, data and scratch disks were at 0, 4 and 5. Keep these runs in the record and interpret the repeat separately.

All eight runs wrote and read back 2,097,152 bytes apiece. Each confirmed 2,099,200 logical payload bytes including offsets, with no extra attempt. Peak backlog reached 64 and ended at zero. Both journals reopened paused at 1012, generation 1. The independent decoder verified the header checksums, all 4,096 target frames, each writer offset and payload, the complete chain, the 32-byte producer head and the last revolution of each source ring. The source writer and every reconstructed target matched SHA-256 873fe740bf73a2bf3924e6beef0b4426a70cd700ec055f8365935f513879499c.

| Run | Admission | Ingest s | Drain s | Elapsed s | Confirmed KiB/s | Longest call s | Oldest through batch s | Source / target flushes |
| ---: | --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | Single | 85.549 | 101.569 | 167.431 | 12.244 | 0.700 | 28.370 | 6,203 / 1,569 |
| 2 | Eight | 22.344 | 106.867 | 124.237 | 16.501 | 0.665 | 22.112 | 3,001 / 1,561 |
| 3 | Eight | 30.178 | 142.031 | 164.858 | 12.435 | 0.937 | 25.844 | 3,007 / 1,563 |
| 4 | Single | 134.067 | 170.899 | 271.057 | 7.563 | 0.531 | 39.451 | 6,226 / 1,585 |
| 5 | Single | 137.485 | 173.796 | 278.688 | 7.356 | 0.705 | 40.926 | 6,224 / 1,582 |
| 6 | Eight | 25.711 | 139.355 | 158.945 | 12.898 | 0.633 | 22.911 | 3,009 / 1,563 |
| 7 | Eight | 26.046 | 140.194 | 160.224 | 12.795 | 0.872 | 20.753 | 3,009 / 1,564 |
| 8 | Single | 123.840 | 165.387 | 257.398 | 7.964 | 0.456 | 38.057 | 6,224 / 1,579 |

Runs 5–8 repeated the order with fresh pairings and no increase in any of the six virtual disk error counters across 302 samples per disk. In that repeat, grouping reduced mean source data VHDX flushes by 51.7% (6,224 to 3,009), mean source data VHDX writes from 55.53 to 31.70 MiB, and combined flushes by 41.4%. Target writes averaged 16.18 and 16.05 MiB, respectively. Source adapter bytes sent averaged 3,500,828 and 3,494,455. These counters include filesystem and transport costs.

Across all eight runs the mean source flush count was 6,219.25 for singles and 3,006.5 for groups. Confirmed bytes divided by summed source time gave 8.414 and 13.481 KiB/s respectively. The longest single admission took 0.705 s and the longest grouped admission took 0.937 s. The group reduced flushes while extending the longest observed call. Storage was shared, the sample was small and host load varied. Retain the existing single-record path and keep groups experimental.

### Group publication across guest power loss

[Windows tests](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/31b53b77c0e627660eb37e54462d129cf9adf567) 31b53b77c0e627660eb37e54462d129cf9adf567 extend the [interrupted-write protocol](#abrupt-interruption-during-a-write). The tagged Windows package executable had SHA-256 54e6ba8e92f8b03de48d454325810c56e9c6dfaf8e386e60f8920964ff9f5bd0. Build with Go 1.20.14 and the [NTFS scratch settings](#repeat-the-ntfs-restart-test). Use a new case ID for each trial. Run TestLabNTFSInterruptedWrite with SIMM_LAB_POWER set to staged on one guest and published on the other, one guest at a time. They exercise independent local pairs. Both faults interrupt the source side of a pair. A VM name does not indicate which journal the trial interrupts.

    go test -buildvcs=false -tags=simm_repl_lab -c -o ..\power.test.exe ./internal/continuousrepl
    .\power.test.exe '-test.v' '-test.run' '^TestLabNTFSInterruptedWrite$'

Before arming a power cut, explicitly flush the copied test executable on the disposable guest and check its hash against the builder. A cached readback alone proved insufficient. In these trials the executable was on the guest OS volume C. Keep TEMP and TMP on the separate labeled scratch volume. Run the following in the guest before starting the test, with the exact file and expected hash from the build.

    $file = [IO.File]::Open($exe, 'Open', 'ReadWrite', 'Read')
    try { $file.Flush($true) } finally { $file.Dispose() }
    Write-VolumeCache -DriveLetter C -ErrorAction Stop
    if ((Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash -ne $expected) { throw 'Unexpected test binary' }

Check the same hash after reboot before running the verification phase.

Set SIMM_LAB_PHASE to arm. Verify the VM and guest identities, scratch disk, executable hash, matching marker and live waiting process before cutting power to that disposable guest. Require an observed off state, a new boot time and continued uptime on the peer. Preserve the raw files before opening the journals. Repeat with SIMM_LAB_PHASE set to check and the same case ID, then compare the original files and independently recompute the frame chain from the original seed. The package cannot issue a VM command.

The first staged power cut exposed a problem in the test setup. The freshly copied executable on the OS disk matched its expected hash before execution, but all 5,525,504 bytes read as zero after restart. The controller refused it before opening the journals. A separate read of all six scratch files found the two correct input frames, an unset head and no receipts. The rejected file was preserved separately for inspection. A fresh copy of the exact binary was flushed and checked on the guest. Verification of the original case then passed. All six originals matched the pre-recovery copy, including after both refused opens.

Two fresh power trials with the explicitly flushed executable passed on December 13, 2026. Each writer started at 0000, then wrote and flushed X and Y separately. Each peer remained up while the guest under test lost power.

- The first trial interrupted the source after the input checkpoint flush. Both frames had reached disk, but capture.head held 32 zero bytes. Two opens required reconciliation. The original files were byte-identical throughout. An explicit new-epoch copy of XY00 at cursor 92 rejected a record from the old epoch, then confirmed the next write at 93 and produced XYZ0.
- The other trial interrupted the source after the final head flush, before CaptureBatch returned. The head matched the input digest. The source reopened with both records outstanding and the receiver at 0000. It delivered both original frames, recovered XY00 at 92 and retained no backlog.
- An independent decoder verified both sets of headers, seeds, frames, chain digests and the fresh baseline. The recorded off states and boot times confirmed separate guest restarts. These trials establish behavior at the two software boundaries on virtual disks.

On DESKTOP, Windows Go 1.20.14 with the race detector passed 88 automated package tests and 21 selected application tests without skips. The latter comprised seven authenticated pairing tests, three lab fixtures and eleven existing Pause and rollback cases. The package run excluded the manual NTFS entries. All four child-process power fixtures passed. Windows and Linux vet and application dependency checks passed both with and without the lab tag. The production dependency lists excluded internal/continuousrepl in all four configurations.

    go test -buildvcs=false -tags=simm_repl_lab -race -count=1 -skip '^TestLabNTFS' ./internal/continuousrepl
    go test -buildvcs=false -tags=simm_repl_lab -race -count=1 -run '^Test(ContinuousReplication(Paired.*|TrialGate|LedgerFixture|CaptureComparison)|PausingOneVMStopsItsRunningRound|PlanPauseStopsRoundsWithoutCountingFailure|ReplicationPausesAtAWholeRecoveryPoint|PausedFileRoundCannot.*|ReplicationJobRollbackStartsTheStoppedServicesAndPauses|VSPause.*)$' ./src/app

A separate local Windows race test used a temporary Go overlay outside the repository. A 64-record group filled the 4,194,340-byte encoded limit at cursor 18,446,744,073,709,551,615. One byte over the limit and a subsequent cursor overflow both refused input before calling the producer. After reopen, all 64 records had individual receipts. Eight deterministic queue and ring configurations then compared both methods across 384 rounds per method, 3,440 variable-size changes, 384 lost replies, 106 input wraps and five split frame headers. Each round captured during Pause, resumed, interrupted one receipt and reopened both sides before retrying. The two methods matched 4,608 file hashes and all independently patched writer images. This additional stress run is separate from the checked-in suite.

The final live audit verified the five ledger files again after the three grouped interruptions. The zero-filled executable was removed from the source guest. All eight remaining source and seven target test executables matched the builder copies. Both guests were idle without test firewall rules, listeners, VSS shadows or exposed volumes. Windows and Linux dependency and vet checks, formatting, layout, release notes, renderer, original baseline, ten layout and sharding tests and git diff --check passed.

[CI on 4e72ae29](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49068498953) passed all 25 jobs and the [handoff check](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49068499016) passed. Use [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for checks on later commits.

### First two-guest results on DESKTOP

The two Server 2025 Standard Core guests reported build 26100.32230. Both copies of the test binary from b31a47a827ef878ca06b07d67a36a761793df817 matched SHA-256 75769d470d6c6c42a261269d10bf09d73e0623fd5debb8c3745b2a168f0c3344. After the interrupted sender, receiver reopen and duplicate delivery, both reported PASS at cursor 564. An independent reconstruction of all 64 changes matched both image hashes, cbc6070ac771996dc8a4c179fbb8840cf6d2a1db23200ae3decda9991e24f9cc. The source test took 87.02 s and the target 87.80 s during concurrent storage tests. These times measure the whole procedure.

At cda93b8df150a75dac09dae02cccf626ec21dfbd the 96 MiB source scratch VHDX returned Windows ERROR_DISK_FULL for a 67,108,864-byte request with 43,790,336 available. TestLabNTFSAllocationRecovery and all twelve generations of TestRollingHistory passed. The first multi-boot setup correctly refused to proceed on a changed source file. The retained header showed three captured changes, one receipt and deferred cursor 94.

[NTFS comparison fix](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/5e62c2e25295575780aad25203e6c4de1de868e6) 5e62c2e25295575780aad25203e6c4de1de868e6 preserves the complete byte comparison. The first reopen must persist the unqueued fourth change. The original trial sampled the journal too early. A new regression verifies the exact header and unchanged ring, then a second reopen with no mutations. No engine code changed. Windows Go 1.20.14 passed 79 ordinary package tests without skips at 89.7% statement coverage. Tagged Windows vet, the normal-volume refusal, Linux vet and Linux test compilation passed. With the corrected package test binary (SHA-256 910d0bb452195b7465bcec83381217f1477d6ecfd667c3a3eda0cc787b67ae6f) a fresh 96 MiB disk produced ERROR_DISK_FULL on a 32 MiB request with 20 MiB available. The original slot and selector remained byte-identical.

At 438fa2a22041c2cd5079c922477a532f802eb3a5 the source rejected an unrelated seed proof and a changed receipt. Outbound denial at the private source adapter prevented receipt of record 17. A separate denial at the target blocked its durable reply. Both roles passed at the expected different positions. Input reached 549, confirmation stopped at 516 and the receiver persisted 517. Independent replay matched SHA-256 6a57746f6f02e6c883aeceb0791e0c5570a3e4f30c3580b63e346e1d3933a3a7 and 187b469894c8d4f20956b2fc1b581e37daf9b96816dd3c5bed77040057d7b03d respectively for the input and receiver. Both temporary adapter denials were removed.

Both guests completed a graceful shutdown and restart one at a time. The peer's uptime continued during each restart. The original positions and hashes matched on reopen. The sender retried record 17, accepted eight further changes while draining and confirmed all 41 outstanding records without applying the duplicate again. Both guests paused at cursor 557, generation 1, with zero backlog and SHA-256 087371206d4ad03b337bef23b93b0d246da0f9f6e36790b748f12c2d3a3d1890, independently reconstructed. Drain took 13.100 s and the oldest change through full confirmation spanned 351.087 s including both outages, setup and shutdown time. On the pressure volume all seven hashes survived restart. The second allocation failed as required before the reserve was released. The selector then advanced to 94 and the next input reached 98.

### Checkpoint 14 measured guest load

For the second independent restarts, both roles and test rules had exited, with no listener or active shadow. Each disposable guest was powered off without an OS shutdown while its peer remained running. Both reopened at paused generation 1 and cursor 557. All eleven NTFS scratch hashes matched before recovery. The selector reused the retired slot once and reopened image 5678 at cursor 98, generation 2. Retrying left that generation unchanged. These were cuts after completed writes.

The recovery binary from 438fa2a22041c2cd5079c922477a532f802eb3a5 then ran 16 batches of 64 changes on the private link. The paused source refused delivery. Resume generation 2 released it. The source adapter was disconnected for 9.155 s after the eighth batch. Its eight-second attempt failed with 48 outstanding and the receipt still at 1069. Exactly one extra payload was attempted. After reconnection, both guests confirmed all 1,024 updates and paused at 1581, generation 3, with zero backlog. An independent reconstruction matched SHA-256 900b36ba5e38a711fb7e2c770e490562bfeeb1eb11810ce301016ff6d9b249a9 on both guests.

| Observation | Request and reply interruption | Restart and catch-up | Sustained replay with link loss |
| --- | ---: | ---: | ---: |
| Source readback bytes | 200,704 | 32,768 | 4,194,304 |
| Attempted payload bytes | 77,900 | 168,100 | 4,202,500 |
| Confirmed payload bytes | 65,600 | 168,100 | 4,198,400 |
| Ingest / drain / pacing wait, seconds | 26.610 / 32.219 / 0.382 | 2.296 / 13.100 / 0.907 | 184.858 / 230.170 / 23.761 |
| Source elapsed, seconds | 61.944 | 13.303 | 376.697 |
| Peak outstanding changes | 33 | 41 | 64 |
| Oldest through batch, seconds | 28.783 | 351.087 | 38.555 |
| Source NIC sent / received bytes | 168,084 / 7,938 | 279,703 / 14,805 | 6,957,809 / 343,755 |
| Target NIC sent / received bytes | 12,844 / 150,732 | 14,805 / 279,703 | 344,644 / 6,957,809 |
| Source guest disk read / write bytes | 0 / 4,505,600 | 303,104 / 2,306,048 | 402,944 / 30,650,368 |
| Target guest disk read / write bytes | 0 / 729,088 | 91,136 / 1,318,912 | 256,512 / 8,450,048 |
| Source data VHDX read / write bytes | 0 / 4,505,600 | 303,104 / 2,306,048 | 411,136 / 115,826,688 |
| Target data VHDX read / write bytes | 0 / 729,112 | 91,136 / 1,331,200 | 256,512 / 33,517,568 |
| Source / target data VHDX flushes | 479 / 62 | 237 / 128 | 12,403 / 3,130 |
| Entire host storage disk read / write bytes | 307,470,336 / 380,683,776 | 8,958,976 / 56,596,480 | 90,502,144 / 408,950,272 |

Each pass used before and after samples from the guest NIC and raw physical disk counters, the Hyper-V virtual storage device for each dedicated data disk, and the physical disk containing G. Virtual disk error deltas were zero. These are different observation points. Guest and virtual disk byte counts diverged on the longer pass. The host disk includes other I/O, including the scratch work during the first interval and development work during load. Do not add these counters or assign the host total to replication. Readback can be cached. Network bytes include framing and unrelated guest traffic.

Observed load readback was 22.158 KiB/s during ingress. Confirmed payload averaged 17.813 KiB/s during drain and 10.884 KiB/s over the source interval, well below the 256 KiB/s logical ceiling. Ingress overlaps drain. The timing bound for the oldest change includes the entire batch and time offline. The 351.087 s restart value includes operator delays. This is a paced, bounded workload on two VMs sharing one physical disk. It establishes neither a continuous arrival rate nor a production bandwidth or recovery objective. Investigate the 15,533 combined virtual disk flushes without weakening durable receipt ordering.

### Abrupt interruption during a write

[Windows interruption tests](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/a97746e06850680c18f8ac56717f06436379e1bf) a97746e06850680c18f8ac56717f06436379e1bf operate only in a tagged Windows test build. On DESKTOP the pinned Go 1.20.14 race run passed 81 package tests and 20 selected application tests without skips. These covered both forced child exits, the full automated package suite, seven authenticated paired tests, the ledger and signal fixtures and eleven Pause or rollback regressions. The separate manual test skipped without explicit settings. Its guard rejected an ordinary TEMP before creating a directory. Tagged vet, layout, formatting and whitespace passed.

    go test -buildvcs=false -tags=simm_repl_lab -race -count=1 -skip '^TestLabNTFS' ./internal/continuousrepl
    go test -buildvcs=false -tags=simm_repl_lab -race -count=1 -run '^Test(ContinuousReplication(Paired.*|TrialGate|LedgerFixture)|PausingOneVMStopsItsRunningRound|PlanPauseStopsRoundsWithoutCountingFailure|ReplicationPausesAtAWholeRecoveryPoint|PausedFileRoundCannot.*|ReplicationJobRollbackStartsTheStoppedServicesAndPauses|VSPause.*)$' ./src/app

Use only the [guarded NTFS scratch setup](#repeat-the-ntfs-restart-test) with at least 8 MiB free and the package binary built at this commit (SHA-256 1485bdf09233e3e2ad92456c42d2c4b9063b5e9689c05c2c18f98c0982af7637). TestLabNTFSInterruptedWrite uses two independent local synthetic pairs, one per disposable guest. It never controls a VM. Verify the binary, VM identity and scratch attachment first. Use SIMM_LAB_POWER=source in one guest and target in the other. Give each its own fresh SIMM_LAB_CASE. Run only this test, with SIMM_LAB_PHASE=arm. Observe the live test process and matching case ID in cut.ready under the new case directory (simm909- plus the case ID and the side, separated by a hyphen). Interrupt only that disposable guest at this barrier. A normal exit, timeout or missing marker invalidates the attempt. Verify a new boot time before SIMM_LAB_PHASE=check with the same settings. Preserve evidence before opening the files. Run one guest at a time.

The source pauses inside the capture callback after a writer flush but before publication. Its zero capture head must force reconciliation twice. The target stops after flushing an intent and a frame, before committing a receipt. Neither its image nor a receipt can be published yet. Require an exact replay, a duplicate with the same receipt and one stored frame on reopen at cursor 91. A forced process exit only rehearses these checks.

The first controller dry run rejected a local time versus UTC comparison before power-off. It was discarded. The controller now compares UTC times, checks that the process is still alive at cut.ready, records the off state and requires a later boot. On fresh source and target cases the two abrupt Hyper-V power-offs occurred while the relevant callbacks were blocked, one guest at a time. Each peer retained uninterrupted uptime. Both checks passed.

- The source writer contained XY00 while the journal and receiver still covered X000. The independent capture head was zero. Two open attempts required full reconciliation. A separate decoder verified that neither attempt changed any file.
- The target's first payload and intent were on disk with zero applied records and zero source confirmations. The image was unavailable. Retrying the exact record and then a duplicate left one applied and one confirmed record at cursor 91. The decoder independently verified the header checksums, the chain from the frozen seed and the unchanged 41-byte frame before and after replay. The interrupted source and target cases use separate epochs.
- The tests interrupt VMs at specific software boundaries. No physical machine lost power. No test authorizes replay of a missing change, promotion or production activation.

### Checkpoint 15 on Windows Server 2025 Core

At 48c6c2b269f2be21a79a8a19e61b331313cb800c both guests verified the ledger executable. The first controller attempt stopped before VSS because the default PowerShell file hash operation denied the open SQLite writer. A fresh case used a read-only FileStream with FileShare.ReadWrite and Get-FileHash -InputStream. The SQLite write reservation remained in force. The controller made no change to the writer's locks.

Two distinct, writer-enabled VSS shadows of the source guest's dedicated 3 GiB NTFS volume completed at transfers 16 and 64 in 10.497 s and 8.856 s including the surrounding checks. Each reported nine stable VSS writers with no errors. SQLite was frozen by a separate BEGIN IMMEDIATE reservation and rejected a competing writer. SQLite is not one of those nine VSS writers. The controller checked each shadow's metadata, exposure, volume identity, bytes and absence of sidecars, then removed that exact shadow. Neither the host nor a real application volume was snapshotted.

The tagged trial delivered 48 whole post-commit database images, eight at a time. The target recovered against a separately transferred source witness. With the source still frozen, the controller allowed the disposable rehearsal on a third copy only. It committed and reopened transfer 65, rolled back to 64 and verified the byte-for-byte restore before releasing the source. The source then verified it could write and roll back. These operations involved only generated ledger data.

| Image | Transfers | SHA-256 |
| --- | ---: | --- |
| Initial VSS seed | 16 | cdf3003af21220174b21e0f89177ba883cc136ec611e90ec30a82158f71607fa |
| Final VSS shadow, live source, recovered target and rolled-back third copy | 64 | 3a6a56534a89b2bcfdda5bfdbcef8c4da345d539b699b9302c3b63a6fb24bd0f |
| Reopened rehearsal before rollback | 65 | 3ca026e4e9a1dc96f67349940620f0eb9abead49282f5591682eb5d6356332c8 |

Independent, immutable SQLite reads on DESKTOP checked integrity, every transaction number and amount, both balances, the epoch and the SHA-256 of each of the five retained files. Transfer 16 had balances 99,527 and 100,473. All four files at transfer 64 had 98,231 and 101,769. This qualifies the controlled single-volume ledger case. It cannot establish a general VSS boundary for arbitrary writers, production cutover or rollback of real services.

All five guest files retained the same hashes after the subsequent interrupted-write power tests. Both guest audits found zero remaining test processes, temporary firewall rules, listeners on the test port or shadow copies, and no exposed R drive. The private NICs were reconnected with no test denials.

### Frozen ledger and controlled rehearsal

[Separate endpoint checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/c8e79cf08ede9f4d3cf3ebaa6104c2b9079e3835) c8e79cf08ede9f4d3cf3ebaa6104c2b9079e3835 and [the Windows ledger trial](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/48c6c2b269f2be21a79a8a19e61b331313cb800c) 48c6c2b269f2be21a79a8a19e61b331313cb800c extend checkpoint 15. The source must have a confirmed empty queue at the independent writer boundary before and after target inspection. A complete target can still lack a corresponding source acknowledgment. This alone blocks recovery.

Windows amd64 Go 1.20.14 passed 78 ordinary package tests without skips at 89.7% statement coverage. A new negative case initially tried a third frame on an already full two-frame target. It now models the lost acknowledgment on the second frame. Windows and Linux package vet and Linux compilation passed. The Windows tagged binary had SHA-256 88124809f1566f828a303d7d1f391448017c5291e14e46ecf04508ee181dcdde. Tagged Windows vet, the operator marker test and TestContinuousReplicationLedgerFixture passed. The fixture uses Windows SQLite with a fixed three-page database, two balances and a transfer history. It detected an unrelated epoch, an unexpected transfer count, a missing credit and a stray sidecar. A competing write transaction was refused while the ledger was frozen. A rehearsal committed and reopened transfer 65 on a third copy, then restored the exact verified bytes at transfer 64. Both guest ledger entry points skipped without settings. A local fixture run does not exercise VSS.

Use the [isolated two-guest procedure](#running-the-isolated-two-guest-check) with the tagged Windows amd64 test binary and the recovery trial's guest-only scratch settings. Select only one test at a time. Assign a new -lab-epoch to this ledger. The controller uses [Diskshadow](https://learn.microsoft.com/en-us/windows-server/administration/windows-commands/diskshadow) inside the disposable source only. Do not point the test at a real database or any volume containing real data.

1. Run TestContinuousReplicationLedgerSeedLab with -lab-role source and -lab-stage ledger-seed. The writer takes a [SQLite write reservation](https://www.sqlite.org/lang_transaction.html) and requires a second connection to return SQLITE_BUSY. While seed.ready exists, take a writer-enabled VSS shadow of the dedicated data volume. Check the volume, shadow identity and writer results. Copy live.db from the frozen directory in the shadow to seed.db in the source case. Require an exact SHA-256 match and no journal, WAL or shared-memory sidecar. Remove just that shadow. Create seed.go and require PASS at transfer 16.
2. Use TestContinuousReplicationLedgerLab with -lab-stage ledger, the same epoch and -lab-seed set to the measured seed SHA-256 on both guests. Start the target first, then the source with the fresh pin. The reserved input callback writes one real transaction and reads back the entire closed-journal 12,288-byte image. The source drains eight at a time. At final.ready repeat the independent shadow check at transfer 64, copy final.db and create final.go.
3. Require release.ready on the source and proof.ready on the target. Compare the source witness with the final shadow and transfer only witness.json to the target over the private management channel. Create proof.go. At rehearse.ready independently compare recovered.db with the frozen source hash. Only with authorization for a disposable rehearsal, create rehearse.go. Require the target to reopen 65 on a third copy, restore the exact database at 64 and recheck the original recovery image. Then create release.go on the source. The source checks its proof again, releases the writer reservation and verifies a rolled-back local write. Require PASS on both machines.
4. Every approval marker is an empty file in the corresponding case directory and has a five-minute timeout. Retain no credentials or pairing data. If any stage is uncertain, stop and reconcile with a fresh case. The test grants no production authority. SQLite is quiesced explicitly, independently of VSS. This trial covers one cooperative workload on one volume. General live capture and recovery of other applications remain unqualified.

### Request loss, receipt loss and sustained replay

[Guest recovery trial](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/438fa2a22041c2cd5079c922477a532f802eb3a5) 438fa2a22041c2cd5079c922477a532f802eb3a5 adds TestContinuousReplicationRecoveryLab behind simm_repl_lab. Go 1.20.14 on Windows 11 Pro amd64 built the tagged application tests with SHA-256 cebb771f3cbb507e688d72177b1ae2b04a3b9c69d5f797c7d9f43e76b7506921. The local run passed 76 replication tests without skips at 89.7% statement coverage, seven paired tests, nine Pause and rollback checks, the paused history guard and the operator marker test. The two guest entry points skipped without settings. Windows and Linux tagged vet, production dependency exclusion, formatting, layout and whitespace passed. Live results are separate.

Use the same binary, isolated addresses, scoped test port, stdin and pin procedure described in [the two-guest check](#running-the-isolated-two-guest-check). Select only TestContinuousReplicationRecoveryLab. Set TEMP and TMP to private scratch directories on separate dedicated NTFS data disks inside the guests, and SIMM_LAB_RECOVERY to disposable. Supply -lab-epoch with the same fresh nonzero 32-digit lowercase hex ID for all stages. Re-pair with a fresh code and pin at each launch. The test creates `simm909-<epoch>-source` and `simm909-<epoch>-target` under TEMP. Never reuse a failed trial. Set -lab-stage on both roles as follows.

1. **interrupt** starts with a verified seed at cursor 500. The source must reject an unrelated seed proof and a damaged first reply. At request.ready on the source, deny only its private NIC's outgoing traffic to the target. Create an empty request.go there. At request.lost confirm the target has no reply.ready, restore the source link and create request.restored. At reply.ready on the target the seventeenth write is durable. Block only the target's outgoing traffic to the source, then create reply.go on the target. Restore the return path when the sender finishes. Require source input 549, acknowledged 516, target 517. Confirm both directions are restored even on failure.
2. Shut down and restart the guests independently, recording boot times. **recover** reopens the same epoch, retries the unconfirmed record, accepts eight more during delivery and pauses both sides at cursor 557, generation 1. Require identical SHA-256 values. Restart independently again before the next stage.
3. **load** requires the saved Pause and retains 48 new inputs before Resume. At link.ready disconnect just the disposable source NIC, create link.down on the source, wait for link.lost, reconnect it to the same private switch, check the original address and create link.up. Require 16 batches of 64 overlapping changes, including 16 more during each drain. The final checks require cursor 1581, generation 3, matching reconstructed bytes and no source backlog. Each gate waits up to 90 seconds. Each stage has a 30-minute limit.

The throttle charges every attempted payload byte including the four-byte offset at 256 KiB/s. The fixture reads back its own 4 KiB writes. Input time can overlap drain time. Oldest age is an upper bound through confirmation of a whole batch, including interruptions. Record separate guest disk, virtual disk, host disk and private NIC counter deltas. Guest counters include filesystem costs. Host-wide counters can include unrelated I/O. Do not infer application RPO, physical media durability or production throughput from this workload.

### Repeat the NTFS restart test

Use a new disposable 96 MiB NTFS disk labeled SIMM909LAB inside a disposable guest. Keep the binary outside that disk. Set TEMP and TMP to a new directory on that volume, SIMM_LAB_NTFS to disposable and SIMM_LAB_CASE to one fresh 32-digit lowercase hexadecimal GUID without hyphens. Preserve the case ID and directory across boots. Build outside the checkout once with the following command.

    go test -buildvcs=false -tags=simm_repl_lab -c -o ..\reboot.test.exe ./internal/continuousrepl

Verify its hash in the guest. Run the following command there for each phase, setting SIMM_LAB_PHASE in the test process to fill, resume and verify in order.

    .\reboot.test.exe '-test.v' '-test.run' '^TestLabNTFSRestart$'

Require an actual disk-full error and original state comparison during fill. Shut down and restart the guest with the reserve intact. Resume must encounter the error again, release only the named reserve, roll through cursor 94 and take input through 98. Restart again. Verify must reopen the decision, reuse the retired slot exactly once and recover the image 5678. A skipped or missing phase leaves the test incomplete. Compare the guest boot times and original file hashes independently. Detach and discard only the scratch disk created for this run.

## Checkpoints 13–15 Windows lab follow-up (2026-12-12, development only)

This section records the earlier SERVER2025 inventory and local checks. For current status and work remaining, use [the DESKTOP results](#windows-guest-qualification-for-909-development-only).

[#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909) and [draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) remain on feat/continuous-replication-foundation. Parent 44fcb654e45580991e283c47e2f3a9daa16c39d3 passed CI and the cross-agent handoff. Check the draft for subsequent CI.

- Direct SERVER2025 session, Windows Server 2025 Standard build 26100. Hyper-V listed BUILDVM02 running (6 GiB) and SERVER2025-CI-PILOT off (4 GiB startup), both with two vCPUs. No VM named BUILDVM01 appeared. Do not assume the pilot is BUILDVM01. No existing guest or runner changed.
- About 23.7 GiB installed, 5 GiB free in Windows, only 2,594–2,948 MiB available to Hyper-V outside builds and as little as 1,016 MiB during compilation. Two [Server 2025 Core guests](https://learn.microsoft.com/en-us/windows-server/get-started/hardware-requirements#ram) need 4 GiB combined at the documented 2 GiB minimum each, plus overhead. NTFS free space was about 82 GiB on C and 142 GiB on D. Server 2025 evaluation ISO present. SIMM-CI and WSL were internal switches. No private switch existed. No VM or switch created.
- [NTFS test 381c424](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/381c424c5f169fa81cc57751340d58a9c1c51009) passed on a new disposable 96 MiB VHDX. With 42,807,296 bytes free, a 67,108,864-byte replacement queue returned ERROR_DISK_FULL before seed input. The original remained byte-identical. Reopening, releasing the reserve, staging, switching and checking the reopened image succeeded. TestRollingHistory passed on the same volume. The disk was detached and removed.
- [Paced replay 4142069](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/41420695872a0893adf012fa3ff9b7cac12b22d3) passed 12 local cycles at a 256 KiB/s logical ceiling, with a lost reply, 32 offline writes, both journals reopened and eight more writes during replay each cycle. All 672 changes matched at cursor 3672 with zero backlog. Attempted 2,804,400 and confirmed 2,755,200 payload bytes. Capture took 0.867 s in aggregate, replay 11.104 s including overlapping capture. Maximum age from first unconfirmed input to the end of its replay batch was 1.030 s. These are synthetic local timings.
- Windows amd64 Go 1.20.14 passed 76 ordinary package tests, seven paired tests and nine Pause or rollback regressions. Loopback matched cursor 564 and the expected digest. The guest entry skipped without settings. Tagged vet, production dependency exclusion, formatting, layout, baseline, release notes and renderer checks passed. Quote dotted Go flags in PowerShell.
- Next, obtain enough Hyper-V memory without taking capacity from runners. Run both disposable guests on a dedicated private switch, interrupt both directions, reboot independently and repeat NTFS tests through shutdown. Physical I/O, sustained network lag, writer freeze, snapshot, application recovery, authorized rehearsal and rollback remain unqualified. Keep checkpoint 16 blocked, engine inactive and PR in draft. No production or Pause changes. Windows publication and updater verification precede any related README, tour, screenshots or demo.

### Repeat the local checks

Run the following command in the checkout for simulated interruption and recovery.

    go test -tags=simm_repl_lab -count=1 -v -run '^TestLabPacedOutageCycles$' ./internal/continuousrepl

Build the NTFS test binary outside the checkout and outside the disposable volume.

    go test -tags=simm_repl_lab -c -o ..\pressure.test.exe ./internal/continuousrepl

In a separate shell, point TEMP and TMP at a fresh 96 MiB disposable NTFS VHDX labeled SIMM909LAB with at least 72 MiB free. Set SIMM_LAB_NTFS to disposable in that shell only. The test reserves 40 MiB. Require both tests to pass without skips, then close that shell and detach the scratch disk.

    ..\pressure.test.exe '-test.v' '-test.run' '^Test(LabNTFSAllocationRecovery|RollingHistory)$'

## Earlier checkpoint 13 lab preparation after checkpoint 15

Continue [#909](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/issues/909) in [draft PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) on feat/continuous-replication-foundation in TechSavageWorks/Server-Inventory-Configuration-Manager. Review the live PR head, [checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911/checks) and latest issue comment first. This work is separate from the 3.5.79 application baseline and the release queue. Related work includes #847 and #908.

| Commit | Scope |
| --- | --- |
| [305e2c8d057ce47c2c30ea4b25420aca7f79762e](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/305e2c8d057ce47c2c30ea4b25420aca7f79762e) | Checkpoint 1. Protocol metadata from 232bfeb951e6aa9c83efb8d8f4a1a670b8771ea3 and tests from 9d3d4ba881afb6c5ab192cb79719bd942fa829be. Checkout and test execution were previously blocked. |
| [1db5fcb16fd0cff0b2c8db5af7b81e231b0db6bd](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/1db5fcb16fd0cff0b2c8db5af7b81e231b0db6bd) | Formatted the original files, registered the isolated package in the layout guard, tested the exception and added focused native Windows coverage. |
| [8f7eb3a2d580df2bb9a7125fd68454e3d7a7a6e9](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/8f7eb3a2d580df2bb9a7125fd68454e3d7a7a6e9) | Checkpoint 2 implementation and tests in internal/continuousrepl. The handoff commit follows it. |
| [f30eb77e0222b44089f5f8982e7e9ff77e7594d3](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/f30eb77e0222b44089f5f8982e7e9ff77e7594d3) | Checkpoint 3. Verified synthetic seed, independent capture history, restart gates and reconstruction tests. |
| [e53fe14f067b8bf068132c35e19139b1dc8920db](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/e53fe14f067b8bf068132c35e19139b1dc8920db) | Checkpoint 4. Ordered pause, bound replies and a loopback test through the paired receiver. |
| [cf5adeb709b3a64ba511c0814965664f2bbfa78d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/cf5adeb709b3a64ba511c0814965664f2bbfa78d) | Checkpoint 5. Target storage limit and direct readback for recent retries. |
| [6476635232e5e836c2b2785f8ee2ccf3e9762768](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/6476635232e5e836c2b2785f8ee2ccf3e9762768) | Checkpoint 6. Independent bounded input, interrupted capture and paired recovery. Parent [checkpoint 5 handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/704ab1458c5a8f0ad54ad076cb134256419a077c). |
| [3dee8ba7ada7337c298bc517be6655f3ddec0f7c](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/3dee8ba7ada7337c298bc517be6655f3ddec0f7c) | Checkpoint 7. One explicit selection between two synthetic epochs. Parent 60a6d7ac17f161b9057cafb15291470751eaae4b. |
| [11ed1b6b71a386bdffbeef2bd07520fd875a2edf](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/11ed1b6b71a386bdffbeef2bd07520fd875a2edf) | Checkpoint 8. Overlapping writes and full target history. Parent 590f994fd51ed7dcbb4e639d460128a65579ce65. |
| [410884ba793680088ddc111203fd913695be944d](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/410884ba793680088ddc111203fd913695be944d) | Checkpoint 8. Paired switch retries across independent restarts. |
| [61536a5373ec94aebd815392ceaa400b682aad7b](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/61536a5373ec94aebd815392ceaa400b682aad7b) | Checkpoint 9. Combined storage admission and restart checks. Parent 695e4ce47978fc4da25f0bf71a5ba2e22cecbb25. |
| [568665dceafdab5f130b0e9ddd5192084a873089](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/568665dceafdab5f130b0e9ddd5192084a873089) | Checkpoint 10. Interrupted replacement allocation. Parent 23326c7119f06bea3300d5c57495a1865f6c87de. |
| [501ec6a2a3806178be0a215efeb3c7f95f861728](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/501ec6a2a3806178be0a215efeb3c7f95f861728) | Checkpoint 11. Two-slot synthetic history rollover. Parent 11283de989a422310b082952266ef994e5eba75f. |
| [9b6ca01bd04a0bc5439d28af5f6ce5ab76124799](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/9b6ca01bd04a0bc5439d28af5f6ce5ab76124799) | Checkpoint 12. Windows cooperative file observation. Parent 4c5ff3518734b50848f387e167bcda73fa7ca9d4. |
| [52eb30ce1160b3a810b4e4de89c5af10817ee9a6](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/52eb30ce1160b3a810b4e4de89c5af10817ee9a6) | Checkpoint 13. Paired process transport, lab validation pending. Parent 3f9f331822ae52351cf9be472579130286d80dab. |
| [d0f56215c4d8226d190c781d906956985d666bba](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/d0f56215c4d8226d190c781d906956985d666bba) | Checkpoint 14. Synthetic pacing and backlog measurement. Parent 381cdd70c077b788d7fb0ed05eb70aab17d9fd6c. |
| [96367ea3195684827723c3f05762d0ebf4be3dfc](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/96367ea3195684827723c3f05762d0ebf4be3dfc) | Checkpoint 15. Read-only synthetic recovery checks. Parent 0c437e77f351159df60d31d3233306718e43a97c. |
| [42b84259b99cdaea783c16c666d539d0d2a40669](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/42b84259b99cdaea783c16c666d539d0d2a40669) | Checkpoint 13 follow-up after checkpoint 15. Isolated two-guest harness. Parent 80dd9b6ab081c8fb84179f6a6445a26b177fd15b. |

The [checkpoint 6 handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/b98edf9b9505c4c39ded43170002fb819e83e430) at b98edf9b9505c4c39ded43170002fb819e83e430 conflicted with a new migration entry at the top of DEVELOPMENT_HANDOFF.md on main. The follow-up moves the replication entries below the 3.5.78 section. Keep future replication entries together there. This preserves both histories and allows draft CI without pulling unrelated release work into the branch.

## What is implemented

The Go stream core runs in user mode. Only test code imports it. It works with synthetic input without a driver. The separate [Windows lab](#volume-capture-lab) uses a source volume filter to capture real writes and flushes in the disposable VM. No production listener, scheduled pass, file or journal copy, block replication, Pause, Resume, cutover, pairing or service changed. SIMM ships no capture driver or automatic promotion for this engine.

- MeasureSeed hashes a frozen synthetic snapshot. Its length, SHA-256 and last included absolute cursor are part of Stream along with job, volume and unique epoch. The first subsequent change maps to sequence 1. The fixture supplies the snapshot and cursor together. This package does not acquire a Windows snapshot.
- CreateSource and CreateTarget take an existing private test directory and a Stream. Creation refuses existing files. OpenSource and OpenTarget never initialize missing state. Each journal permits one writer. The current format is version 4. Previous test formats lack one or more of the seed, pause or history limits. Readers refuse other versions. Use a fresh directory and a new epoch to reconcile.
- InstallSeed writes the exact snapshot to a reserved region after the target header, flushes, independently hashes it from storage and commits before issuing a SeedReceipt. Retry an incomplete transfer from byte zero. OpenTarget verifies confirmed seed bytes at restart. Target.SeedReceipt checks the bytes again after a lost reply. Only Source.ConfirmSeed with a matching receipt permits delivery.
- When supplying an external CaptureLog to Source, its owner must retain its durable head, loss status and all changes after the last persisted capture. Persist input before CatchUp and persist a loss before MarkCaptureLost. OpenSource checks the committed chain against the retained suffix and pending intent before returning a handle. A gap, fork or missing proof requires a fresh epoch. A failed first write can leave no evidence in the queue itself.
- CreateBufferedSource is the self-contained synthetic alternative. Use a fresh directory and epoch. OpenBufferedSource requires all three source files. Its source.crq uses a distinct role to prevent reopening it with a substitute CaptureLog. The existing version 4 external-log source and target formats are unchanged.
- capture.crq is an independent fixed ring with its own 4 KiB checkpoint. capture.head holds a separate 32-byte copy of the input chain digest. InputHead reports the producer position. Progress reports queue and target positions. A change may be durable in the input ring before either queue counter moves.
- Capture takes the exact prior Position, payload length and a synchronous read callback. It checks both capacities and the prior position before calling the producer. ErrInputFull leaves the producer untouched. The callback must wait for admission, return exactly the declared bytes or signal loss, and never call back into the source. Do not use this contract for an external writer that can run ahead.
- Before reading, Capture clears, flushes and checks capture.head. Only a flushed, read-back input commit can publish the next digest. An empty, torn or mismatched commitment blocks recovery even when recording loss failed. After any uncertain I/O, close and reopen. Check InputHead before retrying because a failed final flush may have left a complete new commitment. Missing files must never be recreated in the old epoch.
- BufferedSource.CatchUp verifies the entire outstanding input, even behind a full delivery queue. It frees only the prefix committed to the queue. The two rings use the same frame encoding, so the queue byte increase while locked gives the exact number of new bytes to retire. Reopen verifies any overlap against the committed queue digest before trimming. Only a verified target receipt frees delivery space.
- CatchUp can queue changes during the copy. On ErrFull keep unqueued input, drain confirmed changes and retry. DeferredThrough records the last verified input still owed. Next returning EOF only describes the ring. Progress reports an absolute AppliedCursor only during Streaming. These values do not prove a current recovery point.
- SetPaused stores an ordered control generation on each side. Pause the source first. Resume the receiver first. Repeat the same command after a lost response. A stale or skipped generation fails. Capture continues while paused. Seed transitions, delivery, apply and acknowledgments wait for Resume. The operation serializes behind in-flight writes, including a seed transfer.
- Only an authenticated paired channel can supply replies to VerifySeedReply and VerifyReply. The binary replies identify the seed or the exact record. The application test uses a bounded JSON envelope and the existing receiver on loopback. The handler and route exist only in src/app/continuousrepl_test.go.
- source.crq has a 4 KiB checksummed header and a fixed ring of the requested logical capacity, up to 1 TiB. Each frame costs 36 bytes plus 1 byte to 4 MiB of payload. The append order, previous digest and stream identity bind each SHA-256 chain. ErrFull leaves the committed range intact. Retain and retry the same input or record capture loss. Never skip an input to free space.
- CreateTarget requires a maximum history size in bytes, including frame headers. The file grows on demand. The 4 KiB checkpoint and exact seed length are separate. ErrTargetFull withholds a receipt before another intent can be written. Preserve both directories and retained input. A fresh snapshot must cover any remaining unacknowledged input before it can replace the old baseline. No automatic switch, deletion or compaction exists.
- The target indexes the offsets and digests of the 64 most recent committed frames. It verifies the requested frame from storage before repeating a receipt. Older duplicates use the prefix scan. Reopen validates the full committed chain and rebuilds the index. A retry checks the requested frame, without scrubbing unrelated earlier frames.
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

[Native Windows package tests](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49014499829/job/150761398100) passed at ab33a01272a39449a677c6bf890d3ec9c4049f5a with Go 1.20.14, including the interrupted seed and subprocess exits. The broader run is separate from checkpoint 4.

### Checkpoint 4 verification

Linux amd64 Go 1.20.14 and 1.26.0 passed all 28 isolated tests and the paired loopback test with the race detector. Go 1.26.0 reported 92.6% isolated package statement coverage. Go 1.20.14 vet passed for both packages on Linux and Windows. Both Windows amd64 test executables cross-compiled. Go list excludes the experimental package from the non-test application. Check [PR checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911/checks) for native Windows results on this head.

    go test -buildvcs=false -race -count=1 -v ./internal/continuousrepl
    go test -buildvcs=false -race -count=1 -v -run '^TestContinuousReplicationPairedLoopback$' ./src/app
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -buildvcs=false -c -o ../paired.test.exe ./src/app

The loopback fixture aborts three TLS responses after durable commits. It reconnects with the same ephemeral receiver identity, confirms the baseline, retries a change once without duplicating it, then repeats a lost pause. It checks a stale command, a foreign volume, a stale record and pending changes across restart. The producer fixture stays in memory during this test. Separate package tests reopen retained input from disk. After missing change 94, the paired test refuses the old source, verifies a fresh epoch, applies change 95 and checks the old target still ends at 93. This is a synthetic state transition. No application data was moved.

### Checkpoint 5 verification

All 31 isolated tests and TestContinuousReplicationPairedLoopback passed with the Linux amd64 Go 1.20.14 race detector. The isolated package reported 92.9% statement coverage. Linux and Windows vet and both Windows amd64 test cross-compilations passed. Consult [PR checks](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911/checks) for actual Windows results.

TestTargetRecentIndexRebuiltFromVerifiedFrames exercises index wrap, older duplicates, exact read counts before and after restart and damage to an indexed payload. TestTargetHistoryLimitAndInterruptedReplacement fills a journal exactly, loses a replacement seed write and checks the original file byte for byte. TestTargetCapacityWithPendingAppend recovers a partial frame at the limit.

A temporary Linux Go 1.20.14 measurement overlay compared checkpoint 4 with checkpoint 5. It generated 1,024 overlapping 4,096-byte changes against a 1 MiB synthetic snapshot using random seed 909911, a 32,000 starting cursor, an eight-frame source ring and batches of 16. It dropped every sixteenth reply. Both reconstructed images matched the independently changed input. These are logical byte counts at the journal interfaces after seeding. The experiment excludes TLS framing, OS caching and physical I/O. The overlay was temporary. The package tests retain the per-retry read assertions.

| Measurement | Checkpoint 4 | Checkpoint 5 |
| --- | ---: | ---: |
| Requested change bytes | 4,194,304 | 4,194,304 |
| Retained input bytes read | 6,291,456 | 6,291,456 |
| Source journal bytes read | 25,803,008 | 25,803,008 |
| Source journal bytes written | 17,076,224 | 17,076,224 |
| Payload bytes offered including retries | 4,456,448 | 4,456,448 |
| Target journal bytes written | 12,619,776 | 12,619,776 |
| Target journal bytes read for 64 retries | 137,512,960 | 264,448 |
| Total target journal bytes read | 150,132,736 | 12,884,224 |

### Checkpoint 6 verification

The [checkpoint 5 native package](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49015652099/job/150765178367) and [paired test](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49015652099/job/150765979085) passed at 704ab1458c5a8f0ad54ad076cb134256419a077c. For checkpoint 6 use the exact handoff head and [CI links in draft #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911). Local cross-compilation does not execute Windows tests.

On Linux amd64 with Go 1.20.14, the files committed at 6476635232e5e836c2b2785f8ee2ccf3e9762768 passed all 39 package tests under the race detector with no skips and 93.1% statement coverage. The paired test and all four app regressions below passed under the race detector. Formatting, Linux and Windows vet, Windows amd64 test compilation, production dependency checks on both platforms, layout, five layout tests, five CI sharding tests, provenance, renderer, release notes and whitespace checks passed. Outputs go outside the checkout.

    gofmt -l internal/continuousrepl src/app/continuousrepl_test.go
    go test -buildvcs=false -count=1 -race -coverprofile=../cp6.cover -v ./internal/continuousrepl
    go test -buildvcs=false -race -count=1 -v -run '^(TestContinuousReplicationPairedLoopback|TestReplicationPausesAtAWholeRecoveryPoint|TestPausedFileRoundCannot.*|TestReplicationJobRollbackStartsTheStoppedServicesAndPauses)$' ./src/app
    go vet ./internal/continuousrepl ./src/app
    GOOS=windows GOARCH=amd64 go vet ./internal/continuousrepl ./src/app
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -buildvcs=false -c -o ../cp6.test.exe ./internal/continuousrepl
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -buildvcs=false -c -o ../cp6.paired.test.exe ./src/app
    GOOS=linux GOARCH=amd64 go list -deps ./src/app
    GOOS=windows GOARCH=amd64 go list -deps ./src/app

The first loopback compile overlapped a checkout update from checkpoint 4 to 5 and mixed CreateTarget signatures. It passed on a consistent checkout. A separate shell invocation selected a non-Go program and a dependency check outside the checkout lacked Git metadata. The commands above succeeded with the pinned Go toolchain and dependency checks inside the checkout. Neither failed attempt counts as a passing test.

| Temporary fixture | Observed result |
| --- | --- |
| TestBufferedProcessExit | Five forced exits. Before loss recording, after its flush and after the input commit but before publishing the head all required reconciliation. Exit after publishing the head or after the queue commit recovered the change exactly once. |
| TestBufferedInterruptedHandoff and TestBufferedCaptureLossAndDiskFull | Injected ENOSPC, torn writes, failed syncs, failed first intent, interrupted trimming and lost acknowledgment. No host disk was filled. |
| TestBufferedBackpressureAndRedelivery | 96 overlapping patches, a one-frame delivery queue, a three-frame input ring, 14 dropped receipts and 16 reopen cycles. Queue and input file sizes stayed fixed. The reconstructed image matched byte for byte. |
| Corruption, admission and single-pass tests | Detected damaged or stale files, divergence and corrupt input behind a full queue. Only one concurrent producer won the same cursor. Verified the terminal cursor, unequal frame sizes and one input scan per transfer. |
| TestContinuousReplicationPairedLoopback | Reopened the disk-backed input while paused at queued cursor 92 with change 93 retained only by the producer. Resumed in order. A failed read of 94 blocked the epoch. A new seed and change 95 left the old target at 93. |

A temporary Linux race-test overlay repeated the checkpoint 5 workload with a 16-frame input ring. It reconstructed the same 1 MiB synthetic image after 1,024 patches and 64 dropped replies. Removing the second input scan reduced logical input reads from 23,721,984 to 19,490,816 bytes. The input journal wrote 13,144,064 bytes and made 3,200 sync calls. The head file read and wrote 65,536 bytes each and made 2,048 sync calls. Target retry reads remained 264,448 bytes. These counts exclude startup, seed, reopen, TLS overhead and physical disk behavior. The overlay was temporary. TestBufferedSinglePassReclamation keeps the one-scan check in CI.

### Checkpoint 7 verification and restart procedure

Linux amd64 Go 1.20.14 passed 46 package tests with no skips and 92.2% statement coverage, paired loopback and four Pause and rollback regressions under the race detector. Package vet passed on Linux and Windows, the Windows amd64 package tests cross-compiled, and both production dependency lists exclude the engine. Go formatting, repository layout, five layout tests, baseline verification and whitespace checks passed. The [PR](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) records Windows execution separately. Repeat the package and focused application race commands above with the new source, then run the package checks below.

    go test -race -count=1 -run '^TestSelector' ./internal/continuousrepl
    go vet ./internal/continuousrepl
    GOOS=windows GOARCH=amd64 go vet ./internal/continuousrepl
    GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o ../cp7.exe ./internal/continuousrepl

1. Use a private temporary root. Put a confirmed BufferedSource and Target together in the original subdirectory. Close both. CreateSelector records the initial stream and, as of checkpoint 9, the byte budget below. Use OpenSelector with the same original stream on every restart. Never infer the choice from folders or leftover temporary files.
2. Use OpenActive for all delivery access. A target ahead of the source acknowledgment must match its queued digest. A separate fresh pair in replacement must have a confirmed seed, a different epoch, the same job and volume, no changes, and the exact old InputHead cursor. Stop intake and close both pairs before Switch. A paused pair blocks selection.
3. Switch replays the verified original target history, the unacknowledged queue beyond the target, then input-only changes. Fixtures use a four-byte big-endian offset and replacement bytes in a fixed image up to 8 MiB. The reconstructed SHA-256 must match the verified replacement. The original target file and outstanding changes remain available.
4. The selector flushes and reads back a temporary record before replacing active.crs in the same directory. It confirms the selected digest in selector.lock. After uncertain publication close and reopen, then repeat the same request. A complete new decision can survive a failed flush. A missing, torn or inconsistent decision or damaged selected pair stops recovery. Do not reset either file or fall back to the old target.

Seven new tests cover a full target at cursor 92, a lost receipt, queued change 93 and input-only change 94. The accepted image was 1234. A separately verified 1230 image at the same cursor was rejected. Forced exits after staging, rename and directory flush recovered original, replacement and replacement respectively. Additional tests injected six seed and confirmation failures and seven publication failures, restored an older selector, damaged the active pair and exercised stale records, receipts, malformed patches and Pause.

This assumes one cooperative owner and same-directory atomic replacement. Direct low-level opens can bypass the selector. The Windows directory sync helper remains a no-op. Process exits and injected failures do not prove NTFS power-loss behavior. Checkpoint 9 bounds the temporary decision file and combined logical storage. The selector still performs one switch, keeps both copies and does not coordinate separate hosts.

## Windows capture research

- [Microsoft's journal record description](https://learn.microsoft.com/en-us/windows/win32/fileio/change-journal-records) explains why repeated writes can collapse into one change reason. USNs are byte offsets. Keep them separate from the consecutive synthetic event cursor. The existing repl_track_windows.go and volincrement_windows.go paths remain useful for selecting changed files and reconciling them. They cannot supply all intermediate write payloads.
- For a future capture owner, preserve the volume identity and [journal identity and readable range](https://learn.microsoft.com/en-us/windows/win32/api/winioctl/ns-winioctl-usn_journal_data_v0) independently. An unavailable range, journal reset or unprovable boundary requires reconciliation. A new epoch cannot repair the missing history without a verified copy.
- A [VSS snapshot set](https://learn.microsoft.com/en-us/windows-server/storage/file-server/volume-shadow-copy-service) can supply a candidate baseline. A timestamp or a journal query before or after VSS cannot prove the exact boundary by itself. On disposable hosts, compare an independently logged writer sequence against snapshot content and the durable capture position across freeze, thaw and restart. Record writer failures and require complete coverage of participating volumes.
- Evaluate a signed capture provider separately only if necessary. The [Windows filter callback model](https://learn.microsoft.com/en-us/windows-hardware/drivers/ddi/fltkernel/ns-fltkernel-_flt_operation_registration) distinguishes cached and paging operations. Test overlapping writes, mapped files, flushes, metadata changes, volume changes and failure ordering. At this earlier checkpoint there was no filter. See the later [volume experiment](#volume-capture-lab) for guest-only work.

### Checkpoint 8 verification

The test-only paired receiver accepts one preconfigured original and replacement. Disconnects before selection retained the original. Disconnects after selection retained the replacement. Recreating the client from a saved request or reopening the receiver independently allowed the same request to finish. A delayed retry preserved later delivery. No production route, job, Pause behavior or release file changed.

TestSelectorWrappedOverlap uses eight deterministic schedules with a full history, a lost final receipt, three queued changes and three retained only by the input ring. Each schedule also stages a separately hashed image with one incorrect byte. All eight valid images survived selection and reopen. All eight incorrect images left the original head and pending changes available.

TestContinuousReplicationPairedSwitch uses the existing pinned TLS receiver on loopback. The test binary alone defines the switch endpoint. The receiver owns both synthetic pairs. Each request and reply must match both stream identities, and the replacement seed proof must verify. The client reloads the request from a temporary file with no pairing material. The receiver restart reopens the selector and binds the same address while retaining the client. These are independent component restarts inside a test process. The post-switch patch is applied locally to test a delayed network retry. This does not qualify a distributed commit protocol, host power loss, or real volume replication.

Linux amd64 Go 1.20.14 passed 47 package tests with 92.2% statement coverage, both paired loopback tests and four Pause and rollback regressions under the race detector. All four switch scenarios also passed ten consecutive runs each. Linux and Windows vet, Windows amd64 test cross-compilation, layout, baseline and both production dependency checks passed. Native Windows execution is tracked on the PR. The five layout tests and five sharding tests passed. Use the checkpoint 6 commands with the paired test pattern below and add -buildvcs=false to go list if VCS stamping is unavailable.

    go test -buildvcs=false -race -count=10 -run '^TestContinuousReplicationPairedSwitch$' ./src/app
    go test -buildvcs=false -race -count=1 -run '^(TestContinuousReplicationPaired.*|TestReplicationPausesAtAWholeRecoveryPoint|TestPausedFileRoundCannot.*|TestReplicationJobRollbackStartsTheStoppedServicesAndPauses)$' ./src/app
    go test -buildvcs=false -race -count=1 -cover ./internal/continuousrepl

### Checkpoint 9 storage budget and verification

The selector now reserves the full logical size of both synthetic epochs, including unused target history and the temporary decision file. At 33,633 bytes the replacement fit. One additional byte in any replacement capacity was rejected before reading the supplied seed or creating the slot. Original data and the decision remained byte-identical on refusal. Staging and switching are separate operations. The [checkpoint 8 CI run](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49024443143) passed all 25 jobs. For checkpoint 9 see [the draft PR](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911) for the exact handoff head and native Windows results.

#### Storage contract

Use a dedicated temporary root containing only the seeded original pair. Close the pair and call CreateSelector(dir, original, budget) with an explicit byte limit. It reads the original capacities from the journals. OpenSelector recovers the limit from the checksummed decision and validates the selected journal capacities. Older experimental selectors lack a budget and are rejected. Use a fresh fixture. The version 4 journal format is unchanged.

| Managed files | Logical bytes reserved |
| --- | ---: |
| Each slot, including its three journal pages and capture.head | 12,320 + seed length + queue capacity + input capacity + target history capacity |
| Shared active.crs, selection.tmp and selector.lock | 8,224 |
| Both slots at full capacity, including shared files | 32,864 + both seed lengths + all six capacities |

1. Supply a previously measured frozen synthetic seed with the same length as the original and the exact producer cursor. Stop intake and close active handles. Call Stage(next, limits, snapshot) with SlotLimits for Queue, Input and History. ErrBudget leaves the supplied reader untouched. Measuring the frozen input is a separate caller operation.
2. Stage holds the selector lock, validates the original, creates the replacement files, verifies the copied seed and confirms its receipt. Retry a short transfer with the same identity, exact limits and complete input from byte zero. A completed seed is verified from disk without rereading the caller's copy. Missing files are never reconstructed. Do not remove a partial slot to force a retry.
3. The original remains selected until Switch(next) rechecks the actual replacement capacities, current input boundary and image. The previous restart rules still apply. Only the private selection.tmp scratch file can be discarded on another publication attempt. No epoch is pruned.

The budget covers managed logical bytes only. Incomplete slot creation still stops staging. Physical disk exhaustion, NTFS power loss and application consistency remain unverified. The caller owns the snapshot. Filesystem metadata, cluster rounding, external files and unrelated writers are outside the budget. No physical space is guaranteed. A separate low-level writer can bypass staging, but Switch rejects a pair whose declared capacities would exceed the limit. Both pairs must have one cooperative owner.

#### Test evidence

Linux amd64 Go 1.20.14 passed 53 package tests with 91.5% statement coverage, both paired loopback tests and four Pause and rollback regressions under the race detector with no skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline, five layout tests and five CI sharding tests passed. The package and paired application tests used temporary synthetic data. Six new tests cover exact admission, invalid limits, unused original history, interrupted seed recovery, out-of-band staging, stale positions, Pause, missing state and inconsistent decisions. The existing process-exit test now interrupts publication three times before rename under the exact two-slot limit and checks for one bounded scratch file. Existing injected ENOSPC tests include six interrupted seed and confirmation cases that now retry through Stage. No host disk was filled.

Use the checkpoint 6 vet, cross-compilation and production dependency commands with distinct output files, plus the commands below. Local Windows cross-compilation does not execute the tests.

    gofmt -l src/app internal/continuousrepl
    go test -buildvcs=false -race -count=1 -v -coverprofile=../cp9.cover ./internal/continuousrepl
    go test -buildvcs=false -race -count=1 -v -run '^(TestContinuousReplicationPaired.*|TestReplicationPausesAtAWholeRecoveryPoint|TestPausedFileRoundCannot.*|TestReplicationJobRollbackStartsTheStoppedServicesAndPauses)$' ./src/app
    python3 scripts/check_layout.py
    python3 scripts/check_release_notes.py
    python3 scripts/embed_report_renderer.py --check
    python3 scripts/verify_baseline.py
    python3 -B -m unittest discover -s tests -p test_layout.py
    python3 -B -m unittest discover -s tests -p test_ci_go_shards.py

### Checkpoint 10 verification

Stage now records the exact allocation plan and completed setup steps before consuming any seed. A retry can finish an unconfirmed file. Missing or damaged confirmed files stop the attempt. The original and active decision stayed byte-identical throughout the interruption tests.

The [checkpoint 9 run](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49027254759) passed all 25 jobs after a targeted Edge retry. Checkpoint 10 adds allocation.crs to the private root. The one-byte step and SHA-256 digest bind the selector, next stream, limits and completed step. The common selection.tmp page is reused for atomic receipt replacement. Add 33 bytes to the checkpoint 9 budget. Shared storage is now 8,257 bytes. Both slots require 32,897 bytes plus the two seed lengths and six capacities. The asymmetric test now fits exactly at 33,666 bytes. Use fresh fixture roots for this format. A missing allocation receipt blocks further staging and switching. Version 4 journal bytes are unchanged.

1. Reopen with the original identity. Keep intake stopped. Supply Stage with the identical stream, capacities and frozen seed at offset zero. Allocation is ordered by directory, source.crq, capture.crq, capture.head and target.crq. Only the next unconfirmed step may be in flight. A receipt is published after each flush. Confirmed metadata must match exactly.
2. A retry may extend a new empty file or complete an exact initial header prefix followed by zeros. Unexpected lengths, names, identities, gaps or damaged metadata stop the retry. Never reconstruct a previously confirmed file. Once all files exist and the receipt is complete, run the normal seed verification and explicit Switch checks.
3. The original stays available for recovery. A later input cursor invalidates the pending snapshot. A damaged receipt or stale plan requires reconciliation. Preserve both directories for investigation. Single-file checksums do not detect coordinated rollback of multiple files.

The test matrix injected 21 ENOSPC cases and 18 receipt write, rename and flush failures and forced six child exits after directory creation, data flushes or a temporary receipt flush. Every successful restart used the initial budget and retained the original through staging. Additional tests covered a changed plan, Pause, a later producer cursor, a missing directory, damaged or missing state and attempts to bypass the receipt. No host disk was filled. Use the checkpoint 9 commands with cp10 output names, plus the checkpoint 6 vet, dependency and Windows compilation commands.

Go 1.20.14 on Linux amd64 passed 61 package tests at 91.5% statement coverage, two paired tests and four Pause and rollback regressions under the race detector without skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline and ten layout and sharding tests passed. Native CI status and the handoff commit are recorded on [PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911).

This covers cooperative owners, synthetic files and process exits. Physical disk exhaustion, NTFS power loss and application consistency remain unverified.

### Checkpoint 11 verification

RollIfFull rotates a full synthetic history or one blocked by the next new frame. It checks queued and input-only changes, keeps the previous generation until the next rollover and verifies every retired file before reuse. Manual selection does not grant cleanup permission.

Use a fresh private root. OpenSelector always takes the original identity. The generation chooses the active directory and the other slot remains available until the next verified rollover. At a delivery boundary close active handles and call RollIfFull. Save the returned identity and reopen with OpenActive. After an uncertain result close the selector, reopen and repeat. Stop on ErrReconcile. The same two-slot budget applies. Only the synthetic offset patch format is eligible.

1. Replay the confirmed target image, outstanding delivery queue and producer suffix to the current input cursor. The new epoch derives from the prior identity, cursor and reconstructed seed. Lost receipts do not replay patches already present at the target.
2. A rollover decision records the preceding commitment, allocation receipt and four full-file SHA-256 digests. Only the active commitment or the immediate predecessor can finish a pending switch. A later decision cannot be rolled back by restoring the earlier decision alone.
3. Reclaim only at the next full history, with both active handles held and verified. Check the entire retired set before removing anything. Publish a separate reclaim step, unlink the four named files in order, remove the empty directory and allocate the next pair. A retry accepts only the verified remaining suffix. There is no recursive deletion. Changed, extra or unaccounted missing files stop cleanup.

The tests covered twelve generations with a lost receipt, queued patch and input-only patch in every generation. They checked the prior target byte for byte, restart, idempotent retry and the exact combined limit. Nine failure cases interrupted each removal or the following plan, allocation, publication or confirmation. Guards covered Pause, manual mode, foreign files, missing or modified data, damaged active state, a stale decision and a frame too large for the free tail. Use the checkpoint 9 commands with cp11 output paths and the checkpoint 6 vet, dependency and Windows compilation commands. [Checkpoint 10 CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49031759783) had passed the quick job while its Windows planning jobs were queued. The next branch run includes all earlier package tests.

Go 1.20.14 on Linux amd64 passed 66 package tests at 90.7% statement coverage, both paired tests and four Pause and rollback regressions under the race detector with no skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline and ten layout and sharding tests passed. Native CI status and the handoff commit are recorded on [PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911).

This is opt-in synchronous test storage. The owner must serialize intake and call RollIfFull. Hashing all four files costs a full read at selection and reuse. Physical allocation, NTFS power loss, application consistency and live production capture remain unqualified.

### Checkpoint 12 verification

CaptureFixtureWrite arms an asynchronous directory watch for live.bin inside a private temporary folder. It admits one declared write, reads the resulting bytes independently and checks the writer cursor, stable file identity, length, range and full before and after digests. The existing input fence blocks reuse after uncertain observation.

Use a fresh temporary directory containing only live.bin. The caller independently declares one position, offset, length and before and after SHA-256 values. Wait for CaptureFixtureWrite to admit the request before mutating the file. Flush and close in the callback. Use a bounded context. The callback runs while input is serialized and must not call back into the source. If a notification is missing, malformed or ambiguous, stop and reconcile. No journal, directory event or writer count by itself proves continuity.

The Windows adapter uses [ReadDirectoryChangesW](https://learn.microsoft.com/en-us/windows/win32/api/winbase/nf-winbase-readdirectorychangesw) and validates [notification records](https://learn.microsoft.com/en-us/windows/win32/api/winnt/ns-winnt-file_notify_information). It drains cancelled I/O before reusing operation storage. On Windows, run TestWindowsObservedFixtureReplay and TestWindowsObservationCancellation. The shared replay fixture writes 32 overlapping 256-byte patches, exercises one-frame backpressure, reopens the input four times and compares the reconstructed target. Portable tests cover malformed and duplicate notifications, wrong baseline, extra changes outside the requested range, incorrect digest, truncation, file replacement and lost observation. Repeat the checkpoint 9 commands with cp12 outputs and checkpoint 6 cross-checks. [Checkpoint 11 CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49032210561) had queued Windows jobs when the combined validation was prepared. See #911 for the current result.

Go 1.20.14 on Linux amd64 passed 69 package tests at 90.7% statement coverage, both paired tests and four Pause and rollback regressions under the race detector with no skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline and ten layout and sharding tests passed. Native CI status and the handoff commit are recorded on [PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911).

This prototype relies on a cooperative writer and a fixed file. It cannot infer or recover arbitrary intermediate writes. Local testing exercised portable validation. Windows notification execution must be checked in CI. No production listener, driver, host provisioning or release was added.

### Checkpoint 13 verification

Drain sends through a fixed input cursor and advances only after validating the exact receiver receipt. TestContinuousReplicationPairedProcesses runs the sender in a child process over the pinned loopback receiver. At record 16 the sender exited after verifying the reply but before committing it. Both sides reopened, a second reply was lost and all 64 changes were confirmed at cursor 564.

Run the checkpoint 9 commands with cp13 outputs. The paired expression includes the new child process test. The source receives this run's temporary pairing settings over an anonymous pipe. The test exposes no production endpoint. The target has a separate temporary directory and a four KiB seed. A two-frame source queue and eight-frame producer ring exercise bounded catch-up. At each process boundary the parent checks all bytes and the independent expected chain position. No source queue bytes or pending handoff remained after recovery.

The owner serializes delivery. Capture may proceed during a send. Drain stops at the head from entry, releases all journal locks around the send, and leaves uncertain records available after cancellation, Pause, a lost reply or malformed proof. The caller controls reconnection. FixtureImage verifies the synthetic baseline and history on readback. It grants no promotion permissions.

The next lab requires two authorized disposable Windows guests with direct private connectivity. Reproduce the seeded sender, lost-reply and receiver restart cases across them and verify both saved cursors and image digests after each failure. Do not claim that a loopback pass establishes network interruption behavior between hosts. [Checkpoint 12 CI](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49032616461) was still pending for the native tests during local validation.

Go 1.20.14 on Linux amd64 passed 70 package tests at 90.2% statement coverage, three paired tests and four Pause and rollback regressions under the race detector with no skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline and ten layout and sharding tests passed. Native CI status and the handoff commit are recorded on [PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911).

The two processes shared a Linux machine. Two disposable Windows guests have not been connected. The user identified SERVER2025 and Desktop as possible Hyper-V hosts. This cloud workspace has no Hyper-V management channel. Never repurpose production build guests or change existing runners for the test.

### Checkpoint 14 verification

DrainPaced limits logical payload bytes per second, charges retries, supports cancellation and rechecks the Pause generation before sending. Statistics separate attempted and confirmed payloads and count outstanding source cursors before and after delivery.

TestPacedBacklogRecovery admitted 128 overlapping 4 KiB changes into temporary storage, closed the source, reopened with an eight-frame delivery queue and applied them at a logical ceiling of 2 MiB/s. The 524,800 payload bytes include four bytes of offset per change. Backlog fell from 128 to zero and the target bytes and chain matched. The full Linux race run logged 528.413 ms elapsed including 301.709 ms waiting. A separate focused run measured 445.849 ms including 287.071 ms waiting. These are individual observations on temporary local files. They are not a bandwidth or latency guarantee.

The deterministic tests verify upward rounding at three bytes per second and the maximum integer rate, interrupted waits, a Pause and Resume during a wait, lost receipts, accounting and rejection of zero rate. Use the checkpoint 9 commands with cp14 outputs and the checkpoint 6 platform checks. To collect just the local timing run the following command.

    go test -buildvcs=false -race -count=1 -v -run '^TestPaced' ./internal/continuousrepl

Go 1.20.14 on Linux amd64 passed 72 package tests at 90.0% statement coverage, three paired tests and four Pause and rollback regressions under the race detector with no skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline and ten layout and sharding tests passed. Native CI status and the handoff commit are recorded on [PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911).

The local timer and byte counts exclude TLS and physical I/O overhead. No two-host throughput, production RPO or sustained load target is established.

### Checkpoint 15 verification

InspectFrozen checks source and target identity, matching Pause generations, durable receipts, empty queues, the independent producer head and the reconstructed image. An independent application check runs without journal locks. Input and Pause are checked again afterward. The inspector cannot promote a target or stop a running application.

Checkpoint 13 recorded [paired process evidence](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/381cdd70c077b788d7fb0ed05eb70aab17d9fd6c) at 381cdd70c077b788d7fb0ed05eb70aab17d9fd6c. Checkpoint 14 recorded [local pacing measurements](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/commit/0c437e77f351159df60d31d3233306718e43a97c) at 0c437e77f351159df60d31d3233306718e43a97c. Use the checkpoint 9 race commands with cp15 outputs plus the checkpoint 6 platform checks. The latest draft PR holds current native Windows CI evidence.

A temporary four-byte image represents a two-step transfer between two balances. After closing and reopening both sides, the inspector rejected a debit without its corresponding credit even though the durable cursor and image matched. It accepted the complete transfer. Negative tests also cover missing validation, damaged bytes or producer proof, incorrect witnesses, outstanding data, a writer advancing mid-check and Resume followed by a second Pause. The callback must be independent of the replication cursor. The writer must already be frozen. This check is a point-in-time observation only.

#### Remaining qualification gates

These were the entry criteria for the DESKTOP trial. Review the current [guest observations](#first-two-guest-results-on-desktop), [sustained measurements](#checkpoint-14-measured-guest-load), [power tests](#abrupt-interruption-during-a-write) and [ledger results](#checkpoint-15-on-windows-server-2025-core) separately from the original loopback evidence.

1. Connect a local management session to SERVER2025 or Desktop and confirm the actual host. Inventory guest roles and the memory, storage, private switch and Windows media available for a disposable pair. Preserve BUILDVM01, BUILDVM02, existing runners and existing application jobs. No Hyper-V guest was created or changed from the cloud workspace.
2. Exercise the authenticated transfer between the two guests on a private network. The current automated process test deliberately binds to loopback. Use the dedicated two-guest check below. Check interruption in both directions, independent host restart, cursor recovery, exact image equality and refusal of mismatched proofs. Repeat allocation and rollover with a constrained disposable NTFS volume and controlled shutdown.
3. Measure sustained ingress, transfer and replay, physical byte counts, oldest outstanding change and recovery lag during throttling, disconnection and resumption. Keep synthetic CPU and local timing results separate from observed Windows throughput.
4. Validate a real writer freeze and snapshot boundary with independent workload evidence, recovery, an operator-authorized rehearsal and rollback on disposable data. Never equate a Pause or a matching sequence with a quiesced application. Do not enter production integration, release signing, publication or follow-up documentation until the gates pass.

Go 1.20.14 on Linux amd64 passed 74 package tests at 90.1% statement coverage, three paired tests and four Pause and rollback regressions under the race detector without skips. Linux and Windows vet, Windows amd64 test cross-compilation, both production dependency checks, formatting, layout, release notes, renderer, baseline and ten layout and sharding tests passed. Native CI status and the handoff commit are recorded on [PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911).

The original Linux tests covered only the isolated parts of checkpoints 13 through 15. A two-process loopback test, local rate measurements and a synthetic invariant do not qualify a two-machine deployment, VSS recovery, application cutover or production release.

At 80dd9b6ab081c8fb84179f6a6445a26b177fd15b, [Windows Go 1.20.14](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49033398919/job/150822598301) passed 76 isolated package tests with no skips, including both native file notification cases. The 128-change pacing test confirmed 524,800 logical bytes and drained the backlog in 4.792 seconds on the Windows runner. This measures temporary-file replay only. [Cross-agent handoff](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/actions/runs/49033398927) passed.

A separate temporary Linux race-test overlay exercised 64 consecutive generations with 16 overlapping 4 KiB writes each. Every generation lost one reply, reloaded the source and target, checked the paused image against the writer, then interrupted the input journal allocation with ENOSPC and reopened. All 1,024 changes matched through cursor 4,124. Attempted payload was 4,460,800 bytes and confirmed payload was 4,198,400 bytes. The largest post-switch sample was 388,549 logical bytes against a 461,761-byte budget. The overlay alone used -vet=off because Go 1.20 vet cannot open overlay-only test paths. Normal vet passed on all committed sources.

### Checkpoint 13 lab preparation after checkpoint 15

A separate test build can now run the fixed workload on two disposable Windows guests. The target uses an ephemeral certificate, the existing pairing check and a single test route. The sender exits after validating receipt 16 and before saving it. The target reopens the journal, checks the first 16 changes and drops the next duplicate reply. The restarted source must drain all 64 changes, and the reopened target must match the independent image and chain through cursor 564.

Local Go 1.20.14 on Linux amd64 passed 74 replication tests at 90.1% statement coverage, seven paired tests and four existing Pause and rollback tests under the race detector with no skips. The four lab tests also passed ten consecutive race runs. Linux and Windows vet passed for both test configurations. Production dependencies exclude the engine on both platforms. Layout, release notes, renderer, baseline, five layout tests, five sharding tests, formatting and whitespace checks passed. The package and both Windows amd64 application test binaries cross-compiled. Symbol checks found the two-guest entry only in the tagged binary. The tagged Linux build passed the loopback rehearsal, skipped the guest entry without settings and refused five invalid launches. Exact head and CI status are tracked in [draft PR #911](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/pull/911). The shared workload passed on loopback. The tagged two-guest run, its PowerShell invocation and independent VM reboots remain unverified. No host, VM, runner, service, firewall rule, replication job or Pause behavior was changed for the lab. There is no production activation or release.

For the portable rehearsal with no external listener, run the following command from the repository root. It covers invalid input, the single-route and source-address restrictions, cancellation and the full interrupted sender workload.

    go test -buildvcs=false -race -count=10 -v -run '^TestContinuousReplicationPairedLab' ./src/app

### Running the isolated two-guest check

Use a local management session on the approved Hyper-V host. Verify its identity and inventory the VM roles, available memory and storage, switch and media before selecting guests. For example, these are read-only host checks.

    hostname
    Hyper-V\Get-VM | Select-Object Name, State, MemoryAssigned, ProcessorCount
    Hyper-V\Get-VMSwitch | Select-Object Name, SwitchType
    Get-CimInstance Win32_OperatingSystem | Select-Object FreePhysicalMemory, TotalVisibleMemorySize
    Get-Volume | Select-Object DriveLetter, FileSystem, SizeRemaining

Use two approved disposable Windows guests with distinct private IPv4 addresses on a private test network. Do not repurpose runners, production VMs, application jobs or production data. TCP 49591 must be available only from the selected source to the selected target for the test. The fixture makes no firewall, network, service or host changes. It uses new temporary directories on both guests and has a five-minute run deadline. Use the same reviewed Windows test binary in both guests and verify its SHA-256 after transfer. Build from this branch with Go 1.20.14 in a trusted development environment. No signed distribution or release artifact is produced.

    go test -buildvcs=false -tags=simm_repl_lab -c -o ..\replication-lab.test.exe ./src/app
    Get-FileHash ..\replication-lab.test.exe -Algorithm SHA256

Use a fresh random 20-character lab pairing code from the base32 alphabet A-Z and 2-7. Never use a production code. Keep it off command lines, logs, disk, chat and issue threads. At each guest console, from the directory containing the test executable, set the same two guest addresses and enter that one-time code at the masked prompt. Use Windows PowerShell 5.1 or later.

    $src = Read-Host 'Source guest IPv4'
    $dst = Read-Host 'Target guest IPv4'
    $labCode = Read-Host 'One-time test pairing code' -AsSecureString

On the target guest only, start the receiver. It binds the given target address and accepts the synthetic stream path only from the given source address. The printed fingerprint is public.

    try {
        [Net.NetworkCredential]::new('', $labCode).Password | .\replication-lab.test.exe '-test.v' '-test.run' '^TestContinuousReplicationGuestLab$' -lab-role target -lab-source $src -lab-target $dst
        if ($LASTEXITCODE -ne 0) { throw 'Target check failed' }
    } finally { $labCode.Dispose() }

On the source guest only, copy the exact public fingerprint from the target console. The sender pins that certificate. Each child process receives pairing details through its input pipe.

    $pin = Read-Host 'Target SHA-256 fingerprint'
    try {
        [Net.NetworkCredential]::new('', $labCode).Password | .\replication-lab.test.exe '-test.v' '-test.run' '^TestContinuousReplicationGuestLab$' -lab-role source -lab-source $src -lab-target $dst -lab-pin $pin
        if ($LASTEXITCODE -ne 0) { throw 'Source check failed' }
    } finally { $labCode.Dispose() }

Require PASS from both roles, cursor 564 and image SHA-256 cbc6070ac771996dc8a4c179fbb8840cf6d2a1db23200ae3decda9991e24f9cc on both consoles. Record both results, exact source and test binary hashes, OS builds and elapsed times. A mismatch, timeout, missing output or skipped test leaves this gate open. Start a new run with a new code, certificate and epoch after any failure. The target reopens its journal, while the listener and its certificate remain in memory. This check does not simulate a target VM reboot.

## Limits and next work

1. The isolated DESKTOP checks for checkpoints 13–16 passed. Keep the engine inactive. Before any integration decision, qualify a Windows capture provider against an independent writer trace for overlapping, mapped and cached writes, flush ordering and a precise frozen seed boundary. A writer that cannot wait for admission needs a proven loss signal and full reconciliation. Establish acceptable backlog, Pause latency, recovery time and recovery point targets before treating any storage result as adequate. Driver installation and tests are limited to the disposable lab above. Never target real workloads.
2. The original synchronous producer serializes reads with queue operations. A stalled callback delays Pause. [Retained input](#retained-input) requires a separate durable, immutable log. The whole outstanding suffix is scanned during CatchUp. The separate head detects an inconsistent single-file rollback. Rolling multiple valid files back together before another component records their new position can go undetected. A torn checkpoint requires reconciliation. Automatic rollover is restricted to the isolated synthetic owner.
3. The original trials used a single physical disk. The later trials separated OS disk traffic across available devices on the same Hyper-V host. Guest power cuts cannot qualify physical device power loss. The original workload used a cooperative single-volume SQLite writer. The [paired trials](CONTINUOUS_REPLICATION_VOLUME_LAB.md#two-databases-in-one-shadow-set) cover an attached transaction with two databases on separate volumes under one supervised writer. Their recovery boundaries require the coordinated snapshots. Broader application workloads, separate failure domains, arbitrary intermediate writes, production signing and support, recovery objectives and a real cutover remain unqualified. No production listener, driver or automatic promotion is authorized.

Follow AGENTS.md and DEVELOPMENT_HANDOFF.md. Keep the package inactive and the PR in draft. Do not change release/VERSION or enter the release queue for this checkpoint. For a future release, build, sign, check, publish and verify Windows and the updater before any related README, tour, screenshot or demo work. Record each source commit, actual checks, limits and next step in both handoffs, #909 and #911.
