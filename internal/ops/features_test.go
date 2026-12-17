package ops

import (
	"slices"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/proto"
)

func TestDesktopClientOperationsRequireLocalForwardFeature(t *testing.T) {
	clientOps := []string{OpRDPList, OpRDPObserve, OpRDPInput, OpRDPClipboardGet, OpRDPClipboardSet, OpRDPClipboardCopy}
	for _, op := range clientOps {
		if got := LocalRequiredFeatures(op, nil); !slices.Equal(got, []string{proto.FeatureRDPForward}) {
			t.Errorf("%s local features = %v", op, got)
		}
		if got := RequiredFeatures(op, nil); len(got) > 0 {
			t.Errorf("%s unexpectedly requires target Worker features: %v", op, got)
		}
	}
	for _, op := range []string{OpRDPManage, "rdp_future", OpWorkersList} {
		if got := LocalRequiredFeatures(op, nil); slices.Contains(got, proto.FeatureRDPForward) {
			t.Errorf("%s unexpectedly requires desktop forwarding", op)
		}
	}
}
