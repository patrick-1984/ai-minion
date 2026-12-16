package workers

// device_packages through the Android controller (AND-12, AND-14; proto/
// controller.go): the Router decides the caller as for every Worker op
// (app_install on the Worker), and the Hub signs the operation for the
// Worker's enrolled controller before it is sent. The controller runs only
// what the Hub signed, so a session on the device (its terminals run as the
// Minion app) can neither invoke it nor replay another operation. The
// controller's signed result is verified against the enrolled key before the
// outcome is believed.

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/controllerauth"
	"github.com/patrick-1984/ai-minion/internal/hub/authz"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// errSessionCaller refuses device_packages from a session.
func errSessionCaller() error {
	return proto.NewError(proto.CodeForbidden,
		"package operations are taken from the Worker's owner or an administrator at the Hub (or their API key), never from a session")
}

// devicePackagesArgsOf returns the typed arguments of req.
func devicePackagesArgsOf(args any) (ops.DevicePackagesArgs, bool) {
	switch v := args.(type) {
	case ops.DevicePackagesArgs:
		return v, true
	case *ops.DevicePackagesArgs:
		if v != nil {
			return *v, true
		}
	case json.RawMessage:
		var a ops.DevicePackagesArgs
		if json.Unmarshal(v, &a) == nil {
			return a, true
		}
	}
	return ops.DevicePackagesArgs{}, false
}

// callDevicePackages signs a device_packages for the Worker's controller,
// routes it and verifies the controller's result.
func (rt *Router) callDevicePackages(ctx context.Context, aj *AppJobs, req CallRequest, out **call) (any, error) {
	if req.Principal.Kind == authz.KindWorker || req.source.session != "" {
		return nil, errSessionCaller()
	}
	args, ok := devicePackagesArgsOf(req.Args)
	if !ok {
		return nil, proto.NewError(proto.CodeInvalidArgument, "invalid device_packages arguments")
	}
	args.WorkerID = req.WorkerID
	if args.OpID == "" {
		args.OpID = ops.NewUUIDv7()
	}
	args.Authorization = nil
	if err := args.Validate(); err != nil {
		return nil, err
	}
	auth, code, reason := aj.authorizePackages(ctx, req.Principal, args)
	if auth == nil {
		// Nothing to sign for: answered here, nothing reaches the Worker.
		// The decision still runs first, so a caller without the action
		// learns nothing about the Worker.
		if err := rt.decideOnly(ctx, req); err != nil {
			return nil, err
		}
		return ops.DevicePackagesResult{OpID: args.OpID, Action: args.Action, Package: args.Package,
			Outcome: ops.DevicePackagesUnsupported, ReasonCode: code, Reason: reason}, nil
	}
	args.Authorization = auth
	req.Args = args
	result, err := rt.callRouted(ctx, req, out)
	if err != nil {
		return result, err
	}
	res, ok := devicePackagesResultOf(result)
	if !ok {
		return result, err
	}
	aj.verifyPackagesResult(ctx, req.WorkerID, args, &res)
	return res, nil
}

func devicePackagesResultOf(result any) (ops.DevicePackagesResult, bool) {
	switch v := result.(type) {
	case ops.DevicePackagesResult:
		return v, true
	case *ops.DevicePackagesResult:
		if v != nil {
			return *v, true
		}
	case json.RawMessage:
		var r ops.DevicePackagesResult
		if json.Unmarshal(v, &r) == nil {
			return r, true
		}
	}
	return ops.DevicePackagesResult{}, false
}

// decideOnly decides req as callRouted would, without sending anything.
func (rt *Router) decideOnly(ctx context.Context, req CallRequest) error {
	op, ok := rt.catalog.Lookup(req.Op)
	if !ok || op.Scope != ops.ScopeWorker {
		return proto.NewError(proto.CodeUnsupportedOp, "not a Worker operation")
	}
	accepted, res, err := requestDecision(op, req)
	if err != nil {
		return err
	}
	return rt.az.Decide(ctx, req.Principal, accepted, res)
}

// authorizePackages signs args for the Worker's enrolled controller; without
// one it returns nil and the reason.
func (a *AppJobs) authorizePackages(ctx context.Context, p authz.Principal, args ops.DevicePackagesArgs) (*proto.ControllerAuthorization, string, string) {
	c := a.ctl.Load()
	if c == nil {
		return nil, ops.DeviceReasonNoController, "this Hub does not manage Android controllers"
	}
	ctl, ok, err := c.st.AndroidController(ctx, args.WorkerID)
	if err != nil {
		return nil, ops.DeviceReasonNoHubSigner, "the Hub cannot read the Worker's controller now"
	}
	if !ok {
		return nil, ops.DeviceReasonNoController,
			"this Worker has no enrolled controller (a fully managed device enrolled with the Hub's provisioning QR code)"
	}
	op, cert, _, err := c.sign()
	if err != nil {
		return nil, ops.DeviceReasonNoHubSigner, "the Hub cannot sign now"
	}
	actor, _ := principalActor(p)
	auth, err := controllerauth.SignOp(op, cert, proto.ControllerOpPayload{V: 1, Op: proto.ControllerOpPackages,
		WorkerID: args.WorkerID, Binding: ctl.BindingID, KeyID: ctl.KeyID, ID: args.OpID, Action: args.Action,
		Package: args.Package, IssuedAtMS: c.now().UnixMilli(), TTLMS: controllerauth.PackagesTTL.Milliseconds(), Actor: actor})
	if err != nil {
		return nil, ops.DeviceReasonNoHubSigner, "the Hub cannot sign this operation"
	}
	return auth, "", ""
}

// verifyPackagesResult believes a result only with the enrolled
// controller's signature over the digest of its complete canonical bytes
// (gate B finding 7): the result returned is the one decoded from those
// bytes, never the members the Worker relayed beside them. Anything else is
// returned without its evidence (inventory, effective state, power) and an
// ok outcome becomes failed with result_unverified.
func (a *AppJobs) verifyPackagesResult(ctx context.Context, workerID string, args ops.DevicePackagesArgs, res *ops.DevicePackagesResult) {
	res.Verified = false
	if res.Outcome == ops.DevicePackagesUnsupported && res.Controller == nil {
		// Nothing ran (no controller reachable): nothing to verify.
		res.Canonical = nil
		return
	}
	if c := a.ctl.Load(); c != nil {
		if ctl, ok, rerr := c.st.AndroidController(ctx, workerID); rerr == nil && ok && res.Controller != nil {
			if got, err := verifiedPackagesResult(ctl.KeySPKI, args, res.Controller, res.Canonical); err == nil {
				// The decoded result with the statement; the bytes are not
				// sent on a second time (frame budget, recheck new 4).
				got.Verified, got.Controller, got.Canonical = true, res.Controller, nil
				*res = got
				return
			}
		}
	}
	res.Backend, res.Effective, res.Packages, res.Truncated, res.Power, res.Canonical = "", nil, nil, false, nil, nil
	res.OpID, res.Action, res.Package = args.OpID, args.Action, args.Package
	if res.Outcome == ops.DevicePackagesOK || res.Outcome == "" {
		res.Outcome, res.ReasonCode = ops.DevicePackagesFailed, ops.DeviceReasonUnverified
		res.Reason = "the Worker reported an outcome the controller did not sign; nothing is claimed"
	}
}

// verifiedPackagesResult checks the controller's signed result statement
// against spki and the canonical bytes against its result_sha256, and
// returns the result those bytes hold when it is the result of args.
func verifiedPackagesResult(spki []byte, args ops.DevicePackagesArgs, stmt *proto.ControllerSigned, canonical []byte) (ops.DevicePackagesResult, error) {
	var got ops.DevicePackagesResult
	p, err := controllerauth.DecodeResult(spki, stmt)
	if err != nil {
		return got, err
	}
	if p.Op != proto.ControllerOpPackages || p.ID != args.OpID || p.ResultSHA256 == "" || len(canonical) == 0 ||
		controllerauth.CanonicalResultDigest(canonical) != p.ResultSHA256 {
		return got, controllerauth.ErrBindingMatch
	}
	dec := json.NewDecoder(bytes.NewReader(canonical))
	dec.DisallowUnknownFields()
	if dec.Decode(&got) != nil || dec.More() || got.Verified || got.Controller != nil || got.Canonical != nil {
		return ops.DevicePackagesResult{}, controllerauth.ErrMalformed
	}
	if got.OpID != args.OpID || got.Action != args.Action || got.Package != args.Package || got.Outcome != p.Outcome ||
		(p.Package != "" && p.Package != args.Package) {
		return ops.DevicePackagesResult{}, controllerauth.ErrBindingMatch
	}
	return got, nil
}
