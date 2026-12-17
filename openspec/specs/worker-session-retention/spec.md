# Worker Session Creation and Retention Specification

## Purpose

The Worker creates sessions without disturbing existing terminals, stores Keep choices where the host supports them, and recovers saved layouts subject to current local policy.

## Requirements

### Requirement: Create a new terminal under a distinct safe name

The Worker SHALL validate creation arguments and use the explicit program vector directly or the configured interactive shell by default. An automatic name SHALL avoid live, kept and reserved names. Reuse of the lowest free name is allowed where the host can report stable instances.

#### Scenario: Use the lowest currently free eligible name

- **WHEN** the selected host supplies session instances and an unnamed creation is allowed
- **THEN** the Worker chooses the lowest eligible free minion number and creates one detached terminal

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionCreateNamesWithTheLowestFreeNumber](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-retention.create-lowest","from":"worker.ready","to":"worker.selected","actor":"client","event":"create-terminal","outcome":"created","requires":["created","conservative-name","conflict","unknown"],"expect":{"lowestFreeUsed":true},"source":["code:internal/worker/agent/exec_sessions.go","op:session_create","cli:session_create","migration:worker/0001_session_counter"],"paths":["internal/worker/term/tmux/create.go"],"test":"internal/worker/agent/exec_test.go::TestSessionCreateNamesWithTheLowestFreeNumber","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Use monotonic names when terminal instances are unavailable

- **WHEN** the terminal host cannot attest session instances
- **THEN** a name already issued is not reused for a different terminal

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionCreateWithoutInstancesNeverReusesANumber](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-retention.legacy-name","from":"worker.ready","to":"worker.selected","actor":"client","event":"create-terminal","outcome":"conservative-name","expect":{"previousNumberReused":false},"source":["code:internal/worker/agent/exec_sessions.go","op:session_create"],"test":"internal/worker/agent/exec_test.go::TestSessionCreateWithoutInstancesNeverReusesANumber","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Report a race for an explicitly selected name

- **WHEN** another terminal takes the requested name while creation is in progress
- **THEN** the Worker returns conflict and leaves the existing session untouched

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionCreateLosingARaceForTheNameIsAConflict](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-retention.create-conflict","from":"worker.ready","to":"worker.ready","actor":"client","event":"create-terminal","outcome":"conflict","stay":"Choose another name or retry without an explicit user name.","expect":{"code":"conflict","existingSessionChanged":false},"source":["code:internal/worker/agent/exec_sessions.go","op:session_create"],"paths":["internal/worker/term/tmux/create.go"],"test":"internal/worker/agent/exec_test.go::TestSessionCreateLosingARaceForTheNameIsAConflict","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Keep a possible creation unknown without allocating another name

- **WHEN** the host may have started the session but cannot return final evidence
- **THEN** the Worker records unknown and attempts no automatically renamed replacement

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionCreateFailureAfterCreationIsUnknownAndNeverRetriedUnderAnotherName](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-retention.create-unknown","from":"worker.ready","to":"worker.ready","actor":"client","event":"create-terminal","outcome":"unknown","stay":"Inspect the terminal list before deciding on a new creation.","expect":{"outcome":"unknown","createCalls":1},"source":["code:internal/worker/agent/exec_sessions.go","op:session_create"],"paths":["internal/worker/agent/exec_write.go"],"test":"internal/worker/agent/exec_test.go::TestSessionCreateFailureAfterCreationIsUnknownAndNeverRetriedUnderAnotherName","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Pass a nonempty argument vector directly to the new pane

- **WHEN** the client supplies a working directory and a program with literal arguments
- **THEN** tmux starts that program directly with the supplied working directory and the typed call deduplicates repeats

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionCreatePassesCwdAndArgvAndDedups](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-retention.literal-program","from":"worker.ready","to":"worker.selected","actor":"client","event":"create-with-program","outcome":"created","expect":{"argvPreserved":true,"cwdPreserved":true,"createCalls":1},"source":["code:internal/worker/agent/exec_sessions.go","op:session_create"],"paths":["internal/worker/term/tmux/create.go"],"test":"internal/worker/agent/exec_test.go::TestSessionCreatePassesCwdAndArgvAndDedups","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Avoid names reserved in Keep and sharing choices

- **WHEN** the lowest candidate is kept or reserved by a saved share selection
- **THEN** automatic name allocation skips that candidate

[Source](../../../internal/worker/agent/exec_sessions.go) · [TestSessionCreateSkipsNamesOfASavedSelectionInAnyMode](../../../internal/worker/agent/exec_test.go)

<!-- transition {"id":"worker-session-retention.reserved-names","from":"worker.ready","to":"worker.selected","actor":"client","event":"create-with-reservations","outcome":"created","expect":{"reservedNameUsed":false},"source":["code:internal/worker/agent/exec_sessions.go"],"paths":["internal/worker/agent/exec_keep.go"],"test":"internal/worker/agent/exec_test.go::TestSessionCreateSkipsNamesOfASavedSelectionInAnyMode","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

### Requirement: Persist and expose Keep on supported hosts

A Worker SHALL advertise Keep only when its retention service is attached. It SHALL retain an eligible selected session and expose the stored flag in the session view. Forgetting a kept session SHALL remain possible when the session is gone, unshared or the Worker is preview-only.

#### Scenario: Announce Keep only when its store is attached

- **WHEN** the executor publishes its supported operation set
- **THEN** session_keep_set exists only when the executor has a Keep service

[Source](../../../internal/worker/agent/exec_keep.go) · [TestSessionKeepSetIsAnnouncedOnlyWithAKeepList](../../../internal/worker/agent/exec_keep_test.go)

<!-- transition {"id":"worker-session-retention.advertise-keep","from":"worker.ready","to":"worker.ready","actor":"worker","event":"announce-keep","outcome":"checked","stay":"Clients route Keep only to a Worker that announces it.","expect":{"advertisedWithoutKeepService":false,"advertisedWithKeepService":true},"source":["code:internal/worker/agent/exec_keep.go","op:session_keep_set","cli:session_keep_set","feature:session.keep.v1","worker:keep"],"paths":["internal/worker/agent/mod_keep.go"],"test":"internal/worker/agent/exec_keep_test.go::TestSessionKeepSetIsAnnouncedOnlyWithAKeepList","via":["test"],"logs":[],"noLog":"Capability advertisement is read-only."} -->

#### Scenario: Persist an eligible session and show the retained flag

- **WHEN** the caller marks a current shared session kept on a capable Worker
- **THEN** the keeper persists the record and session listing returns keep true

[Source](../../../internal/worker/agent/exec_keep.go) · [TestSessionKeepSetKeepsListsAndForgets](../../../internal/worker/agent/exec_keep_test.go)

<!-- transition {"id":"worker-session-retention.save-keep","from":"worker.selected","to":"worker-session-retention.kept","actor":"client","event":"keep-terminal","outcome":"kept","expect":{"listedKeep":true,"storedKeep":true},"source":["code:internal/worker/agent/exec_keep.go","op:session_keep_set"],"paths":["internal/worker/store/keep.go"],"test":"internal/worker/agent/exec_keep_test.go::TestSessionKeepSetKeepsListsAndForgets","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Allow forgetting despite a narrower policy

- **WHEN** an authorized caller disables Keep for a session that is unshared or on a preview-only Worker
- **THEN** the retained-session record is removed and the operation reports delivery

[Source](../../../internal/worker/agent/exec_keep.go) · [TestSessionKeepSetForgetsUnsharedAndOnPreviewOnly](../../../internal/worker/agent/exec_keep_test.go)

<!-- transition {"id":"worker-session-retention.forget-keep","from":"worker-session-retention.kept","to":"worker-session-retention.keep-cleared","actor":"client","event":"forget-terminal","outcome":"forgotten","end":true,"expect":{"outcome":"delivered","keepRecordPresent":false},"source":["code:internal/worker/agent/exec_keep.go","op:session_keep_set"],"paths":["internal/worker/store/keep.go"],"test":"internal/worker/agent/exec_keep_test.go::TestSessionKeepSetForgetsUnsharedAndOnPreviewOnly","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Follow the same kept instance when its session name changes

- **WHEN** tmux renames the terminal holding a known kept instance
- **THEN** the keeper updates the stored name and keeps its layout attached to that same instance

[Source](../../../internal/worker/keep/keeper.go) · [TestKeeperFollowsARename](../../../internal/worker/keep/keeper_tmux_test.go)

<!-- transition {"id":"worker-session-retention.rename-kept","from":"worker-session-retention.kept","to":"worker-session-retention.kept","actor":"worker-keeper","event":"rename-terminal","outcome":"followed","stay":"Save and restore under the current name.","expect":{"oldNameKept":false,"newNameKept":true},"source":["code:internal/worker/keep/keeper.go"],"paths":["internal/worker/store/keep.go"],"test":"internal/worker/keep/keeper_tmux_test.go::TestKeeperFollowsARename","via":["test"],"logs":[],"noLog":"The background rename reconciliation does not perform terminal input."} -->

### Requirement: Restore saved layout only when current policy and host allow it

The keeper SHALL save supported layout and resumable tool metadata, wait for a ready host and restore eligible missing kept sessions during startup or managed-host replacement. Preview-only and unshared sessions SHALL remain skipped. An incomplete restore SHALL preserve the previous good layout.

#### Scenario: Restore the saved layout of an eligible missing session

- **WHEN** the terminal host is ready and an eligible kept session is missing
- **THEN** the keeper rebuilds the saved tmux layout and preserves its Keep record

[Source](../../../internal/worker/keep/keeper.go) · [TestKeeperSavesAndRestoresAKeptSession](../../../internal/worker/keep/keeper_tmux_test.go)

<!-- transition {"id":"worker-session-retention.restore-kept","from":"worker-session-retention.kept","to":"worker.selected","actor":"worker-keeper","event":"restore-terminal","outcome":"restored","requires":["restored","unshared","preview","name-taken","incomplete"],"expect":{"sessionRestored":true,"layoutRestored":true},"source":["code:internal/worker/keep/keeper.go"],"paths":["internal/worker/term/tmux/layout.go"],"test":"internal/worker/keep/keeper_tmux_test.go::TestKeeperSavesAndRestoresAKeptSession","via":["test"],"logs":["session_restore@worker-audit"]} -->

#### Scenario: Keep the record while skipping an unshared restore

- **WHEN** a kept session no longer matches the Worker’s share policy
- **THEN** the keeper leaves its saved record intact and creates no terminal for it

[Source](../../../internal/worker/keep/keeper.go) · [TestRestoreSkipsKeptSessionsThatAreNotShared](../../../internal/worker/keep/keeper_test.go)

<!-- transition {"id":"worker-session-retention.restore-unshared","from":"worker-session-retention.kept","to":"worker-session-retention.kept","actor":"worker-keeper","event":"restore-terminal","outcome":"unshared","stay":"Restore may run if the session becomes eligible again.","expect":{"terminalCreated":false,"keepRowRetained":true},"source":["code:internal/worker/keep/keeper.go"],"paths":["internal/worker/store/keep.go"],"test":"internal/worker/keep/keeper_test.go::TestRestoreSkipsKeptSessionsThatAreNotShared","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Hold a due restore while the Worker is preview-only

- **WHEN** a restore pass runs with preview-only active
- **THEN** the keeper creates nothing and retains the due record, then restores after preview-only ends

[Source](../../../internal/worker/keep/keeper.go) · [TestRestoreDoesNothingOnAPreviewOnlyWorker](../../../internal/worker/keep/keeper_test.go)

<!-- transition {"id":"worker-session-retention.restore-preview","from":"worker-session-retention.kept","to":"worker-session-retention.kept","actor":"worker-keeper","event":"restore-terminal","outcome":"preview","stay":"Keep the due restore until local policy permits it.","expect":{"createdWhilePreview":false,"createdAfterPreview":true},"source":["code:internal/worker/keep/keeper.go"],"test":"internal/worker/keep/keeper_test.go::TestRestoreDoesNothingOnAPreviewOnlyWorker","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->

#### Scenario: Leave a recreated name intact when restore discovers it

- **WHEN** a different terminal takes the kept name before the rebuild starts
- **THEN** the keeper skips that name and leaves the existing terminal untouched

[Source](../../../internal/worker/keep/keeper.go) · [TestRestoreSkipsANameTakenMeanwhile](../../../internal/worker/keep/keeper_test.go)

<!-- transition {"id":"worker-session-retention.restore-taken","from":"worker-session-retention.kept","to":"worker-session-retention.kept","actor":"worker-keeper","event":"restore-terminal","outcome":"name-taken","stay":"Reconcile the kept name without replacing a running terminal.","expect":{"restoredCount":0,"auditRows":0},"source":["code:internal/worker/keep/keeper.go"],"paths":["internal/worker/term/tmux/layout.go"],"test":"internal/worker/keep/keeper_test.go::TestRestoreSkipsANameTakenMeanwhile","via":["test"],"logs":[],"noLog":"The restore treats a taken name as a skip."} -->

#### Scenario: Preserve the previous good layout after a failed rebuild

- **WHEN** tmux only creates part of a saved layout before restore fails
- **THEN** the keeper retains the full previous saved layout and records restore_failed

[Source](../../../internal/worker/keep/keeper.go) · [TestFailedRestoreDoesNotOverwriteTheSavedLayout](../../../internal/worker/keep/keeper_test.go)

<!-- transition {"id":"worker-session-retention.restore-incomplete","from":"worker-session-retention.kept","to":"worker-session-retention.kept","actor":"worker-keeper","event":"restore-terminal","outcome":"incomplete","stay":"Inspect the partial terminal before another restore attempt.","expect":{"savedLayoutChanged":false,"auditReason":"restore_failed"},"source":["code:internal/worker/keep/keeper.go"],"paths":["internal/worker/store/keep.go"],"test":"internal/worker/keep/keeper_test.go::TestFailedRestoreDoesNotOverwriteTheSavedLayout","via":["test"],"logs":[],"noLog":"The cited fixture checks the stated outcome. Delivery to a log sink is unmeasured."} -->
