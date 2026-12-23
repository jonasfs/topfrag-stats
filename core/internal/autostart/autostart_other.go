//go:build !windows

package autostart

func systemKey() runKey { return nil }
