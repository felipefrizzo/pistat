//go:build !linux

package collector

func clockTicks() int64 { return 100 }
