// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.150",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "43d21224870c28cecda6c2fddb3bc305d30eed4a68160ffb4bfab8edeb0ef1e0",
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
   "sha256": "5b0d1b6b7ac793da583a51d3a0200b794505aa88da39f2d6637e79f24c8f6f59",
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
   "sha256": "992f33b8ef87b051089a18e153879d1d061dbb6ebb996d165c0ce0dd6b184cbe",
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
   "sha256": "e26fa69bf17304c34ee5fd293b103bb904982d5a59a0bf8cd27c61c70c8117a8",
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
   "sha256": "519e52665cf1c04158739085ea2a409095d061169d0530dad8841f87cbd30bbc",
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
   "sha256": "737af0886fd78ddbd59ce109b9ab0ae41548d4f2bf253f190af972459e1f3741",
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
   "sha256": "43efe18ee3d63b6d8731eab752f1a411ad214d1985b7a02241373306a44f7134",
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
   "sha256": "62c4628b702338afc4d9e55e62e907bb3997441c4deaab7f72dfaae2938f4535",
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
   "sha256": "aee02fe7bc8b209e04b6be9637c9136d1c1902e98d24eacfee6402a3a2e1edf4",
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
   "sha256": "461bf5075ca8106f9916ad5477c43df3a0f4ea3b74a99c53b9e491a712824b59",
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
   "sha256": "d9d91c01b00320ce1c2929775fea02a1d89144ca438927cb5c2d85e4fc97e924",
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
   "sha256": "41e89a0b9b445679432f8fa465cdf9ead3ee35ffb7a09377d1e846ad5ec7e6aa",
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
   "sha256": "8b2b7d4fb23c3a42c62660e86691de51df04014652e7df625a00435c51d3b963",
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
   "sha256": "e034d277bc3bbc7def8fad6d4f540f9679ae7195dca25db369ff1dd41ca08527",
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
     77.6
    ],
    [
     4.7,
     90.6
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Build & Move → + New migration",
   "sha256": "16c81441bc093198b764ca2948074121c875aa8127c1a943087b184b031877df",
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
   "sha256": "0aa3339565c42d30a60ffde3cf2fcd8be481409dfde369e4c7375da34f70ad95",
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
   "sha256": "dfdad96e2036371cf007aee8a2b198efdeda3038d4b075895d0df834f2212191",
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
   "sha256": "8235542927ba8e0795f5c0b47bbfb5b9f947f8176883acc62fee6e728eea7b3b",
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
   "sha256": "9256966338e14ba2738dc4319d75a9c3f58fdd43d4e24748b65e4a50330a99ed",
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
   "sha256": "6d160546860e80b28b5b4608fd363aa449345a3ac575e7ebba268a4984ce008b",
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
   "sha256": "cfad4788f124fd65ef1099f042fc9cad9ea2aba9ee5b30247bbb866466a7c437",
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
   "sha256": "b17a46a2373e7690bfaab7e61d4cfb2ab6d0e60699491f0fea247741002ebd69",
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
   "sha256": "3cc412be9a52b24390d266079fd2d0f31a6e1868afdc2770180173246ced7c76",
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
   "sha256": "609f7dfe6943683ecaa5ecc3f89b328aeb0c2bcbaa1526590dd91af7d7dfca70",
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
   "sha256": "354528bcc5a455588aa686dc240783fbfbded80c59ef3b8f8f199088df1ef619",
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
   "sha256": "e8f020ed3355ced18f7493b0f5b4a186e78364eedaad149f83b20ae5ce89588f",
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
   "sha256": "d58683948ae89980401982df36815c9c456a85e3236002d8fd8271f0e49700d6",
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
   "sha256": "ea1a7b7f3d484df1d934d0e2908c30b3c6dbaf4ebd7efe17a5ab6c02296aef73",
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
   "sha256": "2943bf5eb94e7ee9c650610f38b88a461c1bd66cf01f814d59a411983fdf8cc7",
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
   "sha256": "e35e73bc7c67037f25151995e209d791dd834659bdf6181ddaf2994788a017a1",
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
   "sha256": "c1d3d560fb22cb51f5e2eb7295509d5786d3ac8c86ce82652c0fabc181691ba5",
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
   "sha256": "fcd2dc0a13eefc89a927a5bd68d88fbc45369f979df2f5014491868e96ca260c",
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
   "sha256": "41b2f414a0116dda97f33f4e3cabd861d1291b2ade314b0887226040565fd71f",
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
   "sha256": "88f3404669fc03f96f7d3be00a664affeccfd1b7c5ff87b51b702293c758872f",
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
   "sha256": "da6f0fb818809c0b945a79d2852850f13f2caf2bb14ee493f7d081dd436dc28c",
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
   "sha256": "804cd18e0e2b8f25dbbe07b029e7b8d8d8c704f7b7bb3daaa89e1c1a828a9830",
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
   "sha256": "b790c4da4a07928d20273f721f1ae4c85c6b0fb55002518f1ec48d364b4a2ad1",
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
   "sha256": "f8a1e893fc7b8eeec34f285463bff616d44bd06df12948990de4137e3087d78f",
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
   "sha256": "065ee685b98c317ce6374dd9ecfc6364248031b1e25b5968e114fe78901fbe00",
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
   "sha256": "6851dfc23e6613decd29d6442288ee8c6362643213edf5c792db81c620ed2d0f",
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
   "sha256": "de55d19faf1c96b923e61fa6d58e01a13b3e3bfb2fcbac51964cb5172a3a11a0",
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
   "sha256": "7fc3edcd3f9eb5b75d60c2a3f66539461e63ab78b14241a90e9b723d6d8bc254",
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
   "sha256": "432b909b221e96ee2a2c93ca873b2e4b6a7d0447ce0bfa29b478f5736ef5d1fa",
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
   "sha256": "bcaabbae6ae6f9a3699c1ac0b87166e64dd70a368f9f68e16aa1e74b61687753",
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
   "sha256": "aaebe5e55bd6c1a1ca24560351e0abfd85c14788b0da0e5641e4f8c0b35c2a39",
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
   "sha256": "779ded07d12478c79517cab314979a9160de76b5e1147fc0b02ae8dc55f34d1b",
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
   "sha256": "d3a5e024a10971f3f8755a8e1544c0f3d0395e7c8ba751b8ade92cc20b1ee191",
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
   "sha256": "1d87ad4cf65b44ed72cc445657df8a2b929bc06a238a2e751d4ed890a544b097",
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
