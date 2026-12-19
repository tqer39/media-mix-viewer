//go:build !linux && !darwin && !windows

package httpapi

func freeBytes(string) *uint64 { return nil }
