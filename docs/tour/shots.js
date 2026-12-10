// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.48",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "8bc18f48ea9b10cc8297aab3357c2f40af592e327b7de4f6cc9cf0b026c02f8d",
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
   "sha256": "4a0031b538e51244a555bc1fd7f7309567246689f04ff865452f43d5d259b1f3",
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
   "sha256": "c2eb7e1708ce2aec9ba2b355259f1c8b7a23c8200ca932393e92e49511e9aed5",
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
   "sha256": "b5b9f8f4200b890324c4362689536ae03e2ee171c77579ceb26acb9f0afd2857",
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
   "sha256": "be6c92022e1e79d69c2873c8f8b179bb4c8515d7cea990a9531f86165759c9f2",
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
   "sha256": "719843e51e5f43e76e6a95436e259b7791664d11698a2efbdb7faa8b5f7f01c9",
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
   "sha256": "cfb1875c582c820e4f78d4fb863ec1df2aed9fc33ed3f69abad95b902d6cb67b",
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
   "sha256": "7e9ecdf160a67cb15b8abb8b674528697d27231d31e3f06a8ebc0bf5121e3d5f",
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
   "sha256": "3b92848d82250a7d1afc801dd703a1d017ee23f59de595fb84268dcbc3866f76",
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
   "sha256": "a418277da56b865a4efb8fed1f9e2edadf9efbf647b453ad5695ea66041362c1",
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
   "sha256": "4275231707c6de18a4d951c652f37655a724cc022a6f10b48bd4d55619aac23f",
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
   "sha256": "af0d11dafd4c26428226282039355fbbdbb32f228cb43330ea9111c5864740bc",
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
   "sha256": "5c6b9e220feaf450a9eaca38a148c720b83933dea448e933ccb9de4d38097021",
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
   "sha256": "ed5b45783438af2de0767f0c004f50137269577a9e4dd38eec6a14fcbbae21be",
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
     30.2,
     35.7
    ],
    [
     21.8,
     40.2
    ],
    [
     75.4,
     23.4
    ],
    [
     31.9,
     80.8
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Migration plans",
   "sha256": "9e1777cb5ac5a8396591a8ec515c7d8415be0cda282295f7c8249a702a65c7c0",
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
     38.4,
     50.9
    ],
    [
     79.7,
     50.9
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
   "sha256": "6a9d533fe2da315e13eeab52acb3f19ca1c463e72614ce881835d9a12dd6299d",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpCutOpen"
   ],
   "pins": [
    [
     75.8,
     43.8
    ],
    [
     82.4,
     43.8
    ],
    [
     59.7,
     93.2
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "4538d8b7a900cb800f0ee8c286e4262b0b0225bef3cd37405a743aed3b318092",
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
   "sha256": "eeb0c5e2afd653d2af02b4b82a6d1c11c2f7c1bed6c6af9ea6982a1fd74f8cf2",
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
   "sha256": "155c1670c11e12cb73ac3586469fb3bc0aa00b504c34e22c3912489841d8134a",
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
   "sha256": "5c789fd728923f7a3d5021817a6fc28be209c9ee3a71a5b55832adbfb6c4ac76",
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
   "sha256": "288f8093f6b526d33d1d4bff34b818853923d11a7ac0bb897bb9d5add2ec4c7e",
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
   "sha256": "5adb4d85de72079033e2c99b412f228f0b08351a1beeb97b3ec2cd41b39f8d91",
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
   "sha256": "14d68592d0d88d8689010bb76515b59e0397381718173c97636d447a06556fd1",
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
   "sha256": "344d846d4722e957bcd57d387d7cb2b6a4af562398fcd909acbdf8434961e7df",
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
   "screen": "Migration and replication → All jobs and servers",
   "sha256": "86dce042422ce7d9cf4548cd1ac6b5609e2a2128d8f87c83a250bfd43068597d",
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
     45.8,
     32.3
    ],
    [
     21.7,
     91
    ],
    [
     57.7,
     44.6
    ],
    [
     39.7,
     41.6
    ],
    [
     21.7,
     74.5
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "69196dd2b551adc4a6988537e1d8c9688f7131422ee0c6f67131e3e8a6210793",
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
   "sha256": "de794c75b034d5c8e09974956d5307fa646117fea088e256b6bc2befb87f4bb3",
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
   "sha256": "3e71a0185390b9ff20bc8751842914ac6bb12b00d9b6773ea38a5523ea23e784",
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
   "sha256": "a5737c8cee3b1ef50f38389ba10cffb11595c2c18fcc5a82c8318b5438962530",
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
   "sha256": "afb5285a29d7c736e99da5ca5e35ca2a1129fe6040139d4a4b9e20316a21f83c",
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
