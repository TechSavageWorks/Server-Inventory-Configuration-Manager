package main

import "sync/atomic"

// Stricter security (rule 372; James, 2026-12-22: security that adds work,
// clicks or repeated setup is optional and opt in). It is off by default.
// Off, the app works as it did in 3.6.44: a pairing code manages its Target
// Service, pairing an agent keeps its other consoles, scheduled tasks restore
// from an ordinary package, disk chains may span folders and the command line
// needs no administrator prompt. On, each of those takes the stricter 3.6.45
// behavior. A Target Service keeps its own copy of the choice in
// service.json, set when a console starts it.
var strictSecurity atomic.Bool
