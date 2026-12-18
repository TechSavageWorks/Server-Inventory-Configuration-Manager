// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.14",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "11b95dd790482e135a6bc5cb5e15e5c556ecc238100e93f76262f0ee86a09808",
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
   "sha256": "d16fa3c5e8e9a39cdba94b21d8d74003bd550da9c981bbeb91b8d0d3b471de3f",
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
   "screen": "Migrations → Restore & move roles",
   "sha256": "11d87ead710cb34935bda854b198d2aad2702d2dc23666c6d57702be116cc546",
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
     47.3
    ],
    [
     7,
     51.7
    ],
    [
     7.6,
     66.6
    ],
    [
     93.6,
     93.6
    ]
   ]
  },
  "restore-live": {
   "screen": "Migrations → Restore & move roles",
   "sha256": "b7ddf8064a1d5757fa36e1739247e12c76d621d7d1cfb06895e52e77813bb067",
   "selectors": [
    "#rlOld",
    "#rlLook",
    "#restoreCats",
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
     7.6,
     37.9
    ],
    [
     7,
     58.7
    ]
   ]
  },
  "vmware-host": {
   "screen": "Discovery → Virtualization Platforms",
   "sha256": "59632ef3a37ab69ef5aa2f29632186d88c9068be4e59ada5032803d04c4381d9",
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
   "sha256": "e5e7d0b6cdf2a1937f2cfd4b82121b1a7a328f20cd9175e09f26c7e4aa4d0c95",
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
   "sha256": "c4900fec69cb58bf8b7ebb7a8e252ac6caeb4b065bf4bc10f9a9a4bccbcd8068",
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
   "sha256": "0d3f120667d0c8d7f3dff594d70368f303f813af954ee8c503021432d0956873",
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
   "sha256": "44bbd598c899444bee7b70999d06cd8725caacad8fc7bcf51ce47487b993e025",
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
   "sha256": "346e0ac4e956e06dae7e982e2715178b887b6228b9f4564bb95cc44d680c8d56",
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
   "sha256": "92452b26512ea63de87ec7ff9b28108374e4dfca072a7868372e9befb0f508e2",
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
     89.5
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
   "screen": "Migrations → + New migration",
   "sha256": "fefae14a19f5de4b91e2f120a50def5d8ef280ff43cbc6987c46f6b70a140891",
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
     12.4
    ],
    [
     7,
     22.4
    ],
    [
     7,
     40.5
    ],
    [
     7,
     75.1
    ],
    [
     7,
     94
    ],
    [
     97,
     94
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migrations → + New migration",
   "sha256": "44add227acc540eb7ab45f553fee4c0f25fb715ec313c2338893033073e05b82",
   "selectors": [
    "#nwStepper",
    "[data-nw-method]",
    "#nwMarkSource",
    "#nwFixUp",
    "#nwGaUser"
   ],
   "pins": [
    [
     7,
     12.1
    ],
    [
     7,
     1.5
    ],
    [
     4.7,
     52.6
    ],
    [
     4.7,
     65.4
    ],
    [
     7,
     81.8
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migrations → + New migration",
   "sha256": "c2d87deda0632f71a9c69488f7b200455c511992fdfaa37d88c184ee94c36418",
   "selectors": [
    "#nwStep h3, #nwStep h2",
    "#nwStep *@@Checks",
    "#pfNwPanel",
    "#nwConfirmTick"
   ],
   "pins": [
    [
     7,
     16.1
    ],
    [
     7,
     36.8
    ],
    [
     7,
     73.8
    ],
    [
     4.7,
     82.2
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migrations → + New migration",
   "sha256": "57b92a2c4b30d786f104f93b69e07c0bd00411fda03c6b351b446a42a2af0770",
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
     7,
     12.1
    ],
    [
     7,
     21.2
    ],
    [
     15.9,
     28.3
    ],
    [
     7,
     32.8
    ],
    [
     78.1,
     16.4
    ],
    [
     17.3,
     69.8
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migrations → Plans",
   "sha256": "f96bccb53d3e0c929cfcdd612021350b7d0941901b085082f5464ae1e27e4ca8",
   "selectors": [
    "#mpPlanPick",
    "#mpDetailSettings",
    "#mpSummary",
    "#mpGoBar",
    "#mpCutoverButton"
   ],
   "pins": [
    [
     24.5,
     16.7
    ],
    [
     22.4,
     24.5
    ],
    [
     22.4,
     32
    ],
    [
     72.9,
     37.1
    ],
    [
     77.3,
     22.1
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migrations → Runbook and network map",
   "sha256": "600d83a598a292d17dfb344605e141952ee74b6d39aadaf2207c907737406c6b",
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
   "screen": "Migrations → Build Hyper-V hosts",
   "sha256": "990e991ce0b033812883102193b2974848538790c40ace2478951b04bbc4bf8a",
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
   "screen": "Migrations → Move VMs",
   "sha256": "3521df9abc6be6699e3475d19ea66248aebaf71f11f8fbd26e2130d56c4cb939",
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
     41.4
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
   "screen": "Migrations → Replicate servers",
   "sha256": "2b7cd15eadcb69726735cf788086dde07a696e4528548e59a18bced69587c75c",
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
     62.3,
     27.5
    ]
   ]
  },
  "reconnect-windows": {
   "screen": "Migrations → Replicate servers",
   "sha256": "221a7a50a31774f8d3f752ba09d5abbd39ebc31bf8978908efd969d155fbfa9c",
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
   "sha256": "4f8a8fbf2d3497dfc810f7cc036cf026c313e3c346238e1c4f83dd49a54a97c9",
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
   "sha256": "9cf726d5e5df3e0e9d37558c9b21f8ccdd5c6719c8c16b21e401c33e470ef875",
   "selectors": [
    "#rpCutLiveText",
    "#rpCutShutdown",
    "#rpCutRehearse"
   ],
   "pins": [
    [
     11.6,
     12.3
    ],
    [
     5.6,
     21.6
    ],
    [
     5.6,
     76.4
    ]
   ],
   "clip": {
    "x": 451,
    "y": 244,
    "width": 538,
    "height": 269
   }
  },
  "verify-checks": {
   "screen": "Change SQL01 to HV01",
   "sha256": "4c0ec2482dbdd3875afcc62e6dcfe6458bb9aa2b3041a4aa27e9368922b64c9b",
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
   "sha256": "ad8ee2b928ed7cd3c78b4f07ffbe023c96c8d3e7feb8e7f7e576d23fc2e62750",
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
     91.2,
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
   "sha256": "33c9cf5382d89b6403a43fae4e29e076d8e4cd4ca0e35552aa86ee3e3044006c",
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
   "sha256": "2d4684cba90382eb28e15ac093b14e69d5c7e04933f5b54f66c45292073289a0",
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
   "sha256": "ce4b3c0304fcacba643736958fe6015683208f50e9167b176b5e726f3e1ad084",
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
   "sha256": "558cc4eb63be4c7cd284692c05f98e66ec64a0cfb955e02c1f7c82659e9d832b",
   "selectors": [
    "#vrBody .vr-guide",
    "#vrBody .vr-check",
    "#vrBody button@@Verify services"
   ],
   "pins": [
    [
     11.8,
     47.7
    ],
    [
     11.8,
     66.4
    ],
    [
     84.4,
     81.5
    ]
   ],
   "clip": {
    "x": 298,
    "y": 118,
    "width": 844,
    "height": 664
   }
  },
  "verify-trends": {
   "screen": "Verification → Trends",
   "sha256": "ed6a7758558e1a31c9f2d1fa89a0954f0eebb72d5dea61ac5ea70bc840262e41",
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
   "sha256": "cd669b95d28dce39ff15d656b10cc1bda9cedf80f10e146b0a867b4e94bb639e",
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
   "sha256": "1ba455ff3666f8f11be7d699df9e7cd056b35b7ce9d7603db359633353dc8d5e",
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
   "sha256": "1c5e3a99309c695ee1d84ec18514383b50369fc5c7227a6ad5987750a2bdea85",
   "selectors": [
    "#nrpContent summary",
    "#nrpConfirm",
    "#nrpAccept",
    "#nrpNext"
   ],
   "pins": [
    [
     10.6,
     62
    ],
    [
     10.6,
     72.7
    ],
    [
     6.6,
     79.6
    ],
    [
     84.9,
     91.8
    ]
   ],
   "clip": {
    "x": 318,
    "y": 149,
    "width": 804,
    "height": 602
   }
  },
  "simulator": {
   "screen": "Practice migration → A customer just placed order #102",
   "sha256": "a8c22470d9dc160734bdba05c6f265f1cb6da320fba2b5179642bdc28df78a45",
   "selectors": [
    "practice >> [data-action=\"read-original\"]",
    "practice >> [data-action=\"read-copy\"]",
    "practice >> [data-action=\"try-client\"]",
    "practice >> [data-action=\"return\"]"
   ],
   "pins": [
    [
     34.3,
     26.1
    ],
    [
     91.7,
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
   "sha256": "68534eda50b51440bb613160746e2e707f10cb20b860c1d9b41c68f84ca3773e",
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
     70.8,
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
   "sha256": "1db27359af943af8d0b064ccc2ee9a98451e455919ac2f8f0c749ad89aac09f1",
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
     63.8
    ],
    [
     68.4,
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
   "sha256": "a7282e34cc27fd05c080bbbba10dfeea201bfbfcc067d6741f4459d772095ac8",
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
     50.3,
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
   "sha256": "e743c593b162920ec5645c97647524194fba2c7ca2361a36c0704aa74617dc14",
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
   "sha256": "ba26830eb7e34425fb36ddde6af41be2b1b822f5f2f5c8a3ac6fc903df5ac007",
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
   "sha256": "4027e70a84af9e066bf0858b31c91c33076f11519bcf149d9eab34b22a6e76a5",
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
   "sha256": "774b5bf4a6c1d32c53ea13ae9ca2484ade1dadad8fbc9d6374085403515f1b09",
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
   "sha256": "e405e8c83329f660523f475f3502a9a06007b4ee0a797d09d22489238d4c51c2",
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
   "sha256": "f153d26b497949cd3a7a3f79c4043c7c46bce9f5e9aca10cd04583a24b2b9f7e",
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
  "extend-drive-aligned": {
   "screen": "Extend Windows drive",
   "sha256": "b4c2426984a3fdb0f2ad65c47f6da3e926e39c7cd056b91c78101cedc70475a1",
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
   "screen": "Migrations → Move SQL databases",
   "sha256": "be943c02ea874433395c286b0738eb1a202a19b6325161c29214d7b6bc676304",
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
     79.5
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
     97.2
    ]
   ]
  },
  "dc": {
   "screen": "Migrations → Domain controllers",
   "sha256": "4445f40eac77bf4b21e953c5f0a9d064dc0b99c901b9ea205f71573838338a6c",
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
     17.7,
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
   "screen": "Migrations → Files & shares",
   "sha256": "fc5ed25a1e1343281a24a388716cdab0046d7e3ac535b45c82ee467d8587fc89",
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
   "screen": "Migrations → Convert disk images",
   "sha256": "f2b24316853d41eb5259aee95c259e3d6e9138b9040fffd1a87c94647e97d489",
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
     24.5,
     52
    ],
    [
     20.5,
     56.8
    ]
   ]
  },
  "all-servers": {
   "screen": "Migrations → Plans",
   "sha256": "7d30047b4ee1b96d13d80c1e59b327185fdae0015be038884819a48c1d1ee891",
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
     36.6,
     26.8
    ],
    [
     35.6,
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
   "sha256": "bfaed599be6dc87924a33a74b3d3e1ea1f417a426ae1000ed29f0dfedd70aa71",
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
   "sha256": "8579c19295a2ee7ccc2d7a87f56100bed47a4263063b0f9f7a134dac64e463cd",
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
   "sha256": "707a90a0f2ef2ff1ead687c2ffb4225065f5a66bce979edba26dbdff75fe2bc0",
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
   "sha256": "b9c2700ba3ba131882c3722b6ccfbdaa2978438540c28b890811ae3550219639",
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
   "screen": "Migrations → Roll back",
   "sha256": "9e0646869fef910fbb82eaff51dd6934ef25549736fda2af6c2f4a44c6541b0a",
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
   "sha256": "1963063fd2afc8e8ab2cc3c32671963081da530f771a1b152dfbceb82330e96c",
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
   "sha256": "79e1be384c8167701fac8af5873b4d52e68c25a93ca92603898b44eebc974566",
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
   "sha256": "5eaf9fceb273a8970684dfde66d6400634bad9cfab5230d83ec9b05273dba7e5",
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
   "sha256": "7230e8cca8d20225bc21e3a750fac7f08b247a2db29bf2d3565383b6804df8f0",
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
     54.6
    ],
    [
     35.7,
     58
    ]
   ]
  }
 }
};
