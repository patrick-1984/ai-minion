package ops

import (
	"os"
	"strings"
	"testing"
)

// The exporter disclosure must read the same in the Go constant, install.sh
// and the Android string. install.ps1 accepts no usage any more: its -Join
// and -AcceptUsage were retired with the join token (epic E6).
func TestUsageExporterNoticeMirrors(t *testing.T) {
	if !strings.HasSuffix(UsageDisclosure, " "+UsageExporterNotice) || !strings.Contains(UsageExporterNotice, "usage_claude_exporter=off") {
		t.Fatalf("UsageDisclosure must end with the exporter notice: %q", UsageDisclosure)
	}
	if !strings.Contains(UsageDisclosure, UsageAccessNotice) || strings.Contains(UsageDisclosure, "endpoint host") {
		t.Fatalf("UsageDisclosure must carry the access notice: %q", UsageDisclosure)
	}
	for _, f := range []string{"../../deploy/install.sh", "../../android/app/src/main/res/values/styles.xml"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), UsageExporterNotice) {
			t.Errorf("%s does not carry the exporter notice verbatim", f)
		}
		if !strings.Contains(string(b), UsageAccessNotice) {
			t.Errorf("%s does not carry the access notice verbatim", f)
		}
	}
}
