// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.55",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "472cc2a8c3acd6c76cef5d9b0ad579c7aea0e984f239f76474831a3bf2910518",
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
     45,
     26.1
    ],
    [
     13,
     34.5
    ],
    [
     7.8,
     45.4
    ],
    [
     92.4,
     93.6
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
   "screen": "Build & Move → Restore & move roles",
   "sha256": "a369d1af9b0207c43f44bbe3f3d497bb436d1d047ff9baeee209246c113248a1",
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
     92.5,
     93.6
    ]
   ]
  },
  "restore-live": {
   "screen": "Build & Move → Restore & move roles",
   "sha256": "dd4270259472521d307873b783d569972ec5ac204165e70c17e8a6ccbcaaa189",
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
   "sha256": "4baa44ba8ddb03196776aa530a89d78b95c3aa4820f0e5ee17f0127dd0853a88",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     7,
     64.6
    ],
    [
     26.2,
     60.4
    ],
    [
     25.4,
     64.7
    ],
    [
     31.2,
     7.5
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "c61c70c76900a6ab3ffaa4210574b96ff9af51aa4999ac82242d9807807a11f7",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmObjTasks .dp-task[data-label=\"Move this VM\"]"
   ],
   "pins": [
    [
     27.1,
     54.1
    ],
    [
     26.2,
     60.4
    ],
    [
     85.3,
     67.2
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "54b5bec387758ef8e8e269de9c99a44b7bd8f1c98a3960712e1236d85c6a618e",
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
     23.8
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "1ab90d5bf2c619f07607f84ce93f5586d9080e850d8926b6bedb2c6486ef0720",
   "selectors": [
    "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts"
   ],
   "pins": [
    [
     12.2,
     12.4
    ],
    [
     26.2,
     66.7
    ],
    [
     26.2,
     90.9
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "01db932238c12bbf8ad96e9785bce9fe57ee732e2fd2d4c5a52c073014caa231",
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
   "sha256": "69a3c10cbe0f051d4585908b7b4d5f6a8077720de6e0ae9e64b486eaea0a6da0",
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
   "sha256": "67fda5d1bb4f5d10472233b9a236ab657135f53a30064aaa01c83b352a91cfdb",
   "selectors": [
    "#vmCountBlocked",
    "#vmObjTasks .dp-task[data-label^=\"Migrate \"]",
    "#vmObjTasks .dp-task[data-label=\"Report in Word\"]",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     24.4,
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
     64.8,
     46.2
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
   "screen": "Build & Move → + New migration",
   "sha256": "074f185aa97dacf39e9e4fd974af186d8226f00a8cc18c57c4b4cce7ad35fc16",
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
     96.9,
     94
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Build & Move → + New migration",
   "sha256": "778dd0f2d558a615ceb4fc5449b3642906296fb250e6ad135a89fafd4594fa23",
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
     96.9,
     94
    ]
   ]
  },
  "new-migration-options": {
   "screen": "Build & Move → + New migration",
   "sha256": "62ef28238a11c764d539595afaa55163db33999c88c661ed783102b1446abdb5",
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
     83.2
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Build & Move → + New migration",
   "sha256": "eeecad0fbdc4bb9968f6b82e53f7ebeec643689baa6aeea701c05d9e2223bfcc",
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
   "sha256": "3325f4f7fade569304346c7dad5215729f59645b73df1c79fda50badf74fbdd7",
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
     16.7,
     27.9
    ],
    [
     7,
     32.4
    ],
    [
     75.5,
     16
    ],
    [
     17.9,
     69.4
    ]
   ]
  },
  "migration-plans": {
   "screen": "Build & Move → Jobs",
   "sha256": "11f83bb014c605757c7f43cded16c1a804f6bf32f1c00500b3239d4fb9f7a043",
   "selectors": [
    "#mpPlanPick",
    "#mpProgress",
    "#mpSetCards",
    "#mpSummary"
   ],
   "pins": [
    [
     52.5,
     19.6
    ],
    [
     50.2,
     33.9
    ],
    [
     50.2,
     58.7
    ],
    [
     50.2,
     44.9
    ]
   ]
  },
  "migration-plans-actions": {
   "screen": "Build & Move → Jobs",
   "sha256": "c2b8f58537899edc88286f43978e02fc46c48ff3d5cad37edd5019271cc5866e",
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
     87.6
    ],
    [
     68.3,
     74.6
    ],
    [
     84.6,
     67.4
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Build & Move → Runbook and network map",
   "sha256": "0a4a5280bc6a1c30ccfb9ce8452da5bce621c137f8488e45d969459e23e86a95",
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
     22.8
    ],
    [
     7.7,
     44.3
    ],
    [
     22.4,
     50.5
    ],
    [
     8.7,
     55.6
    ],
    [
     54.9,
     55.6
    ]
   ]
  },
  "hvbuild": {
   "screen": "Build & Move → Build Hyper-V hosts",
   "sha256": "0abbe5e2ce2b238adfac3d288745b3c08d5c40de3969ee7747796ea1ed06d7bb",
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
     92.9,
     94
    ]
   ]
  },
  "move-vms": {
   "screen": "Build & Move → Move VMs",
   "sha256": "b08bfdc06c73f6033ebd2bc520782a6389929103663cf5512d407fa8766c51e4",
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
     26.2,
     56.1
    ],
    [
     26.2,
     70.1
    ],
    [
     26.2,
     76.3
    ]
   ]
  },
  "replicate": {
   "screen": "Build & Move → Replicate servers",
   "sha256": "adf0b4cdaffa458f038d0d44d0d60f24cc0931d90e109a7ca437b15976d0c839",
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
     27.2,
     19.1
    ],
    [
     86.3,
     2.2
    ],
    [
     91.1,
     14.1
    ],
    [
     35.3,
     19.1
    ],
    [
     74.5,
     27.5
    ]
   ]
  },
  "reconnect-windows": {
   "screen": "Build & Move → Replicate servers",
   "sha256": "6668be43448124a8545a916c74de265070c4d7a2378328b26995729b500339b8",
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
     24.7,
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
   "sha256": "701e5fbada19ca126e6f69c3385fb61dcc825ea3ddbc96d22b8ec650746353bc",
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
   "sha256": "7c0512eaef2e983ad6ff969c9407b418b541da44e4f7f541520eda7871d1e4b4",
   "selectors": [
    "#rpCutLiveText",
    "#rpCutShutdown",
    "#rpCutRehearse"
   ],
   "pins": [
    [
     35.7,
     29.8
    ],
    [
     33.4,
     32.6
    ],
    [
     59.9,
     11.1
    ]
   ]
  },
  "verify-checks": {
   "screen": "Change SQL01 to HV01",
   "sha256": "0fbbcc98e716a9b928a7f7a9212e5aa77e0e14e6b80eb99d2919ba4de591fad1",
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
     66.9,
     52.6
    ],
    [
     8.5,
     63.3
    ],
    [
     84.7,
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
   "sha256": "3a83ef7ca65fa8e0079baf9cd3eecc81872795d6f000def12e46b093f5036d26",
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
     89.5,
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
   "sha256": "d29d1e103306cffa40844dc1cbdf974d97a9b9920fc71608656f4c302a719958",
   "selectors": [
    "#vrBody h3@@SQL01-TEST",
    "#vrBody [aria-label=\"Result\"]",
    "#vrBody button@@Review cleanup"
   ],
   "pins": [
    [
     11.8,
     34.8
    ],
    [
     55.3,
     63.6
    ],
    [
     82.7,
     53.2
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
   "sha256": "c27386384de8788d84e6763ae2735df16bdf365c7c354ee02f508e58bd308d5e",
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
     41.7,
     26.9
    ],
    [
     89.4,
     63.7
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
   "sha256": "bea2f57db9d28c1f2e07255adc48af0324e00b808d6a73ff7e153dfa509c05b6",
   "selectors": [
    "#vrBody [aria-label=\"After the move\"]",
    "#vrBody [type=\"number\"]",
    "#vrBody button@@Read dependencies"
   ],
   "pins": [
    [
     11.8,
     62.6
    ],
    [
     55.3,
     62.8
    ],
    [
     71.5,
     78.2
    ]
   ],
   "clip": {
    "x": 298,
    "y": 169,
    "width": 844,
    "height": 562
   }
  },
  "verify-moved": {
   "screen": "Verification → Services",
   "sha256": "2d88217eedc37f984e7934d1be4bf62f0a9d2aa427402efdac647bedd9d9ffe4",
   "selectors": [
    "#vrBody .vr-guide",
    "#vrBody .vr-check",
    "#vrBody button@@Verify services"
   ],
   "pins": [
    [
     11.8,
     50.2
    ],
    [
     11.8,
     70.1
    ],
    [
     83,
     80.5
    ]
   ],
   "clip": {
    "x": 298,
    "y": 135,
    "width": 844,
    "height": 630
   }
  },
  "verify-trends": {
   "screen": "Verification → Trends",
   "sha256": "914ff86fd31d7ef063bc39cc8a13fb1e9578abc24c86525d3cbb7dadc1784838",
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
     20,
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
   "sha256": "737aff1ffc68b50c165c3de259e83b87b33b4c62839e78622079289549485da7",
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
     90.8,
     90.4
    ],
    [
     77,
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
   "sha256": "1d12f8e18c7c5024899ec1505295fdc50b1973bcb3bcc020a532d3b15f522d25",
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
     86.1,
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
   "sha256": "7cbf96594ec635bcf61bfe6772bfa9b00ec8f2b21864c590772406d36381852d",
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
     82.6,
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
   "sha256": "2fefdb81b4bdbefb52481f635b26055b1d7938987029f51b95262590216f8252",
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
     75.5,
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
   "sha256": "3cc25645a8575fa2039cdab39159b5b8bc0722498982ee66e853efe7015d4204",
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
   "sha256": "9edb495af20cd9d0731fecfe9badc48e874e299b820341d44191419ab2ae9dad",
   "selectors": [
    "#dsFields [data-ds=\"used\"] + span",
    "#dsFields [data-ds=\"os\"] + span",
    "#dsCopy .ui-ico",
    "#dsDetailsToggle .ui-ico"
   ],
   "pins": [
    [
     23.7,
     31.2
    ],
    [
     43.4,
     31.2
    ],
    [
     75.5,
     46.9
    ],
    [
     74.7,
     60.7
    ]
   ],
   "clip": {
    "x": 368,
    "y": 109,
    "width": 704,
    "height": 682
   }
  },
  "extend-drive": {
   "screen": "Extend Windows drive",
   "sha256": "3d8f975d823c26c34ca492581cd4d865add77ad3f546ae15cdf240220997deae",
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
     57.4,
     72
    ]
   ]
  },
  "extend-drive-review": {
   "screen": "Review drive extension",
   "sha256": "1e7da1e38510661aa138e64ec2aaa3cf15b53d01ec8917d2cc80e5f277a16237",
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
   "sha256": "95a74a548b43348e96fd3a466101053f47189552e1cd121bf989fd821b10829e",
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
     72.1,
     74.5
    ]
   ]
  },
  "extend-drive-aligned": {
   "screen": "Extend Windows drive",
   "sha256": "5c07800ca7b161527bf7e6f6afffa63562a38c5acfe2b83aade33febd6f85458",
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
     87.4,
     81.1
    ],
    [
     80.9,
     59.1
    ],
    [
     79.7,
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
   "sha256": "1555026e85686ece8f87728c480c1df56458e717f8877ed0f8ec96e5a57c472b",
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
     17.3,
     26.1
    ],
    [
     86.9,
     77.3
    ],
    [
     43,
     37.7
    ],
    [
     8.1,
     40.1
    ],
    [
     86.9,
     91.8
    ]
   ]
  },
  "dc": {
   "screen": "Build & Move → Domain controllers",
   "sha256": "79a6291ab5a4160ea51e929d4b3a67976518260c4c2bd3236903f05fc46e665b",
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
     39.3,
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
     32.9,
     46.7
    ]
   ]
  },
  "shares": {
   "screen": "Build & Move → Files & shares",
   "sha256": "39caebbd4a00c2cfb908cf68a8184dd986a01068dfc1c866fb87119622f63713",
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
     51.2,
     82.8
    ]
   ]
  },
  "convert": {
   "screen": "Build & Move → Convert disk images",
   "sha256": "a1493f73d0184bceab42ca347e441f2b26397d68ff52a5dc9b4a3003d8b38118",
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
     86.8,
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
     26.5,
     52
    ],
    [
     21.9,
     56.7
    ]
   ]
  },
  "all-servers": {
   "screen": "Build & Move → Jobs",
   "sha256": "deeb4021af4655dd1c7667f35b46293c266e4a32c6b280455d0c2e418e4fa066",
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
     40.7,
     16.9
    ],
    [
     35.1,
     26.9
    ],
    [
     34.2,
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
   "sha256": "0e61187f9a91d851e2c4966ceebda159202028d19df02032a3fc90c0ed1a59e6",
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
   "sha256": "3d3db1e5f0d1baa9f929422c2da774fc16d74a735821dd82360b8a740dc9ac23",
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
     91,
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
   "sha256": "c2cfd673096952318cc0d453b5d10ecc230c4e6023eaa893bbe93400a77cb372",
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
     87,
     68.5
    ],
    [
     82.3,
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
   "sha256": "c4e66af4dca5fbb6539dcee9118da4a6d9d9f27aad90aad46d3345b3e93d53b0",
   "selectors": [
    "#vmCompareFactAttention",
    "#vmCompareAttention li@@Inheritance",
    "#vmCompareBody [data-compare=\"subfolder1\"]"
   ],
   "pins": [
    [
     6,
     19.5
    ],
    [
     6.2,
     39
    ],
    [
     4.9,
     96.6
    ]
   ],
   "clip": {
    "x": 9,
    "y": 473,
    "width": 852,
    "height": 363
   }
  },
  "rollback": {
   "screen": "Build & Move → Roll back",
   "sha256": "133d6f669e277182dfe78adc470c5012ae7381fef58a41c1ae37c28e1b6e6984",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     16.9,
     21.2
    ],
    [
     25.2,
     21.2
    ],
    [
     15.5,
     28.4
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "6b0571e273b20fb675394ae1fccae5154229dd553e96b31e473586930bcc6997",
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
   "sha256": "66ab0b3592e72799b197459bd50c93fe95511a04cc19a87ff991a2213a056809",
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
     3.3,
     6
    ],
    [
     21.6,
     6
    ],
    [
     27.8,
     6
    ],
    [
     31.6,
     6
    ],
    [
     47.9,
     6
    ],
    [
     58.9,
     6
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "11561c60d4ac93baa6ebd7f009a75274569154c4d5c146b7bc7782644682d597",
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
   "sha256": "4d61d74b41ae31bcf14019d9ecaa6c34e01fc074610e1c7215ba00d6cc57097d",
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
