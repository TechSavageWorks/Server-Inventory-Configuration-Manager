# Drive Toolkit

This becomes rule 440 in `docs/agents/rules/431-440.md`, with its index line, right before pull request 1333 merges. Until then it stands here, because other work adds rules to that file every day.

440. Drive Toolkit is a separate program built from the same code. James, 2026-12-23: a small program of its own that moves the system drive to a larger or different drive without reinstalling Windows, extends drives (also with the recovery partition in the way) and moves partitions. It is for personal use now; if it works, it may join the app. Reuse what the app has, and give it a native Windows window.

- Build tag `drivetoolkit`, built by `scripts/build_drive_toolkit.py`; tests and signed builds by `.github/workflows/drive-toolkit.yml` (a change to `release/DRIVE_TOOLKIT` makes a signed build). It is not part of the app's releases, and the app must not link `nativeui`.
- `src/app/nativeui` is the core of the native interface branch, copied unchanged at the same paths, so that a later merge of that branch stays clean. Fix the toolkit there, not here. `screens/drive_extend_parts.go` goes away with that merge.
- The old drive is only read. No partition, start entry or file of it changes. The new drive gets a new partition table, so the two never share an identifier.
- James's case, 2026-12-23: C: is nearly full, a 4 TB M.2 SSD goes in beside it, both drives stay in. The copy therefore carries, in its own registry, the mark with which Windows keeps a disk offline (`Partmgr` value `Attributes`), so the new Windows never opens the old drive. Its first-start page shows the old drive and connects it read-only or as a normal drive when asked, and the old drive cannot be chosen to be erased there. A swap clears the mark first.
- The drive to erase is named by model, size, serial and what is on it, checked again right before it is erased, and needs a tick. Every byte is read back past Windows' cache; a volume's first 64 KiB are written last, so a stopped copy never looks finished.
- James, 2026-12-23: the new drive can be partitioned only for the room the old one needs, to add another partition. The review page asks how much C: gets: all of it, the same size as now, or a typed size. C: is always the last partition (start, reserved, recovery, other data, C:), so the free room lies right behind it and nothing blocks extending C: later.
- `reagentc` is never run against the old drive's registration; the copy registers Windows Recovery on its first start.
- Both kinds of internal drive (`stornvme`, `storahci`) are set to start on the copy, and the start files the firmware accepts today are used for it.
- Never test on a real drive of James's computers. `scripts/Test-DriveToolkit.ps1` uses virtual disks; `TestMoveWholeWindows` runs only inside a virtual machine.
