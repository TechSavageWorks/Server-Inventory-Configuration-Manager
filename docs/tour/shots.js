// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.97",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "09e9260195e03374f583f33eafbf9a7a5caff4c771a2ee076dc866989fe0309b",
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
   "sha256": "7454ac520b67341377202a86cd0d2106463bbf8acc3967adbad73400ba3ff16d",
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
   "sha256": "42066ddca5e418172971f24f9dd2fbdc72d7e2a365569f452e5a401d4b70b335",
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
   "sha256": "db5561e1f6d06dc3e5e3da375330e9056cdd0f8dc97052f965d25dc95c426035",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "ed3688cbe53a5a566787428a514c134e81a5674038e058e57dc9068e849a5266",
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
     42.2,
     7.6
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "fc34ee914227893d07c08c5c6acf79409bd78c826e9b9bbd5de18deb28103d3b",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "b257dad1c0ca347337fdcefba69e21bb8da53f0f7ead7be6fa61719aa91c6222",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "b0a5d4c94f1d2546a57571669356d7840e426cc96b78d2dedd722d85b77208f7",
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
   "sha256": "7d8216d686a7bd7efba0bbfc0c7a9cc03136c75a2c6d7ffa1855a513be907dd7",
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
   "sha256": "dcd446f253c6900a621763875ec7658cd3118260a76ea026089810b00f91287d",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "6b4da00204c8125b1c6bb125924a62cf6a3ba4f552a895c92cc864cf88312b0c",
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
     70.4,
     65.2
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "9ae3c57d2ffb506703741ef07fbeed40f8b42daa08f6aa744ae20a3a9e45fa27",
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
   "sha256": "7133f43277ed14265c7e64bdfae94872dd89ca02b8b3aae32a6e3d96b7c34ee8",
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
   "sha256": "1314230e5545c03c2a9a9a643ca0003b992463a82ccc0f45c7172ab8b0c8fffe",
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
   "sha256": "6ebd37dc85a99b10a9c8ffe03120b31881ba7ae0e23302ad8cf92ec37a2219bd",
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
   "sha256": "90ff66d982cf2e4673a7a69ad8d1435f6a7d5cfc4d2b035a4713a25fa9c28d53",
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
   "sha256": "87089c5710461cac65eeae729c71975d12ffb0d72b805dec9ef46cd0be42809a",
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
     79.6,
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
   "sha256": "7d5ebb721fd3788dd81760d6692b60a1de3d9dbd3f07befbdf76716518a57d14",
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
   "sha256": "879b84a9d486ddca4aec6334370104e792caef0a0c0e2a5b1060a51044fac0d2",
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
   "sha256": "528a77c463fa6325ba8b4954d6a7a4ed862fc577ac3cefe12bdc8b7a6327766f",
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
   "sha256": "603244e96138ddd3c951f72c54508dc0ab1a106f350ceef0b6235a1a02ebf0d0",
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
   "sha256": "306f9151532fa90ec769ca47dc1392344f1b3d33fa54f111831a450bd4cd689a",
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
  "reconnect-windows": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "ab4df2c1680a35d2e009e4f08c23422db066ca9b6ae89d35613a16b2a32ac80a",
   "selectors": [
    "#rpAgents tr[data-rp-row=\"ag4|j-filesrv02\"] td:first-child",
    "#rpLiveDrives [data-drive-key=\"file:C\"] .rp-card-badge@@Pick destination",
    "#rpReconnect"
   ],
   "pins": [
    [
     21.2,
     33.9
    ],
    [
     35.1,
     65.4
    ],
    [
     21.9,
     83.9
    ]
   ]
  },
  "simulator": {
   "screen": "Cutover & failover simulator",
   "sha256": "962ed0c99c68e8a7b9b6dcdff0dd86d6be2ee9703609c0e40a9f14988ebfad22",
   "selectors": [
    "#ps-search",
    "#ps-scenario",
    "#ps-step",
    "#ps-run"
   ],
   "pins": [
    [
     6.3,
     15.5
    ],
    [
     72.2,
     18.3
    ],
    [
     77.6,
     93.2
    ],
    [
     87.3,
     93.2
    ]
   ],
   "clip": {
    "x": 118,
    "y": 36,
    "width": 1204,
    "height": 828
   }
  },
  "simulator-recovery": {
   "screen": "Cutover & failover simulator",
   "sha256": "488586fbce4e90863658e41bfc29ea188d2394a33b993465d3b4798ed585a822",
   "selectors": [
    "#ps-notes .ps-error",
    "#ps-return",
    "#ps-run",
    "#ps-log"
   ],
   "pins": [
    [
     67.3,
     50.4
    ],
    [
     14.6,
     93.2
    ],
    [
     88.5,
     93.2
    ],
    [
     74.1,
     43.1
    ]
   ],
   "clip": {
    "x": 118,
    "y": 36,
    "width": 1204,
    "height": 828
   }
  },
  "disk-calculator": {
   "screen": "Disk size calculator",
   "sha256": "29a52a09e6b0cb89cbf4a2d5a0099217d088effc5d64ca3eca333dd3529d50a1",
   "selectors": [
    "#dsValueUnit",
    "#dsPlatformField",
    "#dsCopy .ui-ico",
    "#dsCompareToggle .ui-ico"
   ],
   "pins": [
    [
     26.5,
     45.8
    ],
    [
     70.3,
     41.3
    ],
    [
     77.1,
     68.8
    ],
    [
     7.8,
     88.9
    ]
   ],
   "clip": {
    "x": 368,
    "y": 217,
    "width": 704,
    "height": 466
   }
  },
  "disk-calculator-reverse": {
   "screen": "Disk size calculator",
   "sha256": "df9018d22a46f30d749beab741914923fab7a45bbff1a6adc50ab564c6a7f99f",
   "selectors": [
    "#dsModes [data-ds-mode=\"plat\"]",
    "#dsValueUnit",
    "#dsRows .ds-pick td:first-child",
    "#dsRows tr:nth-child(2) .ui-ico"
   ],
   "pins": [
    [
     41.5,
     17.1
    ],
    [
     26.7,
     28.6
    ],
    [
     12.2,
     67.5
    ],
    [
     62.7,
     73.7
    ]
   ],
   "clip": {
    "x": 368,
    "y": 78,
    "width": 704,
    "height": 744
   }
  },
  "disk-calculator-live": {
   "screen": "Disk size calculator",
   "sha256": "ea5b9410a8b2b46c2526bd245201638954cae7b481c237c580aed18b0c2d5fd6",
   "selectors": [
    "#dsFields [data-ds=\"used\"] + span",
    "#dsFields [data-ds=\"os\"] + span",
    "#dsCopy .ui-ico",
    "#dsDetailsToggle .ui-ico"
   ],
   "pins": [
    [
     23.8,
     32.1
    ],
    [
     43.5,
     32.1
    ],
    [
     77.1,
     48.3
    ],
    [
     77.2,
     62.4
    ]
   ],
   "clip": {
    "x": 368,
    "y": 118,
    "width": 704,
    "height": 664
   }
  },
  "extend-drive": {
   "screen": "Extend Windows drive",
   "sha256": "687f16e2450a8660a3034f9f1bbe9d0f12b0ebc14b0bbf6ab35667df59b8f6e5",
   "selectors": [
    "#growTarget",
    "#growLayout .grow-partitions",
    "#growSize",
    "#growMatch"
   ],
   "pins": [
    [
     26.3,
     26.6
    ],
    [
     27.6,
     41.8
    ],
    [
     26.3,
     57.8
    ],
    [
     58.7,
     72
    ]
   ]
  },
  "extend-drive-review": {
   "screen": "Review drive extension",
   "sha256": "bba780ae1c264342d6372f18f893b740da733366cb93b9645798b0b113e0ee46",
   "selectors": [
    "#growChange",
    "#growSteps",
    "#growBackup"
   ],
   "pins": [
    [
     26.3,
     28
    ],
    [
     26.3,
     55.4
    ],
    [
     24.9,
     76.2
    ]
   ]
  },
  "extend-drive-existing": {
   "screen": "Extend Windows drive",
   "sha256": "ecafd55a6fe1d7f0ba900f701d53f4049c37e7d96647e46fdc6634b2f5b094e0",
   "selectors": [
    "#growRead",
    "#growLayout .grow-legend",
    "#growFree",
    "#growScaleNote summary"
   ],
   "pins": [
    [
     73.3,
     20.3
    ],
    [
     27.4,
     39.9
    ],
    [
     68.3,
     48.3
    ],
    [
     27.2,
     70.3
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "155099c0bb5f5e85b1f2cd024619f79bb2962cb7578219ccf4126320c31e9644",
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
   "sha256": "9bcaccab440366a1151e68efe292cd36f4ed7a2a744d8a453d972ec404fd5bad",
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
   "sha256": "8e26c256929aaa15ea8fd9cecd09daea4f27d338845b817c237ab80b63729b90",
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
   "sha256": "d8030911780753fa6a6549eef3d2f4bafc2b736344271b87fce19b38c21101aa",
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
   "sha256": "6747ddb7d0fd9b6a3c1d7f80bfbb2339e101c2b6a5f829603a61532008891206",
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
   "sha256": "08159fafec2540a032a1986a7f22620f38cf9e4a350b77841c77042a5c9fbd3b",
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
   "sha256": "d4b370cd93db8a8d3c2e979e4e6e7cae4fd866fa5011461e264377762991db06",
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
   "sha256": "cca36894536cb06a337dcde5c4bae1de6c3e823a17d8895242a34faa36cddfa0",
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
   "sha256": "e276760f0f6a6d1e13f5f97233db0d0651a82fec0e835da17963f7582ff536a9",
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
   "sha256": "79fc2834f88df5e9d8dccd2f2105c39604f1a7b8d84bd1763382242a70e1d5dd",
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
