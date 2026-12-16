// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.2",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "6e3fb97b9bfa2c7a356661260d88f713e7f93fcaf0182b1cbba546c4691e4af5",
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
   "sha256": "30ac884e4b6332807ee880faaa7039fc62cd48671b7cb7a11157cd5e45f70c36",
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
   "sha256": "5b63745da0d0725c1de6ab3fd8a797d587ced45ac76beee6778f9494ae5c05c0",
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
   "sha256": "4acac1dd6e817aef34bd6d0a95b1dce19aa914692eccc6671cbf4c2da8f356ad",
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
   "sha256": "48cfa89b5aaad19bf871fe85c1a39921472610ba868bf7611ef5cb764183bc2d",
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
   "sha256": "889c4b1cc461169c4457c645fb84552cd2dc573bb6aa462762216d8947f1a168",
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
   "sha256": "43b04a8a5326cab72cc19ef895c7ba2ac3287aaeb7f0a901d846c809ece703a7",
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
   "sha256": "be17240e612b93440d38351322ae4d17c03333253d76fb2cf9958ce3af0fece8",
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
   "sha256": "2e99f979340001357783f685c9717893e1896b0ee74eb137c55c04eb4d1c493d",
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
   "sha256": "a6fde71381c6ad9d52c2b737bd75932994ecebca3c48aca6f139a361703f3b63",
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
   "sha256": "8745d74e3a1808706cadd61f07b842373c7d284864a4808d7cb3a890d95b1d95",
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
   "sha256": "5d8cc0966829d4cc9627094deaa2ec75571dd22a71fc4d9b422b5aa4970a3b69",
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
   "sha256": "57217ae6f91e5c4c11223be6a6948a30abea5046067744012963e8908dac42a6",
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
   "sha256": "94d14fce9d4df99e9bc5a4fb9d47f944dd1282c9bc10cdf3e8196fd1ae06d158",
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
   "sha256": "2830b210bc4177e2660c13c119a6fd7f8d1e7986884a39f8ab619311acbe893f",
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
   "sha256": "0077df18d6228ab476f8f2bae503e0ea00f01aefa29c4940a6398a5bc2f6317a",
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
   "sha256": "e49065f6e62a7b32e41ba1c10eae013645376506ff2731a60ff63f0a2e22544f",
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
   "sha256": "9e943110228c4a471e528b5a4532189244d020da56f9315b9988feaceba5a828",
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
   "sha256": "a11a11d8bb2bc61fc707c7602c883355ec1256b7b248cd23462e2ae65494dcf1",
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
   "sha256": "5c406eb174f07ac093d9506d6c680c0b6834d78538412db6777efb889315b809",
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
   "sha256": "5c446f756de7870b91e2020ac6491b9c6e67bb703221bed22f938ad9a369cbf7",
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
   "sha256": "238f90810c37ac7a806f1b67b606c4f550ad5521ac55d8b3e18ecb3ac03d789e",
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
   "sha256": "bc9c65f29dca878c155090017ef38b7d86ad708763d1fc89caba9428042d0519",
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
   "sha256": "7c90f2a7c71177368f4311e96b4af567408ca281a1446ee0b0b53607fb5ec310",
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
   "sha256": "c5bca439f68e77ee87b03d04c1717c97793e087a7a666fb259a500c33b61ad36",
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
   "sha256": "74f5b34ca820803272761b9ed9221365af6346a7bafd90c1c200fdcc910b7f86",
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
   "sha256": "c6456771b2dda6767b5751d8acbe2275d520ed541b9c06045368ca1071d682b6",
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
   "sha256": "2a3da4275c80711c8b2dc545cbd5ce891ccfd346dadb88bad96e2b85d54ec7cc",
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
   "sha256": "d3d797e67c044b546caa0e216d5685be404c5bd025b445e2d5a81a9f9b22e0c0",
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
   "sha256": "b82ec4844498abe23547cd2267eb3ad0375282a1839393cd20bb4df96025c606",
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
   "sha256": "c53fba60bdc5be71033ab0e09f7b8e679357563eeaeba3663156ea57c0d35fa7",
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
   "sha256": "05483f0c3beaaf021c44473658c66e22e66264b94e498904119a66ecb2a735c1",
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
   "sha256": "6d1209d6495e6fe266828d89422b4cbb93ed96daa87c6b66f0a334c87edc5d88",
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
   "sha256": "25cbf35749f42ee6bb000d65db40759e4348a3e2e6cabb0cc52b30b705d60510",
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
   "sha256": "1587266a52168d452e0545174b994d2509e6e99b90de23fbc5fa5c2ddfc0223a",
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
   "sha256": "f381ad3e9f43310aeb01381500e84d948c58325f5e54fcdee6df4fa92916a902",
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
   "sha256": "a07766403a7c72922ddd8443d897dc101eb0175efa1310488fdfe592f4d036f8",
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
   "sha256": "63d85a1b087a77efde3ae38238590e482191b48aab08a042947b96a493e25456",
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
   "sha256": "2d97843d21457b14280aaff6846015d33745e7ccfb7b981b95cfb19910bb9e26",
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
   "sha256": "224aa7d84aea3b663a306569a8c110f501278ae6b7bf08898b3875069aa177f0",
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
   "sha256": "724e4178cfd02a7bc997b230802d7c13fc793837e8eedfa5f9db71375ff10e58",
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
   "sha256": "63bb3d0bdbef75fa89b1b684bec132af1841fbdbd4268b88010d1b9730c46b83",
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
   "sha256": "f95dfd46d8913a9bcd2df1f9970879321ed27008734207a7357411f020c5321e",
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
   "sha256": "938fd3e62892a36c9d163469dfab5f55b6fa7bd59e4628e0b612f5a60498cf12",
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
   "sha256": "af8b500a6006f81d9f7a6a16aa1db88ee4213619c7d51b2629599902efa669ba",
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
   "sha256": "024e8e74f43506f86488c90034fa5fd2716cc0fa465ef39495ef696055b4f7b9",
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
   "sha256": "9b6b8cc556e126c8bcd269672f138daf11c4e926d2a86bbbc6b22aaf410465d8",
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
   "sha256": "f7c0723e44d1651f83519a94df469bc22d9e36f310f77462b911877daa358ea9",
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
   "sha256": "75b95c99ef0ec924bdbb3419b786d3e1d141c38dba2ca500c427886f20e56254",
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
   "sha256": "a1438f8e621af20e32d411774324a49b5b1e743db8f7f234c7a6ee9fbcfc28d3",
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
