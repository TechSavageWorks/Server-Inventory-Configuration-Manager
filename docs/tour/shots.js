// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.115",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "6f1fbd9a2c40ff777b0a37d6f4a35c85964038ac472924beffa3f2ca48b18c6a",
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
     1.5,
     10.3
    ],
    [
     7,
     18.8
    ],
    [
     42.9,
     26.1
    ],
    [
     12.7,
     34.5
    ],
    [
     7.8,
     45.4
    ],
    [
     93.5,
     93.6
    ]
   ]
  },
  "server-report": {
   "screen": "Server report (HTML, also Word and text)",
   "sha256": "06ffa8178c6bf6006b52bee54011ea149fd8d518f6580ec88f87d241c83d68ed",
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
     80.7
    ],
    [
     23.3,
     91.4
    ],
    [
     75.9,
     5.6
    ]
   ]
  },
  "restore-package": {
   "screen": "Build & Move → Restore & move roles",
   "sha256": "a90b70612de45e52e09d579dba7cd464be8817e79a04a9cf7399a5b343bd02ed",
   "selectors": [
    "#restoreWhat",
    "#restoreMismatch",
    "#restoreIntegrityNotice",
    "#restoreChanges",
    "#restoreReviewButton"
   ],
   "pins": [
    [
     7,
     25.3
    ],
    [
     7,
     49.1
    ],
    [
     7,
     53.5
    ],
    [
     7.6,
     68.3
    ],
    [
     93.6,
     93.6
    ]
   ]
  },
  "restore-live": {
   "screen": "Build & Move → Restore & move roles",
   "sha256": "8eb01fc54d64344efba48df91c725d29a5013875f28c6d6f4ed141a92ae77288",
   "selectors": [
    "#rlOld",
    "#rlLook",
    "#restoreCats .restore-cat-name@@IIS sites",
    "#rlRead"
   ],
   "pins": [
    [
     7.6,
     19.5
    ],
    [
     7,
     27.5
    ],
    [
     32.5,
     36.4
    ],
    [
     7,
     60.4
    ]
   ]
  },
  "vmware-host": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "77c43b21237abdc84803fac70cca232c886d264347e4fa4e03f556bca88d2758",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     7,
     61.2
    ],
    [
     26.2,
     57
    ],
    [
     25.4,
     61.3
    ],
    [
     28.4,
     7.5
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "29268de28bad09f98330ef31ae9f6da60fc180a508496dca5d07117bf3e55487",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmObjTasks .dp-task[data-label=\"Move this VM\"]"
   ],
   "pins": [
    [
     26.9,
     50.7
    ],
    [
     26.2,
     57
    ],
    [
     85.3,
     63.8
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "8ab23facba8c28b4c70a35312d46f15e779f45e9d728d40d3c847d69232a9cff",
   "selectors": [
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts",
    "#hvuStatus"
   ],
   "pins": [
    [
     26.2,
     28
    ],
    [
     26.2,
     52.1
    ],
    [
     26.2,
     23.9
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "44d322f892c982b8ad95ba4100c5c065e2896f836df65932d301061e6443679e",
   "selectors": [
    "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts"
   ],
   "pins": [
    [
     12.2,
     12
    ],
    [
     26.2,
     63.3
    ],
    [
     26.2,
     87.5
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "90c5d85a6b5da3e16cb7cd6ce3c0b81bf003134173b9f533a6b855aa280a7050",
   "selectors": [
    "#haTiles [data-ha-filter=\"removed\"]",
    "#haSearch",
    "#haDetail"
   ],
   "pins": [
    [
     61.2,
     13.2
    ],
    [
     7.3,
     21.4
    ],
    [
     6.3,
     60.7
    ]
   ]
  },
  "directory": {
   "screen": "Discovery → Directory and Exchange",
   "sha256": "dba22a9c96b1dcf027f825b55e4a088380d2415e5619ace3a189197d7579162e",
   "selectors": [
    "#dxAddAD",
    "#dxTiles",
    "#dxTable"
   ],
   "pins": [
    [
     7.3,
     19.1
    ],
    [
     7.3,
     14.1
    ],
    [
     7.4,
     26
    ]
   ]
  },
  "vmware-readiness": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "4a94eb716f868b840d05f5aadae3545d17d58718317c8fb2662d72b8e278b430",
   "selectors": [
    "#vmCountBlocked",
    "#vmObjTasks .dp-task[data-label^=\"Migrate \"]",
    "#vmObjTasks .dp-task[data-label=\"Report in Word\"]",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     24,
     14.4
    ],
    [
     85.3,
     39.2
    ],
    [
     85.3,
     88.7
    ],
    [
     26.2,
     38.5
    ],
    [
     61.6,
     46.6
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "9abde44bf5c6fceb3edde24802654aec66d1493558d621fa706f9cc8bc8f81f8",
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
   "screen": "Build & Move → + New migration",
   "sha256": "62890de3d4686ca31c3b88d73557777433234a80bb4e521db0e762c1b1666ee4",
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
     7,
     11.7
    ],
    [
     7,
     17.7
    ],
    [
     7,
     35.8
    ],
    [
     7,
     70.4
    ],
    [
     7,
     89.3
    ],
    [
     97,
     94
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Build & Move → + New migration",
   "sha256": "be6f80cc7cac18aba65be5608b27725e3696aeb35ff38f9c15e1bce267781ec3",
   "selectors": [
    "#nwStepper",
    "[data-nw-method]",
    "#nwNext"
   ],
   "pins": [
    [
     7,
     11.7
    ],
    [
     7,
     20
    ],
    [
     97,
     94
    ]
   ]
  },
  "new-migration-options": {
   "screen": "Build & Move → + New migration",
   "sha256": "3e3e1d6016de6c99ce121a5c70e92cf3c17a131b4032f0979ca052b9d1a44848",
   "selectors": [
    "#nwMarkSource",
    "#nwFixUp",
    "#nwGaUser"
   ],
   "pins": [
    [
     4.7,
     52.3
    ],
    [
     4.7,
     65
    ],
    [
     7,
     81.4
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Build & Move → + New migration",
   "sha256": "e32094a07bfa0d9ea1c9385e30ea5ffaa3328c4f33ba12b3f63868fc150e56d5",
   "selectors": [
    "#nwStep h3, #nwStep h2",
    "#nwStep *@@Checks",
    "#nwStep summary@@Optional: check domain controllers",
    "#nwConfirmTick"
   ],
   "pins": [
    [
     7,
     15.7
    ],
    [
     7,
     36.3
    ],
    [
     7,
     68.7
    ],
    [
     4.7,
     81.7
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Build & Move → + New migration",
   "sha256": "37f8e667752e0c851ede51c5fb17c7d34b0d5133b5cced0b9747c137a1ab8190",
   "selectors": [
    "#nwStepper",
    "#nwStep .vm-tile, #nwStep [data-nw-filter]",
    "#nwStep [data-nw-wave], #nwStep [data-nw-pickwave]",
    "#nwStep table, #nwStep .mp-rows",
    "#nwStep button@@Open in Jobs",
    "#nwCutOpen"
   ],
   "pins": [
    [
     7,
     11.7
    ],
    [
     7,
     20.8
    ],
    [
     15.9,
     27.9
    ],
    [
     7,
     32.4
    ],
    [
     78.4,
     16
    ],
    [
     17.3,
     69.4
    ]
   ]
  },
  "migration-plans": {
   "screen": "Build & Move → Jobs",
   "sha256": "57f61a15b08ba81e33c3c0d8d65bcd19289e53f720c6fccb5ff0a68224af859c",
   "selectors": [
    "#mpPlanPick",
    "#mpProgress",
    "#mpSetCards",
    "#mpSummary"
   ],
   "pins": [
    [
     52.3,
     19.6
    ],
    [
     50.2,
     33.9
    ],
    [
     50.2,
     60.4
    ],
    [
     50.2,
     45
    ]
   ]
  },
  "migration-plans-actions": {
   "screen": "Build & Move → Jobs",
   "sha256": "b74060bc5a4ce66aee012f1e8ed7fd62b662382edde5c28696f9d3c7b71e93dc",
   "selectors": [
    "#mpRunGroup",
    "#mpGoBar",
    "#mpCutoverButton",
    "#mpPlanGroup"
   ],
   "pins": [
    [
     50.2,
     67.4
    ],
    [
     68.3,
     87.5
    ],
    [
     68.3,
     74.5
    ],
    [
     84.6,
     67.4
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Build & Move → Runbook and network map",
   "sha256": "bd80d2596070899b5e6dad68174942d8b6526c796d54904c26c906912593ba4f",
   "selectors": [
    "#vmCapAuto",
    "#vmSuggestStages",
    "#vmStages select",
    "#vmStages *@@VMware hosts left once",
    "#vmStages *@@Hyper-V nodes after the wave"
   ],
   "pins": [
    [
     5.5,
     21.1
    ],
    [
     7.7,
     41
    ],
    [
     22.4,
     47.1
    ],
    [
     8.7,
     52.3
    ],
    [
     54.9,
     52.3
    ]
   ]
  },
  "hvbuild": {
   "screen": "Build & Move → Build Hyper-V hosts",
   "sha256": "69442f29c1eff5ae87b2a25492105b70d2dcd61a98776646bbabdd443f21c5e5",
   "selectors": [
    "#hbModeNew",
    "#hbModeCluster",
    "#hbUseVmware",
    "#hbBlank"
   ],
   "pins": [
    [
     7,
     23
    ],
    [
     30.7,
     23
    ],
    [
     4.7,
     29
    ],
    [
     94,
     94
    ]
   ]
  },
  "move-vms": {
   "screen": "Build & Move → Move VMs",
   "sha256": "2d78a9e56c38ee739c4319f8a239aaa1c1dbbead178ec58227f13e207b673398",
   "selectors": [
    "#vmObjTasks .dp-task[data-label=\"Prepare VM…\"]",
    "#vmMove button@@This computer is the Hyper-V host",
    "#vmMovePlanButton",
    "#vmMove button@@Cluster Shared Volume",
    "#vmMoveFolder"
   ],
   "pins": [
    [
     85.3,
     41.3
    ],
    [
     26.2,
     48.7
    ],
    [
     68,
     54.4
    ],
    [
     26.2,
     68.5
    ],
    [
     26.2,
     74.6
    ]
   ]
  },
  "replicate": {
   "screen": "Build & Move → Replicate servers",
   "sha256": "9266e2cf13816c7cf2dda9db8606133198c065c51d9199df65a9ce10fde222d8",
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
     7.3,
     14.1
    ],
    [
     26,
     19.1
    ],
    [
     86.5,
     2.2
    ],
    [
     91.1,
     14.1
    ],
    [
     33.9,
     19.1
    ],
    [
     71.6,
     27.5
    ]
   ]
  },
  "reconnect-windows": {
   "screen": "Build & Move → Replicate servers",
   "sha256": "fcaef485703c51f7ad396f6e5fe4772e7d014f180f39fd27f4f78b94d34eac5a",
   "selectors": [
    "#rpAgents tr[data-rp-row=\"ag4|j-filesrv02\"] td:first-child",
    "#rpLiveDrives [data-drive-key=\"file:C\"] .rp-card-badge@@Pick destination",
    "#rpReconnect"
   ],
   "pins": [
    [
     7.3,
     33.9
    ],
    [
     25.7,
     65.1
    ],
    [
     8.1,
     83.4
    ]
   ]
  },
  "transfer-resume": {
   "screen": "SQL01 to HV01 details",
   "sha256": "e2bad0501280611d06c3b4b7f5a64ffc71f9b2d7b63e767dab40415000e398a6",
   "selectors": [
    "#rpTransferMeters progress",
    "#rpTransferMeters .rp-meter-grid span@@Network",
    "#rpTransferMeters dt@@Saved by receiver",
    "#rpTransferMeters summary"
   ],
   "pins": [
    [
     12.3,
     20.2
    ],
    [
     57,
     26.7
    ],
    [
     12.3,
     56.1
    ],
    [
     12.3,
     43.6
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
   "sha256": "2f79b1a8d3b6da829240319c02f7e49a4c09cf3ee20ad5c4659e158f8e1a2d96",
   "selectors": [
    "#rpCutLiveText",
    "#rpCutShutdown",
    "#rpCutRehearse"
   ],
   "pins": [
    [
     35.7,
     28.9
    ],
    [
     33.4,
     31.7
    ],
    [
     59.9,
     11.1
    ]
   ]
  },
  "verify-checks": {
   "screen": "Change SQL01 to HV01",
   "sha256": "01fa8b7a0be31a045da2a53092ca216e6187fedca5e3e3a4984640b438653366",
   "selectors": [
    "#pfSummary",
    "#pfResults span@@D:",
    "#pfResults summary",
    "#pfRead"
   ],
   "pins": [
    [
     8.5,
     11.1
    ],
    [
     72.2,
     52.6
    ],
    [
     8.5,
     63.3
    ],
    [
     85,
     8.7
    ]
   ],
   "clip": {
    "x": 788,
    "y": 282,
    "width": 625,
    "height": 348
   }
  },
  "verify-versions": {
   "screen": "Change SQL01 to HV01",
   "sha256": "07ffca619f9bdbf5f293e305f2f4fe2e44b4b4cf50518f3ba469c4a4eaa34e3d",
   "selectors": [
    "#mcPeers .mc-peer:last-child",
    "#mcSummary",
    "#mcRefresh"
   ],
   "pins": [
    [
     72.9,
     5.5
    ],
    [
     8.2,
     26.5
    ],
    [
     91.2,
     26.5
    ]
   ],
   "clip": {
    "x": 777,
    "y": 101,
    "width": 647,
    "height": 462
   }
  },
  "verify-tests": {
   "screen": "Verification → Test failover",
   "sha256": "1f928050ee61c92bde36469f07c6ca2f7903ea7572717cbb5578b641f1eb18a1",
   "selectors": [
    "#vrBody h3@@SQL01-TEST",
    "#vrBody [aria-label=\"Result\"]",
    "#vrBody button@@Review cleanup"
   ],
   "pins": [
    [
     11.8,
     34.9
    ],
    [
     55.3,
     63.7
    ],
    [
     83.3,
     53.3
    ]
   ],
   "clip": {
    "x": 298,
    "y": 89,
    "width": 844,
    "height": 722
   }
  },
  "verify-apps": {
   "screen": "Verification → Applications",
   "sha256": "bb349acdf4736da2a55d813bfc44db84cfdf702efb8bca8edf1dd819d6257f0a",
   "selectors": [
    "#vrBody [aria-label=\"Checking\"]",
    "#vrBody button@@Run checks",
    "#vrBody button@@Retest"
   ],
   "pins": [
    [
     10,
     28.2
    ],
    [
     40.8,
     26.9
    ],
    [
     89.6,
     63.8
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
   "sha256": "58f567309a0177baa5bc69d1ad6cd1d644e163e8ef00898e401bff5c13d4efdf",
   "selectors": [
    "#vrBody [aria-label=\"After the move\"]",
    "#vrBody [type=\"number\"]",
    "#vrBody button@@Read dependencies"
   ],
   "pins": [
    [
     11.8,
     61.5
    ],
    [
     55.3,
     61.5
    ],
    [
     74.7,
     77.4
    ]
   ],
   "clip": {
    "x": 298,
    "y": 178,
    "width": 844,
    "height": 544
   }
  },
  "verify-moved": {
   "screen": "Verification → Services",
   "sha256": "9723e4234137829b1a485d8901f74ed4ecccc699cb830dd8af18af321d57a70b",
   "selectors": [
    "#vrBody .vr-guide",
    "#vrBody .vr-check",
    "#vrBody button@@Verify services"
   ],
   "pins": [
    [
     11.8,
     50.3
    ],
    [
     11.8,
     70.1
    ],
    [
     84.4,
     80.6
    ]
   ],
   "clip": {
    "x": 298,
    "y": 136,
    "width": 844,
    "height": 628
   }
  },
  "verify-trends": {
   "screen": "Verification → Trends",
   "sha256": "5813dd738c74aa957b5ce96990874ec5bce9e2e6b7a7d3afdc1c07cde49102db",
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
     18.4,
     33.6
    ],
    [
     11.8,
     70.3
    ],
    [
     11.8,
     87.3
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
   "sha256": "ac4f4e29f1747eb0d2e71c899d86b890f827960c5b4517c2915950cfbc000c23",
   "selectors": [
    "#trial_owner",
    "#trial_reference",
    "#trialNext",
    "#trialEnd"
   ],
   "pins": [
    [
     10.7,
     72.3
    ],
    [
     55.8,
     72.3
    ],
    [
     91.1,
     90.4
    ],
    [
     78.2,
     90.4
    ]
   ],
   "clip": {
    "x": 323,
    "y": 189,
    "width": 794,
    "height": 522
   }
  },
  "native-setup": {
   "screen": "Native replication",
   "sha256": "b77cb488eba3300cacd4b8734b65b3d999cfecb2c347d25fa589c032c95e7fa9",
   "selectors": [
    "#nrpDrive",
    "#nrpSourceLog",
    "#nrpTargetLog",
    "#nrpNext"
   ],
   "pins": [
    [
     10.6,
     55
    ],
    [
     10.6,
     66.5
    ],
    [
     55.7,
     66.5
    ],
    [
     87.3,
     92.1
    ]
   ],
   "clip": {
    "x": 318,
    "y": 137,
    "width": 804,
    "height": 626
   }
  },
  "native-review": {
   "screen": "Native replication",
   "sha256": "a9d6b0677a2385eacb7139af9e6ff2c11c6195c913953ed4bda2c0cf4e02b786",
   "selectors": [
    "#nrpContent summary",
    "#nrpContent .cfm-tick",
    "#nrpAccept",
    "#nrpNext"
   ],
   "pins": [
    [
     10.6,
     66.2
    ],
    [
     10.6,
     72.7
    ],
    [
     6.6,
     78.2
    ],
    [
     84.9,
     91.3
    ]
   ],
   "clip": {
    "x": 318,
    "y": 168,
    "width": 804,
    "height": 564
   }
  },
  "disk-calculator": {
   "screen": "Disk size calculator",
   "sha256": "4fa66f4460b69cf89f0bd54ecd28877c01216b325b10dae79fa19719dd5c2ff0",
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
     76.6,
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
   "sha256": "7dbacbd4cb11395108a40647e646506394c738b588a81cc751fa21828a76a007",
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
   "sha256": "3bf8935ac94bfee4dee7995d0091138c6839bb85caa606b8099e74d27ebd27e9",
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
     76.6,
     48.3
    ],
    [
     76.6,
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
   "sha256": "d4699e6b4595ec6eae54289315decbf410e340d9a5194b101cffaabd0f6b0fc5",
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
     58.5,
     72
    ]
   ]
  },
  "extend-drive-review": {
   "screen": "Review drive extension",
   "sha256": "c55afc6db96af227f84d3bec82f2565d4179d3528f376b11589f92f6ef90ec1c",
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
   "sha256": "5050d5cd6da0c1daf938f749754952c5e93c9f060c19926586991d0101735491",
   "selectors": [
    "#growRead",
    "#growLayout .grow-legend",
    "#growFree",
    "#growScaleNote summary"
   ],
   "pins": [
    [
     73.3,
     29.1
    ],
    [
     27.4,
     48.7
    ],
    [
     68.3,
     57.2
    ],
    [
     72.9,
     74.5
    ]
   ]
  },
  "extend-drive-aligned": {
   "screen": "Extend Windows drive",
   "sha256": "23650f94cf02ba6e95a7260785a0b9c1ce9f3c833aef80a4690ad636bb9a8c7f",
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
     88.7,
     81.1
    ],
    [
     80.9,
     59.1
    ],
    [
     81.4,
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
   "screen": "Build & Move → Move SQL databases",
   "sha256": "e335887816c3a7ce7c276a950c4fe812cd66ef16a204d45d49591ed86994ce9e",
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
     8.1,
     13.3
    ],
    [
     16.9,
     26.1
    ],
    [
     86.9,
     85
    ],
    [
     40.8,
     37.7
    ],
    [
     8.1,
     40.1
    ],
    [
     86.9,
     78
    ]
   ]
  },
  "dc": {
   "screen": "Build & Move → Domain controllers",
   "sha256": "5edef67923b6f888a0f5d983bbcd66b6cb0744594a1e1ab133c6b824474f48e0",
   "selectors": [
    "#dcKinds",
    "#dcPlans *@@Build the new DC",
    "#dcPlans *@@Move the roles",
    "#dcPlans *@@Retire the old DC",
    "#dcPlans button@@Check the domain",
    "#dcPlans select",
    "#dcPlans button@@Roll back"
   ],
   "pins": [
    [
     7.7,
     71.7
    ],
    [
     8.2,
     14.8
    ],
    [
     39.2,
     14.8
    ],
    [
     70.5,
     14.8
    ],
    [
     7.7,
     38.7
    ],
    [
     7.7,
     42.7
    ],
    [
     32.7,
     46.7
    ]
   ]
  },
  "shares": {
   "screen": "Build & Move → Files & shares",
   "sha256": "5077a4ed7b283028d9729c97554b83f7ea52375ce20d44b0ce08484d357dd7e4",
   "selectors": [
    "#migrateParent",
    "#migrateShares input[type=text]",
    "#migrateShares *@@Allow overwrite",
    "#migrateShares *@@Permissions name local accounts",
    "#migrateShares *@@3,821 files"
   ],
   "pins": [
    [
     7.7,
     27.7
    ],
    [
     9.6,
     38.5
    ],
    [
     11,
     41.6
    ],
    [
     10.4,
     78.6
    ],
    [
     51.5,
     82.8
    ]
   ]
  },
  "convert": {
   "screen": "Build & Move → Convert disk images",
   "sha256": "044ab282dda8d44cb480b19fd049fbcc29834dd8ad0d8c60b1537d3d5c900115",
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
     87.2,
     13.7
    ],
    [
     7,
     19
    ],
    [
     7,
     27.9
    ],
    [
     4.9,
     45.8
    ],
    [
     23.7,
     52
    ],
    [
     19.7,
     56.8
    ]
   ]
  },
  "all-servers": {
   "screen": "Build & Move → Jobs",
   "sha256": "7392e64176ca85938e7d90dec51eca74ebfaed059a42ef5f3772db5b5322e5d0",
   "selectors": [
    "#asSummary",
    "#sdViewSwitch",
    "#asPlanSettings",
    "#asRows .as-stage",
    ".as-table [data-tsort-button]@@Stage",
    "#asPane"
   ],
   "pins": [
    [
     6.3,
     8
    ],
    [
     6.3,
     16.9
    ],
    [
     40.6,
     16.9
    ],
    [
     38.2,
     26.8
    ],
    [
     37.2,
     22.9
    ],
    [
     6.3,
     60.1
    ]
   ]
  },
  "alert-sender": {
   "screen": "Add an email sender",
   "sha256": "ac180a1edf82a6dead221194a9521886efd7f24718b335729a920457327ca17b",
   "selectors": [
    "#alMailAddress",
    "#alMailService",
    "#alMailName"
   ],
   "pins": [
    [
     9.4,
     42.3
    ],
    [
     9.4,
     55.9
    ],
    [
     9.4,
     75.9
    ]
   ],
   "clip": {
    "x": 395,
    "y": 227,
    "width": 650,
    "height": 446
   }
  },
  "alert-delivery": {
   "screen": "Add an email sender",
   "sha256": "93267ecb40428f52b12ad585585a9665d4526425ffc7f83a62937e0c75d99838",
   "selectors": [
    "#alMailTestTo",
    "#alMailFields .vm-check input",
    "#alMailClose",
    "#alMailEnable"
   ],
   "pins": [
    [
     9.4,
     60.8
    ],
    [
     4.4,
     78.5
    ],
    [
     92.6,
     5.5
    ],
    [
     91.5,
     94.1
    ]
   ],
   "clip": {
    "x": 395,
    "y": 214,
    "width": 650,
    "height": 472
   }
  },
  "verify-findings": {
   "screen": "Verification → Findings",
   "sha256": "c1a1da5c81dc327804f5e93ea30038768bb3202f8aa30d1b4a3f3c90cd71b725",
   "selectors": [
    "#vrBody .vr-finding h3",
    "#vrBody button@@Next step",
    "#vrBody button@@Write both reports"
   ],
   "pins": [
    [
     11.8,
     47.9
    ],
    [
     87.5,
     68.5
    ],
    [
     82.9,
     77.3
    ]
   ],
   "clip": {
    "x": 298,
    "y": 60,
    "width": 844,
    "height": 780
   }
  },
  "verify-folders": {
   "screen": "Reports",
   "sha256": "8c72638cae78f67a87a12e48dde3460d951e0711d904f1eaaeddc67f1d6f983f",
   "selectors": [
    "#vmCompareFactAttention",
    "#vmCompareAttention li@@Inheritance",
    "#vmCompareBody [data-compare=\"subfolder1\"]"
   ],
   "pins": [
    [
     6,
     20.2
    ],
    [
     6.2,
     40.5
    ],
    [
     4.9,
     96.2
    ]
   ],
   "clip": {
    "x": 9,
    "y": 488,
    "width": 852,
    "height": 349
   }
  },
  "rollback": {
   "screen": "Build & Move → Roll back",
   "sha256": "81b2a723f7b6768b6347a357b393016b5736f52795193a934ea65ec914df15be",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     23.3,
     21.2
    ],
    [
     31.2,
     21.2
    ],
    [
     15.1,
     28.4
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "46a12cecb0005291ddfb07311f204a1be5877a737ff28e209526feba2f8cd7a2",
   "selectors": [
    "#rbDialogData",
    "#rbDialogSteps",
    "#rbTurnOff",
    "#rbConfirmTick"
   ],
   "pins": [
    [
     31.5,
     38.9
    ],
    [
     31.5,
     48.8
    ],
    [
     29.2,
     61.7
    ],
    [
     29.2,
     69.3
    ]
   ]
  },
  "console": {
   "screen": "VM consoles",
   "sha256": "0e54beaaa786f50869035ccc4e8ffe958b51004127d5e3f4d4929ac76c05bf87",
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
     3.2,
     6
    ],
    [
     20.5,
     6
    ],
    [
     26.4,
     6
    ],
    [
     30.1,
     6
    ],
    [
     46,
     6
    ],
    [
     56.7,
     6
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "44177510465f050366b8b7c311f600c64e57eafffca080186c3a11252c7690de",
   "selectors": [
    "#pgReservePct",
    "#pgStopPct",
    "#pgMaxCopies",
    "#pgBizMbps"
   ],
   "pins": [
    [
     37.6,
     32.2
    ],
    [
     52.8,
     38.5
    ],
    [
     37.6,
     46.6
    ],
    [
     37.6,
     69.3
    ]
   ]
  },
  "about": {
   "screen": "Help → About and updates",
   "sha256": "2ae024063e51ff30a857ce234bd9bed3e313aa92840449518a3387958198a69a",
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
     54.8
    ],
    [
     35.7,
     58.1
    ]
   ]
  }
 }
};
