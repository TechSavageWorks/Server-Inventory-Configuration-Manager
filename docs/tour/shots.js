// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.131",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "144207211b292726cc085e9558e8cc094ea6fc0d695063dbd51517c488f1da50",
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
   "sha256": "c1428ed5ab1cf7e163cb4ff89ffc8df17436716884386d9a17f1ab81a77e179b",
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
   "sha256": "a95e60319ea28d479e525300016a3b504b25d4f7d54ff3fd92ff14bd920cb317",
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
   "sha256": "a108ddca3f9d4a5ea73d40a68c281ca89d4c4d924f03a70f39d2a4414d5fbb10",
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
   "sha256": "6a60c517314a607e67d9b5fc52e9e74f3fbfa6f2de68ccd2a8912dea7e21aa1e",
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
   "sha256": "810e8a3d72d4df0099fd3f803413317d61d6a0751061a7e8035269212a51fa84",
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
   "sha256": "d1c3425a7077032aa69b3c3c0fd0d78475215da842b14a9c9fde186841b2a6c6",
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
   "sha256": "569b51859444a44e0e269782310bba32046004c2a448d158199462509aa5a808",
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
   "sha256": "48598bcda689e9336009d7ae626b4230c2cbefc4904229e10322f0433a7af718",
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
   "sha256": "20773823d2da96e9b667b7f7d235b1ddd9c7d5d99b43e2d73e43fc40ebc84ef5",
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
   "sha256": "7b189ec462a33b6eac3401122aa636e741dd838d1579c54e237e1a0e269f7ce5",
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
   "sha256": "f93f200d22e0b788596b180c9fd976fac263076f774366ce633fdbcae5769894",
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
   "sha256": "7cf085f4eb672d7b218ba98db07c6151ff4d90a6812d94848e7bea851f759c47",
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
   "sha256": "e4c7db0fec83e8a55f42ffb0a8220794267d57ca96ab65e5e9f2abdc9869f9c8",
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
   "sha256": "46a4ddda8b811bbc57a570081d6cc1fcd67609e01af2d47c82f5d6f740332e90",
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
   "sha256": "8d4ac7f108da6be67e04a5d606cd86dd1cf7532d8e0a482d9378b3c9d77022a5",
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
   "sha256": "e186e66b42d0fb9096ab6ffd714d626d0337d42bf24695865ca2bba897a74514",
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
   "sha256": "6bc568f753751cba4df4a788a78069d5540de95ef6c5b853ace1a4b8beec2088",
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
   "sha256": "1d519c99a1da497337a4eeebb204f3680a2948622ad54c36b368a6a41e8e4031",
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
   "sha256": "43ab28fe2440363a08d101b449e7aed403e8f4e867fb4a765d6735301aa56b92",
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
   "sha256": "68d888c90c7cbf93a4ae9fdba23f6c45a87e5873dbedd6050c2f896006dc71cb",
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
   "sha256": "50f2b63f453ac5f85489dad845a7d5f84098c4365053be347de18cd29c6d9ab8",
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
   "sha256": "57534f607747125c8a4bb645b319340b0145c537798743892e4f176022548130",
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
   "sha256": "a3a8dde8f4b060360167e375b0051aa70802fedf4d3f9e632f7d8916739f697f",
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
   "sha256": "f65322761b8cd5f612097456dbb3dd660e188a9fa6380bb95616cf5e6193a334",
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
   "sha256": "156bf6c15281ba9fda16abe14d2abf9559df8187c56b939c08576bf5e71815d4",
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
   "sha256": "3bc96ebc6c9479985b7fe1dd720183fb954f6f722ea6c781aceb6a5baa0e319c",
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
   "sha256": "221039705ff22c8977fa22e03c3b00408f25e41e9fc506849a15d9fb27b8b70f",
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
   "sha256": "13fdb4e3f13c4be16f3d6f0d79f051bf0d51ba0e50175709457b707d6ad05520",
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
   "sha256": "4e31f275ef5aa2ab18af01e76838f64148cacf73b0f4be7948139503dfd0cf98",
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
   "sha256": "232ea073e2f42b0d67f00b1553b68d9cf77ec4688651006053b63444fd1626a2",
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
   "sha256": "aec336a269b7b96a7bfb62bc63b36b06163adb381a62cdcce3ab18ce57308553",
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
   "sha256": "d2a774b221dd4b21a508c1a8fbdb8a2d27762436675f80a882c757a84ae63dbf",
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
   "sha256": "26a557367db0cc277785e99879bcf117dfdf385855beb535cd8db6e219a5b98b",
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
   "sha256": "5fc74d9846fac7c32d6697b72b85e0c5d89a87f8584fe4903bea2975a0ce1ae6",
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
   "sha256": "848ae29d6d55b77d292cca95a5a878513cc6d880a8d261ad4da9dba5cda98def",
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
   "sha256": "da540f325b90d720f17f1e6dfe1250e2e552c040969d452c87380ebb15617db4",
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
   "sha256": "b9a65764358ac2335df2693400fc7beba981bd233bc9c502103df80a443bdbac",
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
   "sha256": "9b58b470fae4c6f51a5f2c179f704de1c76b3e77242ea72a9738a17d965ad2c8",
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
   "sha256": "936de595704195cc926e0e3ec7126783942656625515f370ccd41a282b2f08eb",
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
   "sha256": "33765df407e39891044373935de5b34acec7510d0acb65a59f705f658b065cdc",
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
   "sha256": "c252f04708194c252f4f16ce83dc80d1b88e4576165a36b8a2fc2daf864f1c68",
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
     36,
     26.8
    ],
    [
     35,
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
   "sha256": "e9c8aa693d786fa62963ee13a0fa8d67d52935a3b5ca1b47db559008a56f4f43",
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
   "sha256": "325362c4923cce2118671d11cae1915c1672cccf0476edf99bf4d8cc60a5627f",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     16.2,
     21.2
    ],
    [
     24.1,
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
   "sha256": "7de23a920ce4d22545fd2cde3a954bae9b861f423d6132a33e55bdfd300970e9",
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
   "sha256": "7f328c0bd714ea111535127e937e5274a96a57c00b0a54e6b3cc00239650befb",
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
   "sha256": "ff13e6cbf6caff00cb2ebdd51b78233c6bae4defa74e3b59101054213a8aef0e",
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
   "sha256": "9befb0cd6e0e52c758b1d09e4d46bd605bfc162825af354ac3370179392c7a3f",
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
