# New migration wizard

Owner feedback (2026-11-26): "there are so many options that can be chosen and you have to jump around the console to multiple areas to make selections and it's not intuitive", and "choosing any particular migration or replication or restore type should ultimately expose the specific configurations and options and features for that type and exclude others".

Examples from that night: the Receive panel needed for replication, the destination folder set in another tool, Prepare on VMware separate from Move, thumbprint and pairing fields, waves in Plan and runbook versus Migration plans, and a guide that links out to other tools.

## Goal

One **New migration** tool, the first thing in Migration and replication, that takes an operator from "what am I moving" to a running, monitored migration on one sequence of screens. Every value has a default, so for the common case the operator only picks VMs, presses Next, confirms (a tick box by default) and presses Start. Only the options for the chosen way of moving are shown, and advanced options stay folded away. The separate tools stay where they are, listed under **Tools (advanced)**.

## Screens

A step bar across the top (1 What, 2 Where, 3 How, 4 When, 5 Review, 6 Status). Back and Next are at the bottom. A step that cannot go on says why next to Next, and gives a fix inside the step (for example, the vCenter password field), never a link to another tool.

1. **What**
   - Choose the kind of source: VMs on VMware or Hyper-V, Windows or Linux servers (any hardware), file shares, or disk image files.
   - For VMs, the inventory read in Discovery is used. If none is open, or the vCenter password is not held in this session, the sign-in fields are shown right here.
   - A VM list with search, **Select by** (host, cluster, folder, wave, readiness) and readiness badges. Blocked and system VMs cannot be ticked, and the list says why. Many VMs at once.
2. **Where**
   - Target choices that make sense for the source: this Hyper-V host or its cluster, another Hyper-V host or cluster, HyperCore, Nutanix AHV, Proxmox VE, a physical server.
   - For this Hyper-V host, the disk and VM folders are filled in from the host's defaults, or a Cluster Shared Volume on a cluster (with **High availability** ticked).
   - Free space is checked against the chosen VMs.
   - The network map shows only the networks the chosen VMs use. Each has a switch (pre-filled when a switch has the same name or the host has only one external switch) and a VLAN (pre-filled from the source). The map is saved into the plan, so Move VMs, Migration plans and the runbook all use it.
3. **How**
   - The recommended way of moving, worked out from the source, the target and where this application runs, with its **Pick this when** text from `migrationModes`.
   - Other compatible ways are shown as alternatives. Choosing one shows only that way's options; for a Migration plan that is the sync interval, VMs copied at once, bandwidth limits, application-consistent copies, keeping MAC addresses, starting the new VMs and disconnecting the old adapters, folded under **Advanced**.
4. **When**
   - Start the first copies now or at a time you choose.
   - Waves: everything in one wave, the waves already in the plan, or **Suggest waves**. Each VM's wave can be changed in a small table.
   - Each wave has a cutover choice: **When I press Cut over** (the default, after a test) or a date and time.
5. **Review**
   - One summary of every choice, plus checks that block Start: this computer is a Hyper-V host, the vCenter session is live, there is enough space, every network is mapped, and no VM is in another plan.
   - VMware snapshots: VMs with snapshots are listed with **Remove snapshots on N VMs** (confirmed in the way chosen under Help, Settings; the existing batch Prepare), because copies refuse a VM with snapshots.
   - VMware encryption: VMs with encrypted disks (flagged already in What) are listed with **Decrypt N VMs** (confirmed in the way chosen under Help, Settings; the same batch Prepare: snapshots, guest shutdown, virtual TPM, decrypt), with live progress under the checks; Start stays disabled until they are decrypted. VMs encrypted only for their virtual TPM copy as they are.
   - Confirm and press **Start** (by default a tick box: "I understand Start creates the migration ..."; Help, Settings can make it a dialog, the typed plan name or nothing, AGENTS.md rule 55). That saves the network map and waves, creates the migration plan and schedules any timed cutovers, all with that one confirmation.
6. **Status**
   - The live view of what was started: clickable tiles (all, copying, ready, testing, scheduled, done, failed) that filter the list, and a progress bar, speed and time left per VM.
   - Per VM: Test (an isolated NAME-TEST VM), End test, Cut over.
   - Per wave: Cut over the wave now, or at a time.
   - **Open in Plans** opens the shared console, filtered to this plan, where every job of every type is monitored together.

## Phase 1 & Phase 2

- VMs from VMware or Hyper-V to **this Hyper-V host or its failover cluster** or **a remote Hyper-V host or cluster** run end to end in the wizard, through the existing Migration plans engine (`movebatch.go`). Every rule of Move VMs and Migration plans still applies.
- Windows and Linux servers replicate to this Hyper-V host or a remote target (Scale HyperCore, Nutanix AHV, Proxmox VE, physical server) in one unified flow: What picks or enters source servers (with inline push/find), Where sets up the target machine (folding raw address, thumbprint, pairing code and boot media under **Technical details**), Start creates the replication jobs and replication plan in Plans, and Status manages them with **Open in Plans**.
- Every other source and way of moving (HyperCore, Nutanix AHV, Proxmox VE, Move VMs, File shares, Disk image files, SQL Server databases, Server roles, Domain controller, Receive and send disks) goes through the same **What → Where → How → When → Review** screens with zero **Continue in** hand-offs, creates or joins a plan through `/api/servers` and each tool's existing engine API, and opens **Plans** focused on that plan.

## Rules

- No new endpoint. The wizard uses only `/api/vmware/connect`, `/api/vmware/plan`, `/api/vmware/prepare`, `/api/plans`, `/api/servers`, `/api/repl/*`, `/api/sql/*`, `/api/dc/*`, `/api/migrate/discover`, `/api/servermove/discover`, `/api/restore/scan`, `/api/convert/inspect`, and the state.
- The confirmation in Review (rule 55: a tick box by default, or a dialog, the typed plan name or none) covers creating the plan and every timed cutover sent with it; each request carries the plan name and the server checks it. Cut over now in Status asks again, and its tick box is cleared whenever the selected VMs change.
- Ids start with `nw`. The tool is `data-tool="wizard"` with the pane `#tabWizard`. It is the Migration tab's default tool.

## Guided migration folded in (2026-11-26, updated 2026-12-09)

The separate Guided migration tool was removed. Every source and target in New migration goes through What, Where, How, When and Review and ends in a plan in **Plans**, with **Open in Plans** linking back from every dedicated tool under **Tools**.

## Save for later (2026-12-13)

The wizard keeps its choices on the console while you work (What to Review), so a restart or an update does not lose them. **Save for later** in the footer keeps a named copy. The first screen lists them under **Saved migrations to finish**; **Continue** opens the step you were on, or the first earlier step whose choices no longer hold (a VM removed, a host not connected). Passwords, pairing codes, confirmations and source service answers are never saved and are asked again. Starting the migration removes the saved copy. See AGENTS rule 275.
