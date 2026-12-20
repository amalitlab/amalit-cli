package team

// duplicateCensusNeedsProc is why a duplicate-agent sweep test skips off Linux (the macOS test boundary,
// hadron-cli#3848): hostpoller.ScanWorktreeAgents reads /proc for each process's cwd, argv and start time,
// and where there is no /proc it reports no agents by design (detection degrades, never the report). The
// fixtures read /proc/<pid>/stat for the launch anchors too.
const duplicateCensusNeedsProc = "the duplicate-agent census reads /proc, and reports no agents without it"
