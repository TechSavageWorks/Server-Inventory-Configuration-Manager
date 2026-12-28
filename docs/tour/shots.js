// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.106",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "a64cc055512a10d6c462046564759c38a99d4a01ef7373b141e56d4d26453f7c",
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
   "sha256": "5e8b2b4949e6b13d74606abd41071f304965fc1dbe1a45599806cc81ba185dd5",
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
   "sha256": "9f0b66befe7bba6e016b551787d718f223a0849d8277ad209e304982ba55d6ca",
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
   "sha256": "24f34a9e1e827b7afab39a6dc0db51e9c398547814d4055ea503c9598518b3ad",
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
   "sha256": "af8771f96a90a219d2f421397c0d7e93ed4937b32065fc3cf82fc72d83bf4c47",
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
   "sha256": "c15142e0c8cbe435a4e025dea08a8eebadf82c19ce14efc80fadc0bce85cf747",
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
   "sha256": "218fb4e4d0f964df95f57c73704a43c8fc2879abcf887a6998da826dd4535202",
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
   "sha256": "f000a80725a026764bf3f3b36a0434f7fe7e79f51c0336435bec1d3857a2c52a",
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
   "sha256": "d41903b1c9014e3306c10b3dbb2790fb5ca99ca573e6cbe5b1406ed519b59f16",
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
   "sha256": "89cc749c2afbc05ab602710cd2096af788ca5837eadc3ee8a1441f148395f325",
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
     64.1,
     46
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
   "sha256": "3df820ab4e7c78a8758fe8b51b5997fcded386024d4ff3825013de78852dde28",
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
   "sha256": "4893da9517903b033cedb8329a04038f9f1ca9e1c6bae1ea8ea9dfb3532d0fa7",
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
   "sha256": "b479025e7d97ecfa0d1992cd15eee7c521d3bafe7a380a481ab86c9d6ac9d1c8",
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
   "sha256": "566d4b73a64d3d6da5aa9f53324243e6f7d8a1105127cd357c621a6775201234",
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
   "sha256": "3aeaa24f71dc1f0bffec0bac48e7073b8e2d236d00f46e4876feeeda3fa160e4",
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
   "sha256": "849c45e595f2ccc83dc89573dabc98942dae13710b3d488f2eeb9296fb3f0abe",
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
   "sha256": "e654aa8c56c988576573289d273e96bd414ab000ba56fcb7f30dfb5bf7dde336",
   "selectors": [
    "#mpRunGroup",
    "#mpGoBar",
    "#mpCutoverButton",
    "#mpPlanGroup"
   ],
   "pins": [
    [
     50.2,
     67.5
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
     67.5
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Build & Move → Runbook and network map",
   "sha256": "0f34b373b4506a587174d200ed7686eebdbcc0225fe2bc6019dd003b9b3d2919",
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
   "sha256": "d354ea1884afc317a228a5a0c920e13893f907fb10c79d2bd5aac2655aa8e81d",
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
   "sha256": "8a17125d7a9c626fd286d4ab07ae2d99af42a0afdb2e6c97766a08e7ce18134d",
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
   "sha256": "e8a985c780a3f683bf4849606a159b4e0ac6da7a96858947f20c8d21ce193c52",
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
   "sha256": "86c89ef75ab05555682e9d30948a59645188c5d982a7be354e1f6c4dc2c7d879",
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
   "sha256": "84745a47c51eb5a4def419fe3646e4e8d3fa44a982cae017b688f689c0b6b0a0",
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
   "sha256": "4c13f039eea0789b6d65fbbf20e303d252fe576e28afc29c3b6404a588fb6ee9",
   "selectors": [
    "#rpCutLiveText",
    "#rpCutShutdown",
    "#rpCutRehearse"
   ],
   "pins": [
    [
     35.7,
     18.3
    ],
    [
     33.4,
     21.1
    ],
    [
     59.9,
     11.1
    ]
   ]
  },
  "verify-checks": {
   "screen": "Change SQL01 to HV01",
   "sha256": "68cc1f903364055a97e2dcbb79ef80a21cecb843529da9559869aecb612b8a37",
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
   "sha256": "4703fdd052657b7d60ff5820120a0d662042fc793fb37c9bc01f880593c5ccda",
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
   "sha256": "93875ea118d89e29936c1915dc3bd741538b6417f90e8580fce720071adbcc66",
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
   "sha256": "a95bbcb2452c70eb9de91bdcf46aacff2dcd58837d6ec6ffff8a553271f4bf5e",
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
   "sha256": "8a47fe00ecb6913586d9a54cc1067cd7376d1edf5967c131b8af70bef7096b21",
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
   "sha256": "8919199d7fc11c8405932b41b7074ad671eb33103ef15d05e5be43b9db494ae2",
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
   "sha256": "cbc23fc4be0497c2ffe5263c7462fef5e1ab0e780c88161d3f33bcc6ef277038",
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
   "sha256": "100fdd55581a2ec67e93f75af05651ee5ffc50bf771ba9237f7cd618aaad2e5d",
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
   "sha256": "23b6ded5296b88f73097f8c3d345913038cdaf8f46fdbde1447d1be12003bcfa",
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
   "sha256": "8023bc01e39933f1470c94aff5274f62327f099d2be2e813d3da5b6ca6b9f73b",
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
   "sha256": "983efbff09254793ca42545685ae1f9f74e40205fc03bd1dea74b3cbe6b19bc8",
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
   "sha256": "7af837caf943bd499a6e64accfc5919d646eaad1d0b5d30cddef03c5abf77e50",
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
   "sha256": "0c856a9d45248185d82b31b50eb1b7c469c2b0cd2f5f62e512a26e8bebb45420",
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
   "sha256": "4c3b75db70d2053d9406782d7ae7095eb053df2a87af1d3afa50fc1fa0e12ceb",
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
   "sha256": "bd03d1ceae5abda4e30f630797329a400a549195c575525652cf970b0d92123b",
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
   "sha256": "b2d5ec77550c18aa57f437acd92cc6ebdc87b057cef7c206b1a60a09c6bdf68b",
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
   "sha256": "571ed09458c1cc70b39d2f078d9f350885b2500730ef10cb46bcfc6ab6d57fb2",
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
   "sha256": "eb67d87b85c77550d614fe8d777df3f51156b316a85f659341a6d52033df777a",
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
   "sha256": "a94561c9904b11972355ffc638117c35e5362384ea193319208df12b16945513",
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
     36.2,
     26.8
    ],
    [
     35.2,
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
   "sha256": "43d5f4e3f9257156bacd92427829de66cda7ce65b110c4609ebb97637d577c2a",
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
   "sha256": "13234034205bb702e553700613b0c60e343599c9d307391d49205fb4ced3dcfd",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     16.3,
     21.2
    ],
    [
     24.2,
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
   "sha256": "5b61e3af4660db5e5235ece3ed26a62b5ed48f95706ca3f61a60fda7cae88b15",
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
   "sha256": "b7665c213610bc5c3fbf559c0888808a88cc8f45fb89bdc8ff5421c183592207",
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
   "sha256": "0edaa44c3fdc913c4687766ad80c0f264f9aae01a3c80686d9cbfbb73c699633",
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
   "sha256": "b151e9f90b5baca3bc99d46b15020052caaabdf862651e71be0988e375a8cc4d",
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
