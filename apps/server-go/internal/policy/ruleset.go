// Package policy implements the permission modes, declarative ruleset and
// approval gate for agent tool calls (PRD.md §5.1 E1/E2, docs/ADOPTION.md §1.3).
//
// Policy order — deployment toggle → permission mode → ruleset → approval:
//
//  1. the deployment toggle (VIBE_SHELL_ENABLED) outranks everything: when
//     shell execution is off, run_command is refused in every mode;
//  2. the permission mode decides what may run at all (read_only blocks
//     writes, folder_jail refuses external paths, extended_path allows an
//     operator-provisioned extra root with approval for writes, full_disk
//     asks for every call);
//  3. the ruleset applies user allow/ask/deny wildcard rules plus the built-in
//     guards (*.env / *.env.* → ask, *.env.example / *.env.sample → allow);
//     deny always beats allow;
//  4. repeated identical failing calls raise a doom_loop prompt;
//  5. "remember for session" grants satisfy an ask; otherwise the call waits
//     for an approval decision.
package policy

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Effect is the outcome a rule or guard asks for.
type Effect string

const (
	EffectAllow Effect = "allow"
	EffectAsk   Effect = "ask"
	EffectDeny  Effect = "deny"
	// EffectNone means no rule matched.
	EffectNone Effect = ""
)

// ParseEffect validates an effect name.
func ParseEffect(value string) (Effect, bool) {
	switch Effect(strings.ToLower(strings.TrimSpace(value))) {
	case EffectAllow:
		return EffectAllow, true
	case EffectAsk:
		return EffectAsk, true
	case EffectDeny:
		return EffectDeny, true
	default:
		return EffectNone, false
	}
}

// Rule is one declarative ruleset entry: for a tool (wildcards allowed) and a
// resource pattern (wildcards allowed), apply an effect.
//
// Resource is what the tool acts on: a workspace-relative path for the file
// tools, the command string for run_command, the URL for web_fetch.
type Rule struct {
	Tool     string `json:"tool"`
	Resource string `json:"resource_pattern"`
	Effect   Effect `json:"effect"`
}

// String renders the rule in the compact text form: "allow run_command:git *".
func (r Rule) String() string {
	tool := r.Tool
	if tool == "" {
		tool = "*"
	}
	resource := r.Resource
	if resource == "" {
		resource = "*"
	}
	return fmt.Sprintf("%s %s:%s", r.Effect, tool, resource)
}

// ParseRule parses the text form "<effect> <tool>[:<resource pattern>]",
// e.g. "allow run_command:git *", "ask write_file:*.env", "deny *".
func ParseRule(spec string) (Rule, error) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return Rule{}, fmt.Errorf("empty rule")
	}
	effectPart, rest, found := strings.Cut(trimmed, " ")
	if !found || strings.TrimSpace(rest) == "" {
		return Rule{}, fmt.Errorf("rule %q must be '<allow|ask|deny> <tool>[:<resource pattern>]'", spec)
	}
	effect, ok := ParseEffect(effectPart)
	if !ok {
		return Rule{}, fmt.Errorf("rule %q: effect must be allow, ask or deny", spec)
	}
	rest = strings.TrimSpace(rest)
	tool := rest
	resource := "*"
	if name, pattern, hasColon := strings.Cut(rest, ":"); hasColon {
		tool = strings.TrimSpace(name)
		resource = strings.TrimSpace(pattern)
	}
	if tool == "" {
		return Rule{}, fmt.Errorf("rule %q: tool is required", spec)
	}
	if strings.ContainsAny(tool, " \t") {
		return Rule{}, fmt.Errorf("rule %q: expected '<tool>:<resource pattern>' (tool must not contain spaces)", spec)
	}
	if resource == "" {
		resource = "*"
	}
	return Rule{Tool: tool, Resource: resource, Effect: effect}, nil
}

// RulesFromSpecs parses several rule strings; the first error is returned.
func RulesFromSpecs(specs []string) (RuleSet, error) {
	rules := make(RuleSet, 0, len(specs))
	for _, spec := range specs {
		rule, err := ParseRule(spec)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	return rules, nil
}

// RuleSet is an ordered list of rules. Matching is precedence-based, not
// order-based: any matching deny wins, then the built-in env guard, then any
// matching ask, then any matching allow.
type RuleSet []Rule

// MatchResult is the ruleset's verdict for one tool call.
type MatchResult struct {
	Effect Effect
	// Rule is the deciding rule or guard, e.g. "deny run_command:rm *",
	// "guard:*.env", "guard:*.env.example".
	Rule   string
	Source string // "ruleset" | "guard"
}

// Decide evaluates the ruleset (and the built-in env guards) for a call.
//
// Precedence:
//  1. any matching user deny rule → deny;
//  2. built-in env guard: *.env / *.env.* on a mutating tool → ask
//     (a template *.env.example / *.env.sample is exempt from this guard);
//  3. any matching user ask rule → ask;
//  4. any matching user allow rule → allow;
//  5. a template resource → allow (the *.env.example guard);
//  6. otherwise no rule matched.
//
// A user allow rule can therefore never silence the env guard, while a user
// deny always wins.
func (rs RuleSet) Decide(tool, resource string) MatchResult {
	// 1. Deny beats everything.
	if rule, ok := rs.match(tool, resource, EffectDeny); ok {
		return MatchResult{Effect: EffectDeny, Rule: rule.String(), Source: "ruleset"}
	}

	envGuard, envTemplate := envResourceState(tool, resource)
	// 2. Built-in env guard (templates are exempt).
	if envGuard {
		return MatchResult{Effect: EffectAsk, Rule: "guard:*.env", Source: "guard"}
	}
	// 3. Explicit ask rules.
	if rule, ok := rs.match(tool, resource, EffectAsk); ok {
		return MatchResult{Effect: EffectAsk, Rule: rule.String(), Source: "ruleset"}
	}
	// 4. Explicit allow rules.
	if rule, ok := rs.match(tool, resource, EffectAllow); ok {
		return MatchResult{Effect: EffectAllow, Rule: rule.String(), Source: "ruleset"}
	}
	// 5. Template exemption allow guard.
	if envTemplate {
		return MatchResult{Effect: EffectAllow, Rule: "guard:*.env.example", Source: "guard"}
	}
	return MatchResult{Effect: EffectNone}
}

// match returns the first rule of the given effect whose tool and resource
// patterns both match.
func (rs RuleSet) match(tool, resource string, effect Effect) (Rule, bool) {
	for _, rule := range rs {
		if rule.Effect != effect {
			continue
		}
		if !ToolMatches(rule.Tool, tool) {
			continue
		}
		if !MatchPattern(rule.Resource, resource) {
			continue
		}
		return rule, true
	}
	return Rule{}, false
}

// envGuardPattern matches .env-style references in a shell command after the
// template names have been stripped: ".env", "prod.env", "prod.env.local".
var envGuardPattern = regexp.MustCompile(`(?i)(^|[\s/'"=])[^\s'"]*\.env(\.[a-z0-9_-]+)?([\s'"]|$)`)

// envResourceState reports whether a mutating call touches an .env-style
// resource (guard → ask) and whether it touches an allowed template
// (*.env.example / *.env.sample).
//
// Only mutating tools (write_file, run_command) are guarded: reading .env is
// already refused by the tools' protected-path rules.
func envResourceState(tool, resource string) (guard bool, template bool) {
	switch tool {
	case "write_file":
		base := strings.ToLower(path.Base(strings.ReplaceAll(strings.TrimSpace(resource), `\`, "/")))
		if base == ".env.example" || base == ".env.sample" ||
			strings.HasSuffix(base, ".env.example") || strings.HasSuffix(base, ".env.sample") {
			return false, true
		}
		if base == ".env" || strings.HasSuffix(base, ".env") || strings.Contains(base, ".env.") {
			return true, false
		}
		return false, false
	case "run_command":
		command := strings.ToLower(resource)
		stripped := strings.ReplaceAll(command, ".env.example", " ")
		stripped = strings.ReplaceAll(stripped, ".env.sample", " ")
		template = stripped != command
		guard = envGuardPattern.MatchString(stripped)
		return guard, template
	default:
		return false, false
	}
}

// MatchPattern reports whether value matches a glob pattern: `*` matches any
// sequence of characters (including `/`, so `run_command:git *` matches
// `git log -- src/x`), `?` matches any single character, everything else is
// literal. Matching is case-sensitive (tool names are matched by callers in
// their canonical lowercase form; rule tool names are compared
// case-insensitively).
func MatchPattern(pattern, value string) bool {
	return globMatch([]rune(pattern), []rune(value))
}

// ToolMatches reports whether a rule's tool pattern matches a tool name
// (case-insensitive; tool names are lowercase in the locked 7-tool set).
func ToolMatches(pattern, tool string) bool {
	return globMatch([]rune(strings.ToLower(pattern)), []rune(strings.ToLower(tool)))
}

// globMatch is the classic two-pointer wildcard matcher with backtracking to
// the last `*`.
func globMatch(pattern, value []rune) bool {
	pi, vi := 0, 0
	star := -1
	starMatch := 0
	for vi < len(value) {
		switch {
		case pi < len(pattern) && (pattern[pi] == '?' || pattern[pi] == value[vi]):
			pi++
			vi++
		case pi < len(pattern) && pattern[pi] == '*':
			star = pi
			starMatch = vi
			pi++
		case star != -1:
			pi = star + 1
			starMatch++
			vi = starMatch
		default:
			return false
		}
	}
	for pi < len(pattern) && pattern[pi] == '*' {
		pi++
	}
	return pi == len(pattern)
}

// Doom-loop guidance (vibe.md VB-8): the plain message and the three choices
// offered when repeated identical failing calls trip the loop guard.
const (
	DoomLoopPlainMessage = "The agent seems stuck. Try a different approach?"
	DoomLoopTryAnother   = "try_another"
	DoomLoopHint         = "hint"
	DoomLoopStop         = "stop"
)

// ValidDoomLoopGuidance reports whether value is one of the three doom-loop
// choices. An empty value is allowed (it behaves like try_another).
func ValidDoomLoopGuidance(value string) bool {
	switch strings.TrimSpace(value) {
	case "", DoomLoopTryAnother, DoomLoopHint, DoomLoopStop:
		return true
	default:
		return false
	}
}
