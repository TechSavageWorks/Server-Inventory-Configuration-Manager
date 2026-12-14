// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.100",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "e8ceac92fa7b13b1564176a1b4d7a477c7577c9cf2de966e7128a0010d19c988",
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
   "sha256": "bb719c845019f87ccd2b8942df7d54ebeb46bc3d626c3b8b96dd5bafeee78f73",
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
   "sha256": "f4549a9e52fa72960d9dd9246716b96f165e89214c78390146b460d81736e51e",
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
   "sha256": "5003670b56ae4827b051f2a17998e6cd4209b195c214ca0e0fcccc311af22569",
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
   "sha256": "642a7d61553807115fa9b825f416fd3b89606f4b69d65e4ea414bb4d762508d4",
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
   "sha256": "f5f144f96c1a2991b0198281ac3d6ca3c054a7e9e0a7e2a01546b65b9514a045",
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
   "sha256": "772db167a6ed33b5fa99024b0f271639855ffde8232e12f2311f5fbd1a4ebc71",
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
   "sha256": "6cab2d81361c220755ad6155abf9b680336ab1d713dceee84334f9e52526683d",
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
   "sha256": "0cb0c68fabc803317984a9aba714062568000140652f1f3681836d0c0fe9dfe0",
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
   "sha256": "8b6e23948f84babb3a1adb1df4be7bfc0bedd6726df8bcfcc7a740f6f3d211d4",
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
   "sha256": "0fe624b9bdbf81739fa3acf05714cc6daea75ad6f1c53568ddc20e0613b915e6",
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
     14.2
    ],
    [
     21.2,
     24.7
    ],
    [
     21.2,
     42.8
    ],
    [
     21.2,
     76.9
    ],
    [
     21.2,
     95.8
    ],
    [
     96.2,
     93.3
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → + New migration",
   "sha256": "1b386ee5da3c93b56ad62809ab3f536aaf60c8ea944a6c6ffb08d698a95fd127",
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
     14.2
    ],
    [
     21.2,
     7.8
    ],
    [
     18.9,
     53.3
    ],
    [
     18.9,
     65
    ],
    [
     21.2,
     84.7
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → + New migration",
   "sha256": "9f60d8065cdf72ac688145fda0c71b9164dbc13a696358fa2460dc2d8aefcac1",
   "selectors": [
    "#nwStep h3, #nwStep h2",
    "#nwStep *@@Checks",
    "#pfNwPanel",
    "#nwConfirmTick"
   ],
   "pins": [
    [
     21.2,
     18.2
    ],
    [
     21.2,
     38.8
    ],
    [
     21.2,
     76.9
    ],
    [
     18.9,
     84.7
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migration and replication → + New migration",
   "sha256": "5f64f74db4fe0665dfb330ea464a679bcc7cb5439df528b2ba843fdf18db612c",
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
     14.2
    ],
    [
     21.2,
     23.8
    ],
    [
     29.7,
     30.9
    ],
    [
     21.2,
     35.4
    ],
    [
     78.4,
     18.8
    ],
    [
     30.9,
     70.4
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Plans",
   "sha256": "847035f44f6f81f5360c9f11711c51f5ce02fe61516be0dac6a5d5dc948c17d9",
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
     37.8,
     48.9
    ],
    [
     79.1,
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
   "sha256": "97cc3b4b031c504b5d83be99a8346f78f41e3084966c8f0f6afa13a6546d3243",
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
   "sha256": "1e97f079405177e4f3bc7c69cabe4028e70bd9c49ba24f1ad129eec4602ade4e",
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
   "sha256": "d0edeb85aff0f41fc5982e85d2f2d0fc1e314567c288c7a38eeb0ce6cc50c7c1",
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
   "sha256": "b61f558421bc2874e4764a013274094787f2e34389ebd9bb04d22df7db245e4d",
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
   "sha256": "32c6cc41e1f2180810352ddd67246fcbaf84a57465c675b21e3590b275da4d23",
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
   "sha256": "b7ffbde42335d4dfb9fa037fba3ea3ac2d0687653d368686dc35c21f96532ca1",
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
  "transfer-resume": {
   "screen": "SQL01 to HV01 details",
   "sha256": "9f5d748e0d4949d7e3f366a53782aa854d20fec714329bea75b717af8aa33ca7",
   "selectors": [
    "#rpTransferMeters progress",
    "#rpTransferMeters .rp-meter-grid span@@Network",
    "#rpTransferMeters dt@@Saved by receiver",
    "#rpTransferMeters summary"
   ],
   "pins": [
    [
     12.3,
     20.1
    ],
    [
     57,
     26.6
    ],
    [
     12.3,
     56
    ],
    [
     12.3,
     43.5
    ]
   ],
   "clip": {
    "x": 808,
    "y": 279,
    "width": 625,
    "height": 346
   }
  },
  "service-rehearsal": {
   "screen": "Cut over APP03 to APP03-NEW",
   "sha256": "323739b40d47b55e7064fe12f8ab7bbcaa9b78ff11a7fc89ec269a3bfbfe18ff",
   "selectors": [
    "#rpCutLiveText",
    "#rpCutShutdown",
    "#rpCutRehearse"
   ],
   "pins": [
    [
     11.6,
     17.8
    ],
    [
     5.6,
     31.1
    ],
    [
     5.6,
     66.6
    ]
   ],
   "clip": {
    "x": 451,
    "y": 325,
    "width": 538,
    "height": 188
   }
  },
  "native-setup": {
   "screen": "Native replication",
   "sha256": "7faef091d7700a0d24d7268a5891480d0b0e688e290ae3c04bc1c020fe1f5bf5",
   "selectors": [
    "#nrpDrive",
    "#nrpSourceLog",
    "#nrpTargetLog",
    "#nrpNext"
   ],
   "pins": [
    [
     10.6,
     54.6
    ],
    [
     10.6,
     66
    ],
    [
     55.7,
     66
    ],
    [
     87.7,
     91.8
    ]
   ],
   "clip": {
    "x": 318,
    "y": 135,
    "width": 804,
    "height": 630
   }
  },
  "native-review": {
   "screen": "Native replication",
   "sha256": "6edadee4e9a063639d70d333bdce2e39728826fa3634287f9344b8a3a613ba30",
   "selectors": [
    "#nrpContent summary",
    "#nrpConfirm",
    "#nrpAccept",
    "#nrpNext"
   ],
   "pins": [
    [
     10.6,
     61.6
    ],
    [
     10.6,
     72.1
    ],
    [
     6.6,
     79
    ],
    [
     84.9,
     91.5
    ]
   ],
   "clip": {
    "x": 318,
    "y": 147,
    "width": 804,
    "height": 606
   }
  },
  "simulator": {
   "screen": "Practice migration → A customer just placed order #102",
   "sha256": "f62e236a06b64681ec07e3dd052d44acf6d7a7b2e6db9f38892f7acc5ab4c14b",
   "selectors": [
    "practice >> [data-action=\"read-original\"]",
    "practice >> [data-action=\"read-copy\"]",
    "practice >> [data-action=\"try-client\"]",
    "practice >> [data-action=\"return\"]"
   ],
   "pins": [
    [
     34.4,
     26.1
    ],
    [
     92,
     26.1
    ],
    [
     50,
     25
    ],
    [
     80.3,
     43.4
    ]
   ],
   "clip": {
    "x": 73,
    "y": 0,
    "width": 1294,
    "height": 900
   }
  },
  "simulator-missing": {
   "screen": "Practice migration → Client preview · Early rollback",
   "sha256": "c34c06cbe836b7a406ecb4e68232a0b26bd987be760d75e2892ef79962bfd08d",
   "selectors": [
    "practice >> #detail .line:first-child b",
    "practice >> #query",
    "practice >> #queryResult strong",
    "practice >> #dismiss"
   ],
   "pins": [
    [
     46,
     48.6
    ],
    [
     71.9,
     61.1
    ],
    [
     30.8,
     66.9
    ],
    [
     70.9,
     35.6
    ]
   ],
   "clip": {
    "x": 73,
    "y": 0,
    "width": 1294,
    "height": 900
   }
  },
  "simulator-restored": {
   "screen": "Practice migration → Order desk · Client request",
   "sha256": "8c3efe15e921ba9633dfc2f8d9d71f07c1fef3423f303e597f35ae193e222668",
   "selectors": [
    "practice >> #detail .line:first-child b",
    "practice >> #queryResult strong",
    "#practiceFind"
   ],
   "pins": [
    [
     46,
     45.7
    ],
    [
     30.8,
     63.9
    ],
    [
     69.6,
     5.1
    ]
   ],
   "clip": {
    "x": 73,
    "y": 0,
    "width": 1294,
    "height": 900
   }
  },
  "simulator-recovery": {
   "screen": "Practice migration → Final copy fails",
   "sha256": "14145bf997be4563514dfa88ab464d347b20809ddc8b8b51a1313d2af97fb99f",
   "selectors": [
    "practice >> #desk .note.red",
    "practice >> #replacement",
    "practice >> [data-action=\"recover\"]",
    "practice >> [data-action=\"correct\"]"
   ],
   "pins": [
    [
     35.4,
     48.2
    ],
    [
     66,
     17.1
    ],
    [
     49.5,
     69.1
    ],
    [
     35.7,
     69.1
    ]
   ],
   "clip": {
    "x": 73,
    "y": 0,
    "width": 1294,
    "height": 900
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
   "sha256": "2d8e7a206eb9d01bf3af644958f688f42bbb91cc8b434d2e0143305dc17da3c9",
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
   "sha256": "709c88e211ee37b7f3d3deda5e8ad50eef2ca2805329bae386f37b72be6fa770",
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
   "sha256": "667f6ba776b6ab27d885d722d65ec623b0486223af7ed7f70f28ede9320ad0f6",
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
   "sha256": "27d9eecdee69c630ff058c0990913581d4796f6be63a887d45b62a6c8bebd467",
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
     29.6,
     25.9
    ],
    [
     86.3,
     79.8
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
     97.5
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "9294daf54b66747d2666587969ce4bb97b13b85f0b6a7d9510205d31e7188a00",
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
     30.4,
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
   "sha256": "5bf35aaf65540a56b94ed3d8ed75303a98ae1c0656a3262ceee6c3136e817489",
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
   "sha256": "5699df9bc4a7a2fdadb0b60a754776724c6bf28a606a48be0b47b9cf0c903698",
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
   "sha256": "e9c464a9eae09f9a97d1ea7e2809241ca1b772b945ae01f4b552681079d8ec45",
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
   "sha256": "c07924200b10bb4c251960bcbc487590e9f327a9aae2c412d16f6e74c0df3914",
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
     36.7,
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
   "sha256": "6c17e3da6fed25106078f756006119d04d57fc467a69a453c0580167ddeee23a",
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
   "sha256": "d2c7904c380d76529a3dabf79706680a442cff50b744696e089c76ee43b107bd",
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
   "sha256": "8f39c78bb64a4a7b8ba359feb84b67b64baab762ecc1df09160cf4eebc0014f2",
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
   "sha256": "7666288981384d426fbd9ee2d995921bbdc10db93cc032a046ae0e08e866c437",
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
