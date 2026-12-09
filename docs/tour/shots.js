// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.47",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "6525c933d8763c4364363d3ec6af8b2a882d5568e2a35b16c3771753164c8535",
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
   "sha256": "9489a962047e0d4b818e255e5bb8078ca2221bbf89e669259a021458e680e9fe",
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
   "sha256": "b11ed8ef3eac376001342ed7f9adcf13382c74b89c7eba4232556719ce252594",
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
   "sha256": "f14e232a7b895c6a63378bc651c7646ba00acebfc979bdf64ed7ca0736c2e5e4",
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
   "sha256": "ab245fd3c03011f27a8035acced08a7e0c237a21744cf686a20abc74ea750f49",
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
   "sha256": "fbbb4f9237ee147b51e306fcf95ea9cf5ab3d945ad6f44136e4c55a501fcd683",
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
   "sha256": "07d36f77b8b920d66fa1d946ba1944b914e48f22468a07c62f394d55729c42d1",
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
   "sha256": "accfca861c44b25cea2c101a9164b87eb0b4dbc6c1d7e630c61d74b173326006",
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
   "sha256": "f10ba063ba1c2884dbb67440b04f329cdca4ab571069665b497aab2c893b9ef0",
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
   "sha256": "f772ad796a322589b4ba7cd198cfb60492651dd0dd25088b530a88948025119b",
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
   "sha256": "f9aa72fc1709f4476460382823fc08b7f081a7f23d65ba4b6642bcc8064c07aa",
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
   "sha256": "4d23e90776d8cd489fe869f4da0c597a0108e5142ee2adcd7a65847772b2fe18",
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
   "sha256": "fc26379802845b341b39c2e4ecd640ad1ad494a38ba4225eee2e486da72799bd",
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
   "sha256": "08cc1ad603c6096ab52ddc96da5176420f9d58733a77dd6258a876f48d5ff83e",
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
   "sha256": "6765894942ff75092500ce6c9f52a43f97eaf6fd16913a39b10ee6eb5d26f120",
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
     38.5,
     50.9
    ],
    [
     79.9,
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
   "sha256": "e755be885792ae8f1b2c7d54ad0997058417192cbc944feb16609a3814c54abb",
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
   "sha256": "5c60bd51cb8474de91a6989ed91dd9aa3867b0e0e54ac6eec81541589a6b43f4",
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
   "sha256": "ccf901259593214d51e3ea6182a6a9e372109af641956000536e2796314f5c33",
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
   "sha256": "1c04d1946f45815c26964a97cb5691442e8a77d004c8687b5a522c70a3699b49",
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
   "sha256": "ffd568278b3015d3c98dddc2f1d921de743e4210c4cc2229c2ce022157963d6c",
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
     20.6
    ],
    [
     21.7,
     30.4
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
     40.6
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "b4a339901e50887b4ea7e0b7142ce0b086d84a384aff349fe524f1ac79feea26",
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
   "sha256": "166d182e98151340935667ad841804f77f2f1f99d4d79f70d5a8d8d5c152e412",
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
   "sha256": "fbbb121274b576038c62c63782404671618cdd8c3cb2cde100c3e86883557f34",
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
   "sha256": "cf5f3a7548ad854404426eae79daeba67517524baf670197f0d0970cb391802b",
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
   "sha256": "a2260389a7c1b5052c9670316091fc4b3f547cabd9f7e701550a4dd9c3d6e434",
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
   "sha256": "2b25c308ef24bd40c4756bbf54cb0667e83c76bf9555e5de1d3c38a95723b78d",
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
   "sha256": "a4db62cd4c97ef9cdce9b860f804ead688396d1a555b9debcc176e7f44d584bf",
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
   "sha256": "549aa71df7ccab27d154bcd2009615203e25ae1ef25e48c981a30af492a79dbf",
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
   "sha256": "6a9ac08fc3ed2604a50b998c02a877948f885f0ce44e2c81e1f958af355f98b4",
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
   "sha256": "e3d6a95cd04617850bec54d487142ce2ee5a690f8238ff21013ddab2ca7f8d30",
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
