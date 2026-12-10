// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.52",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "e1b415334a3d5091ae2837a3442d234d52d4f420ac8cf91245c34efbfc02cfbb",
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
     72.6,
     28.1
    ],
    [
     44.3,
     36.5
    ],
    [
     39.8,
     47.8
    ],
    [
     93.4,
     93.8
    ]
   ]
  },
  "server-report": {
   "screen": "Server report (HTML, also Word and text)",
   "sha256": "853f26af0772ac7b35f0d862483af3a79ce6362202c316d22a02e061466be18b",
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
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "cc42426e3fbc695a7ee6232d4fc6974da91091e5ae14c8617ff6b68044a792e6",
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
     25.1
    ],
    [
     21.2,
     47.7
    ],
    [
     21.2,
     52.1
    ],
    [
     21.8,
     66.2
    ],
    [
     93.4,
     93.8
    ]
   ]
  },
  "restore-live": {
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "9976ed4229450fc60ee6b5c1fc182bfc3e70ee69f195a887a8b507bf916cd45b",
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
     21.2,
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
   "sha256": "1d40690dd3060f2c8900097283255ebbf5171409368f910313d2d50a46d23f42",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     21.2,
     61.9
    ],
    [
     40.4,
     57.5
    ],
    [
     39.6,
     61.8
    ],
    [
     40.9,
     7.5
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "34ec882cbb078b0d01940df1c893fd82be81d6b61f9f117c9f4f44a8f501661d",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmMoveLinkButton"
   ],
   "pins": [
    [
     41.1,
     51.6
    ],
    [
     40.4,
     57.5
    ],
    [
     78,
     51.6
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "524de2c92ce066a102d502887cd49c5758558b0e97db17e83d0a6d74d4d06fb6",
   "selectors": [
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts",
    "#hvuStatus"
   ],
   "pins": [
    [
     40.4,
     27.5
    ],
    [
     40.4,
     51.7
    ],
    [
     40.4,
     23.4
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "db6f7452e2e097d2048b3c12f0b9e1b0ab81eadb39dd6603aa8851ba5abadda1",
   "selectors": [
    "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts"
   ],
   "pins": [
    [
     26.4,
     11.9
    ],
    [
     40.4,
     63.4
    ],
    [
     40.4,
     87.6
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "d1bcc36ff0fb9002ad48f251c307b40e57b83da5961f8eb6c4049b4c2b2c6aff",
   "selectors": [
    "#haTiles [data-ha-filter=\"removed\"]",
    "#haSearch",
    "#haDetail"
   ],
   "pins": [
    [
     49.1,
     13.6
    ],
    [
     21.2,
     21.7
    ],
    [
     20.2,
     61.6
    ]
   ]
  },
  "directory": {
   "screen": "Discovery → Directory and Exchange",
   "sha256": "0f6aa6b89602e51cea816d656ad6853c5104709bdf9de91d8441b06ee53a6d6b",
   "selectors": [
    "#dxAddAD",
    "#dxTiles",
    "#dxTable"
   ],
   "pins": [
    [
     21.2,
     19.9
    ],
    [
     21.2,
     14.5
    ],
    [
     21.2,
     27.1
    ]
   ]
  },
  "vmware-readiness": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "c0e326c10b2e61ffbe94ed6f370d4a0bb0f326117c4f6aa6c60e28f687305885",
   "selectors": [
    "#vmCountBlocked",
    "#vmNwScopeButton",
    "#vmOpenReportDocx",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     37.7,
     14.4
    ],
    [
     58,
     24
    ],
    [
     80.1,
     24
    ],
    [
     40.4,
     39.6
    ],
    [
     79.1,
     55.7
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "408651b649984e72df525ce8ba4243ffa196b054874fc172411155fcd1e6792b",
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
   "screen": "Migration and replication → + New migration",
   "sha256": "ebe772dbb1888407d6c1fbfab1ee30be08d0c5aaf5fb4347361ab20ad3ddc199",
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
     71.5
    ],
    [
     21.2,
     90.4
    ],
    [
     96.2,
     93.3
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → + New migration",
   "sha256": "d490ccbd66d27ce2598b0c00eb467f574f556e187072606774a4c969ecda149a",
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
     64.1
    ],
    [
     21.2,
     83.7
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → + New migration",
   "sha256": "b6cf1b038f90a1e88c5e1be0b041312b58663573402c4a1a2e90d36558dafc07",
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
   "sha256": "0740049e44fb446373d28acd331887bc0628c6d4516edc0b5279027a007a9ae6",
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
     29.7
    ],
    [
     21.2,
     34.1
    ],
    [
     77.3,
     17.3
    ],
    [
     31.3,
     69.2
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Plans",
   "sha256": "866731b45a2086b3e9dc1c332b06d2ff8eec3f3ce80c9dbd8dbdd2504471e48a",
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
     33
    ],
    [
     38.1,
     49.9
    ],
    [
     80,
     49.9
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
   "sha256": "2ba06ecee9afab5d77fe194850efb5866b713c484ce8b48dc33696f1b61dc1bc",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpCutOpen"
   ],
   "pins": [
    [
     75.8,
     42.9
    ],
    [
     82.4,
     42.9
    ],
    [
     59.2,
     93.7
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "c8aa9bd7018d6076542a3cb65fa887118b733b235b022df33d169084bc663a49",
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
     20.6
    ],
    [
     21.9,
     42.4
    ],
    [
     36.6,
     48.8
    ],
    [
     22.9,
     53.2
    ],
    [
     61.5,
     53.2
    ]
   ]
  },
  "hvbuild": {
   "screen": "Migration and replication → Build Hyper-V hosts",
   "sha256": "c9817ea85f36989fec61d33c8485837affde77452ae4f2a53cf50dc2200c0c21",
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
     93.5,
     93.3
    ]
   ]
  },
  "move-vms": {
   "screen": "Migration and replication → Move VMs",
   "sha256": "08c995db73b3a3491e3c5917dc408fe3f7843ece40d207b7c876964c9dd6709c",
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
     26.8
    ],
    [
     40.4,
     36.9
    ],
    [
     73.8,
     43.2
    ],
    [
     40.4,
     56.1
    ],
    [
     40.4,
     62.2
    ]
   ]
  },
  "replicate": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "23826797e898bbd3bf113d3fcc4c72f01fa627745dcb68fcdca503f2ce30661c",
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
     14.5
    ],
    [
     34.4,
     19.6
    ],
    [
     41.3,
     25.2
    ],
    [
     72.1,
     14.5
    ],
    [
     41.8,
     19.6
    ],
    [
     77,
     33.3
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "9d4b10ebc775ef7f28256aae0fab9d623e6af11cd6561b481ddcf85999676b12",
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
     29.8,
     25
    ],
    [
     28.2,
     36.4
    ],
    [
     52.5,
     44.9
    ],
    [
     21.9,
     47.6
    ],
    [
     36.6,
     40.4
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "56e5cca7446b683780f6cfa7038a5aed00e0d7c5b4f2c79fca6060b3a2e85d02",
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
     41.7
    ],
    [
     21.9,
     46.2
    ],
    [
     44.5,
     51.6
    ]
   ]
  },
  "shares": {
   "screen": "Migration and replication → Files & shares",
   "sha256": "b1a589f07d9090af81852acaeb07e2568687218c69bcd3e9392034d8c5901d22",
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
     58.2,
     84.1
    ]
   ]
  },
  "convert": {
   "screen": "Migration and replication → Convert disk images",
   "sha256": "68360b1c27a8cfa43a00fe5d2ef41c788d7dba1223c332f28f6eb58c2449097b",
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
     38.4,
     55.7
    ],
    [
     34.5,
     60.4
    ]
   ]
  },
  "all-servers": {
   "screen": "Migration and replication → Plans",
   "sha256": "9123ad47d6ab68f1b9429d84693a69e46085835ad5e933e03d6770b66d42456b",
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
     68,
     33.9
    ],
    [
     29.4,
     94.3
    ],
    [
     57.2,
     46.7
    ],
    [
     39.1,
     43.7
    ],
    [
     21.2,
     58.8
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "1970d83a880639ef295a25d3c0a300b53e68deb87aa30b713a307b06a9f7912b",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     29.2,
     20.3
    ],
    [
     36.7,
     20.3
    ],
    [
     28.6,
     26.8
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "7c672bacba18411cb1fe8ad377a73feaccdc8b056a1b68e583723671f7b30ae7",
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
   "sha256": "5e00d791f46c4323e77a2f4d996d5c238634d6eb41b1c4ebeef9a6178b896640",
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
     25.5,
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
     55.3,
     6.5
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "77e27e2549866cb089355abc6473eb48bad3455672bde046459400a4c92ecbb9",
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
   "sha256": "68969de55ff8e9a12abe10bbd743c8502987bb9c21dd6fe60801eae610af961c",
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
