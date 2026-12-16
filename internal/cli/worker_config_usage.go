package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/identity"
	"github.com/patrick-1984/ai-minion/internal/ops"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
	"github.com/spf13/cobra"
)

func newConfigUsageCmd(deps workerConfigDeps) *cobra.Command {
	var accept, asJSON bool
	var expectWorker, expectHub, expectOwner string
	cmd := &cobra.Command{Use: "usage", Short: "Review usage monitoring for this Worker and its pinned Hub", Long: ops.UsageDisclosure, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		ce, err := deps.env(cmd)
		if err != nil {
			return err
		}
		defer ce.release()
		st, err := store.OpenContext(cmd.Context(), ce.stateDir)
		if err != nil {
			return err
		}
		defer func() { _ = st.Close() }()
		enrollment, err := st.LoadEnrollment(cmd.Context())
		if errors.Is(err, store.ErrNotEnrolled) {
			if asJSON && !accept {
				return json.NewEncoder(ce.out).Encode(map[string]any{"enrolled": false, "enabled": false, "source": "", "accepted": false, "required": false, "worker_id": "", "hub_fingerprint": "", "owner": ""})
			}
			return fmt.Errorf("enroll this Worker and connect to its Hub before accepting usage monitoring")
		}
		if err != nil {
			return err
		}
		fp, err := identity.FingerprintOf(enrollment.HubPub)
		if err != nil {
			return err
		}
		if accept && ((expectWorker != "" && expectWorker != enrollment.WorkerID) || (expectOwner != "" && expectOwner != enrollment.Owner) || (expectHub != "" && !strings.EqualFold(expectHub, fp.String()))) {
			return errors.New("the enrollment changed; review the current Hub, Worker and owner before accepting")
		}
		if !asJSON {
			if err := writef(ce.out, "%s\nHub fingerprint: %s\nWorker: %s\nOwner: %s\n", ops.UsageDisclosure, fp, enrollment.WorkerID, enrollment.Owner); err != nil {
				return err
			}
		}
		if accept {
			if err := st.AcceptUsageRegistration(cmd.Context(), enrollment.HubPub, enrollment.WorkerID, enrollment.Owner); err != nil {
				return err
			}
		}
		source, err := st.UsageSource(cmd.Context(), enrollment.WorkerID)
		if err != nil {
			return err
		}
		if asJSON {
			explicit, err := st.UsageRegistration(cmd.Context(), enrollment.WorkerID)
			if err != nil {
				return err
			}
			// Older clients read required as a local action blocking registration.
			// Keep the field for compatibility without suggesting a second approval.
			return json.NewEncoder(ce.out).Encode(map[string]any{"owner": enrollment.Owner, "enrolled": true, "accepted": explicit, "enabled": source != "", "source": source, "required": false, "worker_id": enrollment.WorkerID, "hub_fingerprint": fp.String()})
		}
		if accept {
			if err := writef(ce.out, "Usage monitoring accepted for this enrollment.\n"); err != nil {
				return err
			}
		}
		switch source {
		case "default_on":
			return writef(ce.out, "Usage reporting is on by default for all sessions. Sharing and control permissions are unchanged.\n")
		case "accepted":
			return writef(ce.out, "Usage reporting is on for all sessions on this Worker.\n")
		default:
			return writef(ce.out, "Usage reporting is inactive. Check Worker approval and the Hub monitoring policy.\n")
		}
	}}
	addNamedSettingFlags(cmd, deps.reg(), config.KeyStateDir)
	cmd.Flags().BoolVar(&accept, "accept", false, "Accept usage monitoring for the current Hub enrollment")
	cmd.Flags().StringVar(&expectWorker, "expect-worker-id", "", "Accept only this reviewed Worker id")
	cmd.Flags().StringVar(&expectHub, "expect-hub-fingerprint", "", "Accept only this reviewed Hub fingerprint")
	cmd.Flags().StringVar(&expectOwner, "expect-owner", "", "Accept only this reviewed owner")
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print machine-readable usage registration status")
	cmd.AddCommand(newUsageRecordCmd(deps), newUsageIntegrateCmd(deps), newPrepareUsageCmd(deps))
	return cmd
}
