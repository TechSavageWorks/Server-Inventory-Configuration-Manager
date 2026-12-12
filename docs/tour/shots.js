// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.66",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "0085cff42c37e6dd15842f8282086bdbef2b4ca5bf573b6e1951fb98e206b3bf",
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
   "sha256": "256be30e762bd1e4833d9260d9a23db598868a1798afbc80424f856290a22f0f",
   "selectors": [
    ".profile-card",
    ".health-card",
    ".metric-has-link",
    ".attention",
    "#report-search-input"
   ],
   "pins": [
    [
     22.5,
     31.6
    ],
    [
     71.5,
     31.6
    ],
    [
     22.5,
     76.8
    ],
    [
     22.5,
     87.7
    ],
    [
     76.4,
     5.9
    ]
   ]
  },
  "restore-package": {
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "d331b4273d4d039bc922afd09d173181ab92c6b9a616ee5e15fe5588ca807066",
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
   "sha256": "bb8cce261d14262e6dce3497f3e405810f75f23014653895d65996f22b26439a",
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
   "sha256": "08166770ef87060dda8393e5f3729991a4d8bf4b680fa63f4c1f43dca9a8557d",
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
   "sha256": "13823dacd1f1668c83106aced5428a1ce96dbc2bb4c608e7c0fd378fdc5b3fbb",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmMoveLinkButton"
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
     78.8,
     51.9
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "ea6f89a021f718e4540b1d018c7f5828a86aee613e1b99aa542e5046e6745f85",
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
     51.8
    ],
    [
     40.4,
     23.5
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "c8337d3e515bb6c0550b1298e6a86ac5a4d4601eefabffa6e24a704da9985f14",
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
     63.8
    ],
    [
     40.4,
     87.9
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "93bc102767d9821fd76d9f9d18b49fcea537cde6831e7e5939122ffcbf73216a",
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
   "sha256": "819a5bda3f49dc30a465fc55d00f565fc30ca427a13636059b4c4eb1e589bdd1",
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
   "sha256": "9ac64d5680c238560093049de19a77db2b017ca447df7fa369ce152bfe1a4968",
   "selectors": [
    "#vmCountBlocked",
    "#vmNwScopeButton",
    "#vmOpenReportDocx",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     37.4,
     14.5
    ],
    [
     59.9,
     24.2
    ],
    [
     81.1,
     24.2
    ],
    [
     40.4,
     39.9
    ],
    [
     78.7,
     55.9
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "3bb934d188ccbe0b509e4fb94f6628d4615dcd122ab73bc34f6cf37d10951f85",
   "selectors": [
    "nav.side",
    ".tile",
    "h3@@Readiness by target"
   ],
   "pins": [
    [
     2.8,
     10.5
    ],
    [
     24.4,
     35.4
    ],
    [
     25.6,
     49.4
    ]
   ]
  },
  "new-migration": {
   "screen": "Migration and replication → + New migration",
   "sha256": "63581e1b931178ef3c282f5c8cbbb9820f106fb0c2ca85a99d099f10618bde34",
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
     32.5
    ],
    [
     21.2,
     69.9
    ],
    [
     21.2,
     88.8
    ],
    [
     96.2,
     93.3
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → + New migration",
   "sha256": "6098efd7168fee523db77f58c54d3a41ceadf59986a646873c19199f720ce69f",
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
   "sha256": "c5266806d58ddd4436bbec480a917862d496aa09decd7c420bd0055b19e1a5e3",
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
     75
    ],
    [
     18.9,
     82.8
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migration and replication → + New migration",
   "sha256": "ff9c52bbf733c4ee92279ec0d6ead88708edaa56a2b639192db2d7dcc5552298",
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
   "sha256": "7460e5408ffa950e10b1a5d289bfc52b69d7681447805c0d5d5fdbf167c7b953",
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
     49.8
    ],
    [
     79.6,
     49.8
    ],
    [
     21.2,
     80.4
    ],
    [
     85.5,
     85.2
    ]
   ]
  },
  "migration-plans-waves": {
   "screen": "Migration and replication → Plans",
   "sha256": "4a22ca766ef9a9ad88d6a91fe82fb54093b8847d572400f2a58349df9849d65d",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpCutOpen"
   ],
   "pins": [
    [
     76,
     42.7
    ],
    [
     82.2,
     42.7
    ],
    [
     57.9,
     93.7
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "d10a1ded03f6a3e1ac5dd8bd71884d5f85875c5cda0df0c7f1ba3c59a3c6309f",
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
   "sha256": "aa867767a23cc9ed69001e25f5107194bb3a410c0a4cf9a50856710d729ed58b",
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
   "sha256": "68cde7f86c6851f4b5337fb8f85f4e7878bf0f2321446ed78dbe1694ae583b1e",
   "selectors": [
    "#vmPrepareButton",
    "#vmMove button@@This computer is the Hyper-V host",
    "#vmMovePlanButton",
    "#vmMove button@@Cluster Shared Volume",
    "#vmMoveFolder"
   ],
   "pins": [
    [
     40.4,
     27
    ],
    [
     40.4,
     37
    ],
    [
     73.8,
     43.3
    ],
    [
     40.4,
     56.2
    ],
    [
     40.4,
     62.3
    ]
   ]
  },
  "replicate": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "e6d9f2adba2a79c86315cdb7ecee7ace3bb2c1f209898d7dd4311ed0d4cc208f",
   "selectors": [
    "#rpSummary",
    "#rpAddServer",
    "#rpHereOpen",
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
     33.8,
     19.4
    ],
    [
     46.9,
     23
    ],
    [
     92.1,
     14.4
    ],
    [
     40.7,
     19.4
    ],
    [
     70.4,
     31.3
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "0405eff25e52e137a4e0bdea22556725758d178d353e764d784327949f1d95d2",
   "selectors": [
    "#sqPlans *@@Finance SQL to SQL22",
    "#sqPlans *@@Log shipping",
    "#sqPlans button@@Test",
    "#sqPlans button@@Move the alias now",
    "#sqPlans *@@Created 14 logins",
    "#sqPlans button@@Roll back"
   ],
   "pins": [
    [
     21.9,
     12.9
    ],
    [
     29.7,
     25
    ],
    [
     27.9,
     36.4
    ],
    [
     52.2,
     44.9
    ],
    [
     21.9,
     47.6
    ],
    [
     35.4,
     40.4
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "7f10347921eec460e84b6d6996a764380831c07119b45794a4d33f74c7b84bec",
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
   "sha256": "4b6c456e3edd9f8c9c80d1ac567a6b226d5a3e95c2692a2524f170acd6567403",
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
   "sha256": "3efe2bbaeec7a28ce0f92709f8f79c5200b8a6caa110f1ea930cbd73ead429df",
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
   "sha256": "260d4c41af2a5dd7806be75dc3d606af53d7176b98434f91945aaaba4f701dfb",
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
     61.8
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "fbda7205c394c187eb3fed30441412ba19f2a8ebc9d9a4487e7ef9d2fe0f7c99",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     29.2,
     20.5
    ],
    [
     36.6,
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
   "sha256": "19bcfc7d272f013c14d0517d4ec5f19f76bafcb9e9bc2f9914037d256d83f821",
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
   "sha256": "1fe1bcc16ec39f4a573c2254718299d46d9db2d836216ca7d63ac435643e2496",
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
   "sha256": "8228674a49fe7399dc053e0504939c1101e5a67fe666a25f495c023ecc09916b",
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
   "sha256": "4fdc91d2ce5d7fb76f22f5494514b8d273770d079db07073360a54fed2f53f56",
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
