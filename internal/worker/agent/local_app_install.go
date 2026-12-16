package agent

import (
	"context"
	"encoding/json"

	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/proto"
)

// OpLocalAppInstall is the op of the local control socket that the Minion
// app's files browser sends for a local Install gesture (AND-02): the app
// that started this Worker (proved by the local key it wrote to the Worker's
// stdin at launch, app_stdin.go) installs an APK of the Minion files folder through the
// ordinary install intake, recorded with the local source. Arguments are
// those of app_install (path relative to the Minion files folder, intent);
// the answer is an ops.AppInstallResult. It is no catalog op and never
// reaches the Hub, and a Hub request never reaches it.
const OpLocalAppInstall = "worker_app_install_local"

// OpLocalAppFiles is the op of the local control socket that lists one
// folder of the Minion files folder for the app's files browser (AND-02):
// the same confined listing and relative paths as app_install_status
// (arguments dir and cursor; the answer is an ops.AppInstallStatus with the
// file part only).
const OpLocalAppFiles = "worker_app_files_local"

// localAppInstall serves OpLocalAppInstall.
func (l localExecutor) localAppInstall(ctx context.Context, args json.RawMessage) (json.RawMessage, error) {
	a := l.ex.appInstall.Load()
	if a == nil {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "this Worker installs no apps")
	}
	var in struct {
		ops.AppInstallArgs
		AppKey string `json:"app_key"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, apiErr(proto.CodeInvalidArgument, "", "the arguments cannot be read")
		}
	}
	if !appLocalKeyOK(in.AppKey) {
		return nil, apiErr(proto.CodeForbidden, "", "only the Minion app's files browser installs locally; use minion apps install through the Hub")
	}
	if in.WorkerID != "" {
		return nil, apiErr(proto.CodeInvalidArgument, "worker_id", "a local install names no Worker")
	}
	if in.Intent == "" {
		in.Intent = ops.AppInstallIntentInstall
	}
	res, err := a.LocalInstall(ctx, in.AppInstallArgs)
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

// localAppFiles serves OpLocalAppFiles.
func (l localExecutor) localAppFiles(args json.RawMessage) (json.RawMessage, error) {
	a := l.ex.appInstall.Load()
	if a == nil {
		return nil, apiErr(proto.CodeUnsupportedOp, "", "this Worker installs no apps")
	}
	var in struct {
		ops.AppInstallStatusArgs
		AppKey string `json:"app_key"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &in); err != nil {
			return nil, apiErr(proto.CodeInvalidArgument, "", "the arguments cannot be read")
		}
	}
	if !appLocalKeyOK(in.AppKey) {
		return nil, apiErr(proto.CodeForbidden, "", "only the Minion app's files browser lists the folder this way; use minion apps status")
	}
	in.ID, in.WorkerID = "", ""
	if err := in.AppInstallStatusArgs.Validate(); err != nil {
		return nil, apiErr(proto.CodeInvalidArgument, "", err.Error())
	}
	out := ops.AppInstallStatus{Files: []ops.AppInstallFile{}}
	a.listFiles(&out, in.Dir, in.Cursor)
	return json.Marshal(out)
}
