<p align="center"><img src="images/drive-toolkit/logo.png" width="112" alt="Drive Toolkit icon"></p>

<h1 align="center">Drive Toolkit</h1>

<p align="center"><b>Move Windows to a new drive, extend drives, move partitions, and see how healthy and how full your drives are.</b></p>

<p align="center">
<a href="https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases?q=drive-toolkit&expanded=true"><img src="https://img.shields.io/badge/releases-Drive%20Toolkit-2563eb" alt="Drive Toolkit releases"></a>
<img src="https://img.shields.io/badge/platform-Windows%20x64-2563eb" alt="Windows x64">
<img src="https://img.shields.io/badge/code--signed-yes-15803d" alt="Code-signed">
</p>

<p align="center"><a href="#download">Download</a> · <a href="#getting-started">Get started</a> · <a href="#features">Features</a> · <a href="#screenshots">Screenshots</a> · <a href="#updates-and-settings">Updates</a> · <a href="#development">Development</a></p>

<p align="center"><img src="images/drive-toolkit/hero.png" width="900" alt="Drive Toolkit showing the drive Windows runs from and the new drive to move it to"></p>

## Features

For anyone whose Windows drive is too small, or whose partitions are in the wrong place.

<table>
<tr>
<td width="33%" valign="top"><h3>💽 Move Windows</h3>Copies Windows, your programs and your files to another drive and makes it start.</td>
<td width="33%" valign="top"><h3>📏 Extend a drive</h3>Makes a drive larger, also when the recovery partition is in the way.</td>
<td width="33%" valign="top"><h3>↔️ Move a partition</h3>Moves a partition into the free space next to it.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>🔒 The old drive stays</h3>Moving Windows only reads the old drive, so you can go back to it.</td>
<td width="33%" valign="top"><h3>✅ Checked copies</h3>Everything written is read back and compared.</td>
<td width="33%" valign="top"><h3>⏯️ Continues after a stop</h3>A partition move goes on where it stopped, also after a power cut.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>🩺 Drive health</h3>Shows wear, temperature and errors, and warns before you copy from or to a failing drive.</td>
<td width="33%" valign="top"><h3>🗺️ What uses the space</h3>Map, rings, folders, largest files, types, age, and what grew since last time.</td>
<td width="33%" valign="top"><h3>🧹 Clean up</h3>Lets Windows remove temporary files, old updates and more. Only what you tick.</td>
</tr>
</table>

### Move Windows

- **Choose the size:** C: gets all of the new drive, the same size as now, or a size you type. The rest stays free right behind C: for another partition.
- **Keep both drives in, or swap them.** With both in, the new Windows keeps the old drive offline until you press a button.
- **You can keep working** during the copy, and for days after it.
- **Catch up before you switch:** Drive Toolkit compares both drives and copies only what changed since the copy, then restarts or turns the computer off.

### Partitions

- **Extend a drive** into free space, with Windows Recovery moved out of the way when it stands behind C:.
- **Move a partition** without copying it elsewhere first. Windows cannot use that partition until the move is finished.

### Health and space

- **Drive health** is what the drive itself reports. Many USB adapters pass no report on, and then it says so.
- **One look, seven views:** a map of all files, rings, a folder tree, the largest files with a search, file types, age, and what grew. They all show the folder you opened and the file you picked.
- **Fast:** on NTFS drives Drive Toolkit reads the drive's own list of files. Other drives are read folder by folder, which takes longer.
- **Explained:** click the page file, WinSxS and other large things of Windows to see what they are for and whether they can go.
- **The Space page only looks.** It deletes nothing and does not download files that are kept online.
- **Clean up** uses Windows' own Disk Cleanup. Nothing is ticked in advance, and each entry says what cannot be undone.

## Screenshots

These are drawn by the app's own window on Windows, with example drives.

<details><summary><b>Review before anything is erased</b></summary><br><img src="images/drive-toolkit/review.png" width="900" alt="The review page with the drive now and after, and the size of C:"></details>

<details><summary><b>Move a partition</b></summary><br><img src="images/drive-toolkit/partitions.png" width="900" alt="The list of partitions with the free space next to each"></details>

<details><summary><b>Drive health</b></summary><br><img src="images/drive-toolkit/health.png" width="900" alt="Each drive with its condition, life used, temperature and errors"></details>

<details><summary><b>What uses the space</b></summary><br><img src="images/drive-toolkit/space.png" width="900" alt="A map of the largest folders on C: with a list below it"></details>

<details><summary><b>Clean up</b></summary><br><img src="images/drive-toolkit/clean.png" width="900" alt="What Windows can remove, with the size of each and two of them ticked"></details>

<details><summary><b>Copying, in the dark look</b></summary><br><img src="images/drive-toolkit/copy-dark.png" width="900" alt="The copy with its progress and steps in the dark look"></details>

<details><summary><b>Settings and updates</b></summary><br><img src="images/drive-toolkit/settings.png" width="900" alt="Settings with the look and the update page"></details>

## Download

**⬇️ [Get Drive Toolkit](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager/releases?q=drive-toolkit&expanded=true)**. Take the newest release named Drive Toolkit. The page's "latest" release is the Server Inventory and Migration Manager, another program.

| File | What it is |
| --- | --- |
| `Drive-Toolkit.exe` | The program. Nothing to install. |
| `Drive-Toolkit.exe.sha256.txt` | Its SHA-256 checksum. |
| `update-manifest.json` | What the built-in updater reads. |

## Requirements

- Windows x64, started as administrator.
- To move Windows: a computer that starts with UEFI, a GPT system drive, and a new drive with room for the whole C: partition as large as it is now.
- To move a partition: an NTFS data partition on a GPT drive, with free space next to it. C: of the running Windows cannot be moved.
- Tested on Windows Server 2025 with virtual drives, and with a whole Windows 11 in a virtual machine. **Not yet tested on physical drives.**

## Getting started

1. Make a backup of anything you cannot lose.
2. Connect the new drive, inside the computer or over USB.
3. Run `Drive-Toolkit.exe` and allow it to run as administrator.
4. On **Move Windows**, pick the new drive and press **Review**.
5. Choose how much C: gets, check the drive's name and serial number, tick the box and press **Erase and copy**. Everything on the new drive is erased.
6. When the copy is done, choose **Keep both drives in** or **Swap the drives**. For a drive in a USB enclosure the choices are **Put the new drive inside, keep the old one** or **Swap the drives**. Save your work, close your programs and press **Catch up and restart** or **Catch up and turn off**.

## How to use

- **Keep both drives in:** press **Catch up and restart**. When Windows runs from it, open Drive Toolkit and press **Always start from this drive**.
- **Switch on another day:** open Drive Toolkit again and press **Start from it…** on the new drive. This works until the new Windows has started once.
- **Finish a copy that stopped:** press **Continue**, or open Drive Toolkit later and press **Continue…** on the new drive. What is already copied is compared and kept. This also works after you moved the new drive from USB to a slot inside.
- **Use the old drive again:** in the new Windows, press **Open it read-only** or **Use it as a normal drive**.
- **Extend a drive:** open **Extend a drive** and press **Extend…** next to it.
- **Move a partition:** open **Move a partition** and press **Move…** next to it. **Pause** stops it safely. The partition can be used again once the move is finished.
- **See what fills a drive:** open **Space** and pick the drive. Click anything to see what it is; double-click a folder to open it. Right-click for more, such as **Show in Explorer**.
- **Find files:** on **Space**, open **Largest files** and type part of a name, or an ending such as `*.mp4`. Pick a kind or an age to narrow it down.
- **See what grew:** open **Space** now and again another day. **What grew** lists what changed in between.
- **Keep a list:** **Export…** saves what is shown as a table for Excel.
- **Free space:** on **Space**, open **Clean up**, tick what you want gone and press **Clean up**. Old Windows updates can take several minutes.

## Updates and settings

Drive Toolkit checks GitHub when it opens, every 5 minutes while it is open, and when you come back to it. It never downloads or installs by itself. An update must match the published SHA-256 and carry the same signature, the previous version is kept, and it comes back if the new one does not open. Turn the checks off under **Settings**.

| What | Where |
| --- | --- |
| Look, window size and place | `%LOCALAPPDATA%\Drive Toolkit\Settings` |
| Earlier looks at a drive, for **What grew** | `%LOCALAPPDATA%\Drive Toolkit\Space` |
| Logs of copies, moves, clean-ups and updates | `%LOCALAPPDATA%\Drive Toolkit\Logs` |
| Previous version | `%LOCALAPPDATA%\Drive Toolkit\Rollback` |

## Troubleshooting

- **A partition is missing after a crash during a move:** open Drive Toolkit. It shows the unfinished move and continues it. Do not create or format anything on that drive first.
- **The copy of Windows stopped:** your Windows drive is not changed. Leave the new drive as it is and press **Continue**. Do not format it or change its partitions.
- **The computer still starts from the old drive:** choose the new drive in the firmware's start menu, then press **Always start from this drive** in Drive Toolkit.
- **BitLocker was on:** the copy is written without it. Turn it on again after you start from the new drive.

## Development

Read [AGENTS.md](../AGENTS.md) and rules [452](agents/rules/451-460.md#rule-452), [440](agents/rules/431-440.md#rule-440), [442 to 444](agents/rules/441-450.md#rule-442) first.

```powershell
npm ci --prefix .\scripts\icon-tools
python .\scripts\build_drive_toolkit.py --tests
go test -tags drivetoolkit ./src/app -run TestMove
```

`scripts/Test-DriveToolkit.ps1` creates and erases virtual disks, so run it on a throwaway machine only.
