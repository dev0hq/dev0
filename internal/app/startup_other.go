//go:build !windows

package app

func SetLaunchAtStartup(_ bool) error { return nil }
