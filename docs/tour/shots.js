// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.77",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "9a4d4b8a3a3ff09ade2ef9c508f5ccdf64926bc9243d72636a9820ad30a1bffa",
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
   "sha256": "59565f213ff257b6df7c642caae5920e48b0fdd0d6e2d9939d9079ef67bd2930",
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
   "sha256": "5c767cbd39bcd4ca846ec1326380c53de09e45b9df18ee98fd9837f86e9e17fd",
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
   "sha256": "b9c6cdfdfb0fc93d9ae9977c1a6bedae28a47fce162725f27c86e27c07026dd4",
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
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "71296518de6fb77665af45dc356ae320e47a1f66785466ea06d37570672a52d4",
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
     41.1,
     7.6
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "104531777c5fb457e1ab54f587be0ef9e6f2b783e048ede0e515b085e1b14afa",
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
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "e9472a3a6f36e72ed6c1a72f5f31cad1903f8842b049c193f634600bcc858096",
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
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "9524c13d498495456ebf516f156b2b5c59e0482059469a25be5216d9e4837d87",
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
   "sha256": "d7105cecbc25f37e15b5d57ba0be86a6d670379c65d47807bd4b9567a6a4486e",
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
   "sha256": "681a70fae58d6aecbd6df580ad33f3c8204187cddac4609fe01883911258243f",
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
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "d0f8882e320ad47b0b1d3e069081afb8161afbbe0deb93d31d8608569c3c4def",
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
   "sha256": "4610be38d8b823ecb05cf4215dc2558a8aaba97bec4de0165b22634107cecb36",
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
   "sha256": "d35329a21e7f3c728fb766bccc2b09a321514aefa562bc6f0f191ad2574a0656",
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
   "sha256": "ae47c6b3ba563da7c20d4da693257f341ac0ff79f33588d80ce82d0750c84ea9",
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
   "sha256": "8910d235d40996e05876f0010449299351f2128ce9f832bdd08e135a5471bb58",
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
   "sha256": "0902fcee15e90041d01b7120700730e66799deef66a6b5910a0735657bfdef70",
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
   "sha256": "183080971502c5b9699758f5f08d3b6d8ac603cd929caab372e01a52e151e5c4",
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
     37.9,
     48.9
    ],
    [
     79.4,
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
   "sha256": "81c478999ce1aa8795afa4b287bc3f0491e9142f1ceef7c4fe70df4eade742d9",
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
   "sha256": "37e2c457f65c81175f4b29541a2974390ec41bb33af46161b32021be1b9c3d81",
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
   "sha256": "7d58385530480800f450ca680117ed47353f216e7c8a1c35abbb899d0f32a752",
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
   "sha256": "00eaa407e7329121251ac7396b5c9cec7d899e8e0f3c9896265f6df82d257dc3",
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
   "sha256": "6cdbe1252ce46eaa2779a4e3f5b346843d5d503066d78d93d0939251adb15934",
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
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "1c87abd8a80dc9e2048ef97574f708aa75ff20eea950ff7621c10a1e679b650a",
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
   "sha256": "4ca7d322b03a193f11d6287417f94c90ce73a151a3715bab092a31c998527c44",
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
   "sha256": "b87ebe6bc163923e5532626aab812267000ec880794940f7dc383655f49f6b80",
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
   "sha256": "0289ba587e4beeaf1e9f5ca5e02623423bac7d611cf66da8747318fc7912693a",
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
   "sha256": "b3638e17c3d0863be0af8806992a9c43adbf6ae343fa68eb2611b1df708e4705",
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
   "sha256": "5905a547b8f514c972ac07f1c1062e53a898b5826fe82a94f899210a98d911fa",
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
   "sha256": "45fd9b9338be0aea048fee1cd4b8a7caa8b562369d9c4f3abb610ed97aa40532",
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
   "sha256": "f40672ca7fc58fe3f7046ddf1a8c602cfeb1f373786df54f66bc5fab45cba2f9",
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
   "sha256": "c6dcbb54a449abd3919d751a7171bd992905a58a9df4c37cfcc42f056371532f",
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
   "sha256": "f5ddfb3e6250ed171009be0e98f4ce025b6e52f9d64d1657d8ae17d240315b3d",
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
