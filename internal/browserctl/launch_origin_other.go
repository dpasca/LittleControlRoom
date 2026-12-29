//go:build !darwin

package browserctl

import "time"

func managedProcessStart(int) time.Time { return time.Time{} }

// Foreign locks remain protected without a local launch identity.
func localLaunchOrigin(string) string { return "" }

func matchesGuardedProcess(managedBrowserLaunchOwner) bool { return false }
