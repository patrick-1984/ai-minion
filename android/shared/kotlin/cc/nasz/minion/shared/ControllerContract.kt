// The contract between the Minion app and the Minion controller (android/controller), shared by both builds
// (android/shared). The controller is a separate package with its own UID that holds device owner on a fully
// managed device; the app (and so every terminal of the device) runs under another UID and can neither act
// with the controller's authority nor read its keys. Every privileged operation needs the Hub's signed
// authorization, which the controller verifies itself (Authorization.kt); the Binder interface below only
// moves bytes and statements.
// SPDX-License-Identifier: Apache-2.0
package cc.nasz.minion.shared

object ControllerContract {
    const val WORKER_PACKAGE = "cc.nasz.minion"
    const val CONTROLLER_PACKAGE = "cc.nasz.minion.controller"

    /** The controller's service; bound only with [PERMISSION_CONTROLLER] (signature level, declared by both). */
    const val CONTROLLER_SERVICE = "cc.nasz.minion.controller.ControllerService"
    /** The app's link service the controller uses during setup; bound only with [PERMISSION_LINK]. */
    const val LINK_SERVICE = "cc.nasz.minion.ControllerLinkService"

    const val PERMISSION_CONTROLLER = "cc.nasz.minion.permission.CONTROLLER"
    const val PERMISSION_LINK = "cc.nasz.minion.permission.CONTROLLER_LINK"

    /** The interface token of both Binder interfaces. */
    const val DESCRIPTOR = "cc.nasz.minion.shared.Controller.v1"

    // Transactions of the controller service. Every answer is one JSON string ([MiniJson]).
    /** -> status: device_owner, user, version_code, enrolled (key made, setup done), hub_root, key_id, reason. */
    const val TX_STATUS = 1
    /** job id, generation, a read-only file descriptor, size, sha256 -> {facts:{payload,sig}} or {code,reason}. */
    const val TX_STAGE = 2
    /** job id, generation, authorization JSON -> {accepted} or {code,reason}; the outcome comes with TX_JOB. */
    const val TX_COMMIT = 3
    /** job id -> the job: state, code, reason, result:{payload,sig}. */
    const val TX_JOB = 4
    /** job id -> cancels a job that is not committed. */
    const val TX_CANCEL = 5
    /** request JSON {op_id, action, package, authorization} -> the result JSON (ops.DevicePackagesResult). */
    const val TX_PACKAGES = 6
    // The optional paired adb path (device control, moved into the controller, D18): the raw legacy channel for a
    // dedicated Worker. The adb key and the connection stay in the controller's UID.
    /**
     * launch token (64 hex, the app's, Gate B #21; "" lets the controller make one) -> {token} for this Worker start
     * (the app passes it to the Worker's stdin) or {code, reason}. Sent again with the same token after the controller
     * restarted, so the Worker's bridge comes back without a Worker restart.
     */
    const val TX_BRIDGE_START = 7
    /** -> the answer string, then a socket-pair end (ParcelFileDescriptor) carrying one bridge connection. */
    const val TX_BRIDGE_CONNECT = 8
    /** Ends the bridge of the Worker start. */
    const val TX_BRIDGE_STOP = 9
    /** share mode (none, all, select, later, "" unknown) -> sharing turned on disables device control. */
    const val TX_BRIDGE_SHARE = 10
    // Make this device hands-off (DESIGN-15): an existing device becomes fully managed without a reset. A controller
    // that serves these reports "handsoff" in TX_STATUS; an older one answers nothing (the app installs the new one).
    /** on ("1") or off ("0") -> the controller's setup mode of device control (pair and connect for setup only). */
    const val TX_HANDSOFF_SETUP = 11
    /** "check" or "owner" -> the preflight (accounts, users, owners) or `dpm set-device-owner`, as JSON. */
    const val TX_HANDSOFF_SHELL = 12
    /** hub, hub root (base64), one-time code -> {statement} (the signed enrollment) or {code, reason}. */
    const val TX_HANDSOFF_ENROLL = 13
    /** the Hub's signed confirmation (JSON) -> {ok} once the Hub root is committed, or {reason}. */
    const val TX_HANDSOFF_CONFIRM = 14
    /** Extra of the device control screen: open the pairing for the hands-off setup at once. */
    const val EXTRA_HANDSOFF = "cc.nasz.minion.extra.HANDSOFF"

    /** The controller's device control screen (exported with [PERMISSION_CONTROLLER]). */
    const val DEVICE_CONTROL_ACTIVITY = "cc.nasz.minion.devicecontrol.DeviceControlActivity"

    // Transactions of the app's link service (setup only).
    /** hub, code -> the app keeps the join and joins once its service runs. */
    const val TX_LINK_JOIN = 101
    /** enrollment statement JSON {payload,sig} -> the app hands it to its Worker (enroll.json). */
    const val TX_LINK_ENROLL = 102
    /** -> {joined, enrolled, reason}: what the app knows about the join and the Hub's answer to the enrollment. */
    const val TX_LINK_STATE = 103

    /** Extra of the intent with which the controller opens the app after setup. */
    const val EXTRA_FROM_CONTROLLER = "cc.nasz.minion.extra.FROM_CONTROLLER"

    // Codes of a refusal or a failure (snake_case, as on the Hub).
    const val CODE_NOT_OWNER = "controller_not_device_owner"
    const val CODE_NOT_ENROLLED = "controller_not_enrolled"
    const val CODE_AUTHORIZATION = "authorization_refused"
    const val CODE_DIGEST = "digest_mismatch"
    const val CODE_REFUSED = "refused_by_check"
    const val CODE_STAGING = "staging_failed"
    const val CODE_UNKNOWN_JOB = "unknown_job"
    const val CODE_CALLER = "caller_refused"
    const val CODE_PROTECTED = "protected_package"
    const val CODE_UNSUPPORTED = "unsupported_by_backend"
    const val CODE_PLATFORM = "platform_refused"
    const val CODE_NOT_INSTALLED = "not_installed"
    const val CODE_BUSY = "controller_busy"
}
