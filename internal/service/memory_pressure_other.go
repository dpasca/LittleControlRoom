//go:build !darwin

package service

func HostMemoryPressure() (alert, known bool) { return false, false }
