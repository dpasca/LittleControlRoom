//go:build !darwin && !linux

package browserctl

func processParentAndGroup(int) (int, int, bool) { return 0, 0, false }
