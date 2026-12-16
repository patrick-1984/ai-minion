package cli

// `minion apps install|status` (v0.25.0, docs/guides/android-apps.md): install
// another app on an Android Worker from an APK in its Minion files folder
// (copied there with `minion files push`), through the Hub: with a Hub API
// key, or from a session through the local Worker daemon, which sends it on
// the master lane. The generic
// derived commands app_install and app_install_status stay as they are; these
// add the Worker name, the readable output and the exit status.
//
// Exit status of install: 0 installed, already_installed,
// needs_confirmation_on_device or installing; 3 refused; 1 failed or an
// error; 2 usage. With --wait (AND-19): 0 only installed or
// already_installed, 4 when the wait ends first (the job's id is printed).

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/patrick-1984/ai-minion/internal/client"
	"github.com/patrick-1984/ai-minion/internal/ops"
)

func init() {
	Register(func(root *cobra.Command) {
		addAppsCommands(root, defaultOpsDeps())
	})
}

func addAppsCommands(root *cobra.Command, deps opsDeps) {
	apps := &cobra.Command{
		Use:   "apps",
		Short: "Install apps on an Android Worker from its Minion files folder",
		Long: "Install another app on an Android Worker from an APK that was copied into its Minion files folder " +
			"(minion files push), and show the outcome. Install means install: a new app or an update, no extra question from Minion.\n\n" +
			"Every install is a job with an id: apps status --id shows it, apps cancel cancels it.\n\n" +
			"Exit status of install: 0 installed, already_installed, needs_confirmation_on_device or installing; 3 refused; 1 failed or error; 2 usage. " +
			"With --wait: 0 only installed or already_installed; 4 when the wait ends first (the job goes on).",
		Args:          noArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	apps.AddCommand(newAppsInstall(deps), newAppsStatus(deps), newAppsCancel(deps))
	root.AddCommand(apps)
}

func appsCommonFlags(cmd *cobra.Command) {
	cmd.Flags().String("target", "", "the Android Worker: its id or its name (required)")
	cmd.Flags().Bool(flagJSON, false, "print the result as JSON (one line)")
	addHubFlags(cmd.Flags())
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return &usageError{err} })
}

// appsWorker resolves --target to a Worker id: a UUIDv7 as it is, a name
// through workers_list (it must name exactly one Worker).
func appsWorker(cmd *cobra.Command, backend client.Backend) (string, error) {
	v, _ := cmd.Flags().GetString("target")
	v = strings.TrimSpace(v)
	if v == "" {
		return "", usagef("--target <android-worker> is required")
	}
	if strings.Contains(v, ":") {
		return "", usagef("--target names a Worker, not a session (no \":\")")
	}
	if ops.ValidUUIDv7(v) {
		return v, nil
	}
	raw, err := backend.Call(filesCtx(cmd), ops.OpWorkersList, json.RawMessage(`{}`))
	if err != nil {
		return "", fmt.Errorf("find the Worker %q: %w", v, err)
	}
	var list ops.WorkersListResult
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", errors.New("the result of workers_list cannot be read")
	}
	var found []string
	for _, w := range list.Workers {
		if w.Name == v {
			found = append(found, w.ID)
		}
	}
	switch len(found) {
	case 0:
		return "", fmt.Errorf("no Worker named %q (give its id or a name from minion workers_list)", v)
	case 1:
		return found[0], nil
	}
	return "", fmt.Errorf("%d Workers are named %q: give the Worker's id", len(found), v)
}

func newAppsInstall(deps opsDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "install <path in Minion files>",
		Short: "Install an app on an Android Worker from an APK in its Minion files folder",
		Long: "Install an app on an Android Worker from an APK in its Minion files folder. The path is relative to that folder.\n\n" +
			"Install installs a new app or updates an installed one (the same signer, a version that is not lower); " +
			"the same version already installed reports already_installed. --update-only accepts only an update of an installed app, " +
			"--reinstall installs the installed version again. --allow-new is the older name of the default install.\n\n" +
			"Exit status: 0 installed, already_installed, needs_confirmation_on_device or installing; 3 refused; 1 failed or error; 2 usage. " +
			"With --wait it waits for the job: 0 only installed or already_installed, 3 refused, 1 failed, cancelled, expired or interrupted, " +
			"4 when the wait ends first (the id is printed; the job goes on).",
		Args: cobra.MaximumNArgs(1), SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := pathArg(cmd, args, true)
			if err != nil {
				return err
			}
			if err := ops.ValidAppInstallPath(p); err != nil {
				return usagef("%v", err)
			}
			if v, _ := cmd.Flags().GetString("target"); strings.TrimSpace(v) == "" {
				return usagef("--target <android-worker> is required")
			}
			intent, err := appsIntent(cmd)
			if err != nil {
				return err
			}
			op, _ := ops.Lookup(ops.OpAppInstall)
			// Without a Hub API key the local Worker daemon sends the request to
			// its Hub: on the master lane for a verified session (the
			// apps_install flag of its grant or master acceptance), refused
			// for any other caller.
			backend, _, err := pickBackend(cmd, deps, op)
			if err != nil {
				return err
			}
			id, err := appsWorker(cmd, backend)
			if err != nil {
				return err
			}
			a := ops.AppInstallArgsFor(id, p, intent)
			// The digest of the chosen APK (minion apps status lists it, the
			// files push receipt prints it): only those bytes are installed.
			a.SHA256, _ = cmd.Flags().GetString("sha256")
			if a.SHA256 == "" {
				// Always the chosen file's digest (recheck residual 03): the
				// Worker hashes it now. A Worker that cannot leaves it out
				// (an ordinary install still works; a managed one is
				// refused by the Hub).
				a.SHA256 = appDigest(cmd, backend, id, p)
			}
			if unattended, _ := cmd.Flags().GetBool("unattended"); unattended {
				// The wire form an older Hub or daemon refuses instead of
				// forwarding as an interactive install (gate B finding 1).
				a = a.Unattended()
			}
			// One submission id per command: a transport retry of this
			// request answers with the same job (AND-06).
			a.SubmissionID = strings.ReplaceAll(ops.NewUUIDv7(), "-", "")
			raw, _ := json.Marshal(a)
			res, err := backend.Call(filesCtx(cmd), ops.OpAppInstall, json.RawMessage(raw))
			if err != nil {
				return failure(cmd, printer{w: cmd.OutOrStdout()}, op, "", err)
			}
			if wait, _ := cmd.Flags().GetBool("wait"); wait {
				var first ops.AppInstallResult
				if err := json.Unmarshal(res, &first); err != nil {
					return errors.New("the result of app_install cannot be read")
				}
				timeout, _ := cmd.Flags().GetDuration("timeout")
				final, timedOut, err := waitAppJob(cmd, backend, id, first, timeout)
				if err != nil {
					return err
				}
				return printAppResult(cmd, final, appWaitExitCode(final, timedOut), timedOut)
			}
			return printAppInstall(cmd, res)
		},
	}
	appsCommonFlags(cmd)
	cmd.Flags().String("path", "", "the APK, relative to the Minion files folder")
	cmd.Flags().Bool("allow-new", false, "the older name of the default install (kept for scripts)")
	cmd.Flags().Bool("update-only", false, "accept only an update of an app that is installed already")
	cmd.Flags().Bool("reinstall", false, "install the installed version again")
	cmd.Flags().Bool("unattended", false, "install only through the device's enrolled controller, with nobody at the device; "+
		"refused before anything shows on the device when it has no eligible controller")
	cmd.Flags().String("sha256", "", "install only the APK with this SHA-256 (from minion apps status or the files push receipt); "+
		"another file at the path is blocked as file_changed")
	cmd.Flags().Bool("wait", false, "wait for the job's outcome: exit 0 only when the app is installed (or the same version already was)")
	cmd.Flags().Duration("timeout", 35*time.Minute, "how long --wait waits; a job still running then exits 4 with its id")
	return cmd
}

// printAppResult prints one job (JSON or text) and returns code.
func printAppResult(cmd *cobra.Command, res ops.AppInstallResult, code int, timedOut bool) error {
	if asJSON, _ := cmd.Flags().GetBool(flagJSON); asJSON {
		b, _ := json.Marshal(res)
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(b))
	} else {
		writeAppAttempt(cmd.OutOrStdout(), res)
		if timedOut {
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "The wait ended before the job finished; it goes on: minion apps status --target <worker> --id %s\n",
				safeText(orDefault(res.JobID, res.RequestID)))
		}
	}
	if code != ExitOK {
		return &exitCodeError{code}
	}
	return nil
}

func orDefault(s, def string) string {
	if s != "" {
		return s
	}
	return def
}

// appsIntent is the install intent of the flags: install unless
// --update-only or --reinstall (--allow-new is the default install).
func appsIntent(cmd *cobra.Command) (string, error) {
	updateOnly, _ := cmd.Flags().GetBool("update-only")
	reinstall, _ := cmd.Flags().GetBool("reinstall")
	allowNew, _ := cmd.Flags().GetBool("allow-new")
	switch {
	case updateOnly && (reinstall || allowNew):
		return "", usagef("--update-only cannot be combined with --reinstall or --allow-new")
	case updateOnly:
		return ops.AppInstallIntentUpdateOnly, nil
	case reinstall:
		return ops.AppInstallIntentReinstall, nil
	}
	return ops.AppInstallIntentInstall, nil
}

// appInstallExitCode is the exit status of an install outcome (the legacy,
// asynchronous meaning: a running job or a confirmation on the device is 0).
func appInstallExitCode(outcome string) int {
	switch outcome {
	case ops.AppInstallInstalled, ops.AppInstallAlreadyInstalled, ops.AppInstallNeedsConfirmation, ops.AppInstallInstalling:
		return ExitOK
	case ops.AppInstallRefused:
		return ExitFailedNotSent
	}
	return ExitError
}

// appWaitExitCode is the exit status of install --wait (AND-19): 0 only for
// a verified installed or already installed package; a job still running
// when the wait ends is ExitPartial, with its id printed.
func appWaitExitCode(res ops.AppInstallResult, timedOut bool) int {
	switch {
	case res.Outcome == ops.AppInstallInstalled || res.Outcome == ops.AppInstallAlreadyInstalled:
		return ExitOK
	case timedOut || res.Outcome == ops.AppInstallInstalling || res.Outcome == ops.AppInstallNeedsConfirmation:
		return ExitPartial
	case res.Outcome == ops.AppInstallRefused:
		return ExitFailedNotSent
	}
	return ExitError
}

// appsPollInterval is how often install --wait asks for the job (tests
// shorten it).
var appsPollInterval = 2 * time.Second

// waitAppJob polls app_install_status for job id until it finishes or the
// wait ends; timedOut says the wait ended first.
// appDigest asks the Worker for the SHA-256 of the APK p (app_install_status
// hash); "" when it cannot tell.
func appDigest(cmd *cobra.Command, backend client.Backend, workerID, p string) string {
	raw, _ := json.Marshal(ops.AppInstallStatusArgs{WorkerID: workerID, Hash: p})
	out, err := backend.Call(filesCtx(cmd), ops.OpAppInstallStatus, json.RawMessage(raw))
	if err != nil {
		return ""
	}
	var st ops.AppInstallStatus
	if json.Unmarshal(out, &st) != nil || st.Hashed == nil || st.Hashed.Path != p {
		return ""
	}
	return st.Hashed.SHA256
}

func waitAppJob(cmd *cobra.Command, backend client.Backend, workerID string, res ops.AppInstallResult, timeout time.Duration) (ops.AppInstallResult, bool, error) {
	id := res.JobID
	if id == "" {
		id = res.RequestID
	}
	if id == "" || appResultFinal(res) {
		return res, false, nil
	}
	ctx := filesCtx(cmd)
	deadline := time.Now().Add(timeout)
	t := time.NewTicker(appsPollInterval)
	defer t.Stop()
	for {
		if time.Now().After(deadline) {
			return res, true, nil
		}
		select {
		case <-ctx.Done():
			return res, true, nil
		case <-t.C:
		}
		raw, _ := json.Marshal(ops.AppInstallStatusArgs{WorkerID: workerID, ID: id})
		out, err := backend.Call(ctx, ops.OpAppInstallStatus, json.RawMessage(raw))
		if err != nil {
			// A lost reply or a Worker offline for a moment: ask again
			// until the wait ends; the job keeps its id on the Worker.
			continue
		}
		var st ops.AppInstallStatus
		if json.Unmarshal(out, &st) != nil || st.Job == nil {
			continue
		}
		res = *st.Job
		if appResultFinal(res) {
			return res, false, nil
		}
	}
}

// appResultFinal reports whether a result is a finished job (a result
// without a phase, from a Worker without jobs, is final unless it runs).
func appResultFinal(r ops.AppInstallResult) bool {
	if r.Phase != "" {
		return ops.AppJobFinal(r.Phase)
	}
	return r.Outcome != ops.AppInstallInstalling && r.Outcome != ops.AppInstallNeedsConfirmation
}

func printAppInstall(cmd *cobra.Command, raw json.RawMessage) error {
	var res ops.AppInstallResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return errors.New("the result of app_install cannot be read")
	}
	if asJSON, _ := cmd.Flags().GetBool(flagJSON); asJSON {
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
	} else {
		writeAppAttempt(cmd.OutOrStdout(), res)
	}
	if code := appInstallExitCode(res.Outcome); code != ExitOK {
		return &exitCodeError{code}
	}
	return nil
}

func writeAppAttempt(w io.Writer, res ops.AppInstallResult) {
	id := res.JobID
	if id == "" {
		id = res.RequestID
	}
	if id != "" {
		_, _ = fmt.Fprintf(w, "job: %s\n", safeText(id))
	}
	_, _ = fmt.Fprintf(w, "outcome: %s\n", res.Outcome)
	if res.Phase != "" {
		phase := res.Phase
		if res.Position > 0 {
			phase += fmt.Sprintf(" (place %d in the queue)", res.Position)
		}
		_, _ = fmt.Fprintf(w, "phase: %s\n", safeText(phase))
	}
	if res.Path != "" {
		_, _ = fmt.Fprintf(w, "file: %s (%d bytes, sha256 %s)\n", safeText(res.Path), res.Size, res.SHA256)
	}
	if res.Package != "" {
		app := safeText(res.Package)
		if res.Label != "" {
			app = safeText(res.Label) + " (" + app + ")"
		}
		_, _ = fmt.Fprintf(w, "app: %s\n", app)
		version := fmt.Sprintf("%d", res.VersionCode)
		if res.VersionName != "" {
			version = safeText(res.VersionName) + " (" + version + ")"
		}
		switch {
		case res.NewInstall:
			version += ", new install"
		case res.InstalledVersionCode > 0:
			version += fmt.Sprintf(", installed before: %d", res.InstalledVersionCode)
		}
		_, _ = fmt.Fprintf(w, "version: %s\n", version)
	}
	if res.SignerSHA256 != "" {
		_, _ = fmt.Fprintf(w, "signer sha256: %s\n", res.SignerSHA256)
	}
	if res.Reason != "" {
		cause := safeText(res.Reason)
		if res.ReasonCode != "" {
			cause += " [" + safeText(res.ReasonCode) + "]"
		}
		_, _ = fmt.Fprintf(w, "reason: %s\n", cause)
	}
	if res.Deadline != "" {
		_, _ = fmt.Fprintf(w, "expires: %s\n", safeText(res.Deadline))
	}
	switch {
	case res.NextAction != "":
		_, _ = fmt.Fprintf(w, "next: %s\n", safeText(res.NextAction))
	case res.Outcome == ops.AppInstallNeedsConfirmation:
		name := res.Label
		if name == "" {
			name = res.Package
		}
		if name == "" {
			name = "the app"
		}
		_, _ = fmt.Fprintf(w, "Android asks to confirm the install of %s on the device (its confirmation opens on the Minion screen or from the Minion notification)\n", safeText(name))
	}
}

func newAppsStatus(deps opsDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show whether an Android Worker can install apps, its install jobs (one with --id), the limits and the APK files of a folder of Minion files",
		Args:  noArgs, SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if v, _ := cmd.Flags().GetString("target"); strings.TrimSpace(v) == "" {
				return usagef("--target <android-worker> is required")
			}
			op, _ := ops.Lookup(ops.OpAppInstallStatus)
			backend, _, err := pickBackend(cmd, deps, op)
			if err != nil {
				return err
			}
			id, err := appsWorker(cmd, backend)
			if err != nil {
				return err
			}
			job, _ := cmd.Flags().GetString("id")
			dir, _ := cmd.Flags().GetString("dir")
			args := ops.AppInstallStatusArgs{WorkerID: id, ID: strings.TrimSpace(job), Dir: strings.Trim(dir, "/")}
			if err := args.Validate(); err != nil {
				return usagef("%v", err)
			}
			raw, _ := json.Marshal(args)
			res, err := backend.Call(filesCtx(cmd), ops.OpAppInstallStatus, json.RawMessage(raw))
			if err != nil {
				return failure(cmd, printer{w: cmd.OutOrStdout()}, op, "", err)
			}
			if args.ID != "" {
				return printAppJob(cmd, res)
			}
			return printAppStatus(cmd, res)
		},
	}
	appsCommonFlags(cmd)
	cmd.Flags().String("id", "", "show one install job by its id")
	cmd.Flags().String("dir", "", "list this folder of the Minion files folder")
	return cmd
}

// printAppJob prints the job of status --id.
func printAppJob(cmd *cobra.Command, raw json.RawMessage) error {
	var st ops.AppInstallStatus
	if err := json.Unmarshal(raw, &st); err != nil || st.Job == nil {
		return errors.New("the Worker did not answer with the job (is it older than the install jobs?)")
	}
	if asJSON, _ := cmd.Flags().GetBool(flagJSON); asJSON {
		b, _ := json.Marshal(st.Job)
		_, err := fmt.Fprintln(cmd.OutOrStdout(), string(b))
		return err
	}
	writeAppAttempt(cmd.OutOrStdout(), *st.Job)
	return nil
}

func newAppsCancel(deps opsDeps) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cancel <job id>",
		Short: "Cancel one app install job of an Android Worker",
		Long: "Cancel one app install job by the id that install printed. Only that job is cancelled. A job Android " +
			"installed before the cancellation reached it reports installed.\n\n" +
			"Exit status: 0 cancelled (or the cancellation is on its way); 1 the job finished otherwise, or an error; 2 usage.",
		Args: cobra.MaximumNArgs(1), SilenceUsage: true, SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 {
				return usagef("the job id is required")
			}
			if v, _ := cmd.Flags().GetString("target"); strings.TrimSpace(v) == "" {
				return usagef("--target <android-worker> is required")
			}
			op, _ := ops.Lookup(ops.OpAppInstallCancel)
			backend, _, err := pickBackend(cmd, deps, op)
			if err != nil {
				return err
			}
			id, err := appsWorker(cmd, backend)
			if err != nil {
				return err
			}
			a := ops.AppInstallCancelArgs{WorkerID: id, ID: strings.TrimSpace(args[0])}
			if err := a.Validate(); err != nil {
				return usagef("%v", err)
			}
			raw, _ := json.Marshal(a)
			out, err := backend.Call(filesCtx(cmd), ops.OpAppInstallCancel, json.RawMessage(raw))
			if err != nil {
				return failure(cmd, printer{w: cmd.OutOrStdout()}, op, "", err)
			}
			var res ops.AppInstallResult
			if err := json.Unmarshal(out, &res); err != nil {
				return errors.New("the result of app_install_cancel cannot be read")
			}
			code := ExitOK
			if res.Phase != ops.AppJobCancelled && !res.CancelRequested {
				code = ExitError
			}
			return printAppResult(cmd, res, code, false)
		},
	}
	appsCommonFlags(cmd)
	return cmd
}

func printAppStatus(cmd *cobra.Command, raw json.RawMessage) error {
	if asJSON, _ := cmd.Flags().GetBool(flagJSON); asJSON {
		_, err := fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(raw)))
		return err
	}
	var st ops.AppInstallStatus
	if err := json.Unmarshal(raw, &st); err != nil {
		return errors.New("the result of app_install_status cannot be read")
	}
	w := cmd.OutOrStdout()
	if st.Ready {
		_, _ = fmt.Fprintln(w, "ready: yes")
	} else {
		_, _ = fmt.Fprintf(w, "ready: no (%s)\n", safeText(st.BlockReason))
	}
	if st.AppError != "" {
		_, _ = fmt.Fprintf(w, "app error: %s\n", safeText(st.AppError))
	}
	indent := func(r ops.AppInstallResult) {
		var b strings.Builder
		writeAppAttempt(&b, r)
		for _, line := range strings.Split(strings.TrimRight(b.String(), "\n"), "\n") {
			_, _ = fmt.Fprintln(w, "  "+line)
		}
	}
	switch {
	case len(st.Jobs) > 0:
		_, _ = fmt.Fprintln(w, "install jobs (unfinished first, then the newest):")
		for i, j := range st.Jobs {
			if i > 0 {
				_, _ = fmt.Fprintln(w, "  --")
			}
			indent(j)
		}
	case st.Last != nil:
		_, _ = fmt.Fprintln(w, "last install:")
		indent(*st.Last)
	default:
		_, _ = fmt.Fprintln(w, "last install: none")
	}
	if st.Limits != nil && st.Limits.FreeBytes > 0 {
		_, _ = fmt.Fprintf(w, "limits: an APK of up to %d bytes can be pushed and installed now (%d bytes free)\n",
			st.Limits.MaxUploadBytes, st.Limits.FreeBytes)
	}
	where := "Minion files"
	if st.Dir != "" {
		where += "/" + safeText(st.Dir)
	}
	switch {
	case st.FilesState == ops.AppFilesUnavailable:
		_, _ = fmt.Fprintf(w, "APK files in %s: unavailable (%s)\n", where, safeText(st.FilesReason))
		return nil
	case len(st.Files) == 0 && len(st.Dirs) == 0:
		_, _ = fmt.Fprintf(w, "APK files in %s: none (copy one with minion files push)\n", where)
		return nil
	}
	_, _ = fmt.Fprintf(w, "APK files in %s:\n", where)
	for _, d := range st.Dirs {
		_, _ = fmt.Fprintf(w, "  %12s  %s/\n", "folder", safeText(d))
	}
	for _, f := range st.Files {
		if f.SHA256 != "" {
			_, _ = fmt.Fprintf(w, "  %12d  %s  sha256 %s\n", f.Size, safeText(f.Path), safeText(f.SHA256))
			continue
		}
		_, _ = fmt.Fprintf(w, "  %12d  %s\n", f.Size, safeText(f.Path))
	}
	if st.NextCursor != "" {
		_, _ = fmt.Fprintln(w, "  (more entries; the JSON output has the cursor of the next page)")
	}
	return nil
}
