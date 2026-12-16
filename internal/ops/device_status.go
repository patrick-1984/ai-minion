package ops

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

// DeviceRows turns an Android device status document (contract C2, schema
// 1, every field nullable, unknown = absent) into the effective state rows
// the Worker page shows: each blocked capability with the layer that blocks
// it, its reason code, since when and the shortest next action. The main
// capabilities that the document does not report are shown as unknown.
func DeviceRows(raw json.RawMessage) []DeviceStateRow { return DeviceRowsManaged(raw, false) }

// DeviceRowsManaged is DeviceRows for a Worker whose controller the Hub
// enrolled and serves (enrolled: the negotiated side of the controller,
// gate B finding 17). When the device also reports its controller ready,
// installing and updating apps is effectively ready through the controller:
// those rows say so instead of the ordinary installer's prerequisites, and
// the ordinary install-unknown-apps permission is still shown, but as what
// it is (needed by ordinary installs only), not as a block. Minion's own
// update keeps its ordinary row.
func DeviceRowsManaged(raw json.RawMessage, enrolled bool) []DeviceStateRow {
	var doc map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	var rows []DeviceStateRow
	add := func(r DeviceStateRow) {
		r.Name = proto.SafeText(r.Name, 64)
		r.State = proto.SafeText(r.State, 80)
		r.Layer = proto.SafeText(r.Layer, 80)
		r.Reason = proto.SafeText(r.Reason, 160)
		r.Since = proto.SafeText(r.Since, 40)
		r.NextAction = proto.SafeText(r.NextAction, 200)
		rows = append(rows, r)
	}
	unknown := func(name string) { add(DeviceStateRow{Name: name, State: "unknown (not reported)"}) }

	// The Worker service.
	if svc, ok := obj(doc, "service"); ok {
		r := DeviceStateRow{Name: "Worker service", State: "unknown"}
		running, hasRunning := boolean(svc, "running")
		wanted, hasWanted := boolean(svc, "wanted")
		switch {
		case hasRunning && running:
			r.State = "running"
		case hasWanted && !wanted:
			r.State, r.Blocked, r.Layer = "stopped on the device", true, "Minion app"
			r.Reason, r.NextAction = str(svc, "last_stop_source"), "Start it in the Minion app"
		case hasRunning:
			r.State, r.Blocked, r.Layer = "not running", true, "Android"
			r.Reason = str(svc, "last_stop_source")
			r.NextAction = "Waits for: " + orText(str(svc, "next_start"), "the next start Android permits")
		}
		add(r)
		if auto, ok := boolean(svc, "autostart"); ok && !auto {
			add(DeviceStateRow{Name: "Autostart", State: "off", Blocked: true, Layer: "Minion app setting", Reason: "autostart_disabled",
				NextAction: "Turn Autostart on in the Minion app"})
		}
	} else {
		unknown("Worker service")
	}

	// Pause.
	if p, ok := obj(doc, "pause"); ok {
		switch mode := str(p, "mode"); mode {
		case "", "none":
			add(DeviceStateRow{Name: "Pause", State: "not paused"})
		case "work":
			add(DeviceStateRow{Name: "Pause", State: "work paused (still connected)", Blocked: true, Layer: "Minion app", Reason: "pause_work",
				NextAction: "Resume work"})
		case "hard":
			add(DeviceStateRow{Name: "Pause", State: "disconnected by a local pause", Blocked: true, Layer: "Minion app", Reason: "pause_hard",
				NextAction: "Resume on the device"})
		default:
			add(DeviceStateRow{Name: "Pause", State: mode})
		}
	}

	// Power.
	if pw, ok := obj(doc, "power"); ok {
		if exempt, ok := boolean(pw, "exempt"); ok {
			if exempt {
				add(DeviceStateRow{Name: "Battery use", State: "unrestricted"})
			} else {
				add(DeviceStateRow{Name: "Battery use", State: "optimized", Blocked: true, Layer: "Android battery optimization",
					Reason: "battery_optimized", NextAction: "Allow unrestricted battery use for Minion in Android settings"})
			}
		} else {
			unknown("Battery use")
		}
		if bg, ok := boolean(pw, "background_restricted"); ok && bg {
			add(DeviceStateRow{Name: "Background use", State: "restricted", Blocked: true, Layer: "Android background restriction",
				Reason: "background_restricted", NextAction: "Allow background use for Minion in Android settings"})
		}
		var facts []string
		if v, ok := boolean(pw, "charging"); ok {
			facts = append(facts, map[bool]string{true: "charging", false: "on battery"}[v])
		}
		if v, ok := boolean(pw, "idle"); ok && v {
			facts = append(facts, "device idle (Doze)")
		}
		if v, ok := boolean(pw, "wake_lock_held"); ok {
			facts = append(facts, map[bool]string{true: "wake lock held", false: "no wake lock"}[v])
		}
		if len(facts) > 0 {
			r := DeviceStateRow{Name: "Power", State: strings.Join(facts, ", ")}
			r.Since = str(pw, "last_heartbeat")
			add(r)
		}
		if t := str(pw, "last_network_transition"); t != "" {
			add(DeviceStateRow{Name: "Last network change", State: t})
		}
	} else {
		unknown("Battery use")
	}

	// Notifications.
	if n, ok := obj(doc, "notifications"); ok {
		perm, hasPerm := boolean(n, "permission")
		ch, hasCh := boolean(n, "channel_enabled")
		switch {
		case hasPerm && !perm:
			add(DeviceStateRow{Name: "Notifications", State: "not allowed", Blocked: true, Layer: "Android permission",
				Reason: "notifications_denied", NextAction: "Allow notifications for Minion in Android settings (silent work does not need it)"})
		case hasCh && !ch:
			add(DeviceStateRow{Name: "Notifications", State: "channel muted", Blocked: true, Layer: "Android notification channel",
				Reason: "notification_channel_off", NextAction: "Turn the Minion notification channel on in Android settings"})
		case hasPerm || hasCh:
			add(DeviceStateRow{Name: "Notifications", State: "allowed"})
		default:
			unknown("Notifications")
		}
	} else {
		unknown("Notifications")
	}

	// Installs.
	install, hasInstall := obj(doc, "install")
	caps, _ := obj(install, "capabilities")
	ctlDoc, _ := obj(doc, "controller")
	managed := enrolled && str(ctlDoc, "state") == "ready"
	for _, c := range []struct{ key, name string }{
		{"new_app", "Install new apps"}, {"existing_app", "Update installed apps"}, {"self_update", "Update Minion"},
	} {
		if managed && c.key != "self_update" {
			add(DeviceStateRow{Name: c.name, State: "ready (device controller, nobody needed at the device)"})
			continue
		}
		capObj, ok := obj(caps, c.key)
		if !ok {
			unknown(c.name)
			continue
		}
		state := str(capObj, "state")
		r := DeviceStateRow{Name: c.name, State: orText(state, "unknown")}
		switch state {
		// conditional (AND-18): silent for apps Minion installed or owns; not a block of its own.
		case "", "ready", "available", "allowed", "ok", "silent", "conditional":
		default:
			r.Blocked = true
			r.Layer = orText(str(capObj, "layer"), str(capObj, "source"))
			r.Reason = str(capObj, "reason")
			r.Since = orText(str(capObj, "at"), str(capObj, "timestamp"))
			r.NextAction = str(capObj, "next_action")
		}
		add(r)
	}
	if hasInstall {
		if sp, ok := boolean(install, "source_permission"); ok && !sp {
			if managed {
				add(DeviceStateRow{Name: "Install permission", State: "not granted (needed only by ordinary installs; the device controller installs without it)",
					Layer: "Android install-unknown-apps permission", Reason: "source_permission_denied"})
			} else {
				add(DeviceStateRow{Name: "Install permission", State: "not granted", Blocked: true, Layer: "Android install-unknown-apps permission",
					Reason: "source_permission_denied", NextAction: "Allow Minion to install apps in Android settings"})
			}
		}
	}

	// The optional Minion controller (AND-11): reported only where a controller is installed or expected.
	if ctl, ok := obj(doc, "controller"); ok {
		switch st := str(ctl, "state"); st {
		case "", "absent":
			add(DeviceStateRow{Name: "Device controller", State: "not installed (only fully managed devices have one)"})
		case "ready":
			add(DeviceStateRow{Name: "Device controller", State: "ready (device owner)"})
		default:
			add(DeviceStateRow{Name: "Device controller", State: strings.ReplaceAll(st, "_", " "), Blocked: true, Layer: "Minion controller",
				Reason: str(ctl, "reason"), NextAction: str(ctl, "next_action")})
		}
	}

	// Package and OS facts.
	if pkg, ok := obj(doc, "package"); ok {
		var facts []string
		if v := str(pkg, "installer"); v != "" {
			facts = append(facts, "installed by "+v)
		}
		if v := str(pkg, "update_owner"); v != "" {
			facts = append(facts, "update owner "+v)
		}
		if v, ok := number(pkg, "target_sdk"); ok {
			facts = append(facts, fmt.Sprintf("target SDK %d", v))
		}
		if v, ok := number(pkg, "version_code"); ok {
			facts = append(facts, fmt.Sprintf("version code %d", v))
		}
		if len(facts) > 0 {
			add(DeviceStateRow{Name: "Package", State: strings.Join(facts, ", ")})
		}
	}
	if d, ok := obj(doc, "dial_override"); ok {
		if active, ok := boolean(d, "active"); ok && active {
			r := DeviceStateRow{Name: "Hub address override", State: "active"}
			if e := str(d, "last_error"); e != "" {
				r.Reason, r.NextAction = e, "Clear the override in the Minion app if the address changed"
			}
			add(r)
		}
	}
	if osd, ok := obj(doc, "os"); ok {
		var facts []string
		if v, ok := number(osd, "api"); ok {
			facts = append(facts, fmt.Sprintf("API %d", v))
		}
		if v := str(osd, "build"); v != "" {
			facts = append(facts, v)
		}
		if len(facts) > 0 {
			add(DeviceStateRow{Name: "Android", State: strings.Join(facts, ", ")})
		}
	}
	return rows
}

func obj(m map[string]any, key string) (map[string]any, bool) {
	if m == nil {
		return nil, false
	}
	v, ok := m[key].(map[string]any)
	return v, ok
}

func boolean(m map[string]any, key string) (bool, bool) {
	v, ok := m[key].(bool)
	return v, ok
}

func str(m map[string]any, key string) string {
	switch v := m[key].(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%v", v)
	}
	return ""
}

func number(m map[string]any, key string) (int64, bool) {
	v, ok := m[key].(float64)
	return int64(v), ok
}

func orText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}
