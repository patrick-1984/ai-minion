package localapi

import (
	"runtime"
	"testing"

	"github.com/patrick-1984/ai-minion/internal/config"
)

func unixEnv(goos, xdg string) config.PathEnv {
	return config.PathEnv{
		GOOS:    goos,
		Getenv:  func(k string) string { return map[string]string{"XDG_RUNTIME_DIR": xdg}[k] },
		HomeDir: func() (string, error) { return "/home/u", nil },
		TempDir: func() string { return "/tmp" },
		UID:     1000,
	}
}

// The socket of a Claude app installation is its own, next to the per-user
// socket of the normal Worker and never that one, and the same state
// directory always names the same socket.
func TestEndpointSocketPathIsPerInstallation(t *testing.T) {
	skipOnWindows(t)
	tag, err := EndpointTag("/home/u/.minion-claude-app")
	if err != nil || !validEndpointTag(tag) {
		t.Fatalf("EndpointTag = %q, %v", tag, err)
	}
	if again, _ := EndpointTag("/home/u/./.minion-claude-app/"); again != tag {
		t.Errorf("the cleaned path gives another tag: %q, %q", again, tag)
	}
	if other, _ := EndpointTag("/home/v/.minion-claude-app"); other == tag {
		t.Errorf("two state directories share the tag %q", tag)
	}
	cases := []struct {
		env  config.PathEnv
		want string
	}{
		{unixEnv("linux", "/run/user/1000"), "/run/user/1000/minion/" + tag + "/worker.sock"},
		{unixEnv("linux", ""), "/tmp/minion-1000/" + tag + "/worker.sock"},
		{unixEnv("darwin", "/run/user/1000"), "/home/u/.minion-claude-app/" + tag + "/worker.sock"},
	}
	for _, tc := range cases {
		got, err := EndpointSocketPath(tc.env, "/home/u/.minion-claude-app")
		if err != nil || got != tc.want {
			t.Errorf("%s: EndpointSocketPath = %q, %v; want %q", tc.env.GOOS, got, err, tc.want)
		}
		user, _ := SocketPath(tc.env)
		if got == user {
			t.Errorf("%s: the installation socket is the per-user socket %q", tc.env.GOOS, user)
		}
	}
	for _, bad := range []string{"", "relative/state"} {
		if _, err := EndpointSocketPath(unixEnv("linux", ""), bad); err == nil {
			t.Errorf("state directory %q was accepted", bad)
		}
	}
}

// On Windows the installation is the user's pipe name with the tag, which the
// pipe checks accept as that user's pipe; a malformed tag is not a Minion pipe.
func TestEndpointPipeNameOnWindows(t *testing.T) {
	state := `C:\Users\u\.minion-claude-app`
	if runtime.GOOS != "windows" {
		state = "/home/u/.minion-claude-app" // IsAbs follows the running system
	}
	tag, _ := EndpointTag(state)
	got, err := EndpointSocketPath(windowsEnv(userSID), state)
	if err != nil || got != PipeNamePrefix+userSID+"-"+tag {
		t.Fatalf("EndpointSocketPath = %q, %v", got, err)
	}
	if sid, err := ParsePipeName(got); err != nil || sid != userSID {
		t.Errorf("ParsePipeName(%q) = %q, %v", got, sid, err)
	}
	for _, bad := range []string{
		PipeNamePrefix + userSID + "-ep-1234567",   // short tag
		PipeNamePrefix + userSID + "-ep-1234567G",  // not hex
		PipeNamePrefix + userSID + "-xx-12345678",  // other suffix
		PipeNamePrefix + userSID + "-ep-123456789", // long tag
	} {
		if _, err := ParsePipeName(bad); err == nil {
			t.Errorf("ParsePipeName(%q) accepted a malformed name", bad)
		}
	}
}
