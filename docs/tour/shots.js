// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.49",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "17de032f41e77a11e28f67bfcad01bdff8ecc27427a911957a67dd89dffe99ca",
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
   "sha256": "41edd31099ff9642adbbc96550e3cfb4c46666a18f6a67f92a16e19b8a04f61b",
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
   "sha256": "07d942320afdfbe57b34c5f28e77f3c758c7356ae17c2f8cfb49519af558346f",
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
   "sha256": "d9bf8d565c8f42a9e081eb2debee8afbf629ee3093aa1e2db4347e5d24af6c24",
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
   "sha256": "26f66d991cbcc43ec0d9ba5dd335d411a24c87bf2fd67527053fa3ceff853e86",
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
     78,
     57.7
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "b1f02a27fdea40117d0c7870981b919bf0a2f990857f756dbfc429baf839f571",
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
   "sha256": "0e86b513857047b3bc3b47d4758aa4ed8a7d93177b9341283e5663d3ad525048",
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
   "sha256": "267edc5fdd41029109a7c3a4c9961031e77d63e173ea50ebb2564340faf7ee93",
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
   "sha256": "4d00357054e25f4006aa190d9f23e1f96400c3f74468c7e32b5d18ede66da6e4",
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
   "sha256": "17ea9a2ba14debdc78f260d3ecd46259b92b952c804d5a0c0e37655ce4d8b545",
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
   "sha256": "37c81fb232f00b269065f685bb2e6a874bc08a36638a4247e7379328be792983",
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
   "sha256": "9684559682c89300863ed45b0790a19fc88f79628ed647620bdd292538e80209",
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
   "sha256": "027702609302cecd4a64f2ce35416e5f621ad70fc4ce2f1af18b4e989825904d",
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
   "sha256": "549c6cb85c45aacf0fc747ea8d3fe3f63b790dd051e1db4ab1ce50d7cb847a63",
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
   "sha256": "73ee68938c567f351e968fe21a3055d8990dd0b82eca4f8fc20f3460a2553fa1",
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
   "sha256": "ce081fad953dea748f3ba64c7ac1db3a8d7852ec7e7bbe1f133bcbef307b0c71",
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
   "sha256": "909873cb69a073d8342446d51790c43998dfaf006db75a85090cc38edcccfb5f",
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
   "sha256": "7244dfc2da9ddc07f4cf83a70e3a59549f7a8f529d730281ada5015f867e1433",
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
   "sha256": "cceff34f50dab6b89832ac1f84ac635d50b4ccf6e8326ad3c2bc42a43212542f",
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
   "sha256": "44e3caadc25463ba056dd011a286415767b3680ec7a152631a1bf3a1595299b3",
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
     21.7,
     20.6
    ],
    [
     35,
     25.7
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
     42.3,
     25.7
    ],
    [
     77.5,
     39.4
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "54220f65ae47d73454e991269eecd520168c1ff69f9c5b8972e1b9bf08230b79",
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
   "sha256": "611778b0e6b06d0511e5bfac40222ed06f1f1fef9c520645fd9eb313891bc0bf",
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
   "sha256": "2d8b2c03d80c2fa20d03090754eee190269750c7f5eadf3eeac3d9be50cb7365",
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
     73.7
    ],
    [
     58.6,
     77.9
    ]
   ]
  },
  "convert": {
   "screen": "Migration and replication → Convert disk images",
   "sha256": "07014da97d3d5fff72490338ff1f7b5b7e6ca37511d971d1c8cdbf970329a62a",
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
   "sha256": "1cb492ed784e893ccf3a6b8105250be8b7c8d816286ca77e550b0a8a5301ed03",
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
   "sha256": "219de06d4e255996df8a1378e25ebbfdac05c7ebfa21be2b3d81f0f27445712c",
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
   "sha256": "680ec435bd2a50369d9701c633dcf6619645c465b3851b7ba8198ff2a9e02e4d",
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
   "sha256": "ec8d0daf4752e88f4cae2d257f1aff71754c6f44319d205b438ed42d9811c681",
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
   "sha256": "517ecb1240e4cb73434f1d1e0aee32c99cee4948eb842d91437edb2cc8431c8c",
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
   "sha256": "50b76b73774d534b0fdb03f9abbc7889d6004c9ab38b5afb5c6d781f2fd31dbd",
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
