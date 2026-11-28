package installer

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

var allTools = []string{"git", "java", "node", "go", "rust", "python", "bun", "postgres", "caddy", "nginx", "firewall"}

func TestScriptForEveryDistroAndTool(t *testing.T) {
	wantCmd := map[string]string{"apt": "apt-get install", "dnf": "dnf install", "pacman": "pacman -Sy"}
	for _, d := range Distros {
		for _, tool := range allTools {
			script, ok := ScriptFor(tool, d)
			if !ok {
				t.Errorf("%s/%s: no script", d.ID, tool)
				continue
			}
			if !strings.Contains(script, wantCmd[d.PkgManager]) {
				t.Errorf("%s/%s: script does not use %q:\n%s", d.ID, tool, wantCmd[d.PkgManager], script)
			}
			for other, cmd := range wantCmd {
				if other != d.PkgManager && strings.Contains(script, cmd) {
					t.Errorf("%s/%s: script leaks %s command %q", d.ID, tool, other, cmd)
				}
			}
		}
	}
}

func TestScriptsAreValidBash(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not available")
	}
	for _, d := range Distros {
		for _, tool := range allTools {
			script, _ := ScriptFor(tool, d)
			cmd := exec.Command("bash", "-n")
			cmd.Stdin = strings.NewReader(script)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s/%s: bash -n failed: %v\n%s", d.ID, tool, err, out)
			}
		}
	}
}

func TestCatalogMatchesCheckList(t *testing.T) {
	for _, tool := range CheckAll(context.Background(), Distros[0]) {
		if _, ok := ScriptFor(tool.Name, Distros[0]); !ok {
			t.Errorf("%s is listed in CheckAll but has no install script", tool.Name)
		}
	}
}

func TestCheckCustom(t *testing.T) {
	ctx := context.Background()
	if ok, v := CheckCustom(ctx, "echo tool 1.2.3; exit 0"); !ok || v != "tool 1.2.3" {
		t.Errorf("passing check: got ok=%v version=%q", ok, v)
	}
	if ok, _ := CheckCustom(ctx, "exit 1"); ok {
		t.Error("failing check should report not installed")
	}
	if ok, _ := CheckCustom(ctx, "   "); ok {
		t.Error("empty check command should report not installed")
	}
}

func TestScriptForRejectsUnknown(t *testing.T) {
	if _, ok := ScriptFor("nope", Distros[0]); ok {
		t.Error("unknown tool should be rejected")
	}
	if _, ok := ScriptFor("git", Distro{}); ok {
		t.Error("empty distro should be rejected")
	}
}
