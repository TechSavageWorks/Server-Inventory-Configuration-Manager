// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.57",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "ae25d5c82ca8d5d0cb4196f86e3d32599b492d6c9c27dbd6a684c70ac06c00d5",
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
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "4059c1bbd393615159f255cfeeaa937decedf2ad118bf7254e5c70539eb569e1",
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
   "sha256": "c4f29274106d6c695c50be284bc311719669640ecf5c2316637938f2476e1454",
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
   "sha256": "0a28b8b399cee024a60ec8bdd5367d37669597b104920c7f030bd80fb1b6ae1d",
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
   "sha256": "6cc6aac9b17d3e6d91edd16c7189fae7c5706a8d94a8ed3991b18374c456d00a",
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
   "sha256": "2208e7e51c456234e6bcfaff299e2581785ba6d46f3cc75b03a486433db14700",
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
   "sha256": "0fc41059ca2b1e2eb1c03e8cfd8bb93f493d212942f0f12471ff72dd85f73a60",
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
   "sha256": "2eec25ffff0778d88e0e95a4e432e8554cb1182226b148ab79102e3e4be42f09",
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
   "sha256": "5e4500505488cfc6b9e75f0f246254806ffa21d7d9099ce367e942b3d21390b2",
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
   "sha256": "b82bd3e557e94f8ed43be336778a9fb53798c6994d488b5c9af32722c3f3fcbe",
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
     76.1,
     56.2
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
   "screen": "Migration and replication → + New migration",
   "sha256": "1e7a7f0a0d02064bd156dfa6485aa2b01f083c2c846c49f505cb709faa4f3a5b",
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
   "sha256": "12649af13bcd831c79b19f079a57cdf36f6651d2195ae4150b8a34ad77fb15ae",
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
   "sha256": "a3a1bef80666d4cca7661a5d6aa5451e53c97ef7c68d08d6743f25bab5e2eee6",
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
   "sha256": "cb6cad1857719117c54548422d6e48f8ffea5de5da3e90ae6bcb383d8a2ef90d",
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
   "sha256": "10f3b9e6c10a1598b361596233319ea9a0ff5b3e8247daba5a61aa864a8f13e2",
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
     38,
     49.9
    ],
    [
     79.6,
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
   "sha256": "2ab4636008af62773308d850339fba73f1037768bf30567e75d61c97a779986b",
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
   "sha256": "b6ff48d95ba48bd2ea306242112653d83ddefa3d8e8576eb36d229fa81f0a372",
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
   "sha256": "9aef2fcdc7713bb3e1274cc63c39bf9616c7ab9ab00c7027f3ebff82110f0ed7",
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
   "sha256": "c597b066c5b7bf48c6ba9e34468e957a67a85cbb94527e7ac6ca1dbed99c5227",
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
   "sha256": "218375bd7997cb3342c7da829e407888596f248d72957a4f847ddba0fefd131b",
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
   "sha256": "3de809490fb1e2dfc6d108ac787510b20950e5e9a257f2f967843e55a2985154",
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
   "sha256": "2783127c7f6251b8c04b18b8e8f5bef6d466202f00c8e77deeb43fb07360fc66",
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
   "sha256": "1921e259414bea768efef9cdf962d2659d14aa03a1ebe40529e3ca4149e87b68",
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
   "sha256": "8c0097c23a5383368c208182048cbda825c0dd331e43bad06e2dbbcfa4074782",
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
   "sha256": "ff8d62b0fd722d55086cc4164b7410fc25c71330f8b71ad2f4d20fe9bf0e4633",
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
   "sha256": "4f6b7ecf4db3bdd39d03a60a85dd339f5a83f41d08f6d282b20be69d62c94c9a",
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
   "sha256": "d283a5486d9aac742bbe18961a8caaf4461c041bb408e44d5c95de5904d3dcee",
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
   "sha256": "cc83188de8680c820911a7d70a22087b3af85f9e64a08c56db9f4665e386f440",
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
   "sha256": "5ea4488a49dbce99ec0baab03a3bcd69f5b3590fc92698f248d878d5637350e9",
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
   "sha256": "0550b9035b32e8bbed159b2ec41615d3c53a55478a27e8f330373a8104ff1f39",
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
