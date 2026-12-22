package policy

import "testing"

func TestRiskFor(t *testing.T) {
	cases := []struct {
		tool string
		rule string
		want Risk
	}{
		// Low: edits inside the folder — snapshots protect it.
		{"write_file", "", RiskLow},
		{"read_file", "", RiskLow},
		{"list_files", "", RiskLow},
		{"search_code", "", RiskLow},
		{"git_diff", "", RiskLow},
		// Medium: the outside world.
		{"run_command", "", RiskMedium},
		{"web_fetch", "", RiskMedium},
		// High: outside the folder / guards / denies.
		{"read_file", "external_directory", RiskHigh},
		{"write_file", "guard:*.env", RiskHigh},
		{"run_command", "deny run_command:rm *", RiskHigh},
	}
	for _, tc := range cases {
		if got := RiskFor(tc.tool, tc.rule); got != tc.want {
			t.Errorf("RiskFor(%q, %q) = %s, want %s", tc.tool, tc.rule, got, tc.want)
		}
	}
}

func TestPlainReason(t *testing.T) {
	cases := []struct{ rule, source, want string }{
		{"deployment:shell_disabled", "deployment", "This kind of action is switched off in the app settings."},
		{"mode:read_only", "mode", "This turn is read-only, so nothing can be changed right now."},
		{"guard:*.env", "guard", "Protected files (like .env) are never read or changed."},
		{"doom_loop", "doom_loop", "The same step kept failing, so it stopped to avoid a loop."},
		{"grant:run_command:git *", "approval", "Allowed because you approved this earlier."},
		{"external_directory", "", "The path is outside the project folder."},
		{"deny run_command:rm *", "", "One of your approval rules says no to this."},
		{"", "", "Checked against the project's safety rules."},
	}
	for _, tc := range cases {
		if got := PlainReason(tc.rule, tc.source); got != tc.want {
			t.Errorf("PlainReason(%q, %q) = %q, want %q", tc.rule, tc.source, got, tc.want)
		}
	}
}
