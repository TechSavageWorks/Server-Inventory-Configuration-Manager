# Agent rule index

Every numbered rule that used to live in `AGENTS.md`, moved word for word on 2026-12-15 so `AGENTS.md` stays short enough for every agent to load whole. Rule numbers are unchanged. Find "rule N" here, or open `docs/agents/rules/` and search for `id="rule-N"`.

- [`AGENTS.md`](../../AGENTS.md): the short working rules every contributor reads first.
- [Working notes](working-notes.md): the full build, release, layout and repository-standard notes and the topic notes that had no rule number.
- [Release preparation history](release-preparation-history.md): the 3.4.7 to 3.5.45 "release preparation" paragraphs.

Numbers are not continuous: there is no rule 154–159, 217 or 229–231. Some numbers were given twice by parallel work (151, 204, 207, 208, 216); both entries are kept and the second gets the anchor `rule-N-2` (third `rule-N-3`).

## Adding a rule

Give a new rule the next free number (one above the highest below), add it to the matching file in `rules/` (create the next ten-rule file when needed), and add its line here. Change `AGENTS.md` only for a rule every contributor must know before any change; keep it under 16,000 characters (`scripts/check_layout.py` enforces it).

## Rules 1–10

| Rule | Title |
|---|---|
| [1](rules/001-010.md#rule-1) | Preserve the original layout, collectors, reporting, report viewer, scope controls, and icon unless … |
| [2](rules/001-010.md#rule-2) | Update appVersion, collectorVersion, and the original standalone collector's scriptVersion consisten… |
| [3](rules/001-010.md#rule-3) | Link the approved SVG-derived icon and Windows file/product version metadata during compilation with… |
| [4](rules/001-010.md#rule-4) | Keep the portable filename stable |
| [5](rules/001-010.md#rule-5) | Settings, updater logs/cache/downloads/health/rollback, and browser session files belong under per-u… |
| [6](rules/001-010.md#rule-6) | Startup checks follow the authenticated first UI paint |
| [7](rules/001-010.md#rule-7) | Never automatically download, install, or restart |
| [8](rules/001-010.md#rule-8) | Validate HTTPS/redirect hosts, exact repository and version paths, size, SHA-256, PE sections/entryp… |
| [9](rules/001-010.md#rule-9) | The downloaded application is its own native helper |
| [10](rules/001-010.md#rule-10) | Launch the interface only in an app-owned guest browser profile with extensions and sync disabled |

## Rules 11–20

| Rule | Title |
|---|---|
| [11](rules/011-020.md#rule-11) | Persist native window bounds/maximized state in Settings/window.json, separately from inventory sett… |
| [12](rules/011-020.md#rule-12) | Compile the approved ICO into the EXE |
| [13](rules/011-020.md#rule-13) | Keep credentials, tokens, private signing keys, and customer data out of source and artifacts |
| [14](rules/011-020.md#rule-14) | Preserve the user-approved 3.2.10 collection workspace improvements |
| [15](rules/011-020.md#rule-15) | Run scripts/test_workspace.cjs against the production HTML/CSP before packaging |
| [16](rules/011-020.md#rule-16) | The published, user-approved 3.2.11 changes only targeted report startup cycle handling and bounded … |
| [17](rules/011-020.md#rule-17) | The 2026-10-30 report candidate is user-requested source work, not a published release |
| [18](rules/011-020.md#rule-18) | The update bar |
| [19](rules/011-020.md#rule-19) | Low resolution is a requirement, not a nicety |
| [20](rules/011-020.md#rule-20) | The backend is never the foreground process |

## Rules 21–30

| Rule | Title |
|---|---|
| [21](rules/021-030.md#rule-21) | The 2026-11-10 report redesign is user-requested |
| [22](rules/021-030.md#rule-22) | The 2026-11-12 restore feature is user-requested |
| [23](rules/021-030.md#rule-23) | On 2026-11-12 the owner renamed the application to Server Inventory and Migration Manager everywhere… |
| [24](rules/021-030.md#rule-24) | The 2026-11-12 file share migration |
| [25](rules/021-030.md#rule-25) | The 2026-11-25 VMware migration features |
| [26](rules/021-030.md#rule-26) | Code signing |
| [27](rules/021-030.md#rule-27) | Phase 3 targets |
| [28](rules/021-030.md#rule-28) | The 2026-11-25 disk converter |
| [29](rules/021-030.md#rule-29) | Hyper-V as a migration source |
| [30](rules/021-030.md#rule-30) | Replication and the central console |

## Rules 31–40

| Rule | Title |
|---|---|
| [31](rules/031-040.md#rule-31) | Disk fix-ups |
| [32](rules/031-040.md#rule-32) | Send to a host |
| [33](rules/031-040.md#rule-33) | P2V in the Disk converter |
| [34](rules/031-040.md#rule-34) | Copying running Hyper-V VMs |
| [35](rules/031-040.md#rule-35) | Endpoint protection |
| [36](rules/031-040.md#rule-36) | One Migration and replication area |
| [37](rules/031-040.md#rule-37) | Receiver discovery |
| [38](rules/031-040.md#rule-38) | Works with |
| [39](rules/031-040.md#rule-39) | Move VMs from one console |
| [40](rules/031-040.md#rule-40) | Nothing installed in the machine being moved |

## Rules 41–50

| Rule | Title |
|---|---|
| [41](rules/041-050.md#rule-41) | Migration plans |
| [42](rules/041-050.md#rule-42) | vSphere-style inventory |
| [43](rules/041-050.md#rule-43) | Build Hyper-V hosts |
| [44](rules/041-050.md#rule-44) | Discovery and readiness reports |
| [45](rules/041-050.md#rule-45) | Waves and bulk actions |
| [46](rules/041-050.md#rule-46) | Migration scenarios |
| [47](rules/041-050.md#rule-47) | No-touch cutover |
| [48](rules/041-050.md#rule-48) | Browse buttons for path fields |
| [49](rules/041-050.md#rule-49) | New migration |
| [50](rules/041-050.md#rule-50) | Native feel |

## Rules 51–60

| Rule | Title |
|---|---|
| [51](rules/051-060.md#rule-51) | Full window width and density |
| [52](rules/051-060.md#rule-52) | All jobs and servers |
| [53](rules/051-060.md#rule-53) | Stalled rounds, cutover recovery and receiver addresses |
| [54](rules/051-060.md#rule-54) | Discovery save folder |
| [55](rules/051-060.md#rule-55) | Confirmations |
| [56](rules/051-060.md#rule-56) | SQL Server and domain controller checks |
| [57](rules/051-060.md#rule-57) | Batched merges |
| [58](rules/051-060.md#rule-58) | VDDK reads |
| [59](rules/051-060.md#rule-59) | File shares between two other servers |
| [60](rules/051-060.md#rule-60) | Fluid density |

## Rules 61–70

| Rule | Title |
|---|---|
| [61](rules/061-070.md#rule-61) | Update channels and the test branch |
| [62](rules/061-070.md#rule-62) | Roll back after a cutover |
| [63](rules/061-070.md#rule-63) | Hyper-V change tracking |
| [64](rules/061-070.md#rule-64) | Current sign-in on every account field |
| [65](rules/061-070.md#rule-65) | Copy methods per VM and virtual TPM VMs |
| [66](rules/061-070.md#rule-66) | Discovery beside migrations |
| [67](rules/061-070.md#rule-67) | Protect production while copying |
| [68](rules/061-070.md#rule-68) | VM console |
| [69](rules/061-070.md#rule-69) | Migration UX |
| [70](rules/061-070.md#rule-70) | Is change tracking working? |

## Rules 71–80

| Rule | Title |
|---|---|
| [71](rules/071-080.md#rule-71) | Browser demo and feature tour |
| [72](rules/071-080.md#rule-72) | Move SQL databases |
| [73](rules/071-080.md#rule-73) | Least data, least time |
| [74](rules/071-080.md#rule-74) | Restore onto a new server |
| [75](rules/071-080.md#rule-75) | Move a server live |
| [76](rules/071-080.md#rule-76) | What to restore |
| [77](rules/071-080.md#rule-77) | Move a domain controller |
| [78](rules/071-080.md#rule-78) | Hyper-V commands name their module |
| [79](rules/071-080.md#rule-79) | Logs per VM and the fix-up wait |
| [80](rules/071-080.md#rule-80) | Full subnet masks |

## Rules 81–90

| Rule | Title |
|---|---|
| [81](rules/081-090.md#rule-81) | Windows release first; tour and README afterward |
| [82](rules/081-090.md#rule-82) | Fix-up results stay true |
| [83](rules/081-090.md#rule-83) | The old VM as it is now |
| [84](rules/081-090.md#rule-84) | Hardware identity |
| [85](rules/081-090.md#rule-85) | Fast CI and releases |
| [86](rules/081-090.md#rule-86) | Time synchronization for domain controllers |
| [87](rules/081-090.md#rule-87) | Read every adapter, switch and address |
| [88](rules/081-090.md#rule-88) | Static IP settings from Hyper-V sources |
| [89](rules/081-090.md#rule-89) | Discovery opens where it was left |
| [90](rules/081-090.md#rule-90) | No test builds for now |

## Rules 91–100

| Rule | Title |
|---|---|
| [91](rules/091-100.md#rule-91) | Two Discovery connections at once |
| [92](rules/091-100.md#rule-92) | Live Hyper-V utilization |
| [93](rules/091-100.md#rule-93) | Live VMware utilization |
| [94](rules/091-100.md#rule-94) | Hyper-V Summary like an ESXi host's |
| [95](rules/091-100.md#rule-95) | Live progress for vSphere tasks |
| [96](rules/091-100.md#rule-96) | Plans reconnect their Hyper-V host, and task waits outlast slow vCenters |
| [97](rules/091-100.md#rule-97) | Switch and storage array connectors |
| [98](rules/091-100.md#rule-98) | Hands-off first boot |
| [99](rules/091-100.md#rule-99) | Built-in verification |
| [100](rules/091-100.md#rule-100) | Backups and identity |

## Rules 101–110

| Rule | Title |
|---|---|
| [101](rules/101-110.md#rule-101) | Every node of a Hyper-V cluster |
| [102](rules/101-110.md#rule-102) | Any number of Discovery connections |
| [103](rules/101-110.md#rule-103) | VMware summaries like Hyper-V's |
| [104](rules/101-110.md#rule-104) | Remembered places |
| [105](rules/101-110.md#rule-105) | Sortable tables |
| [106](rules/101-110.md#rule-106) | Recovery points and checkpoints of new VMs |
| [107](rules/101-110.md#rule-107) | Alerts |
| [107a](rules/101-110.md#rule-107a) | Guided email setup |
| [108](rules/101-110.md#rule-108) | Room around controls |
| [109](rules/101-110.md#rule-109) | Converter formats, compression levels and Verify copy |
| [110](rules/101-110.md#rule-110) | Plans from a list and templates |

## Rules 111–120

| Rule | Title |
|---|---|
| [111](rules/111-120.md#rule-111) | Command line |
| [112](rules/111-120.md#rule-112) | Raw device mappings |
| [113](rules/111-120.md#rule-113) | Customers and sites |
| [114](rules/111-120.md#rule-114) | Support bundle |
| [115](rules/111-120.md#rule-115) | New migration's How and Review |
| [116](rules/111-120.md#rule-116) | Recent actions |
| [117](rules/111-120.md#rule-117) | Help from an error |
| [118](rules/111-120.md#rule-118) | Column choice |
| [119](rules/111-120.md#rule-119) | Cutover actions |
| [120](rules/111-120.md#rule-120) | Linux fix-up after cutover |

## Rules 121–130

| Rule | Title |
|---|---|
| [121](rules/121-130.md#rule-121) | Changed-block tracking for the Linux agent |
| [122](rules/121-130.md#rule-122) | Dry run |
| [123](rules/121-130.md#rule-123) | Agent push through PowerShell remoting |
| [124](rules/121-130.md#rule-124) | One wizard design |
| [125](rules/121-130.md#rule-125) | Host archive |
| [126](rules/121-130.md#rule-126) | Verification progress |
| [127](rules/121-130.md#rule-127) | Highly available plans after cutover |
| [128](rules/121-130.md#rule-128) | Rolled back is a state |
| [129](rules/121-130.md#rule-129) | Fix up without an account |
| [130](rules/121-130.md#rule-130) | A VM an earlier cutover left |

## Rules 131–140

| Rule | Title |
|---|---|
| [131](rules/131-140.md#rule-131) | Movable tabs |
| [132](rules/131-140.md#rule-132) | Pause one VM, and overdue cutovers |
| [133](rules/131-140.md#rule-133) | One checklist after a cutover |
| [134](rules/131-140.md#rule-134) | Prepare and fix up is a wizard |
| [135](rules/131-140.md#rule-135) | Pinned list actions and buttons that stay put |
| [136](rules/131-140.md#rule-136) | Plain messages and Check now |
| [137](rules/131-140.md#rule-137) | One line per row and a details pane |
| [138](rules/131-140.md#rule-138) | Pick the source in place |
| [139](rules/131-140.md#rule-139) | Same kind, same size |
| [140](rules/131-140.md#rule-140) | Where a new VM starts |

## Rules 141–150

| Rule | Title |
|---|---|
| [141](rules/141-150.md#rule-141) | Size on Hyper-V |
| [142](rules/141-150.md#rule-142) | Room for the content |
| [143](rules/141-150.md#rule-143) | Fixed options stay out of the list |
| [144](rules/141-150.md#rule-144) | Every plan at once, and row text never cut off |
| [145](rules/141-150.md#rule-145) | Role-aware cutover for SQL Server and domain controllers |
| [146](rules/141-150.md#rule-146) | Right-click menus, the menu bar and icons |
| [147](rules/141-150.md#rule-147) | Tasks column and Read again |
| [148](rules/141-150.md#rule-148) | Local 12-hour times |
| [149](rules/141-150.md#rule-149) | Windows not starting and encrypted copies |
| [150](rules/141-150.md#rule-150) | Per-VM settings |

## Rules 151–160

| Rule | Title |
|---|---|
| [151](rules/151-160.md#rule-151) | Make room on the cluster |
| [151 (2)](rules/151-160.md#rule-151-2) | Appearance, toolbar and VM menus |
| [152](rules/151-160.md#rule-152) | Running work shows in the row |
| [153](rules/151-160.md#rule-153) | Make room with Dynamic Memory |
| [160](rules/151-160.md#rule-160) | Act where the VM runs now |

## Rules 161–170

| Rule | Title |
|---|---|
| [161](rules/161-170.md#rule-161) | Diagnose start problem |
| [162](rules/161-170.md#rule-162) | Form grids line up |
| [163](rules/161-170.md#rule-163) | One output folder, never the Desktop |
| [164](rules/161-170.md#rule-164) | Action options open in their own window |
| [165](rules/161-170.md#rule-165) | Same actions in every view |
| [166](rules/161-170.md#rule-166) | One icon per feature |
| [167](rules/161-170.md#rule-167) | Every disabled control says why |
| [168](rules/161-170.md#rule-168) | The new VM from the old one |
| [169](rules/161-170.md#rule-169) | Role badges |
| [170](rules/161-170.md#rule-170) | Reports for review and export |

## Rules 171–180

| Rule | Title |
|---|---|
| [171](rules/171-180.md#rule-171) | Drag to reorder |
| [172](rules/171-180.md#rule-172) | Read other servers |
| [173](rules/171-180.md#rule-173) | No empty space under a list's actions, and Tasks holds every pane's actions |
| [174](rules/171-180.md#rule-174) | Entra ID joined VMs after a cutover |
| [175](rules/171-180.md#rule-175) | Directory and Exchange discovery |
| [176](rules/171-180.md#rule-176) | Guided directory fixes |
| [177](rules/171-180.md#rule-177) | Object trees in exported reports |
| [178](rules/171-180.md#rule-178) | Directory and Exchange trees |
| [179](rules/171-180.md#rule-179) | Server2025 runners |
| [180](rules/171-180.md#rule-180) | Directory management from the tree |

## Rules 181–190

| Rule | Title |
|---|---|
| [181](rules/181-190.md#rule-181) | Directory sources details |
| [182](rules/181-190.md#rule-182) | Users and groups like Active Directory Users and Computers |
| [183](rules/181-190.md#rule-183) | Quick releases |
| [184](rules/181-190.md#rule-184) | The first-start checkpoint never stays behind |
| [185](rules/181-190.md#rule-185) | No NTLM, shells or temp compiles in remote reads |
| [186](rules/181-190.md#rule-186) | Every report as a web page, Word and PDF |
| [187](rules/181-190.md#rule-187) | Logs say what actually happens |
| [188](rules/181-190.md#rule-188) | The rebuild checklist sees what is done |
| [189](rules/181-190.md#rule-189) | A new node not in the domain yet |
| [190](rules/181-190.md#rule-190) | Host health checks |

## Rules 191–200

| Rule | Title |
|---|---|
| [191](rules/191-200.md#rule-191) | A step that stops part way |
| [192](rules/191-200.md#rule-192) | Cluster validation results |
| [193](rules/191-200.md#rule-193) | Verify's comparison and the live migration test |
| [194](rules/191-200.md#rule-194) | Host time zone |
| [195](rules/191-200.md#rule-195) | Install WebView2 when nothing can show the window |
| [196](rules/191-200.md#rule-196) | Disks that come and go |
| [197](rules/191-200.md#rule-197) | One flow per migration or replication |
| [198](rules/191-200.md#rule-198) | A running target becomes the moved server |
| [199](rules/191-200.md#rule-199) | The receive folder picks itself |
| [200](rules/191-200.md#rule-200) | Drive a live target move from the admin computer |

## Rules 201–210

| Rule | Title |
|---|---|
| [201](rules/201-210.md#rule-201) | Administrator rights, said and offered |
| [202](rules/201-210.md#rule-202) | Find installed agents and pick servers to replicate |
| [203](rules/201-210.md#rule-203) | Guest drivers for KVM targets |
| [204](rules/201-210.md#rule-204) | Batch moves to Nutanix AHV, Proxmox VE and Scale HyperCore with per-VM pairing media |
| [204 (2)](rules/201-210.md#rule-204-2) | Every flow guided, no detours |
| [205](rules/201-210.md#rule-205) | A clean, calm look |
| [206](rules/201-210.md#rule-206) | What matters first, and nothing opens inside a list |
| [207](rules/201-210.md#rule-207) | One place for each kind of action |
| [207 (2)](rules/201-210.md#rule-207-2) | Every feature checks its own results |
| [207 (3)](rules/201-210.md#rule-207-3) | One Plans pane |
| [208](rules/201-210.md#rule-208) | Logs are copiable, and jobs show their disks everywhere |
| [208 (2)](rules/201-210.md#rule-208-2) | In-use files of drive copies come from a shadow copy |
| [209](rules/201-210.md#rule-209) | Agents update themselves |
| [210](rules/201-210.md#rule-210) | Faster drive copies and Network now |

## Rules 211–220

| Rule | Title |
|---|---|
| [211](rules/211-220.md#rule-211) | Copy records survive readers, and pairing keeps the server |
| [212](rules/211-220.md#rule-212) | What the copy holds |
| [213](rules/211-220.md#rule-213) | Copies resume where they stopped |
| [214](rules/211-220.md#rule-214) | Several disks into a running target |
| [215](rules/211-220.md#rule-215) | The system drive copied as files |
| [216](rules/211-220.md#rule-216) | Replicate folders |
| [216 (2)](rules/211-220.md#rule-216-2) | Replica checks |
| [218](rules/211-220.md#rule-218) | Failover monitoring of agent jobs |
| [218a](rules/211-220.md#rule-218a) | Background alerts and failover approval |
| [219](rules/211-220.md#rule-219) | Re-IP rules by subnet |
| [220](rules/211-220.md#rule-220) | Boot order |

## Rules 221–230

| Rule | Title |
|---|---|
| [221](rules/221-230.md#rule-221) | One to many and chained replication |
| [222](rules/221-230.md#rule-222) | Start from a restored copy |
| [223](rules/221-230.md#rule-223) | DNS changes and an estimate for agent replication jobs |
| [224](rules/221-230.md#rule-224) | Protect in reverse and fail back |
| [225](rules/221-230.md#rule-225) | KVM-family sources |
| [226](rules/221-230.md#rule-226) | Space guard, the files method's space and open files on D |
| [227](rules/221-230.md#rule-227) | SNMP traps, a REST API and a PowerShell module |
| [228](rules/221-230.md#rule-228) | Disk size calculator |

## Rules 231–240

| Rule | Title |
|---|---|
| [232](rules/231-240.md#rule-232) | Job details and this computer's role |
| [233](rules/231-240.md#rule-233) | Every summary tile does something you can see |
| [234](rules/231-240.md#rule-234) | Rename and disconnect the old KVM-family VM after a cutover |
| [235](rules/231-240.md#rule-235) | Make a running target's copies permanent |
| [236](rules/231-240.md#rule-236) | C |
| [237](rules/231-240.md#rule-237) | Resumable shadow-copy open-file transfers and idle timeout |
| [238](rules/231-240.md#rule-238) | Unfinished VHDX reclaim, accurate FilesOnly job status, and visible/remembered agent updates |
| [239](rules/231-240.md#rule-239) | Stitch UI/UX overhaul |
| [240](rules/231-240.md#rule-240) | Hardened remembered agent sign-ins and passwordless direct paired-TLS agent updates |

## Rules 241–250

| Rule | Title |
|---|---|
| [241](rules/241-250.md#rule-241) | Shadow-copy transport keepalives, streaming `snapopen`/`snaplinks`, fast link scanning, honest live-… |
| [242](rules/241-250.md#rule-242) | Universal `error 5` shadow-copy fallback, tamper-protected system-drive exclusions, `vsPair.LastOK`,… |
| [243](rules/241-250.md#rule-243) | Workspace polish toward the 3-pillar mockups |
| [244](rules/241-250.md#rule-244) | Verified drive copy totals, honest delta-pass & shadow-copy progress, passwordless UI `directUpdate`… |
| [245](rules/241-250.md#rule-245) | Essential metrics first, never crowded or truncated by variable detail — universal UI/UX rule |
| [246](rules/241-250.md#rule-246) | Exact VSS shadow-copy storage attribution, modern detail popover, and Source vs |
| [247](rules/241-250.md#rule-247) | Remote Admin Console support, paired Target Services, and `SIMMReceiver` service ownership |
| [248](rules/241-250.md#rule-248) | Automated source VSS & System Volume Information |
| [249](rules/241-250.md#rule-249) | Hardened `SIMMReceiver` service handoff, root-share `error 5` preservation, and long-running VSS aud… |
| [250](rules/241-250.md#rule-250) | Replicate Servers UI/UX polish — slide-over Job Log drawer, toolbar Network popover, and compact Thi… |

## Rules 251–260

| Rule | Title |
|---|---|
| [251](rules/251-260.md#rule-251) | Admin Console multi-target Network Visualizer, single role indicator, streamlined bottom header, and… |
| [252](rules/251-260.md#rule-252) | App-wide Tasks sidebar consistency — Plans, All jobs, Move VMs, Discovery, and Move SQL databases |
| [253](rules/251-260.md#rule-253) | Simplified Replicate Servers entry points |
| [254](rules/251-260.md#rule-254) | Persistent migration history and 4-phase cutover time estimation |
| [255](rules/251-260.md#rule-255) | Targets view multi-drive destinations and Image folder clarity |
| [256](rules/251-260.md#rule-256) | Migration history report |
| [257](rules/251-260.md#rule-257) | The old server is off before the target takes over |
| [258](rules/251-260.md#rule-258) | The app checks the moved server and the old server's services itself |
| [259](rules/251-260.md#rule-259) | A live target move rolls back from any console |
| [260](rules/251-260.md#rule-260) | Shared cutover readiness |

## Rules 261–270

| Rule | Title |
|---|---|
| [261](rules/261-270.md#rule-261) | Isolation before the name moves |
| [262](rules/261-270.md#rule-262) | Monitoring keeps four things apart |
| [262a](rules/261-270.md#rule-262a) | Copy age and verification |
| [263](rules/261-270.md#rule-263) | Saved settings are checked against what the agent kept |
| [264](rules/261-270.md#rule-264) | All jobs carries the shared readiness |
| [265](rules/261-270.md#rule-265) | Server comparison names mappings, access, incompatible and missing evidence |
| [266](rules/261-270.md#rule-266) | Closeout reports come from one record |
| [267](rules/261-270.md#rule-267) | Lighter tracked rounds |
| [268](rules/261-270.md#rule-268) | The last live-target rehearsal gaps |
| [269](rules/261-270.md#rule-269) | Settings each copy method uses |
| [270](rules/261-270.md#rule-270) | Real-time copies with built-in Windows methods, part 1 |

## Rules 271–280

| Rule | Title |
|---|---|
| [271](rules/271-280.md#rule-271) | Real-time copies, part 2 |
| [272](rules/271-280.md#rule-272) | Quick copies without the sweep |
| [273](rules/271-280.md#rule-273) | Live file replication settles deletes and renames within seconds |
| [274](rules/271-280.md#rule-274) | One control for how current the copy is kept |
| [275](rules/271-280.md#rule-275) | Unfinished New migrations |
| [276](rules/271-280.md#rule-276) | Computer name after a live move |
| [277](rules/271-280.md#rule-277) | Dynamic or fixed disk files |
| [278](rules/271-280.md#rule-278) | Data still waiting to copy |
| [279](rules/271-280.md#rule-279) | Service startup type in the cutover picker |
| [280](rules/271-280.md#rule-280) | Application stages in the downtime estimate |

## Rules 281–290

| Rule | Title |
|---|---|
| [281](rules/281-290.md#rule-281) | Extend Windows drive |
| [282](rules/281-290.md#rule-282) | Drive preview and capacity comparison |
| [283](rules/281-290.md#rule-283) | Native replication and recovery |
| [284](rules/281-290.md#rule-284) | Standalone Drive Extender |
| [285](rules/281-290.md#rule-285) | Migration verification |
| [286](rules/281-290.md#rule-286) | Client isolation |
| [287](rules/281-290.md#rule-287) | Automatic startup for isolated Windows migrations |
| [288](rules/281-290.md#rule-288) | Stopped agents heal themselves |
| [289](rules/281-290.md#rule-289) | Truthful cutovers, Pause guard rails and one console per cutover |
| [290](rules/281-290.md#rule-290) | Cutover estimates from what was measured |

## Rules 291–300

| Rule | Title |
|---|---|
| [291](rules/291-300.md#rule-291) | Services stopped by hand before a cutover |
| [292](rules/291-300.md#rule-292) | The C: swap is checked before the old server stops and can be undone |
| [293](rules/291-300.md#rule-293) | A live cutover survives interruptions |
| [294](rules/291-300.md#rule-294) | The live cutover's final drive copy comes from the change journal |
| [295](rules/291-300.md#rule-295) | The post-cutover checklist tells the truth and the live cutover is drawn as a timeline |
| [296](rules/291-300.md#rule-296) | The live cutover's drives step resumes in parts and the after-restart read is wired |
| [297](rules/291-300.md#rule-297) | Network now reads every adapter and scales every graph the same way |
| [298](rules/291-300.md#rule-298) | Every kind of server cuts over correctly |
| [299](rules/291-300.md#rule-299) | A cutover that finds a problem waits for you instead of failing |
| [300](rules/291-300.md#rule-300) | Show log has both sides of a cutover and the permission check counts as it goes |

## Rules 301–310

| Rule | Title |
|---|---|
| [301](rules/301-310.md#rule-301) | Every file and folder keeps exactly the old server's permissions |
| [302](rules/301-310.md#rule-302) | A moved domain controller starts as a restored DC and gets its SYSVOL back |
| [303](rules/301-310.md#rule-303) | Every live cutover step shows what it does now |
| [304](rules/301-310.md#rule-304) | A manual Check for updates asks for a fresh answer |
| [305](rules/301-310.md#rule-305) | A shutdown that takes long waits for you instead of failing |
| [306](rules/301-310.md#rule-306) | Slow and failure-prone checks run ahead of the cutover and are reused in the downtime |
| [307](rules/301-310.md#rule-307) | Prepare's writes are rehearsed before the old server stops, and every write takes over what Windows refuses |
| [308](rules/301-310.md#rule-308) | The moved server's first start fixes its drive letters, clock and replication by itself |
| [309](rules/301-310.md#rule-309) | Every migration ends with automatic checks and fixes on the moved server |
| [310](rules/301-310.md#rule-310) | Finish the move removes the way back only when asked, or by itself after N days with passing checks |

## Rules 311–320

| Rule | Title |
|---|---|
| [311](rules/311-320.md#rule-311) | Dynamic-disk and folder-mounted drives, the old CD letter and the last good backup are part of the moved server's first start |
| [312](rules/311-320.md#rule-312) | The Plans list's tiles are the stage strip: Discover, Plan, Replicate, Cut over, Verify, with need-you counts |
| [313](rules/311-320.md#rule-313) | A moved domain controller's first start needs no crash, keeps time and replication honest, and the files method works on Server Core |
| [314](rules/311-320.md#rule-314) | The application check's SQL probe uses a data source SqlClient accepts, and a test checks the real connection string |
| [315](rules/311-320.md#rule-315) | A raw disk that holds only the Windows disk signature is blank to the receiver |
| [316](rules/311-320.md#rule-316) | An administrator console leaves a Target Service that holds startup checks running |
| [317](rules/311-320.md#rule-317) | A return that cannot close names a changed receiver identity |
| [318](rules/311-320.md#rule-318) | A DHCP-only adapter is restored, and every startup refusal says why |
| [319](rules/311-320.md#rule-319) | A refused Allow test client or Open says why and what to do |
| [320](rules/311-320.md#rule-320) | A return closes on a Hyper-V proof of the same destination VM |

## Rules 321–330

| Rule | Title |
|---|---|
| [321](rules/321-330.md#rule-321) | A workgroup server's application check runs on the server itself |
| [322](rules/321-330.md#rule-322) | Each Plans row shows its stage, and its details open with the stage path |
| [323](rules/321-330.md#rule-323) | Screens follow the Stage Design standards; Plans is the first screen in that look |
| [324](rules/321-330.md#rule-324) | Plan settings and History each have one home: a drawer over the Plans list |
| [325](rules/321-330.md#rule-325) | No customer features in the interface |
| [326](rules/321-330.md#rule-326) | Domain controllers builds a new DC without an old one (add to a domain, new forest) |
| [327](rules/321-330.md#rule-327) | A copied disk's running marker is not an unclean stop |
| [328](rules/321-330.md#rule-328) | Client isolation names a machine problem before an address problem |
| [329](rules/321-330.md#rule-329) | Nothing on the old server writes after the final copy |
| [330](rules/321-330.md#rule-330) | A fold the user opens is a right-side drawer, never a dropdown |

## Rules 331–340

| Rule | Title |
|---|---|
| [331](rules/331-340.md#rule-331) | No practice or simulated migrations in the app |
| [332](rules/331-340.md#rule-332) | The updater works like Network Toolkit's |
| [333](rules/331-340.md#rule-333) | One reviewed rehearsal on one isolated Windows pair |
| [334](rules/331-340.md#rule-334) | The agent's job records survive a power cut |
| [335](rules/331-340.md#rule-335) | One failed state answer never closes the application |
| [336](rules/331-340.md#rule-336) | A remote-target job's drives copy on its target, and start by themselves |
| [337](rules/331-340.md#rule-337) | A remote-target live cutover can be continued after the old server is off |
| [338](rules/331-340.md#rule-338) | Client shares are read-only during the final copy |
| [339](rules/331-340.md#rule-339) | A moved server with no address gets its old address back from the agent |
| [341](rules/341-350.md#rule-341) | Keeping the old hardware identity is an opt-in |
| [342](rules/341-350.md#rule-342) | The live capture driver is lab only until Microsoft signs it |
| [343](rules/341-350.md#rule-343) | Live capture streams writes between rounds |
| [344](rules/341-350.md#rule-344) | Roll back the move releases the target's copy, also on a remote target |
| [345](rules/341-350.md#rule-345) | The moved server's address restart starts the moved server again |
| [346](rules/341-350.md#rule-346) | Finish the move of a moved server that runs from a copy is Make it permanent |
| [347](rules/341-350.md#rule-347) | Make it permanent copies from a drive letter and reads the GPT partition ID at 48 |
| [348](rules/341-350.md#rule-348) | Make it permanent skips App Execution Aliases and moves an undeletable copy aside |
| [349](rules/341-350.md#rule-349) | Make it permanent leaves out root items by full path |
| [350](rules/341-350.md#rule-350) | List headers and the sort bar stay pinned; column grips never flicker |
| [351](rules/351-360.md#rule-351) | Build & Move: one door to move, a tool for each thing you build |
| [352](rules/351-360.md#rule-352) | Make it permanent falls back to the copied Windows' own bcdboot and logs every attempt |
| [353](rules/351-360.md#rule-353) | Paths under a volume root keep the separator after the drive |
| [354](rules/351-360.md#rule-354) | The moved server's start time comes from its own Windows; stale page notices clear |
| [355](rules/351-360.md#rule-355) | UPN suffixes, trusts, sites and federation are read, managed and checked in the directory view |
| [355](rules/351-360.md#rule-355) | A confirmation dialog's button says what it is waiting on |
| [356](rules/351-360.md#rule-356) | Plan settings' count tiles show those VMs in Jobs; a finished plan never asks for its source |
| [357](rules/351-360.md#rule-357) | Drawers, windows, menus and tabs open with a gentle animation, never on slower computers |
| [358](rules/351-360.md#rule-358) | A domain controller moves with its directory running, its after-cutover checks read right and its rollback finishes; a Windows-only virtual disk copy is ready to cut over |
| [359](rules/351-360.md#rule-359) | The other DCs' SYSVOL replication is checked before and after a DC moves, with Start it |
| [360](rules/351-360.md#rule-360) | The Replica checks dialog keeps one row of day toggles, lined-up inputs and a pinned footer |
| [361](rules/361-370.md#rule-361) | The offline fix-up's startup lines carry the whole command, and a test runs them |
| [362](rules/361-370.md#rule-362) | A rollback says what it left when the original was not started |
| [363](rules/361-370.md#rule-363) | The idle close waits for running work |
| [364](rules/361-370.md#rule-364) | Plan settings explains itself: purpose, progress, setting cards and grouped actions |
| [365](rules/361-370.md#rule-365) | An unset time never reaches the page as a time: API replies leave zero times out, and platform VM checks need a real time |
| [366](rules/361-370.md#rule-366) | Every typed confirmation goes through the shared tick-box helpers, and a test keeps it that way |
| [367](rules/361-370.md#rule-367) | An isolated cutover sends the current client access version |
| [368](rules/361-370.md#rule-368) | Network now counts only real network links |
| [369](rules/361-370.md#rule-369) | What is typed on a VM's Move tab stays with that VM |
| [370](rules/361-370.md#rule-370) | The replication job editor shows only this job's drives and old server |
| [371](rules/371-380.md#rule-371) | A live server job in a migration plan follows the plan's shared settings |
| [372](rules/371-380.md#rule-372) | Security that adds work is opt-in: one "Stricter security" setting, off by default |
| [373](rules/371-380.md#rule-373) | The application's own window always opens: known by its launch key, never by its browser process |
| [374](rules/371-380.md#rule-374) | An update is tested by downloading it with the version being released |
| [375](rules/371-380.md#rule-375) | One press of Update agent ends in an updated agent, also while a job copies continuously |
| [376](rules/371-380.md#rule-376) | Ask the service itself before saying that its update failed |
| [377](rules/371-380.md#rule-377) | A password the cutover needs is asked for early, and in the Cut over window |
| [378](rules/371-380.md#rule-378) | A server that is away never stalls the page or closes the application |
| [379](rules/371-380.md#rule-379) | A press is answered at once, and a background check never takes a button away |
| [380](rules/371-380.md#rule-380) | Every agent update restarts within seconds, and an old recovery point says why |
| [381](rules/381-390.md#rule-381) | A row never hides what a job needs, and never guesses about an agent |
| [382](rules/381-390.md#rule-382) | The old server's agent never cuts a live move over alone |
| [383](rules/381-390.md#rule-383) | After a rollback the next copy compares every file |
| [384](rules/381-390.md#rule-384) | A bulk Cut over runs a live server move where its drives are |
| [385](rules/381-390.md#rule-385) | Position 0 of a change journal is a position |
| [386](rules/381-390.md#rule-386) | A live move's target keeps the time of its cutover |
| [387](rules/381-390.md#rule-387) | A drive that quick copies keep current is never "Behind" |
| [388](rules/381-390.md#rule-388) | An older Target Service is updated with one press on the job |
| [389](rules/381-390.md#rule-389) | After a rollback the whole compare runs before the old server stops |
| [390](rules/381-390.md#rule-390) | An answer about the replacement holds while only the original server changes |
| [391](rules/391-400.md#rule-391) | A cutover of several servers says why one did not start |
| [392](rules/391-400.md#rule-392) | A live cutover lets the running round finish before anything stops |
| [393](rules/391-400.md#rule-393) | The updater looks and works like NoCap's |
| [394](rules/391-400.md#rule-394) | The log says where a cutover's time goes |
| [395](rules/391-400.md#rule-395) | The drive copies never send a missing or refused password |
| [396](rules/391-400.md#rule-396) | A cutover sends and compares what is missing before anything stops |
| [397](rules/391-400.md#rule-397) | After a rollback, files the moved server may have changed are copied again |
| [398](rules/391-400.md#rule-398) | A rollback stays finishable until the target knows of it |
| [399](rules/391-400.md#rule-399) | A set cutover starts from a paused job too, and says so when it did not |
| [400](rules/391-400.md#rule-400) | The copy is read back before the services stop, then only what was written since |
| [401](rules/401-410.md#rule-401) | After a rollback the target's own change journal names files that were still open |
| [402](rules/401-410.md#rule-402) | A press turns on the change journal of a drive on the old server |
| [403](rules/401-410.md#rule-403) | Continue asks the old server only what it must, and Prepare starts after the first quiet check |
| [404](rules/401-410.md#rule-404) | The expected downtime comes from what this job really took |
| [405](rules/401-410.md#rule-405) | Every press of a password answers, and a saved one can be forgotten |
| [406](rules/401-410.md#rule-406) | A pause costs neither the comparison after a rollback nor downtime |
| [407](rules/401-410.md#rule-407) | Cut over waits for answers that are not there yet |
| [408](rules/401-410.md#rule-408) | A cutover missed while the application was closed asks first |
| [409](rules/401-410.md#rule-409) | An update never changes the old VM of an earlier cutover by itself |
| [410](rules/401-410.md#rule-410) | A missed live cutover is an open alert |
| [411](rules/411-420.md#rule-411) | Change tracking that a check turned off comes back by itself |
| [412](rules/411-420.md#rule-412) | A server restored from a checkpoint or backup is compared whole |
| [413](rules/411-420.md#rule-413) | Tasks keep their place when a job is paused |
| [414](rules/411-420.md#rule-414) | A cutover finishes a round that was paused in the middle |
| [415](rules/411-420.md#rule-415) | The expected downtime ends when the services are back |
| [416](rules/411-420.md#rule-416) | A file that stays open is read every round |
| [417](rules/411-420.md#rule-417) | Everything is compared shortly before a cutover, or in its last round |
| [418](rules/411-420.md#rule-418) | The end of a change journal that was cut off is found through its holes |
| [419](rules/411-420.md#rule-419) | Folder lists are compared every round |
| [420](rules/411-420.md#rule-420) | The final drive copy takes files that a running program still holds open |
| [421](rules/421-430.md#rule-421) | A pass that compares every file copies what the journal names, whatever the time says |
| [422](rules/421-430.md#rule-422) | A member server gets its address back a minute after its start |
| [423](rules/421-430.md#rule-423) | The after-cutover checks go by the target's record of the cutover |
| [424](rules/421-430.md#rule-424) | A plain job's cutover compares everything before the services stop |
| [425](rules/421-430.md#rule-425) | A change journal that is too short says so and has one button |
| [426](rules/421-430.md#rule-426) | Page files read as free space in disk copies |
| [427](rules/421-430.md#rule-427) | A stop during a write does not cost a round its place |
| [428](rules/421-430.md#rule-428) | Only one open copy of the application works on a data folder |
| [429](rules/421-430.md#rule-429) | Comparing first does not cancel the read after the restart |
| [430](rules/421-430.md#rule-430) | A named SQL instance that cannot be looked up is not a failed instance |
| [431](rules/431-440.md#rule-431) | The preparation script is loaded while the old server shuts down |
| [432](rules/431-440.md#rule-432) | Only a copied file that cannot be read fails the read after the restart |
| [433](rules/431-440.md#rule-433) | The Cut over window warns when the last copy reads a whole disk |
| [434](rules/431-440.md#rule-434) | Windows is asked which files are in use when the journal does not go back far enough |
| [435](rules/431-440.md#rule-435) | Clusters reserved behind the change journal's last record are read |
| [436](rules/431-440.md#rule-436) | The agent makes a small change journal larger by itself |
| [437](rules/431-440.md#rule-437) | The app says how long the old server's services are down |
| [438](rules/431-440.md#rule-438) | Permissions are compared before the stop when the last comparison cannot count |
| [439](rules/431-440.md#rule-439) | A version-only change reuses the Windows pass of the tree it came from |
| [440](rules/431-440.md#rule-440) | Drive Toolkit, a separate program: moves Windows to a new drive, extends drives, moves partitions |
| [441](rules/441-450.md#rule-441) | A live cutover spends no time on waits of its own |
| [442](rules/441-450.md#rule-442) | Drive Toolkit asks each drive for its own health report and warns before copying |
| [443](rules/441-450.md#rule-443) | Drive Toolkit shows what uses a drive's space and cleans up only what is ticked |
| [444](rules/441-450.md#rule-444) | Drive Toolkit brings what changed since the copy over before it switches drives |
| [445](rules/441-450.md#rule-445) | A roll back asks only what nobody knows, and takes effect at once |
| [446](rules/441-450.md#rule-446) | A cutover whose last report never arrived ends on the moved server's own word |
| [447](rules/441-450.md#rule-447) | A person can stop a cutover at any moment before the restart |
| [448](rules/441-450.md#rule-448) | Drive Toolkit reads the drive's file table and shows one scan as map, rings, folders, files, types, age and changes |
| [449](rules/441-450.md#rule-449) | Drive Toolkit's partition tools: one page, a preview, protected partitions, tested on virtual disks |
| [450](rules/441-450.md#rule-450) | Drive Toolkit's organizing tools: a list first, checked moves, always an undo, protected folders |
| [451](rules/451-460.md#rule-451) | A button in Tasks never moves because the state changed |
| [452](rules/451-460.md#rule-452) | Drive Toolkit finishes a copy that stopped: the last step repeats itself, and Continue keeps what was copied |
| [453](rules/451-460.md#rule-453) | Drive Toolkit's map: two levels, whole names, one Everything else block; a drive is scanned once while the app is open |
| [454](rules/451-460.md#rule-454) | Drive Toolkit's Space page looks through folders too, kept and shown like drives |
| [455](rules/451-460.md#rule-455) | Drive Toolkit opens without administrator rights; Restart as administrator, and a setting to always start that way |
| [456](rules/451-460.md#rule-456) | Drive Toolkit's Space page: choices for map, columns and units in one place; files with several names count once, and the app explains it |
| [457](rules/451-460.md#rule-457) | Drive Toolkit's Space page: closed folders are named as such; a folder shows its size with each file once and with every name |
| [458](rules/451-460.md#rule-458) | Drive Toolkit renames files and folders with a list of changes, a tick for each name, and what lies deeper first |
| [459](rules/451-460.md#rule-459) | Drive Toolkit has Windows write out its settings right before every snapshot |
| [460](rules/451-460.md#rule-460) | Drive Toolkit moves a folder and leaves a link, whole or not at all; creates, finds, repairs and removes links |
| [461](rules/461-470.md#rule-461) | Drive Toolkit reads a drive only after a button is pressed: no scan or list at startup |
| [462](rules/461-470.md#rule-462) | Drive Toolkit's finest map draws all that fits, and its pale blocks say what they stand for |
| [463](rules/461-470.md#rule-463) | A Drive Toolkit release tests what changed: no Windows move in a VM for other changes, nothing twice |
| [464](rules/461-470.md#rule-464) | Drive Toolkit asks Windows for all drives at once and shows them before their details; changes are checked fresh |
| [465](rules/461-470.md#rule-465) | Drive Toolkit reads and copies several things at once where the drive gains from it; every check stays |
| [466](rules/461-470.md#rule-466) | Drive Toolkit's Activity page shows live which drive is busy, with which programs and files, and why |
| [467](rules/461-470.md#rule-467) | Publish verified SIMM fixes as stable updates when ready |
| [468](rules/461-470.md#rule-468) | A drive that already holds a copy of this Windows leads with keeping it |
| [469](rules/461-470.md#rule-469) | Every Drive Toolkit release is published first and then tested in full |
| [470](rules/461-470.md#rule-470) | Drive Toolkit keeps one readable log of everything it did |
| [471](rules/471-480.md#rule-471) | Drive Toolkit says when a drive keeps freezing |
| [472](rules/471-480.md#rule-472) | Every page of Drive Toolkit has a way back |
| [473](rules/471-480.md#rule-473) | Every page of Drive Toolkit stays open while work runs |
| [474](rules/471-480.md#rule-474) | A drive copied as files leaves out Windows' own app shortcuts, and only those |
| [475](rules/471-480.md#rule-475) | Extend Windows drive works on Windows Server 2012 and 2012 R2 |
| [476](rules/471-480.md#rule-476) | A drive the application mounted in its own folder is a receiving drive like any other |
| [477](rules/471-480.md#rule-477) | The final copy doesn't wait for files that Windows holds open |
| [478](rules/471-480.md#rule-478) | The target server restarts by itself only when the person chose that |
| [479](rules/471-480.md#rule-479) | A Windows error is explained first and kept whole under Details |
| [480](rules/471-480.md#rule-480) | The domain trust of a moved server is tried again before it is called broken |
| [481](rules/481-490.md#rule-481) | Nothing copies back over the new server after an Undo |
| [482](rules/481-490.md#rule-482) | Sync now copies the drives too, from every page |
| [483](rules/481-490.md#rule-483) | The last shadow copy has the last settings of Windows |
| [484](rules/481-490.md#rule-484) | A share keeps its comment when its permissions change |
| [485](rules/481-490.md#rule-485) | A cutover waits for a running copy, and a stopped one says that the old server is still down |
| [486](rules/481-490.md#rule-486) | Another server's drives on a target are replaced only after a question |
| [487](rules/481-490.md#rule-487) | A job's form never shows another job's drives as its own |
| [488](rules/481-490.md#rule-488) | The choice confirmed with a cutover is not a change since the review |
| [489](rules/481-490.md#rule-489) | A failover's DNS record is short-lived, and Undo gives the old one its own lifetime |
| [490](rules/481-490.md#rule-490) | The reverse record is removed before its A record, so Undo puts it back |
| [491](rules/491-500.md#rule-491) | A shadow copy is asked for again when the Windows service stopped |
| [492](rules/491-500.md#rule-492) | The pane on the right never pushes the list down; a tab's menu is as wide as its text |
| [493](rules/491-500.md#rule-493) | A cutover that a person stopped shows Stopped, not Failed |
| [494](rules/491-500.md#rule-494) | A Catch up of Drive Toolkit reads only what changed |
| [495](rules/491-500.md#rule-495) | A catch-up turns the computer off, or says why it did not |
| [496](rules/491-500.md#rule-496) | After a folder failover the domain lets the new server answer for the old name |
| [497](rules/491-500.md#rule-497) | An older target offers Update target, with or without a job |
| [498](rules/491-500.md#rule-498) | Extending says how much to add; free space in the Space map folds; numbers in lists are never cut |
| [499](rules/491-500.md#rule-499) | SQL reads end in New migration, and AUTO_CLOSE has its fix beside it |
| [500](rules/491-500.md#rule-500) | VMs move between two Hyper-V hosts from a third computer |
| [501](rules/501-510.md#rule-501) | A plan that waits for its old host says it isn't copying, and Hyper-V hosts are read again by themselves |
| [502](rules/501-510.md#rule-502) | After a cutover or a time set for it, every place says what really happened |
| [503](rules/501-510.md#rule-503) | The Target Service on this computer follows an app update, after the running copy round |
| [504](rules/501-510.md#rule-504) | New migration and Jobs go by the host as it is now |
| [505](rules/501-510.md#rule-505) | Servers in Discovery keeps a whole first row above its details |
| [506](rules/501-510.md#rule-506) | SQL moves are in every record, and Needs you scrolls as one |
| [507](rules/501-510.md#rule-507) | A SQL copy goes on by itself after a restart or a failed log copy |
| [508](rules/501-510.md#rule-508) | The Target Service starts before the application receives itself |
| [509](rules/501-510.md#rule-509) | A server job after its cutover: no empty place in Tasks, no old line, a green step 3 |
| [510](rules/501-510.md#rule-510) | PDF printing, share cutover message, Server 2025 driver names and firmware |
| [511](rules/511-520.md#rule-511) | Small faults: share check rows, physical disk reads, due SQL cutovers, kept errors |
| [512](rules/511-520.md#rule-512) | Each plan keeps how its own one-off task ended |
| [513](rules/511-520.md#rule-513) | A failed SQL cutover that left the old database offline goes on only with Roll back |
| [514](rules/511-520.md#rule-514) | Administrator rights are asked for once; no endless new copies |
| [515](rules/511-520.md#rule-515) | SQL databases whose name is taken move under another name; clear roll back tick |
| [516](rules/511-520.md#rule-516) | A SQL roll back that did not go through names the server to check |
| [517](rules/511-520.md#rule-517) | A copy of a disk of this computer goes on after a stop |
| [518](rules/511-520.md#rule-518) | Kept free for the native window branch |
| [519](rules/511-520.md#rule-519) | The console starts a stopped agent wherever it can |
| [520](rules/511-520.md#rule-520) | One-off tasks in Jobs: counted once, stopped is not Needs you |
| [521](rules/521-530.md#rule-521) | Reading the same SQL Servers again keeps every choice |
| [522](rules/521-530.md#rule-522) | The steps of a SQL move share one PowerShell |
| [523](rules/521-530.md#rule-523) | A job whose agent doesn't answer looks neither up to date nor ready |
| [524](rules/521-530.md#rule-524) | A one-off task run again from an earlier plan's row belongs to that plan |
| [525](rules/521-530.md#rule-525) | While both SQL Servers are read again, nothing starts from the old state |
| [526](rules/521-530.md#rule-526) | A SQL roll back asks the old server before the new database goes offline |
| [527](rules/521-530.md#rule-527) | Convert disk images never suggests its source, and shows a plan only its own result |
| [528](rules/521-530.md#rule-528) | A stopped agent says so everywhere, and is started again as often as it stops |
| [529](rules/521-530.md#rule-529) | Check for updates always checks when a person presses it |
| [530](rules/521-530.md#rule-530) | The update window names a running step before anyone presses Install |
| [531](rules/531-540.md#rule-531) | Build Hyper-V hosts finishes on a server without a domain |
| [532](rules/531-540.md#rule-532) | Disk to send follows the last conversion, never stays on the original |
| [533](rules/531-540.md#rule-533) | A SQL database whose roll back moved nothing shows Waiting, not Failed |
| [534](rules/531-540.md#rule-534) | Tasks shows the only thing that ticked rows can do first |
| [535](rules/531-540.md#rule-535) | An agent that stops in the middle of a round ends that round, and is started again soon |
| [536](rules/531-540.md#rule-536) | Small faults found with the signed 3.6.87 |
| [537](rules/531-540.md#rule-537) | After its start the application asks how moved SQL databases are |
| [538](rules/531-540.md#rule-538) | Nothing that has ended looks as if it still runs |
| [539](rules/531-540.md#rule-539) | Full screen of the VM console asks for the page, not for the dialog |
| [540](rules/531-540.md#rule-540) | A share cutover names the permissions that did not carry over |
| [541](rules/541-550.md#rule-541) | A read counts as done only when it has ended well |
| [542](rules/541-550.md#rule-542) | A SQL cutover without an answer from the old server counts as holding the database |
| [543](rules/541-550.md#rule-543) | Picking a row never moves the rows of a list |
| [544](rules/541-550.md#rule-544) | Small display faults found with 3.6.88 |
| [545](rules/541-550.md#rule-545) | Moving a server live: a list of one account, and one row for the whole move |
| [546](rules/541-550.md#rule-546) | A right-click menu holds only the actions of the clicked row |
| [547](rules/541-550.md#rule-547) | One button allows the sign-in to one server outside a domain, and it is taken back |
| [548](rules/541-550.md#rule-548) | A share migration's row opens its own History and says what to check |
| [549](rules/541-550.md#rule-549) | SQL log shipping finds its own backups that the old server never recorded |
| [550](rules/541-550.md#rule-550) | The step that waits for the user is the next step in Jobs, not Log |
| [551](rules/551-560.md#rule-551) | Start agent and Pair again accept the current sign-in outside a domain |
| [552](rules/551-560.md#rule-552) | Resume and cut over in Jobs never shuts a server down on one press |
| [553](rules/551-560.md#rule-553) | Start agent never installs over a server that only gives no answer |
| [554](rules/551-560.md#rule-554) | A moved website keeps its HTTPS certificate, and a list of one is still a list |
| [555](rules/551-560.md#rule-555) | Looking at a server never replaces a finished move, and Copy again keeps the stopped sites |
| [556](rules/551-560.md#rule-556) | A restore goes only to the server it was checked for |
| [557](rules/551-560.md#rule-557) | Start asks the new SQL Server again for the names |
| [558](rules/551-560.md#rule-558) | A slow fill of the drive is no copy without the agent |
| [559](rules/551-560.md#rule-559) | Copy again asks before it gives up a working SQL copy |
| [560](rules/551-560.md#rule-560) | A refused sign-in keeps the package and offers its fix |
| [561](rules/561-570.md#rule-561) | A held SQL database has no missed cutover |
| [562](rules/561-570.md#rule-562) | A failed SQL log copy keeps its last time and says when it tries again |
| [563](rules/561-570.md#rule-563) | Start agent opens no form when its sign-in is enough |
| [564](rules/561-570.md#rule-564) | One row per server in New migration, whole labels in Plan settings |
| [565](rules/561-570.md#rule-565) | A package folder without a check says so and can be checked |
| [566](rules/561-570.md#rule-566) | A Hyper-V host read during a copy keeps the VM's disks |
| [567](rules/561-570.md#rule-567) | Sync now and Test failover say started, not done |
| [568](rules/561-570.md#rule-568) | An adapter that is off on the old host stays off |
| [569](rules/561-570.md#rule-569) | A cutover that stopped says that the server is off |
| [570](rules/561-570.md#rule-570) | A recording of network settings belongs to one VM |
| [571](rules/571-580.md#rule-571) | A static address is put back on an adapter that isn't connected |
| [572](rules/571-580.md#rule-572) | A cutover at a set time says what could stop it |
| [573](rules/571-580.md#rule-573) | A copy round records the network settings the VM has now |
| [574](rules/571-580.md#rule-574) | After a roll back a VM is known by either name, and a lost network is amber |
| [575](rules/571-580.md#rule-575) | Start agent tries first, and a refused install offers its fix in New migration |
| [576](rules/571-580.md#rule-576) | What was allowed or ticked is said at once |
| [577](rules/571-580.md#rule-577) | The new VM keeps the old VM's Secure Boot template |
| [578](rules/571-580.md#rule-578) | A rolled back new VM stays off the network after its checkpoint is applied |
| [579](rules/571-580.md#rule-579) | What runs on an agent is named the same everywhere |
| [580](rules/571-580.md#rule-580) | A deleted new VM frees its name at once |
| [581](rules/581-590.md#rule-581) | What the person must know stands beside the tick |
| [582](rules/581-590.md#rule-582) | A VM that is off never counts as "uses DHCP" |
| [583](rules/581-590.md#rule-583) | After Migrate again, an earlier roll back is history |
| [584](rules/581-590.md#rule-584) | A roll back and the rename of the old VM never overlap |
| [585](rules/581-590.md#rule-585) | A plan uses the network map of its own source server |
| [586](rules/581-590.md#rule-586) | Every migration plan keeps the networks of its own VMs |
| [587](rules/581-590.md#rule-587) | An all-zero MAC address is no address, and a new VM is marked before anything can fail |
| [588](rules/581-590.md#rule-588) | Windows counts as running only after it has answered |
| [589](rules/581-590.md#rule-589) | A new VM that is off after its cutover can be started from its row |
| [590](rules/581-590.md#rule-590) | A save of the plan settings never loses a setting |
| [591](rules/591-600.md#rule-591) | Everything that starts a new VM asks for its old VM first |
| [592](rules/591-600.md#rule-592) | The main button of a details pane keeps its place while a request runs |
| [593](rules/591-600.md#rule-593) | A refused cutover is not a failed one, and saved defaults keep every choice |
| [594](rules/591-600.md#rule-594) | What changed on the old VM after the last read reaches the new one, and only a heartbeat means that Windows is up |
| [595](rules/591-600.md#rule-595) | A fix-up shows its progress and result where it was started, and forgets nothing about the move |
| [596](rules/591-600.md#rule-596) | The way back is never offered for removal while a fix-up runs |
| [597](rules/591-600.md#rule-597) | A limit for Robocopy is tested with the real Robocopy |
| [598](rules/591-600.md#rule-598) | A step never moves its own form out of view |
| [599](rules/591-600.md#rule-599) | Review names every choice about the old VM, and a deleted VM ends its checkpoint |
| [600](rules/591-600.md#rule-600) | Open goes to the row's own job |
| [601](rules/601-610.md#rule-601) | A screen says what is true now, about the job or VM the user acted on |
| [602](rules/601-610.md#rule-602) | A roll back and work that starts the new VM wait for each other |
| [603](rules/601-610.md#rule-603) | What a plan's page shows is what happens, and the toolbar opens the plan on the screen |
| [604](rules/601-610.md#rule-604) | A roll back ends the fix-up of its new VM |
| [605](rules/601-610.md#rule-605) | A cutover that stopped keeps its reason until somebody acts |
| [606](rules/601-610.md#rule-606) | What the new host can't give a VM never stops a cutover halfway |
| [607](rules/601-610.md#rule-607) | History opens at the row the user chose |
| [608](rules/601-610.md#rule-608) | A cutover says "shutting down" only when it shuts the old server down |
| [609](rules/601-610.md#rule-609) | Scripts use only what the oldest supported PowerShell has |
| [610](rules/601-610.md#rule-610) | A row says "Shutting down" only once the shutdown is asked for |
| [611](rules/611-620.md#rule-611) | Taking a VM out of its plan asks first, and a moved VM stays moved |
| [612](rules/611-620.md#rule-612) | A result asks only for what is still to do |
| [613](rules/611-620.md#rule-613) | A finished roll back is saved before its clean-up, and a saved setup is checked again |
| [614](rules/611-620.md#rule-614) | "New plan" leads to a form that can finish |
| [615](rules/611-620.md#rule-615) | "Size on Hyper-V" speaks of the old VM |
| [616](rules/611-620.md#rule-616) | Never suggest removing a VM of the same name on the new host |
| [617](rules/611-620.md#rule-617) | The count tile names a stopped cutover too |
| [618](rules/611-620.md#rule-618) | A moved VM stays in Jobs without its plan |
| [619](rules/611-620.md#rule-619) | Every way to one server counts as choosing it |
| [620](rules/611-620.md#rule-620) | A continued setup comes back whole |
| [621](rules/621-630.md#rule-621) | Rolled back means that the old VM runs |
| [622](rules/621-630.md#rule-622) | A window refuses what Start would refuse, and Review names every choice |
| [623](rules/621-630.md#rule-623) | A new plan keeps everything chosen for its VMs |
| [624](rules/621-630.md#rule-624) | The new VM is created from the plan that was checked, and its size is read back |
| [625](rules/621-630.md#rule-625) | What the new host can't give a VM is said in Review, by name |
| [626](rules/621-630.md#rule-626) | An open question doesn't stop an update, and an exit code doesn't prove a script ran |
| [627](rules/621-630.md#rule-627) | The buttons in the details act on what the details name |
| [628](rules/621-630.md#rule-628) | A final copy that reads whole disks is said before the start |
| [629](rules/621-630.md#rule-629) | A Hyper-V VM keeps its Dynamic Memory |
| [630](rules/621-630.md#rule-630) | A copy that was cut off never blocks the next one |
| [631](rules/631-640.md#rule-631) | A new version that asks for WebView2 has started |
| [632](rules/631-640.md#rule-632) | A network choice kept from an earlier plan is named |
| [633](rules/631-640.md#rule-633) | A Hyper-V VM keeps its other settings on the new host |
| [634](rules/631-640.md#rule-634) | The old VM never starts by itself after its cutover |
| [635](rules/631-640.md#rule-635) | The firmware of the old Hyper-V VM says which disk it starts from |
| [636](rules/631-640.md#rule-636) | An old Hyper-V VM that comes back is named, not only prevented |
| [637](rules/631-640.md#rule-637) | Both copy routes ask for a round the same way |
| [638](rules/631-640.md#rule-638) | What is read from the old side is made fit for the new one before it is filled in |
| [639](rules/631-640.md#rule-639) | What needs the person is in view without scrolling |
| [640](rules/631-640.md#rule-640) | The app only calls an old VM unchanged while it is |
| [641](rules/641-650.md#rule-641) | A list drawn again keeps the keyboard and the row that was asked for |
| [642](rules/641-650.md#rule-642) | Review says what the first copy will wait for, and what the first start will ask |
| [643](rules/641-650.md#rule-643) | Started is not back: a roll back says whether the old VM answers |
| [644](rules/641-650.md#rule-644) | A server is only called off when both hosts say so |
| [645](rules/641-650.md#rule-645) | The check of a rolled back server goes on after the application was closed |
| [646](rules/641-650.md#rule-646) | Records cut off while they are read are read again from the new beginning |
| [647](rules/641-650.md#rule-647) | A new VM that ran is never removed without a word about what was written in it |
| [648](rules/641-650.md#rule-648) | A roll back never says what it could not read |
| [649](rules/641-650.md#rule-649) | A roll back keeps the new VM as it is, checkpoint included |
| [650](rules/641-650.md#rule-650) | A roll back that ended early is read again, not guessed |
| [651](rules/651-660.md#rule-651) | The checkpoint of a rolled back VM is left alone by hand too |
| [652](rules/651-660.md#rule-652) | A moved VM without a plan says how its roll back ended |
| [653](rules/651-660.md#rule-653) | A cutover has the disk space before the old server is shut down |
| [654](rules/651-660.md#rule-654) | Resume never starts a cutover whose time has passed |
| [655](rules/651-660.md#rule-655) | Directory keeps its list in view, and an open Roll back window follows the new VM |
| [656](rules/651-660.md#rule-656) | Every new Hyper-V host has its own connection |
| [657](rules/651-660.md#rule-657) | What a cut-over VM needs connects its host by itself |
| [658](rules/651-660.md#rule-658) | Review knows the free space of every drive of this Hyper-V host |
| [659](rules/651-660.md#rule-659) | Migrate again and Delete the new VM connect the new VM's host first |
| [660](rules/651-660.md#rule-660) | A new VM that is off is never shown as moved |
| [661](rules/661-670.md#rule-661) | Nobody says that a server is off, or that a plan is done, before the hosts were read |
| [662](rules/661-670.md#rule-662) | A refusal shows its way out in the window, and the account is named only when it was refused |
| [663](rules/661-670.md#rule-663) | Nobody touches the copies while a new VM may run on them |
| [664](rules/661-670.md#rule-664) | Jobs doesn't call a VM cut over while its roll back is not finished |
| [665](rules/661-670.md#rule-665) | After Migrate again the copies are not in sync until they were synced once |
| [666](rules/661-670.md#rule-666) | Clean up and cut over again also cuts over a paused VM |
| [667](rules/661-670.md#rule-667) | Start the old VM is watched for an hour |
| [668](rules/661-670.md#rule-668) | A VM that is cut over has no VM in its way |
| [669](rules/661-670.md#rule-669) | A file copy that stopped half way leaves no whole copy |
| [670](rules/661-670.md#rule-670) | A file that is already signed and unchanged is never signed again |
| [671](rules/671-680.md#rule-671) | A server job's row says what is true now |
| [672](rules/671-680.md#rule-672) | A continued cutover arms what was prepared, and an old server seen started again leads to the roll back |
| [673](rules/671-680.md#rule-673) | Once the old server was confirmed off, any answer before the restart stops the cutover |
| [674](rules/671-680.md#rule-674) | A press in Build Hyper-V hosts is never lost to a redraw or an open request |
| [675](rules/671-680.md#rule-675) | Open VM never leaves another VM's page open, and three views that showed what no longer applies |
| [676](rules/671-680.md#rule-676) | A stop that was confirmed during a cutover's last part never ends as finished |
| [677](rules/671-680.md#rule-677) | NTFS's own $Extend folder is never copied or checked, and an item on neither server never stops a cutover |
| [678](rules/671-680.md#rule-678) | The cutover window opens at its warning, and a step for every VM of a plan always asks |
| [679](rules/671-680.md#rule-679) | The answer to a press shows in the window where it was pressed |
| [680](rules/671-680.md#rule-680) | A changed power state checks a VM's readiness again |
| [681](rules/681-690.md#rule-681) | A VM left over from a cutover is settled before Next step offers a cutover |
| [682](rules/681-690.md#rule-682) | A MAC address is the host's fact, and a late or paused copy is named as one |
| [683](rules/681-690.md#rule-683) | A rescan somebody asks for always reads the copy, and a drive without a change journal keeps its pace |
| [684](rules/681-690.md#rule-684) | Small facts of a server job are right: time left, two jobs of one server, a first copy, the last check |
| [685](rules/681-690.md#rule-685) | A VM never starts from copies without one of its server's disks unless that is confirmed |
| [686](rules/681-690.md#rule-686) | The old server's planned shutdown survives the end of its agent, and a server that stays on is red |
| [687](rules/681-690.md#rule-687) | An agent that starts on another computer from a copy never runs the old server's job |
| [688](rules/681-690.md#rule-688) | The watch for the old server counts from when the next start was set again |
| [689](rules/681-690.md#rule-689) | Files that a stopped copy took off the new server are named |
| [690](rules/681-690.md#rule-690) | An open question ends when what it asks about has changed |
| [691](rules/691-700.md#rule-691) | A record that is replaced while it may be read is tried again, and a failure is said |
| [692](rules/691-700.md#rule-692) | A moved server with the old hardware identity is known by its system disk |
| [693](rules/691-700.md#rule-693) | A moved server brings its own data disks online |
| [694](rules/691-700.md#rule-694) | An undone cutover says so, and a test VM asks for its network each time |
| [695](rules/691-700.md#rule-695) | The app's own checks show in the post-cutover checklist |
| [696](rules/691-700.md#rule-696) | A file counts as missing only when the old server still has it |
| [697](rules/691-700.md#rule-697) | Fail over now for a job that copies every drive as files |
| [698](rules/691-700.md#rule-698) | An old server that is turned on again after its cutover is red |
| [699](rules/691-700.md#rule-699) | A busy Windows drive is copied by name, not compared whole |
| [700](rules/691-700.md#rule-700) | Changing how Windows goes keeps the other drives' copies |
| [701](rules/701-710.md#rule-701) | An old server on its way out is no failed check |
| [702](rules/701-710.md#rule-702) | After a failover the restart is the next step, and it is a button |
| [703](rules/701-710.md#rule-703) | One vanished or locked file does not compare the whole drive |
| [704](rules/701-710.md#rule-704) | The block copy says which file it writes, whatever way the copy came |
| [705](rules/701-710.md#rule-705) | A first copy shows what was written, not the space in use |
| [706](rules/701-710.md#rule-706) | A new Hyper-V host is checked before anything is installed on it |
| [707](rules/701-710.md#rule-707) | A job knows at once that a test VM uses its copies |
| [708](rules/701-710.md#rule-708) | A copy whose old server went silent says so |
| [709](rules/701-710.md#rule-709) | A cutover whose old server goes away in the last copy waits, then asks |
| [710](rules/701-710.md#rule-710) | A failover the old server called off goes on copying with one button |
| [711](rules/711-720.md#rule-711) | A copy that is held says why, where it is refused, in its row and in its history |
| [712](rules/711-720.md#rule-712) | The next round and a job's text follow what happens now |
| [713](rules/711-720.md#rule-713) | A short cut in the last copy costs a minute, and a vanished file nothing |
| [714](rules/711-720.md#rule-714) | A lost network path is never a deleted file |
| [715](rules/711-720.md#rule-715) | A last copy waits once, and not long, for a server that is gone |
| [716](rules/711-720.md#rule-716) | A form that is drawn anew keeps what somebody is typing |
| [717](rules/711-720.md#rule-717) | After a failover that was called off, the next step is to go on copying |
| [718](rules/711-720.md#rule-718) | A rescan reads the copy on every target of the job |
| [719](rules/711-720.md#rule-719) | Only buttons and words that help in the state at hand |
| [720](rules/711-720.md#rule-720) | A log that Windows keeps writing is copied again, not the whole drive |
| [721](rules/721-730.md#rule-721) | After the wait for a silent server, nothing else waits for it |
| [722](rules/721-730.md#rule-722) | After the last copy, the folders' permissions come as one list |
| [723](rules/721-730.md#rule-723) | Small truths: a missing name, a taken name, a stale error |
| [724](rules/721-730.md#rule-724) | A new server that is starting is waited for, and an error nobody asked for does not stay |
| [725](rules/721-730.md#rule-725) | What changes until the old server goes off is copied or named |
| [726](rules/721-730.md#rule-726) | The last copy is final only once the old server was asked to shut down |
| [727](rules/721-730.md#rule-727) | The same computer goes on with its cutover under a new key |
| [728](rules/721-730.md#rule-728) | Continue sends the old server's disks once more |
| [729](rules/721-730.md#rule-729) | A drive without a journal is compared again, and what was left behind stays in sight |
| [730](rules/721-730.md#rule-730) | An amount over its total is not shown |
| [731](rules/731-740.md#rule-731) | The old server's disks are sent once more right before its shutdown |
| [732](rules/731-740.md#rule-732) | The warnings of a last copy say what is still true |
| [733](rules/731-740.md#rule-733) | A pass that an agent update ended is repeated at once |
| [734](rules/731-740.md#rule-734) | A server that shuts itself down sends its last round again first |
| [735](rules/731-740.md#rule-735) | The new server repeats the disks' last round and names what came late |
| [736](rules/731-740.md#rule-736) | The cutover estimate counts a Windows disk once |
| [737](rules/731-740.md#rule-737) | The old server counts what its files take, and a copy that can't fit stops early |
| [738](rules/731-740.md#rule-738) | A staged copy that was removed by hand starts again when files are chosen |
| [739](rules/731-740.md#rule-739) | Every cutover closes the old server to clients before its last round |
| [740](rules/731-740.md#rule-740) | The list of late files starts with what people miss |
| [741](rules/741-750.md#rule-741) | A drive set to "Not copied" is named |
| [742](rules/741-750.md#rule-742) | Every file that came too late can be read on the console |
| [743](rules/741-750.md#rule-743) | A drive can be left out of a job for good |
| [744](rules/741-750.md#rule-744) | A drive that waits for room goes on as soon as there is some |
| [745](rules/741-750.md#rule-745) | Files of the Windows drive that don't fit: the whole disk is one button away |
| [746](rules/741-750.md#rule-746) | No task moves under the pointer when a cutover starts |
| [747](rules/741-750.md#rule-747) | A cancel that comes too late says what to do instead |
| [748](rules/741-750.md#rule-748) | Words of a cutover that were not true |
| [749](rules/741-750.md#rule-749) | "Cut over" is shown only when the whole cutover is done |
| [750](rules/741-750.md#rule-750) | A drive that stays behind takes its shares with it, named and never in the way |
| [751](rules/751-760.md#rule-751) | A quick copy that was cut off is taken again by the next ones |
| [752](rules/751-760.md#rule-752) | Once the old server replicates again, its drives are copied between rounds again |
| [753](rules/751-760.md#rule-753) | A cutover that was rolled back answers no question of the next one |
| [754](rules/751-760.md#rule-754) | One drive has one scope, however its path is written |
| [755](rules/751-760.md#rule-755) | A copy of the Windows drive waits for a running swap check |
| [756](rules/751-760.md#rule-756) | A quick check reads the complete list when the short one gives up |
| [757](rules/751-760.md#rule-757) | While quick copies rest, the job says when the drive is copied next |
| [758](rules/751-760.md#rule-758) | A first copy is counted before it starts, and the free space is checked every second |
| [759](rules/751-760.md#rule-759) | A drive that waits for room names what it really needs |
