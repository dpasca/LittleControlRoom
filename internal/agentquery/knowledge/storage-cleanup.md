# Disk pressure and disposable worktree outputs

Before a heavy build, download, export, or test batch, check the free space on
the output filesystem. Use `df -h .` for the checkout and check the temp or
cache filesystem too if the job uses a different volume. Before dispatching
to a remote runner, check physical free space there on each destination volume
and record who owns its outputs. Estimate peak concurrent scratch, including
input copies, build caches, packaging, test fixtures, and the final artifacts
before upload finishes. Leave headroom for other jobs and the OS. If the peak
will not fit, cap concurrency, use a smaller batch, or defer the job. Treat the
host's hard-stop warning as a stop for new heavy jobs.

Put reproducible output in the repository's designated build directory. Keep
logs or artifacts that matter out of disposable paths. Archive retained output
to Dropbox when available and hash-check the remote copy before deleting the
local intermediate. Verify the receiving location and expected artifact list
or hashes before reclaiming intermediates. Remove owned, reproducible scratch
as soon as the job finishes or is dropped. If recursive removal is blocked, use the build tool's cleanup or
delete the explicit files and then their empty directories. Report the paths,
size, reason, owner, and retry trigger for any exception retained at closeout.

## Host policy

The LCR TUI samples physically available blocks on the database, temporary,
cache, provider, configured project-root, and approved worktree volumes that
it can read. Low headroom starts below the existing cleanup threshold
(the lower of 40 GiB and 10%). The advisory hard stop starts below the lower
of 5 GiB and a quarter of the low threshold. Each level logs once per volume
until the existing recovery target is reached (the lower of 60 GiB and 15%).
The footer links to Storage and identifies approved workspace candidates when
known. This check covers the local host. Directors check remote runners before
dispatch.

Automatic reclaim checks the database filesystem and worktrees covered by the
operator's `storage-cleanup.toml`. It reclaims only approved,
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
