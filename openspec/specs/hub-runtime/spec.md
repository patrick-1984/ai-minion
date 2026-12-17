# Hub runtime and network boundaries Specification

## Purpose

A listening socket, a live process, a ready application and a verified read-only update trial have different meanings. Load balancers and updaters need to distinguish them.

## Requirements

### Requirement: Start only with usable local resources

The Hub SHALL validate the data directory and network settings, prepare the certificate source when TLS is enabled and acquire the listener before advertising readiness. A bind error SHALL end the attempt without starting application modules.

#### Scenario: Acquire the main listener

- **WHEN** the operator starts a Hub in a fresh writable data directory with a free port
- **THEN** the server opens the listener and exposes health probes while application modules start.

[Source](../../../internal/hub/server/server.go) · [TestRunStartsInFreshDataDir](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.open","from":"hub-runtime.configured","to":"hub-runtime.listening","actor":"hub","event":"start","outcome":"listening","entry":true,"requires":["listening","bad-directory","busy-port"],"expect":{"listener":true},"source":["code:internal/hub/server/server.go","cli:hub serve","cli:hub","setting:listen","setting:data_dir","hub:core"],"test":"internal/hub/server/server_test.go::TestRunStartsInFreshDataDir","via":["test"],"logs":[],"noLog":"Listener acquisition precedes application audit initialization."} -->

#### Scenario: Refuse an unusable data directory

- **WHEN** the data directory is not writable
- **THEN** startup returns the directory error before creating the database or starting a listener.

[Source](../../../internal/hub/server/server.go) · [TestRunRefusesUnwritableDataDirBeforeOpeningAnyFile](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.invalid-dir","from":"hub-runtime.configured","to":"hub-runtime.stopped","actor":"hub","event":"start","outcome":"bad-directory","end":true,"expect":{"databaseCreated":false,"listener":false},"source":["code:internal/hub/server/server.go"],"test":"internal/hub/server/server_test.go::TestRunRefusesUnwritableDataDirBeforeOpeningAnyFile","via":["test"],"logs":[],"noLog":"The startup error is returned to the caller before storage opens."} -->

#### Scenario: Report an occupied address

- **WHEN** another process already owns the requested address
- **THEN** startup returns a listen error identifying the failed address. A new start can use a free port.

[Source](../../../internal/hub/server/server.go) · [TestRunFailsWhenAddressIsTaken](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.collision","from":"hub-runtime.configured","to":"hub-runtime.stopped","actor":"hub","event":"start","outcome":"busy-port","expect":{"listener":false},"source":["code:internal/hub/server/server.go"],"test":"internal/hub/server/server_test.go::TestRunFailsWhenAddressIsTaken","via":["test"],"logs":[],"noLog":"The CLI receives the bind error before any application request."} -->

### Requirement: Assemble modules and gate network traffic

The Hub SHALL initialize modules by order and name, resolve services by their exact type, run start hooks in order and expose the application only after composition. It SHALL unwind initialized modules on failure. The read-only trial SHALL restrict startup to core and store, without management or application traffic.

#### Scenario: Wait for the store and other modules

- **WHEN** a module blocks during initialization
- **THEN** GET /healthz succeeds, /readyz reports starting, and application requests receive 503 with Retry-After 1.

[Source](../../../internal/hub/server/server.go) · [TestHealthEndpointsAnswerWhileInitialisationIsBlocked](../../../internal/hub/server/lifecycle_test.go)

<!-- transition {"id":"hub-runtime.warming","from":"hub-runtime.listening","to":"hub-runtime.listening","actor":"hub","event":"probe","outcome":"starting","stay":"Health probes remain available for the next initialization check.","expect":{"health":200,"ready":503,"retrySeconds":1},"source":["code:internal/hub/server/server.go","http:GET /healthz","http:HEAD /healthz","http:GET /readyz","http:HEAD /readyz"],"paths":["internal/hub/server/health.go"],"test":"internal/hub/server/lifecycle_test.go::TestHealthEndpointsAnswerWhileInitialisationIsBlocked","via":["test"],"logs":[],"noLog":"The startup gate returns a status directly before application middleware."} -->

#### Scenario: Resolve ordered service dependencies

- **WHEN** several modules have the same order
- **THEN** they initialize in name order within that priority before start hooks run.

[Source](../../../internal/hub/server/kernel.go) · [TestModulesInitialiseInOrderThenName](../../../internal/hub/server/kernel_test.go)

<!-- transition {"id":"hub-runtime.order","from":"hub-runtime.listening","to":"hub-runtime.composed","actor":"hub","event":"initialize","outcome":"assembled","requires":["assembled","missing-service","init-failed","trial"],"expect":{"tieBreak":"name"},"source":["code:internal/hub/server/kernel.go"],"test":"internal/hub/server/kernel_test.go::TestModulesInitialiseInOrderThenName","via":["test"],"logs":[],"noLog":"The kernel registration order is an internal initialization contract."} -->

#### Scenario: Fail an unsatisfied dependency

- **WHEN** a module requests a declared type before its provider makes it available
- **THEN** initialization fails and the dependency error identifies the provider and consumer.

[Source](../../../internal/hub/server/kernel.go) · [TestProviderOrderedTooLateIsNamedWithRequirer](../../../internal/hub/server/kernel_test.go)

<!-- transition {"id":"hub-runtime.missing","from":"hub-runtime.listening","to":"hub-runtime.unwinding","actor":"hub","event":"initialize","outcome":"missing-service","expect":{"started":false,"providerNamed":true},"source":["code:internal/hub/server/kernel.go"],"test":"internal/hub/server/kernel_test.go::TestProviderOrderedTooLateIsNamedWithRequirer","via":["test"],"logs":[],"noLog":"Dependency errors are returned through the startup call."} -->

#### Scenario: Unwind earlier modules

- **WHEN** one module returns an initialization error
- **THEN** the kernel stops previously initialized modules in reverse order.

[Source](../../../internal/hub/server/kernel.go) · [TestInitFailureStopsEarlierModulesInReverse](../../../internal/hub/server/kernel_test.go)

<!-- transition {"id":"hub-runtime.abort","from":"hub-runtime.listening","to":"hub-runtime.unwinding","actor":"hub","event":"initialize","outcome":"init-failed","expect":{"order":"reverse"},"source":["code:internal/hub/server/kernel.go"],"test":"internal/hub/server/kernel_test.go::TestInitFailureStopsEarlierModulesInReverse","via":["test"],"logs":[],"noLog":"Startup rollback is witnessed through hook order."} -->

#### Scenario: Isolate a read-only upgrade trial

- **WHEN** the Hub starts with MINION_MAINTENANCE set to readonly
- **THEN** only core and store initialize. The management listener and application jobs remain disabled.

[Source](../../../internal/hub/server/server.go) · [TestMaintenanceBootSkipsApplicationModulesAndManagement](../../../internal/hub/server/maintenance_test.go)

<!-- transition {"id":"hub-runtime.trial","from":"hub-runtime.listening","to":"hub-runtime.trial","actor":"hub","event":"initialize","outcome":"trial","guard":"maintenance trial","expect":{"modules":["core","store"],"management":false},"source":["code:internal/hub/server/server.go"],"test":"internal/hub/server/maintenance_test.go::TestMaintenanceBootSkipsApplicationModulesAndManagement","via":["test"],"logs":[],"noLog":"The trial deliberately omits application audit services."} -->

#### Scenario: Keep the trial unavailable to users

- **WHEN** the trial passes readiness and a client requests application data
- **THEN** the maintenance gate returns 503 with Retry-After 60. The request never reaches a handler.

[Source](../../../internal/hub/server/server.go) · [TestMaintenanceGateRejectsWrites](../../../internal/hub/server/maintenance_test.go)

<!-- transition {"id":"hub-runtime.trial-gate","from":"hub-runtime.trial","to":"hub-runtime.trial","actor":"hub","event":"request","outcome":"maintenance","stay":"The host updater must restart in writable mode or restore the previous installation.","expect":{"status":503,"retrySeconds":60},"source":["code:internal/hub/server/server.go"],"test":"internal/hub/server/maintenance_test.go::TestMaintenanceGateRejectsWrites","via":["test"],"logs":[],"noLog":"The maintenance gate stops requests before application logging and writes."} -->

#### Scenario: Stop a trial without enabling writes

- **WHEN** the trial process receives cancellation
- **THEN** the Hub shuts down the trial modules. A later writable start is a separate process.

[Source](../../../internal/hub/server/server.go) · [TestMaintenanceBootSkipsApplicationModulesAndManagement](../../../internal/hub/server/maintenance_test.go)

<!-- transition {"id":"hub-runtime.trial-end","from":"hub-runtime.trial","to":"hub-runtime.stopped","actor":"hub","event":"stop","outcome":"closed","expect":{"management":false},"source":["code:internal/hub/server/server.go"],"test":"internal/hub/server/maintenance_test.go::TestMaintenanceBootSkipsApplicationModulesAndManagement","via":["test"],"logs":[],"noLog":"No application mutation occurs in this maintenance fixture."} -->

#### Scenario: Publish the composed root

- **WHEN** all start hooks finish and the database ping succeeds
- **THEN** the application becomes available and readiness reports ready.

[Source](../../../internal/hub/server/server.go) · [TestStoreModuleReadyCheckFollowsTheDatabase](../../../internal/hub/server/lifecycle_test.go)

<!-- transition {"id":"hub-runtime.ready","from":"hub-runtime.composed","to":"hub.ready","actor":"hub","event":"activate","outcome":"ready","requires":["ready","start-failed"],"expect":{"status":200,"ready":true},"source":["code:internal/hub/server/server.go","hub:store"],"paths":["internal/hub/server/mod_store.go","internal/hub/server/health.go"],"test":"internal/hub/server/lifecycle_test.go::TestStoreModuleReadyCheckFollowsTheDatabase","via":["test"],"logs":[],"noLog":"The fixture checks the ready endpoint and state store. Log delivery is unmeasured."} -->

#### Scenario: Recover from a failed start hook

- **WHEN** a start hook returns an error after initialization
- **THEN** the kernel calls all applicable stop hooks, including those of modules whose start hooks did not run.

[Source](../../../internal/hub/server/kernel.go) · [TestStartHookFailureStopsEverything](../../../internal/hub/server/kernel_test.go)

<!-- transition {"id":"hub-runtime.hook","from":"hub-runtime.composed","to":"hub-runtime.unwinding","actor":"hub","event":"activate","outcome":"start-failed","expect":{"started":false,"cleanup":"reverse"},"source":["code:internal/hub/server/kernel.go"],"test":"internal/hub/server/kernel_test.go::TestStartHookFailureStopsEverything","via":["test"],"logs":[],"noLog":"The fixture observes the hook sequence and returned error."} -->

#### Scenario: Release the failed listener

- **WHEN** the kernel reports startup failure
- **THEN** the listener closes and the original failure reaches the operator.

[Source](../../../internal/hub/server/server.go) · [TestFailedInitialisationStopsTheListener](../../../internal/hub/server/lifecycle_test.go)

<!-- transition {"id":"hub-runtime.unwind","from":"hub-runtime.unwinding","to":"hub-runtime.stopped","actor":"hub","event":"cleanup","outcome":"closed","expect":{"listener":false},"source":["code:internal/hub/server/server.go"],"paths":["internal/hub/server/kernel.go"],"test":"internal/hub/server/lifecycle_test.go::TestFailedInitialisationStopsTheListener","via":["test"],"logs":[],"noLog":"Startup failure returns before the normal listening announcement."} -->

### Requirement: Report health independently and drain on stop

Readiness SHALL fail during initialization and shutdown and on a failing check. Checks SHALL receive individual deadlines and be evaluated in name order. Shutdown SHALL change readiness before draining requests and run cleanup in reverse order even when a hook fails.

#### Scenario: Expose a failed check without leaking its error

- **WHEN** a ready check panics or reports a deadline error
- **THEN** the readiness check fails by name while liveness remains independent.

[Source](../../../internal/hub/server/health.go) · [TestReadyCheckTimeoutAndPanicFail](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.probe-failure","from":"hub.ready","to":"hub.ready","actor":"hub","event":"probe","outcome":"failed","stay":"A later probe runs the checks again without restarting the server.","requires":["failed","healthy"],"expect":{"ready":false,"reason":"check name"},"source":["code:internal/hub/server/health.go"],"test":"internal/hub/server/server_test.go::TestReadyCheckTimeoutAndPanicFail","via":["test"],"logs":[],"noLog":"Health results are returned in the probe response."} -->

#### Scenario: Accept fresh readiness

- **WHEN** all registered checks pass on a started Hub
- **THEN** the readiness response returns 200 with a ready status and no-store cache policy.

[Source](../../../internal/hub/server/health.go) · [TestHealthEndpointsAndReadinessFlip](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.probe-ok","from":"hub.ready","to":"hub.ready","actor":"hub","event":"probe","outcome":"healthy","stay":"A probe never takes ownership of a connection or changes service state.","expect":{"ready":true,"status":200},"source":["code:internal/hub/server/health.go"],"test":"internal/hub/server/server_test.go::TestHealthEndpointsAndReadinessFlip","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Withdraw readiness before shutdown

- **WHEN** the server context is cancelled
- **THEN** new readiness probes report shutting_down while in-flight requests have a bounded opportunity to finish.

[Source](../../../internal/hub/server/server.go) · [TestRunReadinessFlipsAndShutdownDrains](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.drain","from":"hub.ready","to":"hub-runtime.draining","actor":"hub","event":"stop","outcome":"draining","expect":{"ready":false,"reason":"shutting_down"},"source":["code:internal/hub/server/server.go"],"paths":["internal/hub/server/health.go"],"test":"internal/hub/server/server_test.go::TestRunReadinessFlipsAndShutdownDrains","via":["test"],"logs":[],"noLog":"This checkpoint observes readiness before the final shutdown log."} -->

#### Scenario: Stop registered modules

- **WHEN** requests finish before the drain deadline
- **THEN** the Hub closes its listeners and invokes stop hooks in reverse order.

[Source](../../../internal/hub/server/kernel.go) · [TestStartHooksRunInOrderAndStopHooksInReverse](../../../internal/hub/server/kernel_test.go)

<!-- transition {"id":"hub-runtime.clean","from":"hub-runtime.draining","to":"hub-runtime.stopped","actor":"hub","event":"cleanup","outcome":"closed","requires":["closed","errors"],"sequence":["hub-runtime.drain"],"expect":{"order":"reverse"},"source":["code:internal/hub/server/kernel.go"],"paths":["internal/hub/server/server.go"],"test":"internal/hub/server/kernel_test.go::TestStartHooksRunInOrderAndStopHooksInReverse","via":["test"],"logs":[],"noLog":"The fixture checks ordered startup and shutdown hooks. Log delivery is unmeasured."} -->

#### Scenario: Complete cleanup despite an error

- **WHEN** a stop hook fails
- **THEN** the remaining registered stop hooks still run and the caller receives the combined errors.

[Source](../../../internal/hub/server/kernel.go) · [TestStopRunsAllHooksAndJoinsErrors](../../../internal/hub/server/kernel_test.go)

<!-- transition {"id":"hub-runtime.cleanup-error","from":"hub-runtime.draining","to":"hub-runtime.stopped","actor":"hub","event":"cleanup","outcome":"errors","expect":{"continue":true,"error":true},"source":["code:internal/hub/server/kernel.go"],"test":"internal/hub/server/kernel_test.go::TestStopRunsAllHooksAndJoinsErrors","via":["test"],"logs":[],"noLog":"The isolated kernel reports joined errors to its caller."} -->

### Requirement: Distinguish transport certificates from Hub signing identity

The default TLS listener SHALL require TLS 1.3. Generated key material SHALL survive restarts and failed renewal. An operator-supplied certificate and key SHALL be accepted as a matching pair. A Worker welcome SHALL describe the key actually served on that connection, including across certificate reloads.

#### Scenario: Reuse the generated certificate

- **WHEN** a TLS-enabled Hub restarts against its existing usable local certificate
- **THEN** the certificate fingerprint stays the same and a new connection can serve health checks.

[Source](../../../internal/hub/server/tls.go) · [TestRunReusesCertificateAcrossRestarts](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.self-signed","from":"hub-runtime.configured","to":"hub-runtime.tls","actor":"hub","event":"prepare-tls","outcome":"usable","requires":["usable","unusable"],"expect":{"fingerprintChanged":false},"source":["code:internal/hub/server/tls.go","setting:tls"],"paths":["internal/hub/server/server.go"],"test":"internal/hub/server/server_test.go::TestRunReusesCertificateAcrossRestarts","via":["test"],"logs":["tls-certificate@hub-log"]} -->

#### Scenario: Preserve broken local material for repair

- **WHEN** the on-disk generated pair is damaged
- **THEN** the Hub refuses startup and leaves the files intact for deliberate repair.

[Source](../../../internal/hub/server/tls.go) · [TestBrokenGeneratedFilesAreNeverOverwritten](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.cert-failed","from":"hub-runtime.configured","to":"hub-runtime.stopped","actor":"hub","event":"prepare-tls","outcome":"unusable","expect":{"overwritten":false},"source":["code:internal/hub/server/tls.go"],"test":"internal/hub/server/server_test.go::TestBrokenGeneratedFilesAreNeverOverwritten","via":["test"],"logs":[],"noLog":"The TLS loader returns the failure before opening a listener."} -->

#### Scenario: Serve a TLS probe

- **WHEN** the default listener accepts a TLS 1.3 client
- **THEN** the client obtains the health response over the negotiated TLS connection.

[Source](../../../internal/hub/server/server.go) · [TestRunServesHealthOverTLS13WithSelfSignedCertificate](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.tls-serving","from":"hub-runtime.tls","to":"hub-runtime.listening","actor":"hub","event":"listen","outcome":"secure","expect":{"protocol":"TLS 1.3","health":200},"source":["code:internal/hub/server/server.go"],"paths":["internal/hub/server/tls.go"],"test":"internal/hub/server/server_test.go::TestRunServesHealthOverTLS13WithSelfSignedCertificate","via":["test"],"logs":[],"noLog":"Liveness is separate from application authentication."} -->

#### Scenario: Reload operator certificates

- **WHEN** a Unix operator replaces a configured certificate pair and signals SIGHUP
- **THEN** new handshakes use the replacement certificate without restarting the Hub.

[Source](../../../internal/hub/server/server.go) · [TestRunReloadsCertificateOnRealSIGHUP](../../../internal/hub/server/sighup_unix_test.go)

<!-- transition {"id":"hub-runtime.reload","from":"hub.ready","to":"hub.ready","actor":"hub","event":"reload","outcome":"replaced","stay":"The server retains the bound listener throughout the reload.","expect":{"newConnectionKeyChanged":true},"source":["code:internal/hub/server/server.go"],"paths":["internal/hub/server/tls.go"],"test":"internal/hub/server/sighup_unix_test.go::TestRunReloadsCertificateOnRealSIGHUP","via":["test"],"logs":["tls-certificate-reloaded@hub-log"]} -->

#### Scenario: Preserve the previous connection key

- **WHEN** a Worker connection remains open across a certificate change
- **THEN** its served-key evidence still describes the certificate used for that handshake.

[Source](../../../internal/hub/server/tls_served.go) · [TestServedCertificateKeyIsPerConnection](../../../internal/hub/server/tls_served_test.go)

<!-- transition {"id":"hub-runtime.served-key","from":"hub.ready","to":"hub.ready","actor":"hub","event":"inspect-peer","outcome":"matched","stay":"The evidence is scoped to an existing connection.","expect":{"sameConnectionKey":true},"source":["code:internal/hub/server/tls_served.go"],"test":"internal/hub/server/tls_served_test.go::TestServedCertificateKeyIsPerConnection","via":["test"],"logs":[],"noLog":"A key lookup reads handshake metadata without emitting a new handshake."} -->

### Requirement: Honor forwarding only at the trusted boundary

The Hub SHALL use forwarded client and scheme information only from a configured trusted peer. The management listener SHALL be explicitly configured on loopback and identified by the receiving listener. The public URL determines generated external links when configured.

#### Scenario: Select the first untrusted address from the right

- **WHEN** a trusted proxy appends client and intermediary addresses
- **THEN** the Hub skips trusted hops from the right and returns the first untrusted address. A malformed hop on that side falls back to the immediate peer.

[Source](../../../internal/hub/server/publicurl.go) · [TestClientIP](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.trusted","from":"hub.ready","to":"hub.ready","actor":"hub","event":"resolve-origin","outcome":"trusted","stay":"Resolve the chain independently on each request.","requires":["trusted","untrusted","management"],"expect":{"direction":"right-to-left","malformed":"peer"},"source":["code:internal/hub/server/publicurl.go","setting:trusted_proxies","setting:public_url"],"test":"internal/hub/server/server_test.go::TestClientIP","via":["test"],"logs":[],"noLog":"Network normalization returns a value to the caller."} -->

#### Scenario: Ignore a forwarded protocol on a direct connection

- **WHEN** a peer outside the allowlist supplies forwarding headers
- **THEN** the effective client is that peer and the scheme follows the direct transport.

[Source](../../../internal/hub/server/publicurl.go) · [TestRunIgnoresForwardedHeadersFromUntrustedPeers](../../../internal/hub/server/server_test.go)

<!-- transition {"id":"hub-runtime.untrusted","from":"hub.ready","to":"hub.ready","actor":"hub","event":"resolve-origin","outcome":"untrusted","stay":"An untrusted header conveys no persistent identity.","expect":{"forwarded":false},"source":["code:internal/hub/server/publicurl.go"],"test":"internal/hub/server/server_test.go::TestRunIgnoresForwardedHeadersFromUntrustedPeers","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Distinguish local management from ordinary cleartext

- **WHEN** a passphrase operation arrives on the explicitly configured management listener
- **THEN** the secure-transport check accepts its listener marker. Plain HTTP on the main listener gains no such exception just because its peer is local.

[Source](../../../internal/hub/server/publicurl.go) · [TestIdentityOperationsNeedEffectiveHTTPS](../../../internal/hub/server/mod_hub_identity_test.go)

<!-- transition {"id":"hub-runtime.management","from":"hub.ready","to":"hub.ready","actor":"hub","event":"resolve-origin","outcome":"management","stay":"Authentication and fresh authorization are still required for the operation.","expect":{"managementSecure":true,"ordinaryLoopbackSecure":false},"source":["code:internal/hub/server/publicurl.go","setting:management_listen"],"paths":["internal/hub/server/management.go"],"test":"internal/hub/server/mod_hub_identity_test.go::TestIdentityOperationsNeedEffectiveHTTPS","via":["test"],"logs":[],"noLog":"This probe evaluates the transport predicate before the mutation."} -->

### Requirement: Keep long-lived streams distinct from stalled requests

The server SHALL bound request body reads and stalled HTTP/2 writes without imposing the request body deadline on an upgraded idle Worker socket.

#### Scenario: End a stalled upload

- **WHEN** an HTTP/2 client starts a request body and stops sending it
- **THEN** the read deadline ends the stalled body on that stream.

[Source](../../../internal/hub/httpbody/httpbody.go) · [TestStalledBodyIsCutOnEveryRouteOverTLSHTTP2](../../../internal/hub/server/body_deadline_test.go)

<!-- transition {"id":"hub-runtime.stall","from":"hub.ready","to":"hub.ready","actor":"hub","event":"receive","outcome":"stalled","stay":"Other requests can continue on a healthy server.","requires":["stalled","upgraded"],"expect":{"stalledReadEnded":true},"source":["code:internal/hub/httpbody/httpbody.go"],"paths":["internal/hub/server/server.go"],"test":"internal/hub/server/body_deadline_test.go::TestStalledBodyIsCutOnEveryRouteOverTLSHTTP2","via":["test"],"logs":[],"noLog":"The transport probe observes read completion rather than an application event."} -->

#### Scenario: Keep an upgraded connection alive

- **WHEN** a Worker WebSocket remains idle beyond the ordinary body deadline
- **THEN** the upgraded connection remains usable.

[Source](../../../internal/hub/server/server.go) · [TestWorkerWebSocketIdlesBeyondTheBodyDeadline](../../../internal/hub/server/body_deadline_test.go)

<!-- transition {"id":"hub-runtime.socket","from":"hub.ready","to":"hub.ready","actor":"hub","event":"receive","outcome":"upgraded","stay":"The connection follows its own liveness rules.","expect":{"socketOpen":true},"source":["code:internal/hub/server/server.go"],"paths":["internal/hub/httpbody/httpbody.go"],"test":"internal/hub/server/body_deadline_test.go::TestWorkerWebSocketIdlesBeyondTheBodyDeadline","via":["test"],"logs":[],"noLog":"Idle time alone does not generate an application action."} -->
