package proto

// The Android controller (ACTION-PLAN "One-time setup and authority" items
// 2-5, AND-05 managed path, AND-12, AND-14): a separate, small signed Android
// package with its own UID (android/controller) that holds device owner on a
// fully managed device. It never talks to the Hub itself: the Minion app
// relays between it and the Worker, and the Worker relays over its existing
// authenticated Hub connection with the private call op app_job_v1. Every
// privileged operation is authorized by the Hub, never by the Worker or a
// file a shell wrote:
//
//   - Enrollment (kind controller_enroll): during setup the controller makes
//     its own key (Android Keystore, ECDSA P-256) and signs an enrollment
//     statement that carries the single-use binding secret of the Hub's
//     provisioning QR. The Hub binds that key to the Worker that presents it,
//     once; the controller pinned the Hub root key from the same QR.
//   - Managed install (kind managed_authorize): the controller copies the
//     job's bytes once into its own storage and signs the facts it read
//     itself (package, version, signers, digest, job id and a fresh nonce).
//     The Hub re-decides the job's original actor, matches the digest the job
//     was routed with and answers with a short-lived authorization signed by
//     its operational key (identity.PurposeControllerOp) that binds those
//     facts, the controller key, the enrollment and the job. The controller
//     verifies it (the Hub certificate against the pinned root, the
//     signature, the nonce, the key) and the bytes it streams into the
//     PackageInstaller session.
//   - Results (kind result, controller_result): the controller signs every
//     outcome; the Hub verifies it against the enrolled key and records
//     whether it was verified, so a mixed pair never claims a privileged
//     outcome it cannot prove.
//   - Package operations (op device_packages): the Hub signs the operation
//     itself when it routes it; the controller verifies and runs it.

// FeatureAndroidControllerV1 is announced by an Android Worker whose app
// relays to the controller (the facts, authorizations and results above, the
// enrollment and device_packages). It says nothing about whether a controller
// is installed or enrolled: that is the controller block of the device status
// (android.status.v1), published live.
const FeatureAndroidControllerV1 = "android.controller.v1"

// Kinds of an AppJobArgs for the controller (app_job_v1).
const (
	// AppJobControllerEnroll binds a controller key to the Worker.
	AppJobControllerEnroll = "controller_enroll"
	// AppJobManagedAuthorize asks for the authorization of a managed install.
	AppJobManagedAuthorize = "managed_authorize"
	// AppJobControllerHandsoff asks the Hub for what an existing device needs
	// to become hands-off (DESIGN-15 item 1): a one-time enrollment code bound
	// to this Worker, the Hub root and the verified controller APK of the
	// Hub's release (AppJobAnswer.Handsoff). An older Hub refuses the kind,
	// so the device stops before anything changes on it.
	AppJobControllerHandsoff = "controller_handsoff"
)

// ControllerHandsoff is the Hub's answer to controller_handsoff.
type ControllerHandsoff struct {
	// Binding is the single-use enrollment code (secret) for this Worker.
	Binding string `json:"binding"`
	// HubRoot is the Hub root public key (32 bytes).
	HubRoot []byte `json:"hub_root"`
	// ControllerURL and ControllerSHA256 are the signed controller APK of
	// the Hub's release (verified checksums), ControllerTag its release.
	ControllerURL    string `json:"controller_url,omitempty"`
	ControllerSHA256 string `json:"controller_sha256,omitempty"`
	ControllerTag    string `json:"controller_tag,omitempty"`
	// ExpiresAtMS is when the code stops working (unix milliseconds).
	ExpiresAtMS int64 `json:"expires_at_ms"`
}

// Domain separation of the controller's ECDSA signatures: the controller
// signs "minion/v1/<purpose>" 0x00 payload with SHA256withECDSA, the same
// layout as identity.SignedMessage.
const (
	ControllerPurposeEnroll = "controller-enroll"
	ControllerPurposeFacts  = "controller-facts"
	ControllerPurposeResult = "controller-result"
)

// ControllerSigned is a payload with its signature: the exact bytes that were
// signed (JSON, base64 on the wire) and the signature. The receiver verifies
// before it decodes anything.
type ControllerSigned struct {
	Payload []byte `json:"payload"`
	Sig     []byte `json:"sig"`
}

// ControllerAuthorization is what the Hub hands the controller for one
// operation: the payload ([ControllerOpPayload] as JSON), the Ed25519
// signature of the Hub's operational key over it (purpose controller-op) and
// that key's certificate (identity.HubCert, 153 bytes), which the controller
// verifies against the Hub root it pinned at enrollment.
type ControllerAuthorization struct {
	Payload []byte `json:"payload"`
	Sig     []byte `json:"sig"`
	HubCert []byte `json:"hub_cert"`
}

// ControllerEnrollPayload is the payload of an enrollment statement.
type ControllerEnrollPayload struct {
	V int `json:"v"`
	// Binding is the single-use binding secret of the provisioning QR.
	Binding string `json:"binding"`
	// Key is the controller's public key (X.509 SubjectPublicKeyInfo, DER).
	Key []byte `json:"key"`
	// HubRoot is the Hub root public key the controller pinned (32 bytes).
	HubRoot     []byte `json:"hub_root"`
	Package     string `json:"package"`
	VersionCode int64  `json:"version_code"`
	DeviceOwner bool   `json:"device_owner"`
}

// ControllerFactsPayload is what the controller read itself from the bytes
// it copied for a managed install.
type ControllerFactsPayload struct {
	V     int    `json:"v"`
	JobID string `json:"job_id"`
	// Generation is the Worker's hand-off generation of the job.
	Generation int `json:"generation"`
	// Nonce is fresh per copy; the authorization must echo it.
	Nonce       []byte   `json:"nonce"`
	Package     string   `json:"package"`
	VersionCode int64    `json:"version_code"`
	VersionName string   `json:"version_name,omitempty"`
	Signers     []string `json:"signers"`
	SHA256      string   `json:"sha256"`
	Size        int64    `json:"size"`
	// KeyID is the SHA-256 (hex) of the controller's public key.
	KeyID       string `json:"key_id"`
	DeviceOwner bool   `json:"device_owner"`
}

// Operations of a [ControllerOpPayload].
const (
	ControllerOpInstall  = "install"
	ControllerOpPackages = "packages"
	// ControllerOpWorkerUpdate authorizes an independently approved signed
	// Minion Worker upgrade over the managed install transport.
	ControllerOpWorkerUpdate = "worker_update"
	ControllerWorkerPackage  = "cc.nasz.minion"
	// ControllerOpEnrolled confirms an enrollment: the Hub signs it with the
	// answer to controller_enroll, so a controller adopted on an existing
	// device commits the Hub root it was given only once the Hub that holds
	// that root confirmed its key (DESIGN-15 revision 6).
	ControllerOpEnrolled = "enrolled"
)

// ControllerOpPayload is the payload of a [ControllerAuthorization].
type ControllerOpPayload struct {
	V  int    `json:"v"`
	Op string `json:"op"`
	// WorkerID, Binding (the enrollment's binding id) and KeyID bind the
	// authorization to one enrolled controller of one Worker.
	WorkerID string `json:"worker_id"`
	Binding  string `json:"binding"`
	KeyID    string `json:"key_id"`
	// ID is the job id (install) or the operation id (packages).
	ID string `json:"id"`
	// Install: the facts the controller signed, echoed.
	Generation  int      `json:"generation,omitempty"`
	Nonce       []byte   `json:"nonce,omitempty"`
	Package     string   `json:"package"`
	VersionCode int64    `json:"version_code,omitempty"`
	Signers     []string `json:"signers,omitempty"`
	SHA256      string   `json:"sha256,omitempty"`
	Size        int64    `json:"size,omitempty"`
	// Intent is the install intent of the job (install, update_only,
	// reinstall).
	Intent string `json:"intent,omitempty"`
	// Packages: the action (list, hide, unhide, disable, enable, power).
	Action string `json:"action,omitempty"`
	// IssuedAtMS and TTLMS bound the authorization in time.
	IssuedAtMS int64 `json:"issued_at_ms"`
	TTLMS      int64 `json:"ttl_ms"`
	// Actor names who asked, for the controller's own record.
	Actor string `json:"actor,omitempty"`
}

// ControllerResultPayload is the payload of a controller's result.
type ControllerResultPayload struct {
	V  int    `json:"v"`
	Op string `json:"op"`
	ID string `json:"id"`
	// Generation is the job's hand-off generation (install).
	Generation int    `json:"generation,omitempty"`
	KeyID      string `json:"key_id"`
	// Outcome is installed, already_installed, failed, refused, cancelled
	// or interrupted (install), ok, refused, unsupported or failed (packages).
	Outcome string `json:"outcome"`
	// Code is a snake_case reason code, Message the platform's message.
	Code                 string   `json:"code,omitempty"`
	Message              string   `json:"message,omitempty"`
	Status               int      `json:"status,omitempty"`
	Package              string   `json:"package,omitempty"`
	VersionCode          int64    `json:"version_code,omitempty"`
	Signers              []string `json:"signers,omitempty"`
	SHA256               string   `json:"sha256,omitempty"`
	InstalledVersionCode int64    `json:"installed_version_code,omitempty"`
	AtMS                 int64    `json:"at_ms"`
	// ResultSHA256 is the SHA-256 (hex) of the canonical bytes of a complete
	// package operation result (ops.DevicePackagesResult.Canonical, Gate B
	// #7); empty for installs.
	ResultSHA256 string `json:"result_sha256,omitempty"`
}

// Install outcomes of a [ControllerResultPayload].
const (
	ControllerInstalled        = "installed"
	ControllerAlreadyInstalled = "already_installed"
	ControllerFailed           = "failed"
	ControllerRefused          = "refused"
	ControllerCancelled        = "cancelled"
	// ControllerInterrupted: the session is gone without a result and the
	// installed package does not prove the install (an unknown outcome).
	ControllerInterrupted = "interrupted"
	ControllerOK          = "ok"
	ControllerUnsupported = "unsupported"
)

// Refusal codes of the controller kinds of app_job_v1.
const (
	ControllerNotEnrolled      = "controller_not_enrolled"
	ControllerBadSignature     = "controller_bad_signature"
	ControllerFactsMismatch    = "controller_facts_mismatch"
	ControllerBindingInvalid   = "controller_binding_invalid"
	ControllerAlreadyEnrolled  = "controller_already_enrolled"
	ControllerNoSigner         = "controller_hub_cannot_sign"
	ControllerVerifiedDetail   = "controller=verified"
	ControllerUnverifiedDetail = "controller=unverified"
)
