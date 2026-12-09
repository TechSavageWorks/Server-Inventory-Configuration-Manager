# Handoff: three items for a second agent (2026-12-09)

This brief hands three planned items to another coding agent (Google Antigravity) while Claude keeps the 3.5.45 replication fixes. Read `AGENTS.md`, `DEVELOPMENT_HANDOFF.md` and `docs/REPOSITORY_STANDARDS.md` first. `AGENTS.md` is the rule book: every numbered rule cited below is there.

## How to work

- Branch from the latest `origin/release/next` (except item 1, see below). One branch and one pull request per item, base `release/next`, opened as a draft. Squash-merge only once CI is green (rule 57). Never push to `main`, never force-push `release/next`, never bump `release/VERSION`, `appVersion`, `collectorVersion` or `$scriptVersion`: the release thread does that.
- Keep the root compact (`python scripts/check_layout.py`). Production Go and embedded scripts live in `src/app/`. Embedded PowerShell must run on Windows PowerShell 3.0 and Windows Server 2012. Use only Chrome/Edge 109 features in `src/app/index.html`.
- Before pushing: `go vet ./...` and `go test ./src/app/...` (Linux runs every untagged test), `GOOS=windows go vet ./src/app`, `node scripts/test_workspace.cjs` with `SIMM_CHECK=<check name>` for the screens you touched, and `python scripts/build_demo.py --check`. A new `/api/` call needs a demo handler in `docs/demo/src` (rule 71). If a tour screen moves, run `node scripts/capture_tour.cjs` and `python scripts/check_tour.py`.
- Add each item's rule to `AGENTS.md` (next free number after the highest one there) and a short entry at the top of `DEVELOPMENT_HANDOFF.md` in the same pull request, saying what is not field-validated.

## Rules that every change must keep

- Endpoint protection (rules 35, 123, 185): no vssadmin, wmic, encoded commands, CredSSP, cmd.exe or cscript.exe, no `Add-Type` compiles, no services or scheduled tasks created on another computer, no shadow copy deletion. Reach other Windows computers only with PowerShell remoting by DNS name (`kerberosName`). New embedded scripts are signed in `release.yml` and run with `-ExecutionPolicy RemoteSigned`, never Bypass.
- Secrets reach PowerShell only as one JSON line on standard input and stay in memory. They never go in logs, files, plans or the state response.
- Changing actions are confirmed in rule 55's style (`openMigrateDialog`, `cfmBox`/`cfmOk`/`cfmVal`), and their options open in their own window (rule 164). The server checks every confirmation again.
- Lists use one-line rows with a details pane and a Tasks column (rule 137), with progress shown in the row (rule 152). Wizards use the shared parts (rule 124). Every disabled button says why (rule 167). Times go through `fmtWhen` and `uiWhen` (rule 148). Use plain words with no internal names or the acronym SIMM (`TestUserMessagesHaveNoJargon`).
- One flow, no detours (rule 197): never send the person to another tool to finish.
- Everything must also work when the application runs on a computer that is not in a domain, using an account typed in the application.

## Do not touch (Claude is changing these for 3.5.45)

`volsync*.go`, `livecut*.go`, `repl_*.go`, `vmreceiver*.go`, `vmcopy_*.go`, `spaceguard.go`, `systemfiles*.go`, `swap_system.go`, and the Replicate servers job pane (`rp*` in `index.html`). Open PRs that are also in flight: 701 (Plans stage 1), 699 (Replicate servers job editor, Jobs and Agents views), 756 and 759 (replication details). If an item truly needs one of these files, keep the change minimal and name the file in the PR description, so the release thread can order the merges.

## Item A: rename and disconnect the old KVM-family VM after a cutover

Do this first. It is self-contained.

Today a cutover from Proxmox VE or KVM (libvirt) only turns off the old VM's start-at-boot (`kvmAutostartCommand` in `src/app/kvmsource_round.go`, rule 225). VMware sources also get the rule 62 and rule 82 treatment: the old VM's adapters are set to not connect (`vmDisconnectSourceAdapters`), it is renamed `MIGRATED - DO NOT POWER ON - <name>` (`vmMarkSourceMigrated` in `movebatch_mark.go`, `vmMigratedName`), the old name and note are saved first, and Roll back puts them back (`rbOps.RenameSource`, `rbSource.NameRecord`). A finished fix-up does the rename when the cutover did not (`markSourceAfterFixup`, `fxRenameCandidate` in `fixup_mark.go`).

Build the same for Proxmox VE and libvirt sources:
- **Rename:** Proxmox `qm set <id> --name <new>` and the description note (`--description`). libvirt `virsh domrename` (VM off only) and `virsh desc`. Cut the name to what each platform allows, and keep names valid (Proxmox names are DNS-like: use the `MIGRATED-DO-NOT-POWER-ON-<name>` form there and say so in the rule).
- **Disconnect:** Proxmox `qm set <id> --net<N> <same value>,link_down=1` for each adapter. libvirt `virsh domif-setlink <vm> <mac> down --config`.
- Only on a powered-off VM whose ID and name still match what was read. Save a JSON record of the old name, note and every adapter line before the change, under the move's record folder, and put it on the rollback record. Roll back renames back and brings the links up again before it starts the old VM, and a failure there stops before the start (rule 62's order).
- Run the commands only through the existing SSH path (`replSSHDial`, pinned host key, `sudo -S` with the password on standard input), quoted the way `kvmsource_round.go` quotes. Add them to the allowed-command checks there. Never run any other command.
- Honour the plan's `DisconnectSource` and `KeepSourceName` settings and the per-VM overrides (rule 150), exactly as for VMware. Rule 83's old-VM reading should also read KVM sources (name, power, links), so the plan row shows the old VM as it is now.
- Nutanix AHV and HyperCore are out of scope unless it is easy through the REST paths already in `kvmsource_resthost.go`. If you leave them out, say so in the rule.
- **Tests:** extend `kvmsource_test.go` with a fake host that records commands: rename and disconnect after cutover, refusal when the VM is on or renamed, the record written first, and rollback putting both back. Add a workspace check that a cut-over Proxmox VM's row shows the old VM as renamed.

## Item B: make a running target's copies permanent (rule 198 step 2, rule 214)

After **Make this computer the moved server** (Start VMs from copies, `boothere.go`, `boothere_windows.go`, `Switch-ToCopy.ps1`), the moved server runs from a VHDX through native boot, and its data disks are VHDX files attached at every start (`Attach-CopyDisks.ps1`). Build **Make it permanent**: move the running copy onto this computer's own disks and stop needing the VHDX files.

- Offer it in the same card (`#bhCard`) once the computer runs from the copy (Check already detects that). Use rule 124's wizard parts or rule 164's window, and confirm with this computer's name (rule 55).
- The safe way that needs no extra space beyond about the used data: from the running copy, apply the boot VHDX's volume to a volume of a physical disk. The usual Windows method is to boot Windows Recovery and use `dism /Capture-Image` plus `/Apply-Image`, or to copy the files with Robocopy in backup mode while offline. Then write boot files with `bcdboot` and remove the VHD boot entry only after the new entry starts. Reuse rule 215's Windows Recovery swap image (`New-SwapImage`, `swap_system.go`, the `--swap-system` mode) as the pattern for anything that must run offline: a journal before each move, put-back on failure, and the old boot entry kept until the new one has started once. Read rule 215 fully before designing this, and propose the design in the PR description before writing much code.
- **Data disks:** copy each attached VHDX's volume onto a disk of this computer (empty disks only, confirmed by number, never formatting a disk with partitions). Then point the drive letters at the new volumes and remove the startup line, keeping its record so it can be put back.
- **Never** delete a VHDX until the computer has started from the new disks and the person confirms. Never touch this computer's original Windows volume except the documented steps.
- **Files to change:** `boothere*.go`, `Switch-ToCopy.ps1`, `Attach-CopyDisks.ps1`, maybe a new script. Avoid `systemfiles*.go` and `swap_system.go` (see Do not touch). If you must extend them, keep the change small and name it.
- **Tests:** Go unit tests for the plan and checks with fakes, `TestSwitchToCopyScriptOnlyUsesBuiltInBootTools` kept passing, and a Windows parse test for any new script. This is the riskiest item. If it cannot be done safely, stop after the design and open the PR with the design only.

## Item C: Plans stage 2 (one wizard that always ends in a plan row)

**Depends on PR 701 (Plans stage 1, branch `claude/project-thread-efgvrl`, AGENTS rule 207, `src/app/plangroups.go`, `Replication\plan-groups.json`).** Branch from that branch, not from `release/next`, and open the PR with base `claude/project-thread-efgvrl` until 701 merges. Then retarget it to `release/next`.

The owner wants every migration or replication to live in a plan:
- One home per job: its row in Plans, holding all actions, progress and logs. Other screens show only Open in Plans.
- New migration always ends in a plan row, with no **Continue in** hand-offs (`nwGuideFlow`, `renderNwQueue`, `docs/NEW_MIGRATION_WIZARD.md`).
- Agents without jobs are plan members (`agent:<id>`).
- The person picks only Source and Target, and the app installs or pairs what each side needs (rule 123's push, rule 200's receiver push, rule 202's agent find). Receiver and sender wording folds into technical details.

Stage 2 steps, in the owner's order:
1. `agent:<id>` plan members.
2. Each New migration way that now ends in **Continue in** ends in a plan row instead: create the plan or group entry through each engine's existing API (no second path that changes a job, rule 52), then open that row.
3. The wizard pushes or pairs the source agent and the target receiver in one step.

Do not change the VMware-to-Hyper-V engine (rounds, cutover, fix-up, rollback): owner, 2026-12-09, "don't break what works". Change only grouping and layout around it. Keep the toolbar and right-click conventions of rules 146, 151 and 165.

**Tests:** extend `plangroups` tests and the workspace checks for New migration and Plans. Every hand-off removed must have a check that the wizard ends in a plan row.

## When you finish an item

Push the branch, open the draft PR into its base with the PR template's headings, and list in it:
- the AGENTS rule added;
- the tests run and their results;
- what is not field-validated.

Then stop. The release thread merges it into a batch.
