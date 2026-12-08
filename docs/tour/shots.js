// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.30",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "87cf4dba3bdf26870e1e3dce20f8eb7043ad9251b31e1ffddd79e535348b06fd",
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
     3.9,
     16.6
    ],
    [
     39.5,
     25
    ],
    [
     39.5,
     38.2
    ],
    [
     45.2,
     46.1
    ],
    [
     40.3,
     57.4
    ],
    [
     87.5,
     93.4
    ]
   ]
  },
  "server-report": {
   "screen": "Server report (HTML, also Word and text)",
   "sha256": "292eb9ea839eabaf2fdcd40ac97fe940a2d747c6ae6a68c370949c186c03f2b3",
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
     79
    ],
    [
     22.5,
     89.9
    ],
    [
     76.1,
     5.9
    ]
   ]
  },
  "restore-package": {
   "screen": "Restore",
   "sha256": "43462c24f26488d5dca8d2ba374504b5388a22375b573e9cae7a7ca74090a323",
   "selectors": [
    "#restoreWhat",
    "#restoreMismatch",
    "#restoreIntegrityNotice",
    "#restoreChanges",
    "#restoreReviewButton"
   ],
   "pins": [
    [
     4.9,
     31.2
    ],
    [
     4.9,
     53.8
    ],
    [
     4.9,
     58.2
    ],
    [
     5.6,
     72.3
    ],
    [
     87.5,
     93.4
    ]
   ]
  },
  "restore-live": {
   "screen": "Restore",
   "sha256": "d6cbec9f048c30720a33aac5d6668c3b83cb31e52ca7c016321c305862269fed",
   "selectors": [
    "#rlOld",
    "#rlLook",
    "#restoreCats",
    "#rlRead"
   ],
   "pins": [
    [
     5.6,
     26.3
    ],
    [
     4.9,
     34.1
    ],
    [
     5.6,
     45.3
    ],
    [
     4.9,
     65.7
    ]
   ]
  },
  "vmware-host": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "7e43fb7178d605c7d30c4a26cf6c50d9b3c4e2d74c1a17a99312cac05376dfce",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     21.8,
     59.6
    ],
    [
     40.9,
     55.2
    ],
    [
     40.1,
     59.5
    ],
    [
     41.6,
     13.6
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "8d6821f716a0c9cce6984a5e3e9475bea66849b9af3a8c96d1ac5a8e84997774",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmMoveLinkButton"
   ],
   "pins": [
    [
     41.7,
     49.4
    ],
    [
     40.9,
     61.3
    ],
    [
     63.5,
     52.7
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "c172c203f13155383749cdef3e0103965b2fd06646ffe1f97c29daf20be21446",
   "selectors": [
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts",
    "#hvuStatus"
   ],
   "pins": [
    [
     40.9,
     36.7
    ],
    [
     40.9,
     60.8
    ],
    [
     40.9,
     32.6
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "99a83b0956b14a6eda2fe09a7b19353345a8b114039ac78afb2ee8ca445bfb7f",
   "selectors": [
    "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts"
   ],
   "pins": [
    [
     27,
     18
    ],
    [
     40.9,
     64.3
    ],
    [
     40.9,
     88.4
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "ecc5f2ae2d55a4758b6d0e581ab0910df0833a2a34bd95a78a00708cb97e7b0f",
   "selectors": [
    "#haTiles [data-ha-filter=\"removed\"]",
    "#haSearch",
    "#haDetail"
   ],
   "pins": [
    [
     50,
     19.7
    ],
    [
     21.7,
     27.7
    ],
    [
     20.8,
     63.9
    ]
   ]
  },
  "directory": {
   "screen": "Discovery → Directory and Exchange",
   "sha256": "471e7d0a9ddda25a954929e94b06f33b929aa5e52e06e5471b8eb34321c2204d",
   "selectors": [
    "#dxAddAD",
    "#dxTiles",
    "#dxTable"
   ],
   "pins": [
    [
     21.7,
     26
    ],
    [
     21.7,
     20.6
    ],
    [
     21.8,
     33.1
    ]
   ]
  },
  "vmware-readiness": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "d2c000cff0682c6dc8347707fc2cf7f8ead6e6d22f6b63c473e2079e5edd2755",
   "selectors": [
    "#vmCountBlocked",
    "#vmNwScopeButton",
    "#vmOpenReportDocx",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     38.8,
     20.4
    ],
    [
     51.3,
     33.4
    ],
    [
     80,
     33.4
    ],
    [
     40.9,
     48.8
    ],
    [
     76.9,
     65.4
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "9e75022a3e84dc264c67fd0f81b29c7fb0af06421cf3519e421cc50a7cba6163",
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
     51.5
    ]
   ]
  },
  "new-migration": {
   "screen": "Migration and replication → New migration",
   "sha256": "8010be2fab83e62ab1965794f579e5c7a1f82d9600f1914d043c65b7414473c3",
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
     21.7,
     18.8
    ],
    [
     21.7,
     29.4
    ],
    [
     21.7,
     38.6
    ],
    [
     21.7,
     74.3
    ],
    [
     21.8,
     93.2
    ],
    [
     87.4,
     92.8
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → New migration",
   "sha256": "58e72561e02c6d45921da058fb326db85aad6ff7f03013834d2dfd8a6830b1eb",
   "selectors": [
    "#nwStepper",
    "[data-nw-method]",
    "#nwMarkSource",
    "#nwFixUp",
    "#nwGaUser"
   ],
   "pins": [
    [
     21.7,
     18.8
    ],
    [
     21.7,
     8.1
    ],
    [
     19.5,
     55.5
    ],
    [
     19.5,
     67.1
    ],
    [
     21.7,
     86.8
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → New migration",
   "sha256": "fb3fa4f8c261da58a18fb85bd75a00c3cfbca31f6c4d05004e0180c230ef4bb7",
   "selectors": [
    "#nwStep h3, #nwStep h2",
    "#nwStep *@@Checks",
    "#pfNwPanel",
    "#nwConfirmTick"
   ],
   "pins": [
    [
     21.7,
     22.8
    ],
    [
     21.7,
     45.2
    ],
    [
     21.7,
     82.8
    ],
    [
     19.5,
     90.6
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migration and replication → New migration",
   "sha256": "32360d9d07cf30692bbad4993d18523b9dbf0a4babe29a18e7d273b5dd5f454e",
   "selectors": [
    "#nwStepper",
    "#nwStep .vm-tile, #nwStep [data-nw-filter]",
    "#nwStep [data-nw-wave], #nwStep [data-nw-pickwave]",
    "#nwStep table, #nwStep .mp-rows",
    "#nwStep button@@Open in All servers",
    "#nwCutOpen"
   ],
   "pins": [
    [
     21.7,
     18.8
    ],
    [
     21.7,
     28.5
    ],
    [
     30.6,
     35.7
    ],
    [
     21.8,
     40.2
    ],
    [
     75.2,
     23.4
    ],
    [
     32,
     80.8
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Migration plans",
   "sha256": "fb5d7178ddf2c3b955ef9c90b3788ddd085f6674277fffe8df744ddd6ca0e24e",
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
     21.7,
     26.4
    ],
    [
     21.7,
     33.9
    ],
    [
     38,
     46.1
    ],
    [
     80.1,
     46.1
    ],
    [
     21.7,
     80.5
    ],
    [
     85.5,
     84.8
    ]
   ]
  },
  "migration-plans-waves": {
   "screen": "Migration and replication → Migration plans",
   "sha256": "8108634a8b53077344b6d28923d4d02ce50156a05bc336577c47ca96ffc2b81d",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpCutOpen"
   ],
   "pins": [
    [
     74.9,
     39.1
    ],
    [
     81.7,
     39.1
    ],
    [
     60.3,
     93.2
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "24a41f5305fd9e2b67bd7df919150094563ae658b62c9a7bf3208ff78c9ec14b",
   "selectors": [
    "#vmCapAuto",
    "#vmSuggestStages",
    "#vmStages select",
    "#vmStages *@@VMware hosts left once",
    "#vmStages *@@Hyper-V nodes after the wave"
   ],
   "pins": [
    [
     20.2,
     28.3
    ],
    [
     22.5,
     50.2
    ],
    [
     37.1,
     56.5
    ],
    [
     23.4,
     61
    ],
    [
     61.8,
     61
    ]
   ]
  },
  "hvbuild": {
   "screen": "Migration and replication → Build Hyper-V hosts",
   "sha256": "e3703a7d90724df2e7b1ff5c7816a99ae798e46b102d0aca79c46e75e117243f",
   "selectors": [
    "#hbModeNew",
    "#hbModeCluster",
    "#hbUseVmware",
    "#hbBlank"
   ],
   "pins": [
    [
     21.7,
     30.1
    ],
    [
     41.5,
     30.1
    ],
    [
     19.5,
     36.1
    ],
    [
     87.4,
     92.8
    ]
   ]
  },
  "move-vms": {
   "screen": "Migration and replication → Move VMs",
   "sha256": "97b39f755f4f82890f2d9fb96119b88d6e57cb241c029b14fe6ac6aaae0c61ae",
   "selectors": [
    "#vmPrepareButton",
    "#vmMove button@@This computer is the Hyper-V host",
    "#vmMovePlanButton",
    "#vmMove button@@Cluster Shared Volume",
    "#vmMoveFolder"
   ],
   "pins": [
    [
     40.9,
     32.9
    ],
    [
     40.9,
     43
    ],
    [
     81.3,
     49.2
    ],
    [
     40.9,
     63.8
    ],
    [
     40.9,
     69.9
    ]
   ]
  },
  "replicate": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "7f52f0c1a4ed34123a25e8a66cb0898943809030869b85f5ef772ba65cad84c4",
   "selectors": [
    "#rpSummary",
    "#rpSetupFold",
    "#rpSummary [data-rp-filter=\"alerts\"]",
    "#rpRunbook",
    "#rpAgents .rp-progress-text@@Ready to cut over"
   ],
   "pins": [
    [
     21.7,
     19.7
    ],
    [
     21.7,
     26
    ],
    [
     72.8,
     19.7
    ],
    [
     21.7,
     82.1
    ],
    [
     43.3,
     95.4
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "4d4de6fe2dcfaed591a9f7b6da6aab9013750c616331fec04763c26f5927510e",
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
     22.5,
     19.1
    ],
    [
     30.2,
     31.1
    ],
    [
     28.9,
     42.5
    ],
    [
     55.2,
     51
    ],
    [
     22.5,
     53.7
    ],
    [
     45.2,
     46.5
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "1c977cebb5ceb8bb5af8c969557b4c3de434bfc9a1b8ab5a2fbfcddd2eb37d0b",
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
     23,
     22
    ],
    [
     48.7,
     22
    ],
    [
     74.8,
     22
    ],
    [
     22.5,
     47.8
    ],
    [
     22.5,
     52.3
    ],
    [
     46.4,
     57.7
    ]
   ]
  },
  "shares": {
   "screen": "Migration and replication → Move file shares",
   "sha256": "97f8f3e4170a6f422c87462ee33d4b83b6b133ea3324657bf4d935d61eb8236e",
   "selectors": [
    "#migrateParent",
    "#migrateShares input[type=text]",
    "#migrateShares *@@Allow overwrite",
    "#migrateShares *@@Permissions name local accounts",
    "#migrateShares *@@3,821 files"
   ],
   "pins": [
    [
     22.5,
     23.1
    ],
    [
     24.3,
     34.1
    ],
    [
     25.8,
     37.1
    ],
    [
     25.1,
     69.6
    ],
    [
     31.5,
     71.7
    ]
   ]
  },
  "convert": {
   "screen": "Migration and replication → Convert disk images",
   "sha256": "73f8519f1dc76b15851fbffd79e235530b8c0187f03d80d1cf06e60534f82875",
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
     86.5,
     21.1
    ],
    [
     21.7,
     26.7
    ],
    [
     21.7,
     35.6
    ],
    [
     19.7,
     55.6
    ],
    [
     39.2,
     61.8
    ],
    [
     35.2,
     66.5
    ]
   ]
  },
  "all-servers": {
   "screen": "Migration and replication → All jobs and servers",
   "sha256": "d28010396afa36a9c915e2de2fe916ca333ca2a0c286947427f57dd3c6be31e7",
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
     21.7,
     17.5
    ],
    [
     43.6,
     27.5
    ],
    [
     21.7,
     91
    ],
    [
     58.8,
     39.9
    ],
    [
     40,
     36.9
    ],
    [
     21.7,
     74.5
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "5256d708a6117c0af69e43cef0602ae03f32e126c1459333eadf9956f43a0b0c",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     29.3,
     26.4
    ],
    [
     37.2,
     26.4
    ],
    [
     29.5,
     33
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "1aa07b9078e9f6f50370450ffe308092c64514e67a26ba61a7dfccdf7efb0e47",
   "selectors": [
    "#rbDialogData",
    "#rbDialogSteps",
    "#rbTurnOff",
    "#rbConfirmTick"
   ],
   "pins": [
    [
     31.5,
     34
    ],
    [
     31.5,
     43.8
    ],
    [
     29.2,
     56.8
    ],
    [
     29.2,
     64.3
    ]
   ]
  },
  "console": {
   "screen": "VM consoles",
   "sha256": "04a7a2a395987bb93da76db59ef2cfcace8626dc144a22075a365bef861c11cc",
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
     3.2,
     6.5
    ],
    [
     20.5,
     6.5
    ],
    [
     26.4,
     6.5
    ],
    [
     30.1,
     6.5
    ],
    [
     46,
     6.5
    ],
    [
     57.5,
     6.5
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "4a29765593180aae249fa57dd5d585fccefa759fff8e9116f9545329053d91ea",
   "selectors": [
    "#pgReservePct",
    "#pgStopPct",
    "#pgMaxCopies",
    "#pgBizMbps"
   ],
   "pins": [
    [
     25.2,
     16.4
    ],
    [
     25.2,
     24.4
    ],
    [
     53.1,
     24.4
    ],
    [
     25.2,
     44.9
    ]
   ]
  },
  "about": {
   "screen": "Help → About and updates",
   "sha256": "cd046d4a70a09a4535792a2fbc8838be8cef63fe577b42dd13a0080daa1b6797",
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
