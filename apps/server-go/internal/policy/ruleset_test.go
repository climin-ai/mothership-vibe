package policy_test

import (
	"testing"

	"github.com/climin-ai/mothership-vibe/apps/server-go/internal/policy"
)

func TestMatchPattern(t *testing.T) {
	cases := []struct {
		pattern string
		value   string
		want    bool
	}{
		{"git *", "git status", true},
		{"git *", "git log -- src/x", true}, // * crosses '/'
		{"git *", "npm test", false},
		{"*", "anything/at/all", true},
		{"*", "", true},
		{"", "", true},
		{"", "x", false},
		{"*.env", "prod.env", true},
		{"*.env", ".env", true},
		{"*.env", "prod.env.local", false},
		{"*.env.*", "prod.env.local", true},
		{"*.env.*", ".env.local", true},
		{"src/**", "src/a/b.ts", true},
		{"src/*", "src/a/b.ts", true},
		{"src/*", "lib/a.ts", false},
		{"?.env", "a.env", true},
		{"?.env", "ab.env", false},
		{"run_command", "run_command", true},
		{"run_*", "run_command", true},
		{"Git *", "git status", false}, // MatchPattern is case-sensitive
		{"*a*b*c*", "xxaxxbyyccz", true},
		{"*a*b*c*", "xxaxxbyybb", false},
		{"a*b", "ab", true},
		{"a*b", "a/b", true},
	}
	for _, tc := range cases {
		if got := policy.MatchPattern(tc.pattern, tc.value); got != tc.want {
			t.Errorf("MatchPattern(%q, %q) = %v, want %v", tc.pattern, tc.value, got, tc.want)
		}
	}
}

func TestToolMatches(t *testing.T) {
	if !policy.ToolMatches("RUN_COMMAND", "run_command") {
		t.Error("tool matching must be case-insensitive")
	}
	if !policy.ToolMatches("write_*", "write_file") {
		t.Error("write_* should match write_file")
	}
	if policy.ToolMatches("read_*", "write_file") {
		t.Error("read_* must not match write_file")
	}
}

func TestParseRule(t *testing.T) {
	valid := []struct {
		spec string
		want policy.Rule
	}{
		{"allow run_command:git *", policy.Rule{Tool: "run_command", Resource: "git *", Effect: policy.EffectAllow}},
		{"deny run_command:rm *", policy.Rule{Tool: "run_command", Resource: "rm *", Effect: policy.EffectDeny}},
		{"ask write_file:*.env", policy.Rule{Tool: "write_file", Resource: "*.env", Effect: policy.EffectAsk}},
		{"deny *", policy.Rule{Tool: "*", Resource: "*", Effect: policy.EffectDeny}},
		{"allow list_files", policy.Rule{Tool: "list_files", Resource: "*", Effect: policy.EffectAllow}},
		{"  ALLOW   run_command:git *  ", policy.Rule{Tool: "run_command", Resource: "git *", Effect: policy.EffectAllow}},
		{"ask run_command:echo a:b", policy.Rule{Tool: "run_command", Resource: "echo a:b", Effect: policy.EffectAsk}},
	}
	for _, tc := range valid {
		got, err := policy.ParseRule(tc.spec)
		if err != nil {
			t.Errorf("ParseRule(%q) error: %v", tc.spec, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseRule(%q) = %+v, want %+v", tc.spec, got, tc.want)
		}
	}
	invalid := []string{"", "   ", "allow", "maybe write_file:*", "allow :x", "deny run_command rm *"}
	for _, spec := range invalid {
		if rule, err := policy.ParseRule(spec); err == nil {
			t.Errorf("ParseRule(%q) = %+v, want error", spec, rule)
		}
	}

	// String() round-trips.
	rule, _ := policy.ParseRule("allow run_command:git *")
	if rule.String() != "allow run_command:git *" {
		t.Errorf("String() = %q", rule.String())
	}
	if (policy.Rule{Effect: policy.EffectDeny}).String() != "deny *:*" {
		t.Errorf("zero-pattern String() = %q", (policy.Rule{Effect: policy.EffectDeny}).String())
	}
}

func TestRulesFromSpecs(t *testing.T) {
	rules, err := policy.RulesFromSpecs([]string{"allow run_command:git *", "deny run_command:rm *"})
	if err != nil || len(rules) != 2 {
		t.Fatalf("RulesFromSpecs = %v, %v", rules, err)
	}
	if _, err := policy.RulesFromSpecs([]string{"allow list_files", "nope"}); err == nil {
		t.Fatal("RulesFromSpecs should fail on an invalid rule")
	}
}

func TestRuleSetDecide(t *testing.T) {
	rules, err := policy.RulesFromSpecs([]string{
		"allow run_command:git *",
		"allow run_command:*",
		"deny run_command:rm *",
		"ask write_file:src/*",
		"allow write_file:*",
		"ask run_command:deploy *",
		"deny write_file:secrets/**",
	})
	if err != nil {
		t.Fatalf("RulesFromSpecs: %v", err)
	}

	cases := []struct {
		name     string
		tool     string
		resource string
		effect   policy.Effect
		rule     string
		source   string
	}{
		{"prefix allow", "run_command", "git status", policy.EffectAllow, "allow run_command:git *", "ruleset"},
		{"allow wildcard", "run_command", "go test ./...", policy.EffectAllow, "allow run_command:*", "ruleset"},
		{"deny beats allow", "run_command", "rm -rf build", policy.EffectDeny, "deny run_command:rm *", "ruleset"},
		{"ask beats allow", "write_file", "src/app.ts", policy.EffectAsk, "ask write_file:src/*", "ruleset"},
		{"allow inside", "write_file", "docs/readme.md", policy.EffectAllow, "allow write_file:*", "ruleset"},
		{"deny specific path", "write_file", "secrets/key.txt", policy.EffectDeny, "deny write_file:secrets/**", "ruleset"},
		{"ask prefix", "run_command", "deploy prod", policy.EffectAsk, "ask run_command:deploy *", "ruleset"},
		{"no match", "read_file", "README.md", policy.EffectNone, "", ""},
		{"no match on other tool", "search_code", "git status", policy.EffectNone, "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rules.Decide(tc.tool, tc.resource)
			if got.Effect != tc.effect || got.Rule != tc.rule || got.Source != tc.source {
				t.Fatalf("Decide(%s, %q) = %+v, want effect=%q rule=%q source=%q", tc.tool, tc.resource, got, tc.effect, tc.rule, tc.source)
			}
		})
	}

	// Tool wildcards work too.
	wild, _ := policy.RulesFromSpecs([]string{"deny write_*:*"})
	if got := wild.Decide("write_file", "x"); got.Effect != policy.EffectDeny {
		t.Fatalf("tool wildcard deny = %+v", got)
	}
	if got := wild.Decide("read_file", "x"); got.Effect != policy.EffectNone {
		t.Fatalf("tool wildcard leaked to read_file: %+v", got)
	}
}

func TestRuleSetEnvGuards(t *testing.T) {
	empty := policy.RuleSet{}

	// .env / .env.* writes ask; templates are allowed.
	for _, resource := range []string{".env", ".env.local", "sub/.env", "config/prod.env", "prod.env.local", "prod.env.production", ".ENV"} {
		got := empty.Decide("write_file", resource)
		if got.Effect != policy.EffectAsk || got.Rule != "guard:*.env" || got.Source != "guard" {
			t.Errorf("write_file %q = %+v, want guard ask", resource, got)
		}
	}
	for _, resource := range []string{".env.example", ".env.sample", "config/prod.env.example", "prod.env.sample"} {
		got := empty.Decide("write_file", resource)
		if got.Effect != policy.EffectAllow || got.Source != "guard" || got.Rule != "guard:*.env.example" {
			t.Errorf("write_file %q = %+v, want template allow", resource, got)
		}
	}
	// Non-env paths and read tools are not guarded.
	if got := empty.Decide("write_file", "src/environment.ts"); got.Effect != policy.EffectNone {
		t.Errorf("environment.ts = %+v, want none", got)
	}
	if got := empty.Decide("read_file", ".env.local"); got.Effect != policy.EffectNone {
		t.Errorf("read_file .env.local = %+v, want none (tools block protected reads)", got)
	}

	// Shell commands referencing .env files are guarded too.
	for _, command := range []string{
		"echo SECRET=1 > prod.env",
		"echo SECRET=1 > .env.local",
		"cp config.example .env",
		"source ./deploy/.env.production",
		"echo x > prod.env && cat .env.example",
	} {
		got := empty.Decide("run_command", command)
		if got.Effect != policy.EffectAsk || got.Rule != "guard:*.env" {
			t.Errorf("run_command %q = %+v, want guard ask", command, got)
		}
	}
	for _, command := range []string{
		"echo KEY= > .env.example",
		"cat .env.sample",
		"git status",
		"go test ./...",
		"deploy --env production",
		"echo environment",
	} {
		got := empty.Decide("run_command", command)
		if got.Effect == policy.EffectAsk {
			t.Errorf("run_command %q = %+v, must not trigger the env guard", command, got)
		}
	}

	// A user allow rule can never silence the env guard.
	allowAll, _ := policy.RulesFromSpecs([]string{"allow write_file:*", "allow run_command:*"})
	if got := allowAll.Decide("write_file", "prod.env"); got.Effect != policy.EffectAsk {
		t.Errorf("allow-all silenced the env guard: %+v", got)
	}
	if got := allowAll.Decide("run_command", "echo x > prod.env"); got.Effect != policy.EffectAsk {
		t.Errorf("allow-all silenced the shell env guard: %+v", got)
	}

	// A user deny always wins, even over templates.
	denyTemplate, _ := policy.RulesFromSpecs([]string{"deny write_file:.env.example"})
	if got := denyTemplate.Decide("write_file", ".env.example"); got.Effect != policy.EffectDeny {
		t.Errorf("deny template = %+v, want deny", got)
	}

	// A user ask on a template still asks.
	askTemplate, _ := policy.RulesFromSpecs([]string{"ask write_file:*.env.example"})
	if got := askTemplate.Decide("write_file", ".env.example"); got.Effect != policy.EffectAsk || got.Rule != "ask write_file:*.env.example" {
		t.Errorf("ask template = %+v, want user ask", got)
	}
}
