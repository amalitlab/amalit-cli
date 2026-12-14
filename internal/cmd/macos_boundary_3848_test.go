package cmd

// hostRunNeedsLinux is why a test that drives `team host run` skips off Linux (the macOS test boundary,
// hadron-cli#3848): the run launches every worker through Orca, and the launch pins the agent by pidfd
// (OrcaLaunchPlatformError, cli#2914), so off Linux it refuses before its first request.
const hostRunNeedsLinux = "team host run launches every worker through Orca, which pins the agent by pidfd"
