// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.5",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "4065add3be9f3795e5a22145ff3e694fbde473df22c9075570cdaf3203f67ec8",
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
   "sha256": "75fa8a720e3fbea63b29ea44e3ac3176ab09efc029b33f2c1290293b1f4a43f6",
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
     78.5
    ],
    [
     23.3,
     89.2
    ],
    [
     75.9,
     5.6
    ]
   ]
  },
  "restore-package": {
   "screen": "Migration and replication → Restore & move roles",
   "sha256": "b32e878067dba93aa8407b6ff0cabdfe5aa8f13642c737ca0a038bf8b5010960",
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
   "sha256": "84091067d2b79090a0a8211c21c9d6808ab20436d73ab541b0380687e3343a12",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "16737220a1660233379f54e0dcfafd8cc14510d84840a1811095c9af9f53e8f5",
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
     42,
     7.5
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "e2950bc729e380c46494477ca1dd04d6116db2a3c00f974778b6415fab513ead",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "16ed631b0b32c4df71df641f2b8c3ed9827895d7f593c9c1c312f44284443f7d",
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
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "67b9b4fdb6471b2cb2cd546c0b9d8878870b9051f669502b29467a56546179e1",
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
   "sha256": "c4beb92648d477021fd3a81125d0f90f5e6d26686d55540eb40634f7ba886526",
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
   "sha256": "66d8076b5c6e96b783222ed074133050156562c0fd0da9afa0985f3bf55ee1fb",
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
   "sha256": "dd244503cd17b1bc3edb67508a049b2b00c1d5f1030d8d853bf44c618341526a",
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
   "sha256": "e07d453c5538f3e5b126e72d5cd5ece9515454eac795c28f915b4f5f7822d972",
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
     54.8
    ]
   ]
  },
  "new-migration": {
   "screen": "Migration and replication → + New migration",
   "sha256": "a5982280faa264b21ba5f579855ddc88a46d19f8c905e9ce8989b50e4d15a8c9",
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
   "sha256": "24d48ed0647d872e01ce4124a921b41c551be2c1d79534dd8ed979919ce192cd",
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
     64.7
    ],
    [
     21.2,
     84.4
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → + New migration",
   "sha256": "f464d3885caa54107d941cca3afce5a58b9b6ca181e1de264c3cf01bdfd0cdae",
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
   "sha256": "227036decdd5633520b50e78e758c481ebf5f8f47d8db19e564ee5fec2e3d8d4",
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
     77.3,
     18.8
    ],
    [
     31.3,
     70.4
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Plans",
   "sha256": "1f98d9818dc5ef6c3af79a33cf1387b45846a38992b8c5bf9a615987f4a398b7",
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
     38.1,
     48.9
    ],
    [
     80,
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
   "sha256": "00fde42e6e3401d82b28088960ca6a323a74ea4a8d90c36da9cb40d334b24752",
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
   "sha256": "4b75aa2e0ffda76e02da1cc894f286ebcf09adadf1d8ea7a8e27746890280d08",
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
   "sha256": "f69f5a7a348c174ed1dd6db20295855e233e019e318d7751bf7b78b0978eb4ec",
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
   "sha256": "66589079f573940b7e92b8e95a1d9cf2324592283a8f7a92af7a40fcba99ab03",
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
   "sha256": "cbb6cb29174c1392fe3f29ad51a4f5368b38dc5df8395374ead59f13e8c08a64",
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
     38.6,
     19.4
    ],
    [
     81.2,
     3.4
    ],
    [
     92.1,
     14.4
    ],
    [
     45.8,
     19.4
    ],
    [
     77,
     27.7
    ]
   ]
  },
  "reconnect-windows": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "df7f1a6dc4b3946d047913979b54bd3dd77f75288168cac71e97a8f723ce066d",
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
     34.8,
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
   "sha256": "a7a9a411b4162d37cb4cb967930020b0caed33ee7d7b5607560b7298d67c3110",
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
   "sha256": "274d893b2764d32ca86f8f5eb89f24dd2e77d1a24f4e41ec3eac9f74fec59adb",
   "selectors": [
    "#rpCutLiveText",
    "#rpCutShutdown",
    "#rpCutRehearse"
   ],
   "pins": [
    [
     11.6,
     17.7
    ],
    [
     5.6,
     31
    ],
    [
     5.6,
     66.7
    ]
   ],
   "clip": {
    "x": 451,
    "y": 324,
    "width": 538,
    "height": 189
   }
  },
  "verify-checks": {
   "screen": "Change SQL01 to HV01",
   "sha256": "260efbddb359349a485efc6513ff475d8fccc39cb24bfe11c14901d4676588c1",
   "selectors": [
    "#pfSummary",
    "#pfResults span@@D:",
    "#pfResults summary",
    "#pfRead"
   ],
   "pins": [
    [
     8.5,
     11.3
    ],
    [
     72.5,
     52.7
    ],
    [
     8.5,
     63.3
    ],
    [
     85.5,
     8.7
    ]
   ],
   "clip": {
    "x": 788,
    "y": 279,
    "width": 625,
    "height": 349
   }
  },
  "verify-versions": {
   "screen": "Change SQL01 to HV01",
   "sha256": "9c6c37f761853f5e33a4ae860b48bba21ee299f7d5a7794f8585d21cb0d540e8",
   "selectors": [
    "#mcPeers .mc-peer:last-child",
    "#mcSummary",
    "#mcRefresh"
   ],
   "pins": [
    [
     72.9,
     5.9
    ],
    [
     8.2,
     21.2
    ],
    [
     91.3,
     21.2
    ]
   ],
   "clip": {
    "x": 777,
    "y": 101,
    "width": 647,
    "height": 431
   }
  },
  "verify-tests": {
   "screen": "Verification → Test failover",
   "sha256": "5bda6d2b5577308fb699c7ebbec4887bcd17860a1fb932fb6019e3fa5c0e0cdb",
   "selectors": [
    "#vrBody h3@@SQL01-TEST",
    "#vrBody [aria-label=\"Result\"]",
    "#vrBody button@@Review cleanup"
   ],
   "pins": [
    [
     11.8,
     34.2
    ],
    [
     55.3,
     63.1
    ],
    [
     82,
     52.6
    ]
   ],
   "clip": {
    "x": 298,
    "y": 82,
    "width": 844,
    "height": 736
   }
  },
  "verify-apps": {
   "screen": "Verification → Applications",
   "sha256": "769a640f3686460b29e9f66d0ef32cd92f2c663d1c6745429551ac337bc4dd5e",
   "selectors": [
    "#vrBody [aria-label=\"Checking\"]",
    "#vrBody button@@Run checks",
    "#vrBody button@@Retest"
   ],
   "pins": [
    [
     10,
     28.1
    ],
    [
     40.8,
     26.9
    ],
    [
     89.3,
     64
    ]
   ],
   "clip": {
    "x": 298,
    "y": 0,
    "width": 844,
    "height": 900
   }
  },
  "verify-services": {
   "screen": "Verification → Services",
   "sha256": "ba0c0787ed46451e8e5fbaf1babed21ee2ca624d84328e68c1a61bd53b818cf6",
   "selectors": [
    "#vrBody [aria-label=\"After the move\"]",
    "#vrBody [type=\"number\"]",
    "#vrBody button@@Read dependencies"
   ],
   "pins": [
    [
     11.8,
     60.3
    ],
    [
     55.3,
     60.5
    ],
    [
     73.5,
     76.5
    ]
   ],
   "clip": {
    "x": 298,
    "y": 173,
    "width": 844,
    "height": 554
   }
  },
  "verify-moved": {
   "screen": "Verification → Services",
   "sha256": "755ce686f08e6e0b97c12ad174f17a3dcb06e8f5689b1775fda052c3aa47ce29",
   "selectors": [
    "#vrBody .vr-guide",
    "#vrBody .vr-check",
    "#vrBody button@@Verify services"
   ],
   "pins": [
    [
     11.8,
     47
    ],
    [
     11.8,
     65.4
    ],
    [
     84.2,
     80.7
    ]
   ],
   "clip": {
    "x": 298,
    "y": 113,
    "width": 844,
    "height": 674
   }
  },
  "verify-trends": {
   "screen": "Verification → Trends",
   "sha256": "1f9345d02c26c2241e97bf5ec105c7875134c303b99c7ca03104ada144e4e1cf",
   "selectors": [
    "#vrBody .tr-choice:nth-child(2)",
    "#trSeries button@@1 hour",
    "#trSeries [type=\"range\"]",
    "#trSeries summary"
   ],
   "pins": [
    [
     40.2,
     16.8
    ],
    [
     18.6,
     33.6
    ],
    [
     11.8,
     70.3
    ],
    [
     11.8,
     87.8
    ]
   ],
   "clip": {
    "x": 298,
    "y": 0,
    "width": 844,
    "height": 900
   }
  },
  "verify-recovery": {
   "screen": "Application recovery tests",
   "sha256": "22fe79ea71f0dd2ee0146781ed45f26d2ab970557e967d3406b71341e59b75e4",
   "selectors": [
    "#trial_owner",
    "#trial_reference",
    "#trialNext",
    "#trialEnd"
   ],
   "pins": [
    [
     10.7,
     71.7
    ],
    [
     55.8,
     71.7
    ],
    [
     91.1,
     90.1
    ],
    [
     77.1,
     90.1
    ]
   ],
   "clip": {
    "x": 323,
    "y": 187,
    "width": 794,
    "height": 526
   }
  },
  "native-setup": {
   "screen": "Native replication",
   "sha256": "3b615373d57b9678df2a58a0e11e5a2742ecdc3e353a591e2d494fab22702dec",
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
     87,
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
   "sha256": "7abd0a34336b01e2bd1ba7adaf0c989d66711d63e9390a24993f89d16e246546",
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
     84.3,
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
   "sha256": "0c20b54b6c09672b919252779ac187ba577829389ac4f4dca10eef9c2ca77b9d",
   "selectors": [
    "practice >> [data-action=\"read-original\"]",
    "practice >> [data-action=\"read-copy\"]",
    "practice >> [data-action=\"try-client\"]",
    "practice >> [data-action=\"return\"]"
   ],
   "pins": [
    [
     33.9,
     26.1
    ],
    [
     90.3,
     26.1
    ],
    [
     50,
     24.9
    ],
    [
     80.3,
     43.3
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
   "sha256": "fdadcb83547afe1bcfc926344cab65b4af847ca540ea2886c8e78ccdd4b8932b",
   "selectors": [
    "practice >> #detail .line:first-child b",
    "practice >> #query",
    "practice >> #queryResult strong",
    "practice >> #dismiss"
   ],
   "pins": [
    [
     46,
     48.7
    ],
    [
     71.9,
     61.1
    ],
    [
     30.8,
     66.7
    ],
    [
     70.6,
     35.7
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
   "sha256": "68efd9fc5b6920dea9f38f5e088b34293111bbedcc45be8f984f5c8d16389b28",
   "selectors": [
    "practice >> #detail .line:first-child b",
    "practice >> #queryResult strong",
    "#practiceFind"
   ],
   "pins": [
    [
     46,
     45.8
    ],
    [
     30.8,
     63.7
    ],
    [
     68.7,
     5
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
   "sha256": "0ef256039045789e0f2bb952291c455a93e75cb8eed1dfbb15dd416f3647b123",
   "selectors": [
    "practice >> #desk .note.red",
    "practice >> #replacement",
    "practice >> [data-action=\"recover\"]",
    "practice >> [data-action=\"correct\"]"
   ],
   "pins": [
    [
     35.4,
     48.1
    ],
    [
     66,
     17
    ],
    [
     52.4,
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
   "sha256": "86bf4ac0e42395b9bd767c3db473b0d05f7de738b7409869387c3d7fea9a3662",
   "selectors": [
    "#dsValueUnit",
    "#dsPlatformField",
    "#dsCopy .ui-ico",
    "#dsCompareToggle .ui-ico"
   ],
   "pins": [
    [
     26.4,
     45.8
    ],
    [
     70.3,
     41.3
    ],
    [
     76.7,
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
   "sha256": "f2fcb87122b59e8a157cc0e4375130796e768a3d080872fd7c7a2f523d328026",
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
     26.6,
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
   "sha256": "e3dc800d0cf58b32b9798cd68bf421c32f8fa48b6fe28d7bd819ddaeeffa137a",
   "selectors": [
    "#dsFields [data-ds=\"used\"] + span",
    "#dsFields [data-ds=\"os\"] + span",
    "#dsCopy .ui-ico",
    "#dsDetailsToggle .ui-ico"
   ],
   "pins": [
    [
     23.7,
     32.1
    ],
    [
     43.4,
     32.1
    ],
    [
     76.7,
     48.3
    ],
    [
     76.8,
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
   "sha256": "93dce24372f66924f610b1794a19eebb1ff59b1a4eb59a2b381ebd741d6808f0",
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
     57.3,
     72
    ]
   ]
  },
  "extend-drive-review": {
   "screen": "Review drive extension",
   "sha256": "78fdd9f9ba4565db6c7f077d39dace44e97ed2f8614e5699e02b3bb8ec0f4fd6",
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
   "sha256": "bd7958d2eb3cebbc807aa18a985158831d95138117946563c1da04effebec604",
   "selectors": [
    "#growRead",
    "#growLayout .grow-legend",
    "#growFree",
    "#growScaleNote summary"
   ],
   "pins": [
    [
     72.9,
     20.3
    ],
    [
     27.4,
     39.9
    ],
    [
     68,
     48.3
    ],
    [
     27.2,
     70.3
    ]
   ]
  },
  "extend-drive-aligned": {
   "screen": "Extend Windows drive",
   "sha256": "6e169ecbefc208eff3472254e716cf52a049d9e192acb37bc6d2d07bf41f0778",
   "selectors": [
    "#growLayout .grow-partitions",
    "#growScaleNote summary",
    "#growFree",
    "#growReview"
   ],
   "pins": [
    [
     12.2,
     42.8
    ],
    [
     88.6,
     81.1
    ],
    [
     80.3,
     59.1
    ],
    [
     80.9,
     92.6
    ]
   ],
   "clip": {
    "x": 294,
    "y": 95,
    "width": 852,
    "height": 710
   }
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "33927343555379069212867c7764b20da36fc9b6e2cab521778517a5aeba2c0a",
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
     79.8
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
     97.5
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "7329e73fd08584f799f09c4fc8783b39980c0ab33535552a3632593356f3be11",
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
     30.9,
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
   "sha256": "f657f02294b831b5e2779debc874cd9f6e579fd681b5f3803a96ecb562524acc",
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
   "sha256": "d64f100785b7e8bf7cd3edb53f2a04c3f4bce966563bc5e204fab479af0ac7c7",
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
   "sha256": "e66d1924e044581155774c0c1a8d87e4d56c8bf113ed3b007e428e087e6351dd",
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
     58.8
    ]
   ]
  },
  "alert-sender": {
   "screen": "Add an email sender",
   "sha256": "3e5f18062dae0bef7d17215f52ee5386e774a12ebfa006f71cb0826424202ac1",
   "selectors": [
    "#alMailAddress",
    "#alMailService",
    "#alMailName"
   ],
   "pins": [
    [
     9.4,
     43
    ],
    [
     9.4,
     55.9
    ],
    [
     9.4,
     75.3
    ]
   ],
   "clip": {
    "x": 395,
    "y": 228,
    "width": 650,
    "height": 444
   }
  },
  "alert-delivery": {
   "screen": "Add an email sender",
   "sha256": "82a8fa5fe434412f78ed5c83f9bf2a6934da59cb09cb95de8a86e8e512864e54",
   "selectors": [
    "#alMailTestTo",
    "#alMailFields .vm-check input",
    "#alMailClose",
    "#alMailEnable"
   ],
   "pins": [
    [
     9.4,
     60.6
    ],
    [
     4.4,
     77.7
    ],
    [
     92.7,
     5.9
    ],
    [
     91.8,
     93.7
    ]
   ],
   "clip": {
    "x": 395,
    "y": 211,
    "width": 650,
    "height": 478
   }
  },
  "verify-findings": {
   "screen": "Verification → Findings",
   "sha256": "16e429842d7e0fe31dd5a3808dfd8df78914c97de4347ef29913641160b8f7d9",
   "selectors": [
    "#vrBody .vr-finding h3",
    "#vrBody button@@Next step",
    "#vrBody button@@Write both reports"
   ],
   "pins": [
    [
     11.8,
     47.5
    ],
    [
     86.6,
     67.8
    ],
    [
     81.7,
     77
    ]
   ],
   "clip": {
    "x": 298,
    "y": 49,
    "width": 844,
    "height": 802
   }
  },
  "verify-folders": {
   "screen": "Reports",
   "sha256": "3b131a9f97e7f592f9b19dfd2546471cf5248b591c1d7a13737b8c3e0a666e26",
   "selectors": [
    "#vmCompareFactAttention",
    "#vmCompareAttention li@@Inheritance",
    "#vmCompareBody [data-compare=\"subfolder1\"]"
   ],
   "pins": [
    [
     6.3,
     20.2
    ],
    [
     6.5,
     40.6
    ],
    [
     5.1,
     96.3
    ]
   ],
   "clip": {
    "x": 31,
    "y": 479,
    "width": 808,
    "height": 348
   }
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "f4e9ff45ba297d30981cc59753d49cace219aee6705b7b4a0561894220d7978d",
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
   "sha256": "f9ea9d3aca11bff8cf921b2a59b93d7d561e7bfc69e49225643c0661a02e3c3b",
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
   "sha256": "87b0669c46624ff9362f55b3e210fc3fea6ba97684abf45bf677fc37ae16af70",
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
   "sha256": "205066fba4051e23c9fd8198a392083f6bf47ee7a86fb37c6ceefdc3c41475c6",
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
   "sha256": "ae15e933e58865de0da22bfb40296335e63558a3d47bde997b3147c7b87d2f48",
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
