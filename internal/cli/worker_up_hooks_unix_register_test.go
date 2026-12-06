//go:build unix

package cli

import "testing"

// The owner helper takes the bound of a replacement without a terminal that
// worker up hands over (A2).
func TestWorkerRegisterCLIHelperTakesTheSignInBound(t *testing.T) {
	helper, _, err := NewRoot().Find([]string{"worker", "pre-start-owner"})
	if err != nil {
		t.Fatal(err)
	}
	args := ownerHookInput{register: true, front: &regFront{until: untilAwaitingApproval, signInWait: defaultReplaceSignInWait}}.helperArgs()
	if err := helper.ParseFlags(args); err != nil {
		t.Fatal(err)
	}
	if d, err := helper.Flags().GetDuration("sign-in-wait"); err != nil || d != defaultReplaceSignInWait {
		t.Errorf("sign-in-wait = %v, %v", d, err)
	}
}
