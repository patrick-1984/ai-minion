# Worker Presence, Discovery and Tray Specification

## Purpose

Local consumers can discover a Go Worker through validated per-instance records and the local endpoint. The tray uses those facts and the ordinary local commands to operate the selected Worker.

## Requirements

### Requirement: Publish bounded per-instance presence and verify it on read

The Worker SHALL publish an owned, permission-checked presence record with a bounded lifetime. Discovery SHALL distinguish a valid live response, heartbeat state, stale evidence and absence.

#### Scenario: Record running presence and a clean stopped marker

- **WHEN** a native Unix Worker starts, refreshes the heartbeat and later stops cleanly
- **THEN** the private record reports that same instance running, then stopped. A crash leaves a record that becomes stale when the heartbeat expires

[Source](../../../internal/worker/agent/mod_presence.go) · [TestUserLifecycleRunningStoppedCrash](../../../internal/worker/presence/presence_unix_test.go)

<!-- transition {"id":"worker-presence-tray.publish","from":"worker.ready","to":"worker-presence-tray.presence-active","actor":"worker","event":"publish","outcome":"recorded","entry":true,"expect":{"clean_stop_marked":true,"crash_record_becomes_stale":true},"source":["code:internal/worker/agent/mod_presence.go","worker:presence"],"paths":["internal/worker/presence/publisher.go","internal/worker/presence/reader.go"],"test":"internal/worker/presence/presence_unix_test.go::TestUserLifecycleRunningStoppedCrash","via":["test"],"logs":[],"noLog":"The test rereads the record over a controlled clock."} -->

#### Scenario: Keep late shutdown from replacing current presence

- **WHEN** a replacement process publishes a newer record and the old process writes its stop marker afterwards
- **THEN** discovery still selects the new live instance and does not let the late stop marker retire it

[Source](../../../internal/worker/presence/publisher.go) · [TestReplacementAndLateStopMarker](../../../internal/worker/presence/presence_unix_test.go)

<!-- transition {"id":"worker-presence-tray.presence-replacement","from":"worker-presence-tray.presence-active","to":"worker-presence-tray.presence-active","actor":"worker","event":"replace-instance","outcome":"newer-kept","stay":"Continue refreshing the replacement instance heartbeat.","expect":{"new_instance_retained":true,"old_stop_overwrites":false},"source":["code:internal/worker/presence/publisher.go"],"paths":["internal/worker/presence/reader.go","internal/worker/presence/discovery.go"],"test":"internal/worker/presence/presence_unix_test.go::TestReplacementAndLateStopMarker","via":["test"],"logs":[],"noLog":"The test compares discovery records before and after the late stop marker."} -->

#### Scenario: Discover an installed profile with its own state home

- **WHEN** a freshly logged-in reader has different environment values from a running systemd service
- **THEN** the reader follows valid service state registration to the Worker’s relocated profile

[Source](../../../internal/cli/worker_discover.go) · [TestDiscoverFreshLoginFindsRelocatedService](../../../internal/cli/worker_discover_unix_test.go)

<!-- transition {"id":"worker-presence-tray.relocated-profile","from":"worker-presence-tray.presence-active","to":"worker-presence-tray.relocated-found","actor":"operator","event":"discover","outcome":"found","end":true,"expect":{"relocated_profile_found":true},"source":["code:internal/cli/worker_discover.go","cli:worker discover"],"paths":["internal/worker/presence/services_linux.go","internal/worker/presence/discovery.go"],"test":"internal/cli/worker_discover_unix_test.go::TestDiscoverFreshLoginFindsRelocatedService","via":["test"],"logs":[],"noLog":"The test inspects discovery output for the relocated service."} -->

#### Scenario: Prefer verified local activity over a stale heartbeat

- **WHEN** discovery sees a stale presence file and a verified live socket response from the same instance
- **THEN** the result marks that instance running from the verified response and does not duplicate it

[Source](../../../internal/cli/worker_discover.go) · [TestDiscoverLiveSocketOverridesAStaleHeartbeat](../../../internal/cli/worker_discover_unix_test.go)

<!-- transition {"id":"worker-presence-tray.live-over-stale","from":"worker-presence-tray.presence-active","to":"worker-presence-tray.presence-active","actor":"operator","event":"merge-discovery","outcome":"live-confirmed","stay":"Future discovery continues to compare the heartbeat and endpoint.","expect":{"state":"running","duplicate_instance":false},"source":["code:internal/cli/worker_discover.go"],"paths":["internal/worker/presence/reader.go","internal/worker/presence/discovery.go"],"test":"internal/cli/worker_discover_unix_test.go::TestDiscoverLiveSocketOverridesAStaleHeartbeat","via":["test"],"logs":[],"noLog":"The test verifies the final discovery status."} -->

#### Scenario: Reject unsafe public presence files

- **WHEN** a reader sees a public record with the wrong owner or mode or a symbolic link in its place
- **THEN** the candidate is rejected instead of incorporated into discovery results

[Source](../../../internal/worker/presence/reader.go) · [TestPublicReaderRejectsWrongModeOwnerAndLinks](../../../internal/worker/presence/presence_unix_test.go)

<!-- transition {"id":"worker-presence-tray.reject-record","from":"worker-presence-tray.presence-active","to":"worker-presence-tray.presence-active","actor":"operator","event":"verify-presence","outcome":"unsafe-refused","stay":"The reader can still inspect independently validated records.","expect":{"unsafe_record_used":false},"source":["code:internal/worker/presence/reader.go"],"paths":["internal/worker/presence/fs_unix.go"],"test":"internal/worker/presence/presence_unix_test.go::TestPublicReaderRejectsWrongModeOwnerAndLinks","via":["test"],"logs":[],"noLog":"The fixture checks the invalid records are skipped."} -->

#### Scenario: Keep Windows presence under the private user profile

- **WHEN** a Windows Worker publishes presence and the reader checks its profile
- **THEN** the record uses the protected private directory and the Unix root-public form is refused

[Source](../../../internal/worker/presence/fs_windows.go) · [TestWindowsPrivateRecordAndRootIsRefused](../../../internal/worker/presence/presence_windows_test.go)

<!-- transition {"id":"worker-presence-tray.windows-presence","from":"worker.ready","to":"worker-presence-tray.presence-active","actor":"worker","event":"publish-windows","outcome":"private","expect":{"private_record":true,"public_root_allowed":false},"source":["code:internal/worker/presence/fs_windows.go"],"paths":["internal/worker/presence/publisher.go"],"test":"internal/worker/presence/presence_windows_test.go::TestWindowsPrivateRecordAndRootIsRefused","via":["test"],"logs":[],"noLog":"The Windows fixture validates record access and rejects a root-public path."} -->

### Requirement: Use explicit Tray controls on the selected Worker

The tray SHALL refresh from the Worker’s status and pass an explicit intended action to the normal CLI. When ending sessions may be destructive, it SHALL present confirmation before issuing stop.

#### Scenario: Render the answering Worker status

- **WHEN** the tray polls a Worker that provides a valid status response
- **THEN** the tray displays the current Worker state based on its CLI result

[Source](../../../internal/tray/tray.go) · [TestRefreshShowsStatus](../../../internal/tray/tray_test.go)

<!-- transition {"id":"worker-presence-tray.tray-refresh","from":"worker-presence-tray.presence-active","to":"worker-presence-tray.tray-visible","actor":"operator","event":"refresh-tray","outcome":"updated","expect":{"status_view_updated":true},"source":["code:internal/tray/tray.go"],"paths":["cmd/minion-tray/gui.go"],"test":"internal/tray/tray_test.go::TestRefreshShowsStatus","via":["test"],"logs":[],"noLog":"The test inspects the rendered tray model."} -->

#### Scenario: Invoke start and refresh the tray status

- **WHEN** the user chooses Start for the selected Worker
- **THEN** the tray calls the normal start command and refreshes the status when it returns

[Source](../../../internal/tray/tray.go) · [TestStartRunsCommandAndRefreshes](../../../internal/tray/tray_test.go)

<!-- transition {"id":"worker-presence-tray.tray-start","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"start","outcome":"requested","stay":"The tray continues showing status from the selected Worker.","expect":{"start_invoked":true,"status_refreshed":true},"source":["code:internal/tray/tray.go"],"paths":["internal/cli/worker_start.go"],"test":"internal/tray/tray_test.go::TestStartRunsCommandAndRefreshes","via":["test"],"logs":[],"noLog":"The test records the command and refresh."} -->

#### Scenario: Confirm before stopping sessions that may be affected

- **WHEN** the tray sees running sessions that might end when the Worker stops
- **THEN** it asks for confirmation before issuing the stop command

[Source](../../../internal/tray/tray.go) · [TestStopConfirmsWhenSessionsCouldEnd](../../../internal/tray/tray_test.go)

<!-- transition {"id":"worker-presence-tray.tray-stop","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"stop","outcome":"confirmed","stay":"Cancel leaves the process running. Proceeding refreshes reported status.","requires":["confirmed","no-sessions"],"expect":{"confirms_before_stop":true},"source":["code:internal/tray/tray.go"],"paths":["internal/cli/worker_down.go"],"test":"internal/tray/tray_test.go::TestStopConfirmsWhenSessionsCouldEnd","via":["test"],"logs":[],"noLog":"The tray fixture checks confirmation and invokes only the selected action."} -->

#### Scenario: Stop without confirmation when there are no affected sessions

- **WHEN** the user chooses Stop for a Worker that reports no affected sessions
- **THEN** the tray invokes the stop command without an extra confirmation

[Source](../../../internal/tray/tray.go) · [TestStopWithoutSessionsDoesNotAsk](../../../internal/tray/tray_test.go)

<!-- transition {"id":"worker-presence-tray.tray-stop-empty","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"stop","outcome":"no-sessions","stay":"The tray refreshes the selected Worker’s stopped state.","expect":{"confirmation_count":0,"stop_invoked":true},"source":["code:internal/tray/tray.go"],"paths":["internal/cli/worker_down.go"],"test":"internal/tray/tray_test.go::TestStopWithoutSessionsDoesNotAsk","via":["test"],"logs":[],"noLog":"The fixture checks the prompt count and executed command."} -->

#### Scenario: Pass the intended pause mode explicitly

- **WHEN** the user selects Pause from an out-of-date tray view
- **THEN** the command requests pause and does not accidentally toggle the Worker back to active

[Source](../../../internal/tray/tray.go) · [TestStalePauseClickNeverResumes](../../../internal/tray/tray_test.go)

<!-- transition {"id":"worker-presence-tray.tray-pause","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"pause","outcome":"explicit","stay":"The refreshed view can present the actual new state.","expect":{"resume_invoked":false,"pause_target_explicit":true},"source":["code:internal/tray/tray.go"],"test":"internal/tray/tray_test.go::TestStalePauseClickNeverResumes","via":["test"],"logs":[],"noLog":"The tray fixture records the explicit CLI action."} -->

### Requirement: Support the Linux desktop in the tray

On Linux the tray SHALL offer an explicit action that opens the sign-in address again from the sign-in window. It SHALL add no automatic launch, dialog, confirmation or tick to the Connect and Sign in flow, and SHALL refuse every address that is not an absolute http or https address. A missing dialog program SHALL be reported without a dialog, and the AppIndicator hint SHALL appear only on GNOME.

#### Scenario: Open the sign-in address again from the Linux sign-in window

- **WHEN** the Linux sign-in window shows an address and the person presses "Open in browser"
- **THEN** the tray opens that address once with xdg-open and shows the window again with the same text. Without the press nothing is opened, and only Close ends the window

[Source](../../../internal/tray/signin_window.go) · [TestLinuxSignInWindowReopensTheAddress](../../../internal/tray/signin_window_test.go)

<!-- transition {"id":"worker-presence-tray.signin-reopen","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"open-signin-address","outcome":"reopened","stay":"The sign-in window keeps following the registration until it is closed or the registration is over.","requires":["reopened","refused"],"expect":{"addresses_opened":1,"window_shown_again":true,"automatic_opens_added":0,"dialogs_added":0},"source":["code:internal/tray/signin_window.go"],"paths":["cmd/minion-tray/gui.go","internal/tray/proc_unix.go","internal/tray/tray.go"],"test":"internal/tray/signin_window_test.go::TestLinuxSignInWindowReopensTheAddress","via":["test"],"logs":[],"noLog":"The fixture records the windows opened and the addresses handed to the opener."} -->

#### Scenario: Refuse an address that is not a web address

- **WHEN** the address to open is empty, starts with a dash, has another scheme, no host or credentials
- **THEN** no program is started and the tray reports the failure; a missing xdg-open names the xdg-utils package

[Source](../../../internal/tray/proc_unix.go) · [TestOpenAddressUsesXdgOpen](../../../internal/tray/proc_unix_test.go)

<!-- transition {"id":"worker-presence-tray.signin-reopen-refused","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"open-signin-address","outcome":"refused","stay":"The window stays open and shows the address to copy.","requires":["reopened","refused"],"expect":{"program_started":false,"only_argument_is_address":true},"source":["code:internal/tray/proc_unix.go"],"paths":["internal/tray/tray.go"],"test":"internal/tray/proc_unix_test.go::TestOpenAddressUsesXdgOpen","via":["test"],"logs":[],"noLog":"The test replaces xdg-open on PATH and reads the arguments it received."} -->

#### Scenario: Name a missing dialog program without a dialog

- **WHEN** the tray starts on a Linux desktop without zenity, qarma or matedialog
- **THEN** the menu shows a disabled line that names the zenity package and standard error says which windows cannot open and how to install it

[Source](../../../internal/tray/desktop.go) · [TestCheckDesktop](../../../internal/tray/desktop_test.go)

<!-- transition {"id":"worker-presence-tray.dialogs-missing","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"start-tray","outcome":"dialogs-missing","guard":"No dialog program is found on a desktop other than Windows or macOS.","stay":"The menu items that run commands without a dialog keep working.","expect":{"menu_line_names_package":true,"dialog_needed":false},"source":["code:internal/tray/desktop.go"],"paths":["cmd/minion-tray/gui.go"],"test":"internal/tray/desktop_test.go::TestCheckDesktop","via":["test"],"logs":["dialog-program-missing@stderr"]} -->

#### Scenario: Give the AppIndicator hint on GNOME only

- **WHEN** the tray starts on a desktop whose XDG_CURRENT_DESKTOP names GNOME, or on KDE, Xfce or Cinnamon
- **THEN** only the GNOME desktop gets the AppIndicator hint on standard error; the others get none

[Source](../../../internal/tray/desktop.go) · [TestCheckDesktop](../../../internal/tray/desktop_test.go)

<!-- transition {"id":"worker-presence-tray.gnome-hint","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"start-tray","outcome":"gnome-hint","guard":"XDG_CURRENT_DESKTOP names GNOME.","stay":"The hint is informational; the tray runs as on any desktop.","expect":{"hint_on_gnome":true,"hint_on_kde_xfce_cinnamon":false},"source":["code:internal/tray/desktop.go"],"paths":["cmd/minion-tray/gui.go"],"test":"internal/tray/desktop_test.go::TestCheckDesktop","via":["test"],"logs":["gnome-appindicator-hint@stderr"]} -->

### Requirement: Read the real status output in the tray

The tray's status parser MUST accept the real output of `minion worker status --json` built from the same commit, on Linux and on Windows.

#### Scenario: Read the real status output of the same commit

- **WHEN** the tray workflow runs the tray's status parser against `minion worker status --json` of a Worker that was never set up, on Linux and on Windows
- **THEN** every field the tray reads is present with the JSON type it expects and the menu shows the Worker stopped and not set up

[Source](../../../internal/tray/tray.go) · [TestStatusContract](../../../internal/tray/status_contract_test.go)

<!-- transition {"id":"worker-presence-tray.status-contract","from":"worker-presence-tray.tray-visible","to":"worker-presence-tray.tray-visible","actor":"operator","event":"read-real-status","outcome":"decoded","stay":"The tray keeps polling the status every five seconds.","expect":{"fields_checked":"all fields of Status","status_line":"Worker stopped","platforms":["linux","windows"]},"source":["code:internal/tray/tray.go","cli:worker status"],"paths":["internal/cli/worker_status.go","internal/worker/agent/status.go",".github/workflows/tray.yml"],"test":"internal/tray/status_contract_test.go::TestStatusContract","via":["test"],"logs":[],"noLog":"The test reads the command output and the tray view only."} -->
