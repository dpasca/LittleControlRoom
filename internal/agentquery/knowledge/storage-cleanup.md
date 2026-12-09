# Disk pressure and disposable worktree outputs

Before a heavy build, download, export, or test batch, check the free space on
the output filesystem. Use `df -h .` for the checkout and check the temp or
cache filesystem too if the job uses a different volume. Estimate the peak
space including temporary copies. When there is little headroom, use an
existing build cache, cap concurrency, or use a smaller batch.

Put reproducible output in the repository's designated build directory. Keep
logs or artifacts that matter out of disposable paths. Archive retained output
to Dropbox when available and hash-check the remote copy before deleting the
local intermediate. Remove scratch you own as soon as the job finishes or is
dropped. If recursive removal is blocked, use the build tool's cleanup or
delete the explicit files and then their empty directories. Report the paths,
size, and reason for any retained local output at closeout.

## Host policy

The running LCR TUI checks the database filesystem and the volumes of worktrees
covered by the operator's `storage-cleanup.toml`. It reclaims only approved,
Git-ignored directories in clean, merged LCR worktrees that have a completed
latest turn assessed as done and have been idle for more than an hour. It
checks ownership, live activity, and open files. An unavailable or inconclusive
`lsof` check blocks deletion. The policy belongs to the operator.

The Storage dialog measures LCR's data directory. LCR retires its closed
stall captures after 30 days. Workspaces and worktree recovery archives are
accounted for in Storage and follow their own retention and approval rules.

For the whole linked checkout, use LCR's `worktree.remove` control for the
exact path. For manual review use `/clean`. If pressure persists, identify the
filesystem, free space, largest retained output, and who owns it. A completed
turn by itself does not authorize deleting another task's files.
