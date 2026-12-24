# Review with Grok · offline prototype

This is a test-only walkthrough for macOS and Linux. It always reviews the
same synthetic change to `fixture/count.go`. No project selector, provider
registration, login, API client or external Grok executable is involved.

## Try the two steps

1. Inspect the complete simulated request.

   ```sh
   go test ./internal/grokreview -count=1 -v -run '^TestReviewWithGrok$' -args -review-with-grok=preview
   ```

2. Repeat that command with the printed digest in place of `preview`.
   The receipt should identify the empty-input bug, the fake session and
   request, 20 simulated tokens and unknown cost. No paid route is accepted.

The approval binds the synthetic preview and fixture route. One job object
allows one launch. Another explicit invocation creates a separate simulation.
The preview limit is 4 KiB and the response limit is 64 KiB. The runner
executes only the Go test binary, in a private temporary directory with
a private prompt file and an allowlisted environment. The fake CLI checks
the arguments, environment and sole input file. No MCP or tools are wired.

Run `go test ./internal/grokreview -count=1` for the automatic failure and
cancellation checks. Those use the same fake subprocess. The parser accepts
a narrow subset of [headless streaming JSON](https://github.com/xai-org/grok-build/blob/main/crates/codegen/xai-grok-pager/docs/user-guide/14-headless-mode.md).
Error codes and routing evidence are synthetic. Counts come from the final
aggregate only. Missing cost stays unknown. The fixture discards partial
results, thought events and stderr.

## Before any real integration

No subscription eligibility, real CLI compatibility or OS confinement is
established here. A real adapter needs independently verified subscription-only
routing with no paid fallback, explicit consent to disclose the selected
snapshot, isolated authentication, and enforced containment against file,
command, hook, network and MCP access beyond the approved inference.
Rejecting a tool event after execution cannot provide that containment.
Keep real provider use disabled until these properties are verified separately.
