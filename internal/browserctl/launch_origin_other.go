//go:build !darwin

package browserctl

// Foreign locks remain protected without a local launch identity.
func localLaunchOrigin(string) string { return "" }

func matchesGuardedProcess(managedBrowserLaunchOwner) bool { return false }
