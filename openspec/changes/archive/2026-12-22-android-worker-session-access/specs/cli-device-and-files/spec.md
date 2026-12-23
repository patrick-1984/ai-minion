## MODIFIED Requirements

### Requirement: Prepare file operations against the selected local and remote roots

The CLI SHALL use the specialized file client for listing and transfer, resolve the specified Worker and target scope, and reject a local destination outside the caller’s working root before network activity.

#### Scenario: Select the specialized file command aliases

- **WHEN** an operator requests file listing, pull or push through the CLI
- **THEN** the specialized commands replace the generated aliases and use the file-specific arguments and data client

[Source](../../../internal/cli/files.go) · [TestFilesCommandsReplaceTheDerivedOnes](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.file-commands","from":"worker.ready","to":"cli-device-and-files.file-cli","actor":"operator","event":"open-file-command","outcome":"selected","expect":{"specializedCommandsRegistered":true},"source":["code:internal/cli/files.go","cli:files","cli:files ls","cli:files pull","cli:files push"],"test":"internal/cli/files_test.go::TestFilesCommandsReplaceTheDerivedOnes","via":["test"],"logs":[],"noLog":"Selecting a CLI command does not create a transfer."} -->

#### Scenario: Allow an explicit Worker target for Minion files

- **WHEN** an operator supplies a Worker without a session for a compatible Minion files operation
- **THEN** the wrapper constructs the Worker-scoped file area for list, pull or push and preserves it when calling through the local session daemon

[Source](../../../internal/cli/files.go) · [TestFilesWorkerTarget](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.file-area","from":"cli-device-and-files.file-cli","to":"cli-device-and-files.file-cli","actor":"operator","event":"resolve-files-target","outcome":"worker-area","stay":"Use the explicitly selected Worker and area.","expect":{"workerAreaSelected":true},"source":["code:internal/cli/files.go"],"test":"internal/cli/files_test.go::TestFilesWorkerTarget","via":["test"],"logs":[],"noLog":"Target parsing constructs the request before opening a file transfer."} -->

#### Scenario: Refuse a pull destination outside the working root

- **WHEN** the operator gives a local output path beyond the permitted folder
- **THEN** the CLI refuses before making a network request or publishing a file

[Source](../../../internal/cli/files.go) · [TestFilesPullRefusesADestinationOutsideTheFolderBeforeTheNetwork](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.root-validation","from":"cli-device-and-files.file-cli","to":"cli-device-and-files.file-cli","actor":"operator","event":"pull-file","outcome":"local-refusal","stay":"Choose a path inside the caller’s working folder.","expect":{"networkRequests":0,"destinationPublished":false},"source":["code:internal/cli/files.go","cli:files pull"],"test":"internal/cli/files_test.go::TestFilesPullRefusesADestinationOutsideTheFolderBeforeTheNetwork","via":["test"],"logs":[],"noLog":"Local validation fails before requesting transfer admission."} -->

#### Scenario: Accept a relative local source in the push plan

- **WHEN** an operator names a file under the working folder with a relative spelling
- **THEN** the wrapper builds its verified source plan and maps the intended remote destination

[Source](../../../internal/cli/files.go) · [TestFilesPushPlanCommandWithDotSlash](../../../internal/cli/files_test.go)

<!-- transition {"id":"cli-device-and-files.file-push","from":"cli-device-and-files.file-cli","to":"cli-device-and-files.file-cli","actor":"operator","event":"push-file","outcome":"planned","stay":"Submit the plan through the selected transfer route.","expect":{"relativeSourceAccepted":true},"source":["code:internal/cli/files.go","cli:files push"],"test":"internal/cli/files_test.go::TestFilesPushPlanCommandWithDotSlash","via":["test"],"logs":[],"noLog":"The plan describes the source before final destination publication."} -->
