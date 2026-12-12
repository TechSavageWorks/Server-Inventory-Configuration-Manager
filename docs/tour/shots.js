// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.68",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "a52ce7fe343668020a0108b93cd52309f93f7d621060e74f3f6c685e90e2c034",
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
   "sha256": "0a5c0f1ac5e91978cd748a88283350c0d1879d8c6ba9618ff71fcb45835e0fad",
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
     49.5
    ],
    [
     21.2,
     53.9
    ],
    [
     21.8,
     68
    ],
    [
     93.4,
     93.8
    ]
   ]
  },
  "restore-live": {
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "f46e0f73344161eb38af5623738a5bab00330f6150a36d0c0e3767ba8e6c3ce9",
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
   "sha256": "74112dedb3c509fbf5eedd995145353fa89d6d337bb1344dfb4528fd12ffb2b6",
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
   "sha256": "43010566013fac00f035f13b1dd6e37e02a40dee183886b97713c2f986caeb18",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmObjTasks .dp-task[data-label=\"Move this VM\"]"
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
     84.3,
     64.3
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "bc473f5d6d1fd671759e31ce988a1c0c3b613985d8cc7c3ab44c6d89c4200648",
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
     63.5
    ],
    [
     40.4,
     23.4
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "2d6c98bcd4334824ad330e8b9a7a7b59a5507ebb8a1a4014005b4f318541d68a",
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
     87.5
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "b5173ef49764a84477c43097bff60ed6b80ed76071f2afb8c92155f5f3b4964f",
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
   "sha256": "f8384a8f4e0d9c0d29bc89c8ba6a841f841a3acc002a0e7b97b13c0e11216bee",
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
   "sha256": "378ece6e0a3da9c321a39bac3444362e639f24f8b93eaf36ccf2afb8b53461b1",
   "selectors": [
    "#vmCountBlocked",
    "#vmObjTasks .dp-task[data-label^=\"Migrate \"]",
    "#vmObjTasks .dp-task[data-label=\"Report in Word\"]",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     37.7,
     14.4
    ],
    [
     84.3,
     36.7
    ],
    [
     84.3,
     50.4
    ],
    [
     40.4,
     43.9
    ],
    [
     70.8,
     65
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
   "sha256": "cb15c45771eb84a12cb064d6b5ae7a18b71773313edb3a7f245d66e28a15da6e",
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
   "sha256": "fd0eec68da89c2e4e61d561dcc5a26e40b48751cab29e0246b9c632e30940757",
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
   "sha256": "6664181d3d868ac621c692d43f8bc990a23aa6e3430e0397adebec1ca1bc2e43",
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
   "sha256": "55d72f96ba1089aa94dd4d00d224f833da1676cdec1da008d0e78676f0e52b1a",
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
     77.3,
     17.3
    ],
    [
     31.3,
     69
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Plans",
   "sha256": "7f8cb8f6f09ebf6e4d27c1aff6f1d378777348ee5678b0a5f6d774a05722b33d",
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
     38,
     48.9
    ],
    [
     79.5,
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
   "sha256": "a727feaa030b43c9cb529a25fc8bd0bb512a4f1600e590c4aa9f22a0dd312c68",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpPane .dp-tasks .dp-task[data-label=\"Cut over…\"]"
   ],
   "pins": [
    [
     75.8,
     34.1
    ],
    [
     82.4,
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
   "sha256": "fbe084c135018e3d1010c3ffb1c506e065a6dfb561e738db389221d94ddace79",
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
   "sha256": "e0498ae9084699b1169fbd2f8be77150ea5dd0cd8292a26263e89158a50a7d72",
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
   "sha256": "bceab47479bc74aaf0139086853a091a1aab803dc5db39544e55d92f87b15cb7",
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
     50.5
    ],
    [
     48.6,
     58.5
    ],
    [
     40.4,
     74.8
    ],
    [
     40.4,
     85.6
    ]
   ]
  },
  "replicate": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "480641c4f7d8b92333a2c8b08c706cc6303c0603f8c6dfe543d0ad72a0b04f00",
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
     46.5,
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
     75.3,
     31.3
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "b2e068db2fc99f0ad3a58bcca00cbf98881b19ca8820150a509082ab8b6767f0",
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
     29.8,
     25.9
    ],
    [
     86.3,
     77.7
    ],
    [
     52.5,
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
   "sha256": "5d4127f550c4a81e78003c9288539548bd6f41beeeffce27b1bf4eb0015f7ada",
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
   "sha256": "dde96b932c53620e3b0d7c7b4156b32f85068a33a687ff1d57ea88a590e47c21",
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
   "sha256": "d35e3b032838349d66336ec9e9a5bba8217901f55b374002dfd93acbce4ddec0",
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
   "sha256": "ef8669845efacdd8b3f42b4ef94a2224454e89c9681d11e30c7b815ddc9d95f5",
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
     74.3,
     29.2
    ],
    [
     29.4,
     94.3
    ],
    [
     57.2,
     42
    ],
    [
     39.1,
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
   "sha256": "3517f7fa530247b39de500b98e1516a24961b7ac3473b440be1f2a559b7436e5",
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
   "sha256": "d93184026f9bd980c631c56ddc3481431a2701236826936d3f0fde06830b171e",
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
   "sha256": "332857da6846aead9b0c8b38cbce3ea3820de808b7098b355c95d8e2b3587a15",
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
   "sha256": "a5a079cdaebd1f5ec2517682f68fed8beef4bcaf0e90b0c51e127b727eff20cb",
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
   "sha256": "e29a77182dddc8a948f2fbf6fe7d059e004c811c5868c283955c04318378e3f1",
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
