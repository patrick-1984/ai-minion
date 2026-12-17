# Worker credential files and trusted installation paths Specification

## Purpose

Private Worker state and user-targeted installations depend on the verified owner of credential files and filesystem paths. These boundaries prevent an ambiguous or changed path from redirecting state access.

## Requirements

### Requirement: Resolve an installation path under the selected account's trust rules

When setup creates a Unix state directory for a selected user, it SHALL assign only created paths to that account. The installer SHALL refuse an untrusted ancestor before creating files and avoid following links during ownership changes.

#### Scenario: New private state directories get ownership for the selected user

- **WHEN** privileged setup creates missing directories for a selected worker profile
- **THEN** ownership is assigned to the newly created paths, and previously existing directories retain their owners.

[Source](../../../internal/worker/service/trusted.go) · [TestOpenTrustedDirCreatesAndGivesEveryCreatedDirectoryOnly](../../../internal/worker/service/trusted_test.go)

<!-- transition {"id":"worker-private-state.create-selected-dirs","from":"worker-private-state.install-target","to":"worker-private-state.trusted-state","actor":"installer","event":"prepare-private-state","outcome":"created","entry":true,"requires":["created","untrusted-ancestor","ownership-failed"],"expect":{"newDirectoriesOwned":true,"existingDirectoriesChanged":false,"unixMode":"0700"},"source":["code:internal/worker/service/trusted.go"],"paths":["internal/worker/service/trusted_unix.go"],"test":"internal/worker/service/trusted_test.go::TestOpenTrustedDirCreatesAndGivesEveryCreatedDirectoryOnly","via":["test"],"logs":[],"noLog":"Directory creation is local and does not create Hub enrollment."} -->

#### Scenario: Untrusted linked ancestor cannot redirect state creation

- **WHEN** a requested custom state path traverses an untrusted symlink outside the selected user's home
- **THEN** the installer refuses and makes no owned directories on the target side of that link.

[Source](../../../internal/worker/service/trusted.go) · [TestOpenTrustedDirRefusesALinkedAncestorOutsideTheHome](../../../internal/worker/service/trusted_test.go)

<!-- transition {"id":"worker-private-state.state-ancestor-refused","from":"worker-private-state.install-target","to":"worker-private-state.install-target","actor":"installer","event":"prepare-private-state","outcome":"untrusted-ancestor","stay":"Choose an eligible state path before retrying setup.","expect":{"ownershipChanges":0,"targetDirectoriesCreated":0},"source":["code:internal/worker/service/trusted.go"],"paths":["internal/worker/service/trusted_unix.go"],"test":"internal/worker/service/trusted_test.go::TestOpenTrustedDirRefusesALinkedAncestorOutsideTheHome","via":["test"],"logs":[],"noLog":"The ancestor verification fails before a target path is used."} -->

#### Scenario: Ownership assignment failure prevents successful setup state

- **WHEN** the selected user cannot be assigned ownership of a directory created for its profile
- **THEN** the installer returns the ownership error.

[Source](../../../internal/worker/service/trusted.go) · [TestOpenTrustedDirPropagatesChownError](../../../internal/worker/service/trusted_test.go)

<!-- transition {"id":"worker-private-state.state-owner-failure","from":"worker-private-state.install-target","to":"worker-private-state.install-target","actor":"installer","event":"prepare-private-state","outcome":"ownership-failed","stay":"The operator can retry with a valid owner and access.","expect":{"statePreparationSucceeded":false},"source":["code:internal/worker/service/trusted.go"],"paths":["internal/worker/service/trusted_unix.go"],"test":"internal/worker/service/trusted_test.go::TestOpenTrustedDirPropagatesChownError","via":["test"],"logs":[],"noLog":"The verification checks a failed local ownership operation only."} -->

#### Scenario: Trusted owner link can resolve within its allowed trust boundary

- **WHEN** the state directory contains a different state path linked by its trusted owner from a protected directory
- **THEN** the supported path resolves, and a link that climbs outside the built path is refused.

[Source](../../../internal/worker/service/trusted_unix.go) · [TestOpenTrustedDirFollowsOnlyLinksOfTheTrustedOwner](../../../internal/worker/service/trusted_test.go)

<!-- transition {"id":"worker-private-state.trusted-link","from":"worker-private-state.trusted-state","to":"worker-private-state.trusted-state","actor":"installer","event":"resolve-state-link","outcome":"scoped","stay":"The opened handle remains bound to its validated target.","expect":{"trustedLinkResolved":true,"climbingLinkResolved":false},"source":["code:internal/worker/service/trusted_unix.go"],"paths":["internal/worker/service/trusted.go"],"test":"internal/worker/service/trusted_test.go::TestOpenTrustedDirFollowsOnlyLinksOfTheTrustedOwner","via":["test"],"logs":[],"noLog":"The path-resolution probe does not run enrollment."} -->

#### Scenario: Ownership walk refuses a path replaced by a symlink

- **WHEN** a directory entry becomes a symbolic link while the ownership walk is in progress
- **THEN** the walk changes no entries through the replacement link.

[Source](../../../internal/worker/service/trusted.go) · [TestChownTreeDoesNotFollowADirectorySwappedForALinkDuringTheWalk](../../../internal/worker/service/trusted_test.go)

<!-- transition {"id":"worker-private-state.chown-swapped","from":"worker-private-state.trusted-state","to":"worker-private-state.trusted-state","actor":"installer","event":"assign-state-ownership","outcome":"foreign-target-skipped","stay":"Only entries inside the trusted directory remain eligible.","expect":{"linkedTargetOwnershipChanged":false},"source":["code:internal/worker/service/trusted.go"],"paths":["internal/worker/service/trusted_unix.go"],"test":"internal/worker/service/trusted_test.go::TestChownTreeDoesNotFollowADirectorySwappedForALinkDuringTheWalk","via":["test"],"logs":[],"noLog":"The assertion observes filesystem ownership boundaries."} -->

#### Scenario: Private installer file replacement does not follow a link at the destination

- **WHEN** the installer writes a settings file at a trusted directory path with an existing symbolic link at that name
- **THEN** it replaces the directory entry and assigns the verified destination ownership without changing the earlier link target.

[Source](../../../internal/worker/service/trusted.go) · [TestWriteFileInReplacesAndGivesTheFileAndNeverFollowsALink](../../../internal/worker/service/trusted_test.go)

<!-- transition {"id":"worker-private-state.stage-file","from":"worker-private-state.trusted-state","to":"worker-private-state.trusted-state","actor":"installer","event":"publish-private-file","outcome":"replaced","stay":"The selected user's state uses the replaced destination file.","expect":{"destinationRegularFile":true,"priorLinkTargetChanged":false},"source":["code:internal/worker/service/trusted.go"],"paths":["internal/identity/privatetemp.go"],"test":"internal/worker/service/trusted_test.go::TestWriteFileInReplacesAndGivesTheFileAndNeverFollowsALink","via":["test"],"logs":[],"noLog":"File publication is local to the verified opened directory."} -->

### Requirement: Check credential access on the object opened for reading

Private credential readers SHALL require an owner-qualified regular file and read through the inspected open descriptor. Replacing a credential atomically SHALL permit the next request to use the replacement after its own checks.

#### Scenario: Read returns the checked file after its path is replaced

- **WHEN** the client already opened and verified an owner-private file and another process atomically replaces the path
- **THEN** the existing read still returns the file tied to the checked descriptor.

[Source](../../../internal/identity/perm.go) · [TestOpenPrivateKeepsReadingTheCheckedFile](../../../internal/identity/openprivate_unix_test.go)

<!-- transition {"id":"worker-private-state.private-descriptor","from":"worker-private-state.credential-path","to":"worker-private-state.credential-path","actor":"caller","event":"read-private-credential","outcome":"checked-handle","entry":true,"stay":"The next read must check a new descriptor.","requires":["checked-handle","symlink-refused"],"expect":{"readUsesVerifiedDescriptor":true},"source":["code:internal/identity/perm.go"],"paths":["internal/identity/perm_unix.go"],"test":"internal/identity/openprivate_unix_test.go::TestOpenPrivateKeepsReadingTheCheckedFile","via":["test"],"logs":[],"noLog":"The probe reads known fixture contents without displaying credentials."} -->

#### Scenario: Symbolic link is refused even when its target is owner-private

- **WHEN** the configured credential path is a symlink to an otherwise protected file
- **THEN** the client refuses the link itself.

[Source](../../../internal/identity/perm_unix.go) · [TestOpenPrivateRefusesASymlinkEvenToAPrivateFile](../../../internal/identity/openprivate_unix_test.go)

<!-- transition {"id":"worker-private-state.private-symlink","from":"worker-private-state.credential-path","to":"worker-private-state.credential-path","actor":"caller","event":"read-private-credential","outcome":"symlink-refused","stay":"Supply the regular owner-private path directly.","expect":{"credentialRead":false},"source":["code:internal/identity/perm_unix.go"],"paths":["internal/identity/perm.go"],"test":"internal/identity/openprivate_unix_test.go::TestOpenPrivateRefusesASymlinkEvenToAPrivateFile","via":["test"],"logs":[],"noLog":"Credential verification fails before the target body is read."} -->

#### Scenario: Hub API client uses the verified replacement on its next call

- **WHEN** a private API key file is replaced atomically between two authenticated API calls
- **THEN** the later call uses the replacement key, while a symlink at the same path is refused.

[Source](../../../internal/client/hub.go) · [TestHubAPIKeyFileSymlinkRefusedAndAtomicRotationUsed](../../../internal/client/hub_private_unix_test.go)

<!-- transition {"id":"worker-private-state.rotate-key-file","from":"worker-private-state.credential-path","to":"worker-private-state.credential-path","actor":"caller","event":"reload-hub-credential","outcome":"updated","stay":"Every request continues to validate the current private credential path.","expect":{"replacementKeyUsed":true,"linkedKeyUsed":false},"source":["code:internal/client/hub.go"],"paths":["internal/identity/perm_unix.go"],"test":"internal/client/hub_private_unix_test.go::TestHubAPIKeyFileSymlinkRefusedAndAtomicRotationUsed","via":["test"],"logs":[],"noLog":"The authentication fixture observes key rotation through a throw-away endpoint."} -->
