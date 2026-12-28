<p align="center"><img src="images/drive-toolkit/logo.png" width="112" alt="Drive Toolkit icon"></p>

<h1 align="center">Drive Toolkit</h1>

<p align="center"><b>Move Windows to a new drive, change partitions, and see how healthy and how full your drives are.</b></p>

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
<td width="33%" valign="top"><h3>📏 Change partitions</h3>Create, delete, format, shrink, extend and rename, with a preview of the drive.</td>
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
<tr>
<td width="33%" valign="top"><h3>📁 Organize</h3>Move, sort and rename many files at once, after you have seen the list.</td>
<td width="33%" valign="top"><h3>👯 Duplicates</h3>Finds files that are there more than once and sets the extra ones aside.</td>
<td width="33%" valign="top"><h3>↩️ Undo</h3>Takes a change to your files back, also one that was stopped halfway.</td>
</tr>
<tr>
<td width="33%" valign="top"><h3>📈 Live activity</h3>Shows which drive is busy now, which programs and files cause it, and why.</td>
</tr>
</table>

### Move Windows

- **Choose the size:** C: gets all of the new drive, the same size as now, or a size you type. The rest stays free right behind C: for another partition.
- **Keep both drives in, or swap them.** With both in, the new Windows keeps the old drive offline until you press a button.
- **You can keep working** during the copy, and for days after it.
- **Catch up before you switch:** Drive Toolkit reads and copies only what changed since the last copy, then restarts or turns the computer off. It can also compare both drives completely, which checks the rest of the copy too.

### Partitions

- **One page for every drive,** USB drives too. Click a partition or free room to see what can be done with it, and why something is not possible.
- **Create, delete, format, shrink, rename, change the drive letter and check for errors.** Each change shows the drive as it is and as it will be first.
- **Set up or erase a whole drive,** such as a new one or one from a Mac or another computer.
- **Protected:** what Windows and the computer need to start cannot be deleted, formatted or moved.
- **Extend** into free space, with Windows Recovery moved out of the way when it stands behind C:. Type how much to add, or press a button from +10 GB to +1 TB.
- **Move a partition** without copying it elsewhere first. Windows cannot use that partition until the move is finished.

### Health and space

- **Drives are read only when you press a button.** Opening the app or a page, or picking a drive, reads nothing. After the press the drives show first; their health and what is on them follow, also when a drive has to wake up.
- **Drive health** is what the drive itself reports. Drives behind common ASMedia, Realtek and JMicron USB adapters are asked through the adapter. Others pass no report on, and then it says so. Not yet tested with a physical USB adapter.
- **One look, seven views:** a map of the largest folders, rings, a folder tree, the largest files with a search, file types, age, and what grew. They all show the folder you opened and the file you picked. Press **Scan C:** to look through a drive. The result stays while the app is open; **Refresh** scans it again. **Scan a folder…** does the same for one folder.
- **Fast:** on NTFS drives Drive Toolkit reads the drive's own list of files. Other drives are read folder by folder, which takes longer.
- **Explained:** click the page file, WinSxS and other large things of Windows to see what they are for and whether they can go.
- **Your choice of view:** press the button beside **Scan a folder…** for a more detailed map (**All that fits** draws single files, as many as there is room for; the palest blocks are everything too small to draw), the free space in it (click that block to make it a narrow strip, and again to bring it back), the map beside or below the folder list, the columns of that list, and the unit of sizes.
- **Counts files once:** Windows gives many of its files several names. Programs that count every name show more than is really in use; click **Other programs may show more** to see how much. A folder that shares files with another one shows both sizes when you click it. **Count a file at each of its names** in the page's options makes all sizes comparable with such a program.
- **The Space page only looks.** It deletes nothing and does not download files that are kept online.
- **Clean up** uses Windows' own Disk Cleanup. Nothing is ticked in advance, and each entry says what cannot be undone.

### Activity

- **Press Start watching** to see how busy each drive is, now and in the last minute. Watching reads nothing from the drives and changes nothing.
- **A plain answer first:** which drive is busiest, the program behind most of it, and why. It also says when a drive is slow to answer.
- **Programs or Files,** now, in the last minute, or since you started. **Share of the work** is the time the drive needed for it, so many tiny requests count for what they cost.
- **The program that made a change counts,** also when Windows writes it to the drive a few seconds later.
- **Click a drive** to see only that one. **Click a program or file** to see what it uses, or who uses it, and to show it in Explorer.
- Without administrator rights only the drives are shown.

### Organize

- **Move to another place:** a folder, or only the files you name, also to another drive. There each file is copied, read back and compared before the original is removed.
- **Leave a link:** when a whole folder moves, a link can take its old place, so programs and shortcuts still find it. For the folder of a program or a game this is chosen for you. The whole folder is copied and compared first, with who may use it, its dates and the links in it. Only then the two change places and the old files are removed. **Undo** or **Move the folder back here…** brings it back.
- **Create a link:** choose a folder or a file, where the link goes and its name. Drive Toolkit picks the kind that fits, and you can choose another: a folder link, a symbolic link, a second name of a file, or a shortcut.
- **Links in a folder:** every link and shortcut in a folder or on a drive, where it points, and whether it still works. Remove the ones you tick, or let them point to a new place, for example after a drive letter has changed. The files they point to are never touched.
- **Sort into folders:** the loose files of a folder, by kind, ending, year, month or size.
- **Rename files and folders:** pick files, folders or both, then add changes one after the other: replace, add or remove words, upper and lower case, tidy up, numbers, dates (also when a photo was taken), the folder's name, or the ending. The list shows every new name while you type, and each has a tick. Sets of changes can be saved.
- **Find duplicates:** files with the same content. The extra ones go into the folder **Duplicates set aside**. Nothing is deleted.
- **Find empty folders** and remove them.
- **A list first, an undo after.** You see every change before it happens, and what is left alone and why.
- **Protected:** folders of Windows, folders of programs (these only move with a link), and files that are kept online.
- **Favorites and saved filters** for folders and files you come back to.

## Screenshots

These are drawn by the app's own window on Windows, with example drives.

<details><summary><b>Review before anything is erased</b></summary><br><img src="images/drive-toolkit/review.png" width="900" alt="The review page with the drive now and after, and the size of C:"></details>

<details><summary><b>Partitions</b></summary><br><img src="images/drive-toolkit/partitions.png" width="900" alt="Every drive drawn with its partitions, and the tools for the picked one at the bottom"></details>

<details><summary><b>A new partition</b></summary><br><img src="images/drive-toolkit/new-partition.png" width="900" alt="The drive now and after, with the size, letter, name and format of the new partition"></details>

<details><summary><b>Drive health</b></summary><br><img src="images/drive-toolkit/health.png" width="900" alt="Each drive with its condition, life used, temperature and errors"></details>

<details><summary><b>What uses the space</b></summary><br><img src="images/drive-toolkit/space.png" width="900" alt="A map of the largest folders on C:, each with its name and size"></details>

<details><summary><b>A map with as many files as fit</b></summary><br><img src="images/drive-toolkit/space-every-file.png" width="900" alt="The same map with the folders and files inside each main folder, one color for each"></details>

<details><summary><b>Folders with a map beside them</b></summary><br><img src="images/drive-toolkit/space-folders.png" width="900" alt="The folders of C: with their share and size, and a map of the picked folder beside them"></details>

<details><summary><b>Clean up</b></summary><br><img src="images/drive-toolkit/clean.png" width="900" alt="What Windows can remove, with the size of each and two of them ticked"></details>

<details><summary><b>Move a folder and leave a link</b></summary><br><img src="images/drive-toolkit/move-with-link.png" width="900" alt="The folder of a game with its new place on another drive, and Leave a link chosen for the old place"></details>

<details><summary><b>Links in a folder</b></summary><br><img src="images/drive-toolkit/links.png" width="900" alt="Each link and shortcut in a folder with its kind, where it points and whether it works"></details>

<details><summary><b>Sort into folders</b></summary><br><img src="images/drive-toolkit/organize.png" width="900" alt="The loose files of a folder with the folder each would go into, and a tick for each"></details>

<details><summary><b>Rename files and folders</b></summary><br><img src="images/drive-toolkit/rename.png" width="900" alt="Three changes on the left, and each name now and after with a tick on the right"></details>

<details><summary><b>What uses the drives right now</b></summary><br><img src="images/drive-toolkit/activity.png" width="900" alt="Each drive with how busy it is, and the programs using them with their share of the work and the reason"></details>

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

- Windows x64. **Space** and **Organize** work without administrator rights, and **Activity** shows the drives; everything else needs them.
- To move Windows: a computer that starts with UEFI, a GPT system drive, and a new drive with room for the whole C: partition as large as it is now.
- To move a partition: an NTFS data partition on a GPT drive, with free space next to it. C: of the running Windows cannot be moved.
- Tested on Windows Server 2025 with virtual drives, and with a whole Windows 11 in a virtual machine. **Not yet tested on physical drives.**

## Getting started

1. Make a backup of anything you cannot lose.
2. Connect the new drive, inside the computer or over USB.
3. Run `Drive-Toolkit.exe`, open **Move Windows**, press **Restart as administrator** and allow it.
4. Pick the new drive and press **Review**.
5. Choose how much C: gets, check the drive's name and serial number, tick the box and press **Erase and copy**. Everything on the new drive is erased.
6. When the copy is done, choose **Keep both drives in** or **Swap the drives**. For a drive in a USB enclosure the choices are **Put the new drive inside, keep the old one** or **Swap the drives**. Save your work, close your programs and press **Catch up and restart** or **Catch up and turn off**. When there is a warning to read first, the computer stays on, and **Restart now** or **Turn off now** goes on.

## How to use

- **Keep both drives in:** press **Catch up and restart**. When Windows runs from it, open Drive Toolkit and press **Always start from this drive**.
- **Switch on another day:** open Drive Toolkit again and press **Catch up…** on the new drive. **Catch up only** brings the copy up to date and leaves the computer on, as often as you like. This works until the new Windows has started once.
- **Check the whole copy:** tick **Compare both drives completely** before a Catch up. Choose it when the new drive may be faulty; it takes about as long as reading the old drive once. The first Catch up of a copy made before version 0.8.14 always does this.
- **Finish a copy that stopped:** press **Continue**, or open Drive Toolkit later and press **Continue…** on the new drive. What is already copied is compared and kept. This also works after you moved the new drive from USB to a slot inside.
- **Use the old drive again:** in the new Windows, press **Open it read-only** or **Use it as a normal drive**.
- **Change a partition:** open **Partitions**, click it in the drawing and choose what to do at the bottom, such as **Extend…**, **Shrink…** or **Format…**.
- **Make a new partition:** click free room and press **New partition…**. On a new drive press **Set up this drive…** first.
- **Move a partition:** click it and press **Move…**. **Pause** stops it safely. The partition can be used again once the move is finished.
- **Start as administrator:** press **Restart as administrator** where it is offered, or in **Settings**. Tick **Always start as administrator** there to start that way every time; Windows still asks for your permission.
- **See what fills a drive:** open **Space** and pick the drive. Click anything to see what it is; double-click a folder to open it. Right-click for more, such as **Show in Explorer**.
- **Look through one folder:** on **Space**, press **Scan a folder…**. Network folders work too. The folder gets a card beside the drives.
- **Go through the folders:** on **Space**, open **Folders**. The map beside the list shows the folder you pick. **Open levels…** opens the whole list so many levels deep.
- **Find files:** on **Space**, open **Largest files** and type part of a name, or an ending such as `*.mp4`. Pick a kind or an age to narrow it down.
- **See what grew:** open **Space** now and again another day. **What grew** lists what changed in between.
- **Keep a list:** **Export…** saves what is shown as a table for Excel.
- **Free space:** on **Space**, open **Clean up**, tick what you want gone and press **Clean up**. Old Windows updates can take several minutes.
- **Move a folder to another drive:** open **Organize**, choose the folder and the new place, look at the list and press **Move**. Or right-click the folder on **Space** and choose **Move to another place…**.
- **Make room on C: for a game or a program:** close it, open **Organize**, choose its folder and the new place. **Leave a link** is chosen for you. Press **Move**. To bring it back, open **Links in a folder**, pick the link and press **Move the folder back here…**.
- **Tidy a folder:** on **Organize**, pick what to do and choose the folder. Take the tick off what you want to keep as it is.
- **Get rid of duplicates:** press **Set aside**, check that you miss nothing, then delete the folder **Duplicates set aside** in Explorer. That frees the room.
- **Take a change back:** press **Undo** at the top of **Organize**. Undoing again takes back the change before it.

## Updates and settings

Drive Toolkit checks GitHub when it opens, every 5 minutes while it is open, and when you come back to it. It never downloads or installs by itself. An update must match the published SHA-256 and carry the same signature, the previous version is kept, and it comes back if the new one does not open. Turn the checks off under **Settings**.

| What | Where |
| --- | --- |
| Look, window size and place, start as administrator | `%LOCALAPPDATA%\Drive Toolkit\Settings` |
| Earlier looks at a drive, for **What grew** | `%LOCALAPPDATA%\Drive Toolkit\Space` |
| Log of everything the app did | `%LOCALAPPDATA%\Drive Toolkit\Logs\Drive Toolkit log.txt`, with a file for each piece of work in `Details` |
| Log of updates | `%LOCALAPPDATA%\Drive Toolkit\Logs\Updates.log` |
| What **Undo** needs, for the last 20 changes | `%LOCALAPPDATA%\Drive Toolkit\Organize` |
| Previous version | `%LOCALAPPDATA%\Drive Toolkit\Rollback` |

## Troubleshooting

- **A partition is missing after a crash during a move:** open Drive Toolkit. It shows the unfinished move and continues it. Do not create or format anything on that drive first.
- **The copy of Windows stopped:** your Windows drive is not changed. Leave the new drive as it is and press **Continue**. Do not format it or change its partitions.
- **The computer still starts from the old drive:** choose the new drive in the firmware's start menu, then press **Always start from this drive** in Drive Toolkit.
- **BitLocker was on:** the copy is written without it. Turn it on again after you start from the new drive.

## Development

Read [AGENTS.md](../AGENTS.md) and rules [440](agents/rules/431-440.md#rule-440), [442 to 450](agents/rules/441-450.md#rule-442) and [452 to 456](agents/rules/451-460.md#rule-452) first.

```powershell
npm ci --prefix .\scripts\icon-tools
python .\scripts\build_drive_toolkit.py --tests
go test -tags drivetoolkit ./src/app -run TestMove
```

`scripts/Test-DriveToolkit.ps1` and `scripts/Test-DriveToolkitTools.ps1` create and erase virtual disks, so run them on a throwaway machine only.
