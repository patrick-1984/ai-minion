package ops

import "reflect"

// OpDeviceHandsoff asks an Android Worker to show "Make this device
// hands-off" on the device (DESIGN-15 item 1): the Minion app opens the
// screen if it is in front, or posts a notification whose tap opens it. On
// the screen the person installs the Minion controller, pairs device control
// and the controller becomes the device owner, so that later installs need
// nobody at the device. Nothing is erased and no PC is needed. The answer says what
// reached the person (Delivery), never more.
const OpDeviceHandsoff = "device_handsoff"

// Deliveries of device_handsoff: what the app reported within a few seconds.
const (
	// HandsoffScreenOpened: the app showed the screen (Minion was in front).
	HandsoffScreenOpened = "screen_opened"
	// HandsoffNotified: the app posted the notification.
	HandsoffNotified = "notified"
	// HandsoffNotificationUnavailable: notifications cannot reach a person;
	// the screen opens when Minion is opened on the device.
	HandsoffNotificationUnavailable = "notification_unavailable"
	// HandsoffRequested: the request is stored; the app did not answer in
	// time (it shows it when it runs or is opened).
	HandsoffRequested = "requested"
	// HandsoffReady: the device is hands-off already.
	HandsoffReady = "ready"
)

// DeviceHandsoffArgs are the arguments of device_handsoff.
type DeviceHandsoffArgs struct {
	WorkerID string `json:"worker_id,omitempty"`
}

// Validate checks the Worker id.
func (a DeviceHandsoffArgs) Validate() error {
	if a.WorkerID != "" && !ValidUUIDv7(a.WorkerID) {
		return invalid("worker_id", "must be a UUIDv7")
	}
	return nil
}

// DeviceHandsoffResult is the answer of device_handsoff.
type DeviceHandsoffResult struct {
	// Delivery is one of the Handsoff* values.
	Delivery string `json:"delivery"`
	// Message says it in words for people.
	Message string `json:"message"`
}

func init() {
	Register(Op{
		Name: OpDeviceHandsoff,
		Summary: "Show \"Make this device hands-off\" on an Android Worker (owner or admin, like Install): the person installs the " +
			"Minion controller and makes it device owner with only the taps Android requires (nothing erased, no PC); afterwards installs need nobody at the device.",
		Scope: ScopeWorker, Actions: MustActionSet(ActionAppInstall), Mutates: true,
		Args: reflect.TypeFor[DeviceHandsoffArgs](), Result: reflect.TypeFor[DeviceHandsoffResult](),
	})
}
