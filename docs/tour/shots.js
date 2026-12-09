// Written by scripts/capture_tour.cjs: the screen each tour screenshot shows and where its pins sit (percent of the image).
window.TOUR_SHOTS = {
 "version": "3.5.44",
 "width": 1440,
 "height": 900,
 "shots": {
  "this-server": {
   "screen": "Discovery → Servers",
   "sha256": "97c03d85fb28f3967ff07f7671a3de2a09d17ba0b602b0ccd735c177e7f6a872",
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
     3.9,
     15.3
    ],
    [
     39.5,
     25
    ],
    [
     39.5,
     38.2
    ],
    [
     45.2,
     46.1
    ],
    [
     40.3,
     57.4
    ],
    [
     93.3,
     93.4
    ]
   ]
  },
  "server-report": {
   "screen": "Server report (HTML, also Word and text)",
   "sha256": "292eb9ea839eabaf2fdcd40ac97fe940a2d747c6ae6a68c370949c186c03f2b3",
   "selectors": [
    ".profile-card",
    ".health-card",
    ".metric-has-link",
    ".attention",
    "#report-search-input"
   ],
   "pins": [
    [
     22.5,
     31.6
    ],
    [
     71.5,
     31.6
    ],
    [
     22.5,
     79
    ],
    [
     22.5,
     89.9
    ],
    [
     76.1,
     5.9
    ]
   ]
  },
  "restore-package": {
   "screen": "Restore",
   "sha256": "ef33af47ffc74d1162c4a3a76cf38448b104db0fcbe58f6b403290b0e00bdb75",
   "selectors": [
    "#restoreWhat",
    "#restoreMismatch",
    "#restoreIntegrityNotice",
    "#restoreChanges",
    "#restoreReviewButton"
   ],
   "pins": [
    [
     4.9,
     31.2
    ],
    [
     4.9,
     53.8
    ],
    [
     4.9,
     58.2
    ],
    [
     5.6,
     72.3
    ],
    [
     93.4,
     93.4
    ]
   ]
  },
  "restore-live": {
   "screen": "Restore",
   "sha256": "11fff1e89fd841edaa1e399e57a2417f886287773599eaa66a0572f60be6286d",
   "selectors": [
    "#rlOld",
    "#rlLook",
    "#restoreCats",
    "#rlRead"
   ],
   "pins": [
    [
     5.6,
     26.3
    ],
    [
     4.9,
     34.1
    ],
    [
     5.6,
     45.3
    ],
    [
     4.9,
     65.7
    ]
   ]
  },
  "vmware-host": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "f17660eff7c649088e4953246ae37e68b229274df6e30159cb5d77649862c1a7",
   "selectors": [
    "#vmInvTree",
    "#vmObjTabs",
    "#vmDrawerBody",
    "#vmTargetSelect"
   ],
   "pins": [
    [
     21.8,
     68
    ],
    [
     40.9,
     63.5
    ],
    [
     40.1,
     67.9
    ],
    [
     42.1,
     13.6
    ]
   ]
  },
  "vmware-vm": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "daa443f493ddfffc31a43cd1d0d39c853be1e69aa48f13afaf5c59235ba7826c",
   "selectors": [
    "#vmDrawerTitle",
    "#vmObjTabs",
    "#vmMoveLinkButton"
   ],
   "pins": [
    [
     41.7,
     57.7
    ],
    [
     40.9,
     63.5
    ],
    [
     70.2,
     57.7
    ]
   ]
  },
  "vmware-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "33e8f7a152a0f7f445befd7c7330b9488cf621f485f194f8b2730de946daf7d1",
   "selectors": [
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts",
    "#hvuStatus"
   ],
   "pins": [
    [
     40.9,
     33.6
    ],
    [
     40.9,
     57.7
    ],
    [
     40.9,
     29.5
    ]
   ]
  },
  "hyperv-utilization": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "24cc0c6f24137b4d14e66e9e33786ec30f851e341ab4c89a6aba6330dc563243",
   "selectors": [
    "#vmConnTabs [data-conn-server]:not([aria-selected=\"true\"])",
    "#hvuData [data-hvu-tile=\"cpu\"]",
    "#hvuHosts"
   ],
   "pins": [
    [
     27,
     18
    ],
    [
     40.9,
     69.5
    ],
    [
     40.9,
     93.6
    ]
   ]
  },
  "recorded-hosts": {
   "screen": "Discovery → Discovered systems",
   "sha256": "19f8bb8a9409402e5852c9dd27d3adfbcbab077bd5da6ada0f958ecc66ad7eaf",
   "selectors": [
    "#haTiles [data-ha-filter=\"removed\"]",
    "#haSearch",
    "#haDetail"
   ],
   "pins": [
    [
     50,
     19.7
    ],
    [
     21.7,
     27.7
    ],
    [
     20.8,
     63.9
    ]
   ]
  },
  "directory": {
   "screen": "Discovery → Directory and Exchange",
   "sha256": "97b811520e7b10153637978fac4ed9a44644ab2432c6313dc826ff4d2fe7b7e1",
   "selectors": [
    "#dxAddAD",
    "#dxTiles",
    "#dxTable"
   ],
   "pins": [
    [
     21.7,
     26
    ],
    [
     21.7,
     20.6
    ],
    [
     21.8,
     33.1
    ]
   ]
  },
  "vmware-readiness": {
   "screen": "Discovery → VMware and Hyper-V",
   "sha256": "6267469325d26d71064bbd1c2fe4328bca273d5669de4f70cf4ef7b4ae6342b2",
   "selectors": [
    "#vmCountBlocked",
    "#vmNwScopeButton",
    "#vmOpenReportDocx",
    "#vmListBulk",
    "#vmTableBody td.vm-reasons"
   ],
   "pins": [
    [
     38.8,
     20.5
    ],
    [
     57.8,
     30.1
    ],
    [
     80.2,
     30.1
    ],
    [
     40.9,
     45.7
    ],
    [
     79.5,
     61.7
    ]
   ]
  },
  "vmware-report": {
   "screen": "Readiness report (HTML, also Word and PDF)",
   "sha256": "9e75022a3e84dc264c67fd0f81b29c7fb0af06421cf3519e421cc50a7cba6163",
   "selectors": [
    "nav.side",
    ".tile",
    "h3@@Readiness by target"
   ],
   "pins": [
    [
     2.8,
     10.5
    ],
    [
     24.4,
     35.4
    ],
    [
     25.6,
     51.5
    ]
   ]
  },
  "new-migration": {
   "screen": "Migration and replication → New migration",
   "sha256": "8b703eda1037249fc08ae874874b5fa4d123451fb1775774a327670bd874b14d",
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
     21.7,
     18.8
    ],
    [
     21.7,
     29.4
    ],
    [
     21.7,
     38.6
    ],
    [
     21.7,
     77.6
    ],
    [
     21.8,
     96.5
    ],
    [
     96.2,
     92.8
    ]
   ]
  },
  "new-migration-how": {
   "screen": "Migration and replication → New migration",
   "sha256": "f505ccda78e71fa6fad0bc87ae2bd74ce44ead4d5919b4934ef174ef1b7c852f",
   "selectors": [
    "#nwStepper",
    "[data-nw-method]",
    "#nwMarkSource",
    "#nwFixUp",
    "#nwGaUser"
   ],
   "pins": [
    [
     21.7,
     18.8
    ],
    [
     21.7,
     8.1
    ],
    [
     19.5,
     55.5
    ],
    [
     19.5,
     67.1
    ],
    [
     21.7,
     86.8
    ]
   ]
  },
  "new-migration-review": {
   "screen": "Migration and replication → New migration",
   "sha256": "aa7cbdbe265233fef028d5369f929c2843c130643f35381732d8c93b907eb2dd",
   "selectors": [
    "#nwStep h3, #nwStep h2",
    "#nwStep *@@Checks",
    "#pfNwPanel",
    "#nwConfirmTick"
   ],
   "pins": [
    [
     21.7,
     22.8
    ],
    [
     21.7,
     45.2
    ],
    [
     21.7,
     82.8
    ],
    [
     19.5,
     90.6
    ]
   ]
  },
  "new-migration-status": {
   "screen": "Migration and replication → New migration",
   "sha256": "64df3967e825c0bae2ba3d29af288c636257d8b7ed716d8a70b0c4b3916fd280",
   "selectors": [
    "#nwStepper",
    "#nwStep .vm-tile, #nwStep [data-nw-filter]",
    "#nwStep [data-nw-wave], #nwStep [data-nw-pickwave]",
    "#nwStep table, #nwStep .mp-rows",
    "#nwStep button@@Open in All servers",
    "#nwCutOpen"
   ],
   "pins": [
    [
     21.7,
     18.8
    ],
    [
     21.7,
     28.5
    ],
    [
     30.6,
     35.7
    ],
    [
     21.8,
     40.2
    ],
    [
     75.3,
     23.4
    ],
    [
     31.9,
     80.8
    ]
   ]
  },
  "migration-plans": {
   "screen": "Migration and replication → Migration plans",
   "sha256": "5beed8282731123eb9c0ef51313d0c6d2aee22cafb557c52311f60c81704d5d0",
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
     21.7,
     26.4
    ],
    [
     21.7,
     33.9
    ],
    [
     38,
     50.9
    ],
    [
     79.9,
     50.9
    ],
    [
     21.7,
     80.5
    ],
    [
     85.5,
     84.8
    ]
   ]
  },
  "migration-plans-waves": {
   "screen": "Migration and replication → Migration plans",
   "sha256": "4ee8b8cc1de27ecfe0c3ddac58faca91144d53afa212c9dafc7971927f7d42d1",
   "selectors": [
    "#mpGoTitle",
    "#mpGoPills [data-mp-gopill]",
    "#mpCutOpen"
   ],
   "pins": [
    [
     74.9,
     43.8
    ],
    [
     81.7,
     43.8
    ],
    [
     60,
     93.2
    ]
   ]
  },
  "plan-rolling": {
   "screen": "Migration and replication → Plan and runbook",
   "sha256": "0142702e25623d4b8fc47a6be1870e15e669d33bac66a98554bd76f551942381",
   "selectors": [
    "#vmCapAuto",
    "#vmSuggestStages",
    "#vmStages select",
    "#vmStages *@@VMware hosts left once",
    "#vmStages *@@Hyper-V nodes after the wave"
   ],
   "pins": [
    [
     20.2,
     28.3
    ],
    [
     22.5,
     50.2
    ],
    [
     37.1,
     56.5
    ],
    [
     23.4,
     61
    ],
    [
     61.8,
     61
    ]
   ]
  },
  "hvbuild": {
   "screen": "Migration and replication → Build Hyper-V hosts",
   "sha256": "ef8118189a498022d900f9f875d97ef0a094e93d655248af8ce2939f9dd63e0b",
   "selectors": [
    "#hbModeNew",
    "#hbModeCluster",
    "#hbUseVmware",
    "#hbBlank"
   ],
   "pins": [
    [
     21.7,
     30.1
    ],
    [
     41.5,
     30.1
    ],
    [
     19.5,
     36.1
    ],
    [
     93.4,
     92.8
    ]
   ]
  },
  "move-vms": {
   "screen": "Migration and replication → Move VMs",
   "sha256": "81482e9c29869ddd7b51cf6083a49692ff82714b746fd5ff00c6278b48b2e639",
   "selectors": [
    "#vmPrepareButton",
    "#vmMove button@@This computer is the Hyper-V host",
    "#vmMovePlanButton",
    "#vmMove button@@Cluster Shared Volume",
    "#vmMoveFolder"
   ],
   "pins": [
    [
     40.9,
     32.9
    ],
    [
     40.9,
     43
    ],
    [
     81.3,
     49.2
    ],
    [
     40.9,
     63.8
    ],
    [
     40.9,
     69.9
    ]
   ]
  },
  "replicate": {
   "screen": "Migration and replication → Replicate servers",
   "sha256": "15e401deade64f28984003b077a87738aed3f0e64ecc102e641ac6ae550942b3",
   "selectors": [
    "#rpSummary",
    "#rpSetupFold",
    "#rpSummary [data-rp-filter=\"alerts\"]",
    "#rpRunbook",
    "#rpAgents .rp-progress-text@@Ready to cut over"
   ],
   "pins": [
    [
     21.7,
     20.6
    ],
    [
     21.7,
     30.4
    ],
    [
     72.8,
     20.6
    ],
    [
     34.8,
     25.7
    ],
    [
     58.9,
     40.6
    ]
   ]
  },
  "sql": {
   "screen": "Migration and replication → Move SQL databases",
   "sha256": "a920ac0e21ffc4bf5673bcd24ae9aac39fe41687888095ae7dbd90f7f2804d43",
   "selectors": [
    "#sqPlans *@@Finance SQL to SQL22",
    "#sqPlans *@@Log shipping",
    "#sqPlans button@@Test",
    "#sqPlans button@@Move the alias now",
    "#sqPlans *@@Created 14 logins",
    "#sqPlans button@@Roll back"
   ],
   "pins": [
    [
     22.5,
     19.1
    ],
    [
     30.2,
     31.1
    ],
    [
     28.8,
     42.5
    ],
    [
     55.2,
     51
    ],
    [
     22.5,
     53.7
    ],
    [
     37,
     46.5
    ]
   ]
  },
  "dc": {
   "screen": "Migration and replication → Move a domain controller",
   "sha256": "cffbeaa17385cef2fe64f87b5b0e3480c0e0887b7822a62957f1f89aef80a997",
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
     23,
     22
    ],
    [
     48.7,
     22
    ],
    [
     74.8,
     22
    ],
    [
     22.5,
     47.8
    ],
    [
     22.5,
     52.3
    ],
    [
     46.3,
     57.7
    ]
   ]
  },
  "shares": {
   "screen": "Migration and replication → Move file shares",
   "sha256": "075e60578dd3fe14e77f8e571ddae75d6b1b834bae93d654637881565ffbc379",
   "selectors": [
    "#migrateParent",
    "#migrateShares input[type=text]",
    "#migrateShares *@@Allow overwrite",
    "#migrateShares *@@Permissions name local accounts",
    "#migrateShares *@@3,821 files"
   ],
   "pins": [
    [
     22.5,
     23.1
    ],
    [
     24.3,
     34.1
    ],
    [
     25.8,
     37.1
    ],
    [
     25.1,
     69.6
    ],
    [
     31.5,
     71.7
    ]
   ]
  },
  "convert": {
   "screen": "Migration and replication → Convert disk images",
   "sha256": "b3df91159fe4cbbfa1c3f1a38f18c466eb6a8903f0f89be57ac22ab7cdfce2dc",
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
     21.1
    ],
    [
     21.7,
     26.7
    ],
    [
     21.7,
     35.6
    ],
    [
     19.7,
     55.6
    ],
    [
     39.2,
     61.8
    ],
    [
     35.2,
     66.5
    ]
   ]
  },
  "all-servers": {
   "screen": "Migration and replication → All jobs and servers",
   "sha256": "02def5ef6565412705cdca89f65f653463565b2714f061c3d2a1ce932b2bbdde",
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
     21.7,
     17.5
    ],
    [
     43.8,
     32.3
    ],
    [
     21.7,
     91
    ],
    [
     58.8,
     44.6
    ],
    [
     40,
     41.6
    ],
    [
     21.7,
     74.5
    ]
   ]
  },
  "rollback": {
   "screen": "Migration and replication → Roll back",
   "sha256": "12399def61c4ec45299356a88bf5926d62e83f8b7bdd411b950a4b174bfd4edd",
   "selectors": [
    "#rbList *@@Can be rolled back",
    "#rbList button@@Roll back",
    "#rbMethod"
   ],
   "pins": [
    [
     29.3,
     26.4
    ],
    [
     37.3,
     26.4
    ],
    [
     29.5,
     33
    ]
   ]
  },
  "rollback-dialog": {
   "screen": "Roll back PRINT01",
   "sha256": "004e25c3baa2e643af0cbfadf0661c4c5636c69d2e540514a31c064975e22020",
   "selectors": [
    "#rbDialogData",
    "#rbDialogSteps",
    "#rbTurnOff",
    "#rbConfirmTick"
   ],
   "pins": [
    [
     31.5,
     34
    ],
    [
     31.5,
     43.8
    ],
    [
     29.2,
     56.8
    ],
    [
     29.2,
     64.3
    ]
   ]
  },
  "console": {
   "screen": "VM consoles",
   "sha256": "4f0059b4871fd31b1db8c34548eb7fa30ce9724ca1194912a05e077dc0ee2d3c",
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
     6.5
    ],
    [
     20.5,
     6.5
    ],
    [
     26.4,
     6.5
    ],
    [
     30.1,
     6.5
    ],
    [
     46,
     6.5
    ],
    [
     57.5,
     6.5
    ]
   ]
  },
  "settings-production": {
   "screen": "Help → Settings",
   "sha256": "5974b532f5f727c9309750b6fc60d2c214c61c0a7bc4b9602af68e816f61b497",
   "selectors": [
    "#pgReservePct",
    "#pgStopPct",
    "#pgMaxCopies",
    "#pgBizMbps"
   ],
   "pins": [
    [
     25.2,
     16.4
    ],
    [
     25.2,
     24.4
    ],
    [
     53.1,
     24.4
    ],
    [
     25.2,
     44.9
    ]
   ]
  },
  "about": {
   "screen": "Help → About and updates",
   "sha256": "a150306672f3f76e53878b5f67aeb58d791230c3ab21cf60ce46c15341dbb17c",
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
