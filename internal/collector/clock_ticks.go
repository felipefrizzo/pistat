package collector

// clockTicks is the host's USER_HZ.
//
// Linux exposes this via sysconf(_SC_CLK_TCK), but golang.org/x/sys only wraps
// that on Solaris. Every Raspberry Pi OS and mainstream distro in current use
// reports 100 — including the Pi 3B+ this was built against — so hardcoding
// avoids cgo without losing correctness for the intended hosts.
func clockTicks() int64 { return 100 }
