//go:build !darwin

package hostwatch

func pidGone(int) bool { return false }
