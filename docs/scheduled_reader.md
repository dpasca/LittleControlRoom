# A single read-only operation per manager check

**Offline candidate only.** No production runner, grant, command, setting or
schema migration exists. A recurring check still delivers a prompt with no tool
permissions. A separate one-off command prefix can match additional arguments
and cannot constrain what the program reads or which services it contacts.

## Smallest supported design to build

1. Allow an operator to bind **one reviewed reader** to future occurrences of an
   existing daily schedule. Keep the original schedule and its expiry. Show the
   exact checkout identity, role revision, provider, session, duty, local time,
   zone, first and last slots, fixed query scope, runtime fingerprints and output
   fields. Require separate confirmation. No grant through delegation, a board
   answer, a saved prefix or the schedule itself. No agent-defined executable,
   arguments, environment, URLs, credential names or checkpoints.
2. Use the existing host queue, exact idle target and delivery window. Before
   submission, choose a single execution route for the slot. For a bound slot
   only the host may attempt the read. The session gets a **receipt only** and
   must never receive the original execution request too. A missing, revoked or
   unusable bound reader produces a blocked receipt without fallback. Unbound
   schedules keep their current behavior. Older hosts must refuse bound slots
   before enabling this feature. Draining or canceling the binding is required
   before rollback to a version that cannot enforce it.
3. Recheck the schedule and role using the same store transaction as the claim.
   Verify the exact project, session, authority, privacy, expiry, stop state and
   runtime again at launch. Persist one attempt keyed by schedule ID and UTC slot
   before doing any work. A retry of message delivery may only reuse a saved
   receipt. An interrupted attempt is uncertain and blocks another run until
   reconciled. Never run a backlog or pair a manual retry with a scheduled read.
   Use durable commits for the execution ledger, including across power loss.
4. The only variable input is a validated, offset-bearing checkpoint from a
   trusted prior successful read or an explicitly verified initial baseline.
   Construct the fixed argument vector directly. No shell. Keep any approved
   overlap, fixed searches and receipt-relative searches distinct. Atomically
   record a complete result and advance to its verified coverage boundary.
   On partial results, timeout, malformed output, unexpected identity or scope,
   or access failure, preserve the checkpoint and mark the **read** failed.
   A delivered message and zero matches are both distinct from that failure.
5. Keep an explicit stop independent of the schedule. Revocation, expiry,
   pause, session replacement or authority change must block queued work.
   Cancel an active helper on stop, suppress late results and retain its attempt.
   Resume only within a still-valid approval. A changed scope requires fresh
   confirmation.

## Release blockers

The host needs a protected, independently verified execution environment. Pin
the bytes actually executed, including interpreter, startup hooks, standard
library, imported modules, native libraries and trust store. Hashing a script
and then running it from a writable checkout leaves a replacement race.
Package versions and local installation records alone cannot establish trust.

A restricted service must enforce one noninteractive credential lookup, a
fixed refresh destination and an allowlist of metadata operations including
methods, paths, query fields and response fields. Refuse redirects, alternate
accounts, broader queries, new consent and sign-in. Never hand credentials to
a model. A general process launcher or an unrestricted interpreter would leave
other destinations and data accessible. Keep access off until containment can
be independently demonstrated with deny tests and the normal system approvals.

Use bounded capture, a strict schema with only approved counts and fixed error
codes, and no raw service response, stderr or private identifiers in logs or
prompts. Reject extra or duplicate keys and inconsistent exit status. Before
rollout prove that an older binary, a stopped session, a manual retry or a
power loss cannot cause a second read.

## Offline evidence

Run `go test ./internal/store -run '^TestManager(Reader|Schedule)' -count=1`.
The fixture in `manager_reader_test.go` uses the real store, daily tick,
delivery claim and occurrence validation with temporary SQLite tables and
synthetic inputs. It models separate approval, runtime drift, date bounds,
a failed check, competing claims and a delivery retry after database reopen.
The fake reader has only a typed count or failure. It cannot start a process.
The test does not prove macOS containment, trusted runtime provenance, output
parsing, power-loss durability or actual third-party access.
