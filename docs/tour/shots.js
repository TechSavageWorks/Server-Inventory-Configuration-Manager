// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.94",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "0c26aed989f2187ecb1bb8dc6611d6e0718b378da5f4f5636d1c5fb8014dd5c4",
   "selectors": [
    "#discoveryNav [data-tool=\"server\"]",
    "#outputPath",
    "#presetMaximum",
    "#scopeSearch",
    "#inventoryCategories .category-group-head",
    "#startButton"
   ],
   "pins": [
    [
     4.6,
     11.2
    ],
    [
     38.9,
     20.2
    ],
    [
     72,
     28.1
    ],
    [
     44.2,
     36.5
    ],
    [
     39.8,
     47.8
    ],
    [
     93.7,
     93.8
    ]
   ]
  },
  "server-report": {
   "screen": "Server report (HTML, also Word and text)",
   "sha256": "7454ac520b67341377202a86cd0d2106463bbf8acc3967adbad73400ba3ff16d",
   "selectors": [
    ".profile-card",
    ".health-card",
    ".metric-has-link",
    ".attention",
    "#report-search-input"
   ],
   "pins": [
    [
     23.3,
     31.2
    ],
    [
     71.8,
     31.2
    ],
    [
     23.3,
     76.4
    ],
    [
     23.3,
     87
    ],
    [
     76.2,
     5.6
    ]
   ]
  },
  "restore-package": {
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "9ae4dd0eb8636a9ea602c1b98859b83f291334b035524df0e43ce90ab6b6383f",
   "selectors": [
    "#restoreWhat",
    "#restoreMismatch",
    "#restoreIntegrityNotice",
    "#restoreChanges",
    "#restoreReviewButton"
   ],
   "pins": [
    [
     21.2,
     26.9
    ],
    [
     21.2,
     47.5
    ],
    [
     21.2,
     51.9
    ],
    [
     21.8,
     66
    ],
    [
     93.8,
     93.8
    ]
   ]
  },
  "restore-live": {
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "434dc495050fceaeeff375e8c71cabfe268f014af2d593175edb0e0295655720",
   "selectors": [
    "#rlOld",
    "#rlLook",
    "#restoreCats",
    "#rlRead"
   ],
   "pins": [
    [
     21.8,
     20.2
    ],
    [
     21.1,
     28.1
    ],
    [
     21.8,
     39.3
    ],
    [
     21.2,
     59.6
    ]
   ]
  },
  "vmware-host": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "c9099dc511750d3ddff73a5e11830420ac278901bd6941057e02c6e1758d4bab",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     21.2,
     62.2
    ],
    [
     40.4,
     57.8
    ],
    [
     39.6,
     62.1
    ],
    [
     42.2,
     7.6
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "447618994bd5baf23e99976cdbf704527a01790ca5c3c16cd3530b42102897e8",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmObjTasks .dp-task[data-label=\"Move this VM\"]"
   ],
   "pins": [
    [
     41.1,
     51.9
    ],
    [
     40.4,
     57.8
    ],
    [
     84.3,
     64.6
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "d9c5ec5d91b12e58336c98deea3cc2752853a0a1269acac8d5a5e723ccf27e1e",
   "selectors": [
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts",
    "#hvuStatus"
   ],
   "pins": [
    [
     40.4,
     27.6
    ],
    [
     40.4,
     63.7
    ],
    [
     40.4,
     23.5
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "c754ee8f2d0ac719bc7e930f66d2b5af167c4cf3185acad4e612e48c8132954f",
   "selectors": [
    "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts"
   ],
   "pins": [
    [
     26.4,
     12
    ],
    [
     40.4,
     63.7
    ],
    [
     40.4,
     87.9
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "4c6b8ca9a5f44fd1f4553159e07ddb3ded0df006a1940675ede37ba4c695d025",
   "selectors": [
    "#haTiles [data-ha-filter=\"removed\"]",
    "#haSearch",
    "#haDetail"
   ],
   "pins": [
    [
     66.8,
     13.6
    ],
    [
     21.2,
     21.5
    ],
    [
     20.2,
     61.6
    ]
   ]
  },
  "directory": {
   "screen": "Discovery → Directory and Exchange",
   "sha256": "4a6f0efa3cdcfb23aab9d050cb67f43b41909fc742f189adf9bc23cc3686f2ce",
   "selectors": [
    "#dxAddAD",
    "#dxTiles",
    "#dxTable"
   ],
   "pins": [
    [
     21.2,
     19.8
    ],
    [
     21.2,
     14.4
    ],
    [
     21.2,
     26.9
    ]
   ]
  },
  "vmware-readiness": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "29ac1428b3fc931056ad836530a5bf3720c522e206da20049e99474d782f7aad",
   "selectors": [
    "#vmCountBlocked",
    "#vmObjTasks .dp-task[data-label^=\"Migrate \"]",
    "#vmObjTasks .dp-task[data-label=\"Report in Word\"]",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     37.4,
     14.5
    ],
    [
     84.3,
     36.9
    ],
    [
     84.3,
     50.6
    ],
    [
     40.4,
     44.1
    ],
    [
     69.3,
     65.2
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "9ae3c57d2ffb506703741ef07fbeed40f8b42daa08f6aa744ae20a3a9e45fa27",
   "selectors": [
    "nav.side",
    ".tile",
    "h3@@Readiness by target"
   ],
   "pins": [
    [
     2.8,
     10.6
    ],
    [
     25.9,
     37.1
    ],
    [
     27.1,
     52.8
    ]
   ]
  },
  "new-migration": {
   "screen": "Migration and replication → + New migration",
   "sha256": "d67b427fca6f1ab5fb10b2e1df2e1d6af82d8cd930b94edd3f20bbbfab52618a",
   "selectors": [
    "#nwStepper",
    "#nwHere",
    "[data-nw-source=\"vms\"]",
    "#nwVmList",
    "#nwVmOff",
    "#nwNext"
   ],
   "pins": [
    [
     21.2,
     12.8
    ],
    [
     21.2,
     23.3
    ],
    [
     21.2,
     41.4
    ],
    [
     21.2,
     75.5
    ],
    [
     21.2,
     94.4
    ],
    [
     96.2,
     93.3
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → + New migration",
   "sha256": "0636a509183ba9f9d882563ad9c74399b52474ae6f8af0fa0a73f63d6dacd7b7",
   "selectors": [
    "#nwStepper",
    "[data-nw-method]",
    "#nwMarkSource",
    "#nwFixUp",
    "#nwGaUser"
   ],
   "pins": [
    [
     21.2,
     12.8
    ],
    [
     21.2,
     7.1
    ],
    [
     18.9,
     52.6
    ],
    [
     18.9,
     64.4
    ],
    [
     21.2,
     84.1
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → + New migration",
   "sha256": "d0fe9f8900ca595b59868dec99324d41044e759a2406aa888b217fad6acd85c9",
   "selectors": [
    "#nwStep h3, #nwStep h2",
    "#nwStep *@@Checks",
    "#pfNwPanel",
    "#nwConfirmTick"
   ],
   "pins": [
    [
     21.2,
     16.7
    ],
    [
     21.2,
     37.4
    ],
    [
     21.2,
     75.5
    ],
    [
     18.9,
     83.3
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migration and replication → + New migration",
   "sha256": "49e14488afb0a33719d75237286c5df2e43e45b14997839e4f8796a3582bfa88",
   "selectors": [
    "#nwStepper",
    "#nwStep .vm-tile, #nwStep [data-nw-filter]",
    "#nwStep [data-nw-wave], #nwStep [data-nw-pickwave]",
    "#nwStep table, #nwStep .mp-rows",
    "#nwStep button@@Open in Plans",
    "#nwCutOpen"
   ],
   "pins": [
    [
     21.2,
     12.8
    ],
    [
     21.2,
     22.4
    ],
    [
     29.7,
     29.5
    ],
    [
     21.2,
     34
    ],
    [
     78.4,
     17.3
    ],
    [
     30.9,
     69
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Plans",
   "sha256": "220b7d65e60321d0e228d45fcb1b3ba3dc333f886f11a2fd96f423fd065b8697",
   "selectors": [
    "#mpDetailSettings",
    "#mpSummary",
    "#mpRows .vm-track",
    "#mpRows .dp-read",
    "#mpPane",
    "#mpPane .dp-tasks"
   ],
   "pins": [
    [
     21.2,
     25.4
    ],
    [
     21.2,
     32.9
    ],
    [
     38.1,
     48.9
    ],
    [
     79.8,
     48.9
    ],
    [
     21.2,
     61.8
    ],
    [
     85.5,
     66.5
    ]
   ]
  },
  "migration-plans-waves": {
   "screen": "Migration and replication → Plans",
   "sha256": "3c0657c7d5fdeae8ce85b8069bf486555ea4e3dc203032247472bf1f6448fe11",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpPane .dp-tasks .dp-task[data-label=\"Cut over…\"]"
   ],
   "pins": [
    [
     76,
     34.1
    ],
    [
     82.2,
     34.1
    ],
    [
     86.3,
     68.9
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "317bb101f71bbf304e86b168ec27c1826d5d2e374fea2a024ed6756315b4668b",
   "selectors": [
    "#vmCapAuto",
    "#vmSuggestStages",
    "#vmStages select",
    "#vmStages *@@VMware hosts left once",
    "#vmStages *@@Hyper-V nodes after the wave"
   ],
   "pins": [
    [
     19.7,
     20.7
    ],
    [
     21.9,
     42.6
    ],
    [
     36.6,
     48.8
    ],
    [
     22.9,
     53.4
    ],
    [
     61.5,
     53.4
    ]
   ]
  },
  "hvbuild": {
   "screen": "Migration and replication → Build Hyper-V hosts",
   "sha256": "03089e42defdf6fc716346a5901138e9df48f89ae3145cc1cb460191136e454d",
   "selectors": [
    "#hbModeNew",
    "#hbModeCluster",
    "#hbUseVmware",
    "#hbBlank"
   ],
   "pins": [
    [
     21.2,
     24.1
    ],
    [
     41.1,
     24.1
    ],
    [
     18.9,
     30
    ],
    [
     93.8,
     93.3
    ]
   ]
  },
  "move-vms": {
   "screen": "Migration and replication → Move VMs",
   "sha256": "73949b412d8450485b02a062780e49045a2a5de692b520cbd9bf1de236e7e32d",
   "selectors": [
    "#vmObjTasks .dp-task[data-label=\"Prepare VM…\"]",
    "#vmMove button@@This computer is the Hyper-V host",
    "#vmMovePlanButton",
    "#vmMove button@@Cluster Shared Volume",
    "#vmMoveFolder"
   ],
   "pins": [
    [
     84.3,
     41.4
    ],
    [
     40.4,
     50.6
    ],
    [
     48.5,
     58.5
    ],
    [
     40.4,
     74.8
    ],
    [
     40.4,
     85.7
    ]
   ]
  },
  "replicate": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "ac330fd5d5454c890131d8762fbf0c3b8789df9fd8e9ecb1ec473c6b85ea937a",
   "selectors": [
    "#rpSummary",
    "#rpAddServer",
    "#roleChip",
    "#rpSummary [data-rp-filter=\"alerts\"]",
    "#rpRunbook",
    "#rpAgents .rp-progress-text@@Ready to cut over"
   ],
   "pins": [
    [
     21.2,
     14.4
    ],
    [
     38.1,
     19.4
    ],
    [
     81.7,
     3.4
    ],
    [
     92.1,
     14.4
    ],
    [
     45.1,
     19.4
    ],
    [
     75.3,
     27.7
    ]
   ]
  },
  "reconnect-windows": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "400ee8cd56d22e17b6418c8202529f5c1500db019a3ff6fa903fefdd7c72707b",
   "selectors": [
    "#rpAgents tr[data-rp-row=\"ag4|j-filesrv02\"] td:first-child",
    "#rpLiveDrives [data-drive-key=\"file:C\"] .rp-card-badge@@Pick destination",
    "#rpReconnect"
   ],
   "pins": [
    [
     21.2,
     33.9
    ],
    [
     35.1,
     65.4
    ],
    [
     21.9,
     83.9
    ]
   ]
  },
  "extend-drive": {
   "screen": "Extend Windows drive",
   "sha256": "2dcade71718eed5f517c5d13e99d038e1108003d555896c3ee820badadad8821",
   "selectors": [
    "#growTarget",
    "#growLayout .grow-partitions",
    "#growSize",
    "#growMatch"
   ],
   "pins": [
    [
     26.3,
     26.6
    ],
    [
     27.6,
     41.8
    ],
    [
     26.3,
     57.8
    ],
    [
     58.7,
     72
    ]
   ]
  },
  "extend-drive-review": {
   "screen": "Review drive extension",
   "sha256": "ef711ff0a737caa8c8613d5b7dc84d07a29c2ea9e4da50d11dce7b44e2f25732",
   "selectors": [
    "#growChange",
    "#growSteps",
    "#growBackup"
   ],
   "pins": [
    [
     26.3,
     28
    ],
    [
     26.3,
     55.4
    ],
    [
     24.9,
     76.2
    ]
   ]
  },
  "extend-drive-existing": {
   "screen": "Extend Windows drive",
   "sha256": "5925207009e3e5183b517f08b1ce0f4552d6f7e0e362d6adbd6391d96ae40557",
   "selectors": [
    "#growRead",
    "#growLayout .grow-legend",
    "#growFree",
    "#growScaleNote summary"
   ],
   "pins": [
    [
     73.3,
     20.3
    ],
    [
     27.4,
     39.9
    ],
    [
     68.3,
     48.3
    ],
    [
     27.2,
     70.3
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "a03588e02a821073a5e133ca05e2c34b054ae453d16a4d3245dc4fbea03b2bbf",
   "selectors": [
    "#sqPlans *@@Finance SQL to SQL22",
    "#sqPlans *@@Log shipping",
    "#sqPane .dp-tasks .dp-task[data-label=\"Test\"]",
    "#sqPlans button@@Move the alias now",
    "#sqPlans *@@Created 14 logins",
    "#sqPane .dp-tasks .dp-task[data-label=\"Roll back…\"]"
   ],
   "pins": [
    [
     21.9,
     13.4
    ],
    [
     29.7,
     25.9
    ],
    [
     86.3,
     77.7
    ],
    [
     52.2,
     37.8
    ],
    [
     21.9,
     40.5
    ],
    [
     86.3,
     92
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "6a87320aa338dcce797d321b57b201de42e1da994e548304821eeeace84fbc21",
   "selectors": [
    "#dcPlans *@@Build the new DC",
    "#dcPlans *@@Move the roles",
    "#dcPlans *@@Retire the old DC",
    "#dcPlans button@@Check the domain",
    "#dcPlans select",
    "#dcPlans button@@Roll back"
   ],
   "pins": [
    [
     22.4,
     15.8
    ],
    [
     48.3,
     15.8
    ],
    [
     74.6,
     15.8
    ],
    [
     21.9,
     40
    ],
    [
     21.9,
     44.5
    ],
    [
     44.2,
     49.9
    ]
   ]
  },
  "shares": {
   "screen": "Migration and replication → Files & shares",
   "sha256": "b88fab090f3a9cf9181af1acddf5e8071b219db286abfebeea318ed0f51e6997",
   "selectors": [
    "#migrateParent",
    "#migrateShares input[type=text]",
    "#migrateShares *@@Allow overwrite",
    "#migrateShares *@@Permissions name local accounts",
    "#migrateShares *@@3,821 files"
   ],
   "pins": [
    [
     21.9,
     29.2
    ],
    [
     23.8,
     40.3
    ],
    [
     25.2,
     43.2
    ],
    [
     24.6,
     79.8
    ],
    [
     58.4,
     84.1
    ]
   ]
  },
  "convert": {
   "screen": "Migration and replication → Convert disk images",
   "sha256": "be6696f24f9d72f981c1d81c77a98a137ecfe937b29493d2bac628740e42121a",
   "selectors": [
    "#cvLocal",
    "#cvInfo",
    "#cvFormats",
    "#cvVerify",
    "#cvFixSummary",
    "#cvSendSummary"
   ],
   "pins": [
    [
     87.6,
     15
    ],
    [
     21.2,
     20.6
    ],
    [
     21.2,
     29.5
    ],
    [
     19.1,
     49.6
    ],
    [
     38.3,
     55.8
    ],
    [
     34.4,
     60.6
    ]
   ]
  },
  "all-servers": {
   "screen": "Migration and replication → Plans",
   "sha256": "e9c6cdaca362521d9d125c9e5245fb4d6f742b717355c3b0609ee8cc891b6269",
   "selectors": [
    "#asSummary",
    "#asMethod",
    "#asActions",
    "#asRows *@@One step needs you",
    ".as-table [data-tsort-button]@@State",
    "#asPane"
   ],
   "pins": [
    [
     21.2,
     19.4
    ],
    [
     74.2,
     29.2
    ],
    [
     29.4,
     94.3
    ],
    [
     56.4,
     42
    ],
    [
     38.6,
     38.9
    ],
    [
     21.2,
     58.8
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "756db7ab13023f7a4ef2aba588ad1532a9a5503431ec677e0f263696e8ad8031",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     29.3,
     20.5
    ],
    [
     36.7,
     20.5
    ],
    [
     28.5,
     27.2
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "fb9485f7cabee87f33cbabd9bfb44a912b0198beeaeea4209a3f9034860a6c71",
   "selectors": [
    "#rbDialogData",
    "#rbDialogSteps",
    "#rbTurnOff",
    "#rbConfirmTick"
   ],
   "pins": [
    [
     31.5,
     39.5
    ],
    [
     31.5,
     49.3
    ],
    [
     29.2,
     60.6
    ],
    [
     29.2,
     68.2
    ]
   ]
  },
  "console": {
   "screen": "VM consoles",
   "sha256": "7b42f4b96373265a39462f2d0203a4970531c6dd1990b4d375d6d9a33c0cc319",
   "selectors": [
    "#consoleDialog button@@Ctrl+Alt+Del",
    "#cnPasteButton",
    "#cnClipButton",
    "#cnFilesButton",
    "#cnNative",
    "#cnInfoButton"
   ],
   "pins": [
    [
     3.1,
     6.5
    ],
    [
     20.2,
     6.5
    ],
    [
     25.5,
     6.5
    ],
    [
     29,
     6.5
    ],
    [
     44.3,
     6.5
    ],
    [
     55.2,
     6.5
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "bca61ef9cdd806d0383254510e0767b92723fdbaa062d816dd46b06e3ddbeb25",
   "selectors": [
    "#pgReservePct",
    "#pgStopPct",
    "#pgMaxCopies",
    "#pgBizMbps"
   ],
   "pins": [
    [
     37.6,
     35.1
    ],
    [
     52.8,
     41.2
    ],
    [
     37.6,
     47.3
    ],
    [
     37.6,
     67.8
    ]
   ]
  },
  "about": {
   "screen": "Help → About and updates",
   "sha256": "58ad92786e1bf36d65c3c135d6ccdb2400e6a30cb3d19bce1a0ad0dccc71328e",
   "selectors": [
    "#aboutUpdate",
    "#updateCheckButton",
    "#aboutChannel"
   ],
   "pins": [
    [
     35.7,
     49.5
    ],
    [
     35.7,
     54.9
    ],
    [
     35.7,
     58.5
    ]
   ]
  }
 }
};
