# Worker address recovery and transport boundaries Specification

## Purpose

The Worker transport can recover from a narrow network-path failure while keeping Hub identity checks intact. Connection supervision, bulk pacing and terminal-safe reporting bound side effects of transport failures.

## Requirements

### Requirement: Recover the configured Hub address without changing its trust identity

The supported address override SHALL apply only to its named host and preserve the original TLS hostname and port. Its network fallback SHALL follow reachability and network change, while identity mismatch SHALL prevent adopting the fallback.

#### Scenario: Address override matches only the named host and preserves port

- **WHEN** the Worker runs on a platform supporting the configured address override
- **THEN** the dial wrapper uses the chosen address for the matching Hub hostname and preserves the original port.

[Source](../../../internal/hubdial/hubdial.go) · [TestTargetOnlyNamedHostKeepsPort](../../../internal/hubdial/hubdial_test.go)

<!-- transition {"id":"worker-transport-resilience.unchanged-host","from":"worker-transport-resilience.network-configured","to":"worker-transport-resilience.override-current","actor":"worker","event":"configure-address-override","outcome":"configured","entry":true,"expect":{"matchingHostUsesOverride":true,"portPreserved":true,"otherHostUnaffected":true},"source":["code:internal/hubdial/hubdial.go"],"paths":["internal/hubdial/dial_android.go","internal/transport/hubdial_state.go"],"test":"internal/hubdial/hubdial_test.go::TestTargetOnlyNamedHostKeepsPort","via":["test"],"logs":[],"noLog":"The address selector test sends no identity or operation frames."} -->

#### Scenario: Non-Android dial wrapper retains the ordinary transport target

- **WHEN** a platform without Android address-override support creates its dial wrapper
- **THEN** the same caller endpoint reaches the underlying implementation.

[Source](../../../internal/hubdial/dial_other.go) · [TestDialIsTheIdentityOutsideAndroid](../../../internal/hubdial/dial_other_test.go)

<!-- transition {"id":"worker-transport-resilience.non-android","from":"worker-transport-resilience.network-configured","to":"worker-transport-resilience.network-configured","actor":"worker","event":"configure-address-override","outcome":"ordinary-dial","stay":"The supported platform dialer continues using normal resolution.","requires":["configured","ordinary-dial"],"expect":{"originalAddressPreserved":true},"source":["code:internal/hubdial/dial_other.go"],"paths":["internal/hubdial/hubdial.go"],"test":"internal/hubdial/dial_other_test.go::TestDialIsTheIdentityOutsideAndroid","via":["test"],"logs":[],"noLog":"The wrapper test checks unchanged dialing inputs."} -->

#### Scenario: Consecutive unreachable override attempts permit DNS fallback

- **WHEN** the saved address is unreachable on the configured override path for its configured failure threshold
- **THEN** the next dial resolves the same original hostname and keeps a working resolution fallback.

[Source](../../../internal/hubdial/hubdial.go) · [TestFallbackAfterRepeatedUnreachable](../../../internal/hubdial/hubdial_test.go)

<!-- transition {"id":"worker-transport-resilience.fallback","from":"worker-transport-resilience.override-current","to":"worker-transport-resilience.resolved-fallback","actor":"worker","event":"recover-hub-address","outcome":"resolved","expect":{"dnsFallbackActive":true,"unrelatedHostUnchanged":true},"source":["code:internal/hubdial/hubdial.go"],"paths":["internal/transport/hubdial_state.go"],"test":"internal/hubdial/hubdial_test.go::TestFallbackAfterRepeatedUnreachable","via":["test"],"logs":[],"noLog":"The fallback changes the network path while preserving the original Hub name."} -->

#### Scenario: Network change can fall back to the saved endpoint after DNS failure

- **WHEN** a network change triggers a fresh lookup and the original hostname fails to resolve
- **THEN** the same dial tries the saved address and status records the resolution failure.

[Source](../../../internal/hubdial/hubdial.go) · [TestFallbackOnNetworkChangeReportsResolutionError](../../../internal/hubdial/hubdial_test.go)

<!-- transition {"id":"worker-transport-resilience.resolution-error","from":"worker-transport-resilience.override-current","to":"worker-transport-resilience.override-current","actor":"worker","event":"recover-hub-address","outcome":"lookup-failed","stay":"The stored address continues to be tried while the new network does not resolve the host.","requires":["resolved","lookup-failed"],"expect":{"savedAddressDialed":true,"resolutionErrorReported":true},"source":["code:internal/hubdial/hubdial.go"],"paths":["internal/transport/hubdial_state.go"],"test":"internal/hubdial/hubdial_test.go::TestFallbackOnNetworkChangeReportsResolutionError","via":["test"],"logs":[],"noLog":"The probe checks local status without applying a new Hub identity."} -->

#### Scenario: Identity mismatch invalidates the resolved fallback

- **WHEN** the resolved fallback address responds with a Hub identity that fails verification
- **THEN** the fallback is dropped and later attempts resume the configured address path.

[Source](../../../internal/hubdial/hubdial.go) · [TestIdentityMismatchNeverFallsBack](../../../internal/hubdial/hubdial_test.go)

<!-- transition {"id":"worker-transport-resilience.fallback-identity","from":"worker-transport-resilience.resolved-fallback","to":"worker-transport-resilience.override-current","actor":"worker","event":"verify-fallback-identity","outcome":"refused","expect":{"dnsFallbackActive":false,"savedAddressUsedNext":true},"source":["code:internal/hubdial/hubdial.go"],"paths":["internal/worker/agent/connector.go"],"test":"internal/hubdial/hubdial_test.go::TestIdentityMismatchNeverFallsBack","via":["test"],"logs":[],"noLog":"Transport recovery does not commit the mismatched Hub identity."} -->

#### Scenario: Address substitution still verifies the original TLS hostname

- **WHEN** a caller verifies TLS after substituting the TCP dial address
- **THEN** the certificate is checked for the original hostname and the wrong name is refused.

[Source](../../../internal/hubdial/hubdial.go) · [TestTLSWrongCertificateNameFails](../../../internal/hubdial/hubdial_test.go)

<!-- transition {"id":"worker-transport-resilience.hostname-preserved","from":"worker-transport-resilience.override-current","to":"worker-transport-resilience.override-current","actor":"worker","event":"verify-tls-name","outcome":"checked","stay":"Only a trusted endpoint for the named host may pass this TLS check.","expect":{"wrongCertificateNameAccepted":false},"source":["code:internal/hubdial/hubdial.go"],"paths":["internal/transport/ws.go"],"test":"internal/hubdial/hubdial_test.go::TestTLSWrongCertificateNameFails","via":["test"],"logs":[],"noLog":"The TLS hostname check precedes application traffic."} -->

### Requirement: Bound retries and share link bandwidth with control traffic

A failing connection SHALL use bounded jittered backoff and avoid losing the active link unnecessarily. Bulk file traffic SHALL share the link under a common pacer which bounds queued wait and stops probing when idle.

#### Scenario: Reconnect wait grows to a capped jittered range

- **WHEN** the Worker calculates delays through a sustained sequence of failed attempts
- **THEN** every delay remains positive, caps at the configured maximum and remains available through repeated failures.

[Source](../../../internal/transport/backoff.go) · [TestBackoffNeverExceedsCapAndNeverGivesUp](../../../internal/transport/backoff_test.go)

<!-- transition {"id":"worker-transport-resilience.bounded-backoff","from":"worker-transport-resilience.retrying","to":"worker-transport-resilience.retrying","actor":"worker","event":"select-retry-delay","outcome":"scheduled","entry":true,"stay":"A failed attempt can schedule another until shutdown or a successful link.","expect":{"delayNeverZero":true,"capSeconds":60,"gaveUp":false},"source":["code:internal/transport/backoff.go"],"paths":["internal/worker/agent/connector.go"],"test":"internal/transport/backoff_test.go::TestBackoffNeverExceedsCapAndNeverGivesUp","via":["test"],"logs":[],"noLog":"The backoff calculation only chooses a delay."} -->

#### Scenario: Transport probes a resumed link before discarding it

- **WHEN** a Worker resumes after a wall-time jump across an otherwise idle link
- **THEN** its monitor sends a bounded probe and retains the connection if the peer responds.

[Source](../../../internal/transport/keepalive.go) · [TestRunKeepaliveVerifiesAfterResume](../../../internal/transport/liveness_test.go)

<!-- transition {"id":"worker-transport-resilience.resume-probe","from":"worker.connected","to":"worker.connected","actor":"worker","event":"check-after-resume","outcome":"verified","stay":"The existing authenticated link can continue.","expect":{"probeSent":true,"responsiveLinkClosed":false},"source":["code:internal/transport/keepalive.go"],"paths":["internal/transport/mux.go"],"test":"internal/transport/liveness_test.go::TestRunKeepaliveVerifiesAfterResume","via":["test"],"logs":[],"noLog":"A transport liveness probe does not carry an application operation."} -->

#### Scenario: Bulk pacer reduces rate when measured queue delay rises

- **WHEN** bulk legs are active and probing detects a growing queue
- **THEN** the shared pacing rate decreases towards the measured link capacity.

[Source](../../../internal/transport/pacer.go) · [TestPacerCutsRateToShareOfMeasuredLink](../../../internal/transport/pacer_test.go)

<!-- transition {"id":"worker-transport-resilience.pacer-congestion","from":"worker-transport-resilience.bulk-active","to":"worker-transport-resilience.bulk-active","actor":"transport","event":"sample-bulk-queue","outcome":"reduced","entry":true,"stay":"The active transfers share that reduced transmission rate.","requires":["reduced","increased"],"expect":{"measuredLinkBytesPerSecondApprox":20000000,"newRateBytesPerSecondApprox":12800000},"source":["code:internal/transport/pacer.go"],"paths":["internal/transport/fxconn.go"],"test":"internal/transport/pacer_test.go::TestPacerCutsRateToShareOfMeasuredLink","via":["test"],"logs":[],"noLog":"The fixture checks the local pacing calculation."} -->

#### Scenario: Pacer increases occupied capacity when the queue stays short

- **WHEN** active transfers reach their allowed rate without excessive measured queue delay
- **THEN** the pacer increases the rate within its growth bound.

[Source](../../../internal/transport/pacer.go) · [TestPacerGrowsWhenQueueIsShortAndLimited](../../../internal/transport/pacer_test.go)

<!-- transition {"id":"worker-transport-resilience.pacer-available","from":"worker-transport-resilience.bulk-active","to":"worker-transport-resilience.bulk-active","actor":"transport","event":"sample-bulk-queue","outcome":"increased","stay":"Further measurements adapt the common rate.","expect":{"startupRateAfterProbeBytesPerSecond":1500000},"source":["code:internal/transport/pacer.go"],"paths":["internal/transport/fxconn.go"],"test":"internal/transport/pacer_test.go::TestPacerGrowsWhenQueueIsShortAndLimited","via":["test"],"logs":[],"noLog":"The pacer changes scheduling rather than publishing an operation result."} -->

#### Scenario: Bulk wait exits on write deadline or closed data leg

- **WHEN** a data leg is waiting for its pacing budget when its deadline expires or it closes
- **THEN** the waiter returns the corresponding deadline or close error.

[Source](../../../internal/transport/pacer.go) · [TestPacerWaitHonoursRateDeadlineAndClose](../../../internal/transport/pacer_test.go)

<!-- transition {"id":"worker-transport-resilience.pacer-abort","from":"worker-transport-resilience.bulk-active","to":"worker-transport-resilience.bulk-idle","actor":"transport","event":"await-bulk-budget","outcome":"interrupted","expect":{"deadlineReturnsError":true,"closeInterruptsWait":true},"source":["code:internal/transport/pacer.go"],"paths":["internal/transport/fxconn.go"],"test":"internal/transport/pacer_test.go::TestPacerWaitHonoursRateDeadlineAndClose","via":["test"],"logs":[],"noLog":"The canceled wait does not publish an application-level file receipt."} -->

#### Scenario: Idle bulk transfer does not keep a probe loop active

- **WHEN** no file legs use the pacer for its idle interval
- **THEN** the periodic pacing probes stop until further bulk use.

[Source](../../../internal/transport/pacer.go) · [TestPacerProbesStopWhenIdle](../../../internal/transport/pacer_test.go)

<!-- transition {"id":"worker-transport-resilience.pacer-idle","from":"worker-transport-resilience.bulk-idle","to":"worker-transport-resilience.bulk-idle","actor":"transport","event":"idle-bulk-legs","outcome":"quiescent","stay":"A later active transfer can start measurement again.","expect":{"probeLoopStopped":true},"source":["code:internal/transport/pacer.go"],"test":"internal/transport/pacer_test.go::TestPacerProbesStopWhenIdle","via":["test"],"logs":[],"noLog":"There are no ongoing bulk requests when the probe loop stops."} -->

### Requirement: Keep remote protocol errors safe to render

The terminal rendering of remote protocol errors SHALL neutralize control content and bound display length while retaining structured facts for callers.

#### Scenario: Terminal error rendering neutralizes unsafe control text

- **WHEN** a remote protocol error contains control sequences or formatting directives
- **THEN** the error's displayed string omits those controls while the structured message remains separately available.

[Source](../../../internal/proto/safetext.go) · [TestErrorTextCannotCarryTerminalControls](../../../internal/proto/safetext_test.go)

<!-- transition {"id":"worker-transport-resilience.safe-protocol-error","from":"worker-transport-resilience.remote-error","to":"worker-transport-resilience.remote-rendered","actor":"caller","event":"render-protocol-error","outcome":"sanitized","entry":true,"end":true,"expect":{"displayContainsControlCharacters":false,"structuredMessagePreserved":true},"source":["code:internal/proto/safetext.go"],"paths":["internal/proto/codes.go"],"test":"internal/proto/safetext_test.go::TestErrorTextCannotCarryTerminalControls","via":["test"],"logs":[],"noLog":"The sanitization test renders only an existing error object."} -->
