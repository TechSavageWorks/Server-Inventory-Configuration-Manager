// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.48",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "0d2259681859be480c39eda7f07761a2035f4fa15bdd398e96bae6ed9d7d3f74",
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
     15.3
    ],
    [
     39.5,
     25
    ],
    [
     73.2,
     32.8
    ],
    [
     44.9,
     41.3
    ],
    [
     40.3,
     52.5
    ],
    [
     93.4,
     93.4
    ]
   ]
  },
  "server-report": {
   "screen": "Server report (HTML, also Word and text)",
   "sha256": "09f5515deb757dd9fb880e887e6f71c5523a2dd0019f9256b38eb43ebbee3532",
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
     76.3,
     5.9
    ]
   ]
  },
  "restore-package": {
   "screen": "Restore",
   "sha256": "4c447a3ea51a0c5b3539f03c4656f40bfab51bf997c8291817b3ef761e245033",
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
     93.4,
     93.4
    ]
   ]
  },
  "restore-live": {
   "screen": "Restore",
   "sha256": "ca69d6bc1ffe480db386495152c99d0d9ace028772cc24abb62f8d49dc843ae2",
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
   "sha256": "fcc68484eb23fb7620a4f56dd3e79365640054ff4250e619fed9c996e239572a",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     21.8,
     68
    ],
    [
     40.9,
     63.5
    ],
    [
     40.1,
     67.9
    ],
    [
     41.5,
     13.6
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "fb1281a0439f5cb868cd5690f528ec6c70511b068395c3138af7c6bc6eee9b87",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmMoveLinkButton"
   ],
   "pins": [
    [
     41.7,
     57.7
    ],
    [
     40.9,
     63.5
    ],
    [
     70.4,
     57.7
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "3a131a389b126fe849af6c05c0d7f15cfcda0e0d7c06f936074a70321ec21c60",
   "selectors": [
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts",
    "#hvuStatus"
   ],
   "pins": [
    [
     40.9,
     33.6
    ],
    [
     40.9,
     57.7
    ],
    [
     40.9,
     29.5
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "e2bc2bc4855402400580bb6f6662e3c7491433776699862dbd2b9c3014eb47b3",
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
     69.5
    ],
    [
     40.9,
     93.6
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "4b5b5a03a33a97160c71dbeb85ddd4d3d37c0ad1518515b3ddd4cce988583b4a",
   "selectors": [
    "#haTiles [data-ha-filter=\"removed\"]",
    "#haSearch",
    "#haDetail"
   ],
   "pins": [
    [
     49.7,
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
   "sha256": "c5a790db684071164d5c8c0d88d110a8198cb3ec681618612c8238c46a4fcd88",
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
   "sha256": "536620cec1e8399b0ed69145fbd615afa4f278b08d0e991dffbb3a8a660852ed",
   "selectors": [
    "#vmCountBlocked",
    "#vmNwScopeButton",
    "#vmOpenReportDocx",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     38.3,
     20.5
    ],
    [
     58,
     30.1
    ],
    [
     80.1,
     30.1
    ],
    [
     40.9,
     45.7
    ],
    [
     76.5,
     62.3
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "a0f508d8d786fcf7383156ee90f44e29676f81a862e4791ac9de509468504c54",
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
   "sha256": "fa4424f73a01a8f55d0dd2524f9fc767b01d73a349116a14490c485af269930d",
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
     77.6
    ],
    [
     21.8,
     96.5
    ],
    [
     96.2,
     92.8
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → New migration",
   "sha256": "ecb4a0acf7cc2deb9b42c92ce4d8a5a7ec2736757759d1ad51131b4b7c7b0b7e",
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
     66.9
    ],
    [
     21.7,
     86.6
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → New migration",
   "sha256": "0e8bf1a8d6d4af3260c3ed1dc0b5944d8405049c1a0e226cd6f49f964df2ade5",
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
     43.5
    ],
    [
     21.7,
     81.1
    ],
    [
     19.5,
     88.9
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migration and replication → New migration",
   "sha256": "12189b244c1e95cf01769c1b23db09323ce6170ac01ed443aefdd07e2135d13a",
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
     21.7,
     18.8
    ],
    [
     21.7,
     28.5
    ],
    [
     30.2,
     35.7
    ],
    [
     21.8,
     40.2
    ],
    [
     77.3,
     23.4
    ],
    [
     31.9,
     75.2
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Plans",
   "sha256": "c424cd514b3ed6f5dadcd1a630c14e1a16a661bad48f161a0c95e3ac9231717a",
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
     30.2
    ],
    [
     21.7,
     37.7
    ],
    [
     38.6,
     54.7
    ],
    [
     80.3,
     54.7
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
   "screen": "Migration and replication → Plans",
   "sha256": "9669f5ad6292df164926f3e2ea530a0a12168db911dd3889dc33af6beadc4ded",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpCutOpen"
   ],
   "pins": [
    [
     75.8,
     47.6
    ],
    [
     82.4,
     47.6
    ],
    [
     59.7,
     93.2
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "eda38c34b98e21c27987fe6a22c0780e3e37b8caedb6c7e176b24bc7ca58cf82",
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
     26.6
    ],
    [
     22.5,
     48.5
    ],
    [
     37.1,
     54.8
    ],
    [
     23.4,
     59.3
    ],
    [
     61.8,
     59.3
    ]
   ]
  },
  "hvbuild": {
   "screen": "Migration and replication → Build Hyper-V hosts",
   "sha256": "8aebe234af6a7becd6557b595e6d9c6364242010088071daeb33064b2ef6ae6d",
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
     93.5,
     92.8
    ]
   ]
  },
  "move-vms": {
   "screen": "Migration and replication → Move VMs",
   "sha256": "4da682ae54c351e2b6b86418cc832e4d8c08ba284c70d58233e0f3b7de2432ec",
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
     74.4,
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
   "sha256": "3be848d069fc1cc85fc0de31a48fef15b1ec5db56c876a8ce6a2e65ebc9ba41d",
   "selectors": [
    "#rpSummary",
    "#rpSetupFold",
    "#rpHereOpen",
    "#rpSummary [data-rp-filter=\"alerts\"]",
    "#rpRunbook",
    "#rpAgents .rp-progress-text@@Ready to cut over"
   ],
   "pins": [
    [
     21.7,
     20.6
    ],
    [
     21.7,
     35.9
    ],
    [
     41.9,
     31.3
    ],
    [
     72.6,
     20.6
    ],
    [
     34.7,
     25.7
    ],
    [
     56.8,
     46.1
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "1d0fa8721a5983c45b3bf55d9603a4d0844480671c7facd042316a8e43d34439",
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
     19
    ],
    [
     30.3,
     31.1
    ],
    [
     28.8,
     42.5
    ],
    [
     53.1,
     51
    ],
    [
     22.5,
     53.7
    ],
    [
     37.1,
     46.5
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "bbf924be0d4aadd04d1b71d97254266c8491e88c0de9798e870938bb063f30ae",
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
     21.9
    ],
    [
     48.6,
     21.9
    ],
    [
     74.8,
     21.9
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
     45,
     57.7
    ]
   ]
  },
  "shares": {
   "screen": "Migration and replication → Move file shares",
   "sha256": "c2ed2dfcf4492342c10124f14e775c4af17f625e7579e624704c485c666c0134",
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
   "sha256": "5e69569a14e3b59ec8e3f1ebb04cf5a7814d41e513010f8e2e16cba4b2fdcd70",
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
     86.7,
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
     38.9,
     61.8
    ],
    [
     35,
     66.5
    ]
   ]
  },
  "all-servers": {
   "screen": "Migration and replication → Plans",
   "sha256": "90c636d27046530e26232dd40eb4430b55b474429743202374833bed5dc85321",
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
     21.3
    ],
    [
     44.2,
     36.1
    ],
    [
     29.9,
     93.8
    ],
    [
     57.7,
     44.3
    ],
    [
     39.7,
     41.3
    ],
    [
     21.7,
     81.8
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "e78104bec745404efdf972d827f5c468d844eb07f0de46eccf828e61da2012e1",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     29.7,
     26.3
    ],
    [
     37.2,
     26.3
    ],
    [
     29.1,
     32.9
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "50338de1a1745cb38338131f1c0620920f25c687bf3ee201158c423c249cad7f",
   "selectors": [
    "#rbDialogData",
    "#rbDialogSteps",
    "#rbTurnOff",
    "#rbConfirmTick"
   ],
   "pins": [
    [
     31.5,
     34.8
    ],
    [
     31.5,
     44.6
    ],
    [
     29.2,
     55.9
    ],
    [
     29.2,
     63.5
    ]
   ]
  },
  "console": {
   "screen": "VM consoles",
   "sha256": "f7e67e11cf558733383d2de0ec8618604527e3814e36a084caae17b3f2103825",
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
     20.1,
     6.5
    ],
    [
     25.6,
     6.5
    ],
    [
     29.1,
     6.5
    ],
    [
     44.5,
     6.5
    ],
    [
     55.4,
     6.5
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "5cfede2b3d7a071912bdecf98ae636e2e72fb17bab64ccb2c02ac474998b9e3d",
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
   "sha256": "1819606d4e4b6cf88d71730240612039065a5a329a6fc7d2f1c8347e3f66f01d",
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
