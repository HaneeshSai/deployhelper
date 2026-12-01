package api

import (
	"os"
	"regexp"
	"testing"
)

// The installer starts the agent and then polls it until it answers. It has no
// session, so every API path it calls must be one the agent serves without a
// sign-in. Polling any other path (as it once did with /api/system/info) gets a
// 401 forever and the installer reports a healthy agent as "didn't come up".
func TestInstallerOnlyCallsPathsThatNeedNoSignIn(t *testing.T) {
	script, err := os.ReadFile("../../../scripts/install.sh")
	if err != nil {
		t.Skipf("installer not found: %v", err)
	}
	calls := regexp.MustCompile(`127\.0\.0\.1:\$PORT(/[A-Za-z0-9/_.-]+)`).FindAllStringSubmatch(string(script), -1)
	if len(calls) == 0 {
		t.Fatal("found no agent calls in install.sh; has the check moved?")
	}
	for _, c := range calls {
		if !isPublicPath(c[1]) {
			t.Errorf("install.sh calls %s on the agent, which needs a sign-in; use a public path such as /api/auth/status", c[1])
		}
	}
}
