// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.6.1",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "b083e155e1db58e7b856db83d36587bc0e1256d45442f3615e4f26a271bd6769",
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
   "sha256": "b6af3afc238eef9fc52d3e8b07e146c8018493f0b1fbf0aa46b1fa2ff36031cd",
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
   "sha256": "8c43ad895c15a9a10e578ac2d5013672ba60c680a0a01174b51a7485caa46d80",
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
   "sha256": "37ba42dd7fed5a44885325ac11fec632e991edfd69b56a5b16803116bf9e606b",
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
   "sha256": "e1ee9f6b5e10a95ca0b3cb686f80284e10d6bd7f93cc660a62c4f32495b00147",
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
   "sha256": "ef5ace03a95e0b1d840b9b22f153d19e3b9a79dac96cba83bc94e91a2deb75f3",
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
   "sha256": "db5a1c6216b90b52b06c6b5720793815a4a64756e65b5c487e7d1bc7a92f326f",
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
   "sha256": "dad93ab63581fc85f901330b1ecab97f1998eb71f684e97e6ed89ec7b8f2a87f",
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
   "sha256": "b83d41af288471737e1c79ce00d766b50e0e173cd33b7c8e6ca4f8e7af86cef2",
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
   "sha256": "7a071ebb6c87355f27d355b9be558ec167422acf384f6999145d2fe280d22043",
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
   "sha256": "ef7cfd7c731ee8c95e502e357b30d1367b7f788ae5ce9ea233e2b3139e87f129",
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
   "sha256": "b782baa3fe46856048afa5969a0fe63f672b4cab20fc13ba0ba6587147faaa1b",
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
   "sha256": "4f14128499fad6c80c56d04ed8bca92489bb7f58d01679690a308c95ac7f44ce",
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
   "sha256": "6387ae0b757daa70ff365c2cab2883a2d2d82fbfa745018166fb72aa5c84e8ea",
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
   "sha256": "e296916bf11c0b3e856b1f1a8a7558688e088e60811f9101a5fa1a4c820ae452",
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
     38.2,
     48.9
    ],
    [
     80.1,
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
   "sha256": "1d8bc17efee2bc3dc00109c22f16e463b16059fc99b7d002345d579e14be3e2e",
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
   "sha256": "d05b526af57e718c8766590f0bdea303678d17a3a490c8c5b281a2ebb7473ccb",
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
   "sha256": "bb0663720c98f72e6e365f53e20090b033bf7ac88d7ef939cc0965dcb10f2837",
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
   "sha256": "4503375dc68f0bad529fe85bcbea9c2ce16b72ad505393548bb0e2dc2784686d",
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
   "sha256": "79c1ea88750e0f8b54cc8398d869447945a1317bd08da201b6918159a36609ac",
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
   "sha256": "5a58642aa59964758975132639eb4c2cc4826d3b3dc5cd98108d3e0bbc4eda9e",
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
   "sha256": "0f2ce423c8f14eac306d6ad391d9eed1633bc7639670b668b55976171c75fd74",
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
   "sha256": "b6091ba3b266363224fdb207261f3ce477cae72f132b5906f1e0e77dd8f7e64a",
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
   "sha256": "bfd2d618ff261a82116ce3602f024d88c57cd300fc5858a94d3ecd0a3fcf20d8",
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
   "sha256": "b54b14b7e873038610cde396f59d1f11d9523c13487f2e2069a496226dc72060",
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
   "sha256": "6362f5a26cdafa387d715eaeec7249a8d66be96117577ca49fe4d3684ea32ea8",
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
   "sha256": "4fe81092e4e1964be6969c392f4211909b9e0d7a8e847bb79516bf37bbc12861",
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
   "sha256": "13452c69bec28e62fcfe5bb7d5fb5482a1ee577c107b7101eed4307fda57abd4",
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
   "sha256": "6bbafb480a8a71694121207c6a1dcdb95b698ab6fa60a41580e920d8074249a9",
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
   "sha256": "27163112cc2fd11d894a3a21fa4a69e65efd74af14b9ef1d31a4b57470584e68",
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
   "sha256": "aba137432841b6bcdaaf66055f30f335c5f772b226358d88aca3d9892a761f31",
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
   "sha256": "10f648d36b58d8eb5e8a0fd1a8170324c9c54e7201f56013b32964fbd62c9cd0",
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
   "sha256": "846c1abe9928f1e01b8bee2733363330c5b355155fe40789323f7c5a7f21167a",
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
   "sha256": "3e2f958add785dbad72778b0006f29e6398549f8cc23a2608bab9093d6c98328",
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
   "sha256": "3c2772a2fcc0b69232a19ec2d15405d1b63e7bcc058fa69840dd91ea7b428e89",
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
   "sha256": "8204287def100cd575e748c06682cbbe05a0b40912d2e4d003b82723a6f5cf52",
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
   "sha256": "914f5f6f7bd5f0c5e4d7c709fdcfb4969a940001a8f584dbb528b8605cf38dc8",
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
   "sha256": "914b00b95b82c96fc96cfdb6eabc37c0a83492359065977eef3e1019018bd6f9",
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
   "sha256": "ab49d6bd6f604599cb10dc0365d494d795b80ca8b2095327f69999a229f361d2",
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
   "sha256": "7d9098d00c31ef1b476f622ec3a77499efeca742cad2bde6dff3b2782e4afea9",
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
   "sha256": "1a34a0aeba2d4aa47401810abaecfd14d2dfae764994f4f3c988710c18c78440",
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
   "sha256": "5c5f893146cf18be7175febe7c9db4454656e426a3cbb7eb26c384ceebafac33",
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
   "sha256": "7503dbb3d91030f77c25d922e6bc0fcb002b394e7f68bebddf425c94b44ba56e",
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
   "sha256": "2fbc2e69b635786ec79c1ad0069cc8c93c4f0671d75829df255b5f61627407cb",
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
   "sha256": "aee99e8bde6e60b1d1cd3d82374f8771e5b0a4532a27f09b656c986aaaecc998",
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
   "sha256": "c6c3ab51e366f95f05d5c6b8335c2a325464ab4464c5f85e67211b42f87d1ade",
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
   "sha256": "bd88fe61cec02dedebf1ead3acae5eb219d885afd7b0ef9c576784c5be5c970b",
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
   "sha256": "12b6b60ef3ce45a9918937921cf03d5a5454941f5a693bfa42a0a66efa32ae3e",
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
   "sha256": "0c6be58d7d305775e7a2024a2f1579e5331cb1fd63ac50e16d39961ad364ecd6",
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
   "sha256": "2119d3dcc6beb6e6946bf28257af0067557f2fa2bbc48ed843c03fe75a95b28d",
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
   "sha256": "4dd235d07dcca799b1e1554030f5ff39ce1c638e71525262b944353ec1b2a330",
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
