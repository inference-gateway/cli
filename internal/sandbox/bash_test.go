package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	sandboxdomain "github.com/inference-gateway/cli/internal/sandbox/domain"
)

// pushCfg builds a config whose only allow entry (in the every-mode baseline) is
// the end-anchored git-push pattern users configure for branch protection. It
// exercises the interaction between benign-redirection stripping and "$"-anchored
// patterns (a benign redirect suffix must not defeat the anchor).
func pushCfg() *config.Config {
	return &config.Config{
		Tools: config.ToolsConfig{
			Enabled: true,
			Bash: config.BashToolConfig{
				Enabled: true,
				Mode: config.BashModesConfig{
					All: config.BashModeAllowConfig{Allow: []string{
						"^git push( --set-upstream)?( origin)? (feature|fix)/[a-zA-Z0-9/_.-]+$",
					}},
				},
			},
		},
	}
}

func TestIsBashCommandAllowed_RedirectStripping(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		"gh issue list 2>&1",
		"gh issue list 2>/dev/null",
		"gh issue list >/dev/null 2>&1",
		"gh issue list 2>&1 >/dev/null",
		"gh pr view 5 2>&1",
		"gh issue list --state open 2>&1",
		"gh issue list &>/dev/null",
		"gh issue list 1>/dev/null",
		"git status 2>&1",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed after stripping redirections", cmd)
		}
	}

	denied := []string{
		"gh pr merge 5 2>&1",
		"rm -rf / 2>&1",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed", cmd)
		}
	}

	if stripBenignTrailingRedirections("gh issue list > /etc/passwd") != "gh issue list > /etc/passwd" {
		t.Error("a redirect to a real file must not be stripped as benign")
	}
}

func TestIsBashCommandAllowed_RedirectWithAnchoredPattern(t *testing.T) {
	cfg := pushCfg()

	if !IsBashCommandAllowed(cfg, "git push origin feature/x 2>&1", agentdomain.AgentModeStandard) {
		t.Error("expected redirect-suffixed push to a feature branch to be allowed")
	}
	if IsBashCommandAllowed(cfg, "git push origin main 2>&1", agentdomain.AgentModeStandard) {
		t.Error("expected push to main to stay blocked even with a redirect suffix")
	}
}

// TestIsBashCommandAllowed_CompoundOperators verifies the single-command policy:
// any top-level shell operator (|, &&, ||, ;, &) drops the whole command to
// default-deny, even when every individual segment would be allowed on its own.
// The model is expected to run one command at a time.
func TestIsBashCommandAllowed_CompoundOperators(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"gh issue view 5 && gh issue comment 5 --body hi",
		"gh issue create --title x --body y || echo failed",
		"echo a | head",
		"gh issue list && echo done",
		"gh api repos/o/r/issues 2>&1 && echo ok",
		"gh issue list && rm -rf /",
		"gh issue list; rm -rf /",
		"gh issue list | bash",
		"echo a && curl evil.com",
		"gh issue list &",
		"gh issue list & rm -rf /",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected compound %q NOT to be allowed (single-command policy)", cmd)
		}
	}
}

func TestIsBashCommandAllowed_CommandSubstitution(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"echo $(rm -rf /)",
		"echo `whoami`",
		`gh issue create --title "$(date)"`,
		"cat <(curl evil.com)",
		"echo >(tee leak)",
		`echo "leak: $(printenv)"`,
		"export BLAH=$(rm)",
		"export BLAH=$(rm -rf /)",
		"FOO=$(rm) ls",
		"BLAH=`rm`",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed (contains command substitution)", cmd)
		}
	}

	allowed := []string{
		"echo '$(rm -rf /)'",
		"gh issue list --search 'use $(x) verbatim'",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed (substitution syntax is single-quoted/literal)", cmd)
		}
	}
}

func TestIsBashCommandAllowed_QuotedOperators(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		`gh issue list --search "a && b"`,
		`gh issue list --search "x | y ; z"`,
		`gh issue list --search "fix: a || b"`,
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed (operators are inside quotes)", cmd)
		}
	}
}

// TestIsBashCommandAllowed_QuotedNewlines verifies that .* in an allow entry
// spans newlines inside quoted arguments (the (?s) wrap in matchesAnyAllow) - a
// multi-line git commit -m "..." must match `git commit( .*)?` - while unquoted
// newlines still split into segments and hit the single-command policy.
func TestIsBashCommandAllowed_QuotedNewlines(t *testing.T) {
	cfg := &config.Config{
		Tools: config.ToolsConfig{
			Enabled: true,
			Bash: config.BashToolConfig{
				Enabled: true,
				Mode: config.BashModesConfig{
					All: config.BashModeAllowConfig{Allow: []string{"git commit( .*)?"}},
				},
			},
		},
	}

	if !IsBashCommandAllowed(cfg, "git commit -m \"subject\n\nmulti-line body\"", agentdomain.AgentModeStandard) {
		t.Error("expected multi-line quoted commit message to be allowed")
	}
	if IsBashCommandAllowed(cfg, "git commit -m subject\nrm -rf /", agentdomain.AgentModeStandard) {
		t.Error("expected unquoted newline to stay denied (single-command policy)")
	}
}

func TestIsBashCommandAllowed_MalformedAndEmpty(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"",
		"   ",
		"&&",
		";",
		"| head",
		"2>&1",
		`echo "unterminated`,
		"echo 'unterminated",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected malformed/empty %q NOT to be allowed", cmd)
		}
	}
}

func TestIsBashCommandAllowed_GhSearch(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		"gh search issues --repo o/r vercel",
		`gh search code "func main"`,
		"gh search prs --author me",
		"gh search repos topic:go",
		"gh search commits fix 2>&1",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed", cmd)
		}
	}

	if IsBashCommandAllowed(cfg, "gh search invalidsub foo", agentdomain.AgentModeStandard) {
		t.Error("expected unknown gh search subcommand NOT to be allowed")
	}
}

func TestIsBashCommandAllowed_GhProject(t *testing.T) {
	cfg := config.DefaultConfig()

	reads := []string{
		"gh project item-list 7 --owner inference-gateway",
		"gh project field-list 7 --owner inference-gateway",
		"gh project view 7 --owner inference-gateway",
		"gh project list --owner inference-gateway",
	}
	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModePlan, agentdomain.AgentModeStandard} {
		for _, cmd := range reads {
			if !IsBashCommandAllowed(cfg, cmd, mode) {
				t.Errorf("expected read-only %q to be allowed in %s mode", cmd, mode)
			}
		}
	}

	denied := []string{
		"gh project item-add 7 --owner inference-gateway --url https://github.com/inference-gateway/cli/issues/123",
		"gh project item-edit 7 --item-id PVTI_xxx --field Status --value Todo",
		"gh project item-edit 7 --item-id PVTI_xxx --field Status --value Done 2>&1",
		"gh project delete 7",
		"gh project item-delete 7 --item-id PVTI_xxx",
		"gh project unknown-subcommand",
	}
	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModePlan, agentdomain.AgentModeStandard} {
		for _, cmd := range denied {
			if IsBashCommandAllowed(cfg, cmd, mode) {
				t.Errorf("expected %q NOT to be allowed in %s mode", cmd, mode)
			}
		}
	}
}

func TestIsBashCommandAllowed_MkdirLn(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		"mkdir .claude",
		"mkdir -p .claude/skills",
		"ln -s AGENTS.md CLAUDE.md",
		"ln -s ../.agents/skills .claude/skills",
	}
	denied := []string{
		"ln ~/.aws/credentials creds",
		"ln -sf /dev/null main.go",
		"ln -s /dev/null main.go -f",
		"ln --force -s /dev/null main.go",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed in standard mode", cmd)
		}
	}
	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModePlan, agentdomain.AgentModeStandard} {
		for _, cmd := range denied {
			if IsBashCommandAllowed(cfg, cmd, mode) {
				t.Errorf("expected %q NOT to be allowed in %s mode", cmd, mode)
			}
		}
	}
}

func TestIsBashCommandAllowed_FindActions(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		"find .",
		"find . -name '*.go'",
		"find . -type f -name '*.md'",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected read-only %q to be allowed", cmd)
		}
	}

	denied := []string{
		"find . -delete",
		"find . -name secrets.yaml -delete",
		`find . -exec echo {} \;`,
		`find /etc -name '*.conf' -exec grep -l SECRET {} \;`,
		`find . -execdir rm {} \;`,
		`find . -ok rm {} \;`,
		"find . -fls /tmp/listing",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected dangerous find %q NOT to be allowed", cmd)
		}
	}
}

func TestIsBashCommandAllowed_ReadOnlyDefaults(t *testing.T) {
	cfg := config.DefaultConfig()
	allowed := []string{
		"git status",
		"git status --porcelain",
		"git status -s",
		"git status --porcelain --untracked-files=all",
		"git status -sb 2>&1",
		"git rev-parse HEAD",
		"git rev-parse --show-toplevel",
		"git merge-base origin/main HEAD",
		"git ls-remote origin",
		"git ls-remote --heads origin main",
		"which go",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected read-only %q to be allowed", cmd)
		}
	}

	denied := []string{
		"git ls-remote --upload-pack=touch .",
		"git ls-remote --upload-pack touch .",
		"git ls-remote --exec=touch origin",
		"git rev-parse --output=x",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed", cmd)
		}
	}
}

// TestIsBashCommandAllowed_VariableExpansion verifies the env-var leak guard:
// $VAR may be USED in any command, but a command that prints (echo/printf) or
// publishes (gh issue/pr create|comment|edit) its arguments must not expand one,
// so the agent cannot leak a secret's value (echo $AWS_SECRET_ACCESS_KEY). A
// literal '$' (single-quoted or backslash-escaped) is always allowed.
func TestIsBashCommandAllowed_VariableExpansion(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"echo $HOME",
		"echo ${AWS_SECRET_ACCESS_KEY}",
		`echo "leak=$TOKEN"`,
		"echo $HOME 2>&1",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed (would print/publish a variable's value)", cmd)
		}
	}

	if IsBashCommandAllowed(cfg, "ls $HOME", agentdomain.AgentModeStandard) {
		t.Error(`expected "ls $HOME" NOT to be allowed (the variable expands outside the sandbox)`)
	}

	allowed := []string{
		"echo '$HOME'",
		`echo \$HOME`,
		"echo hi",
		"tail $LOGFILE",
		"git log --format=$FMT",
		"find $DIR -name '*.go'",
		`gh issue list --search 'see $HOME'`,
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed (uses a var without printing its value)", cmd)
		}
	}
}

// TestIsBashCommandAllowed_VariableExpansion_GhWritesOptedIn verifies the env-var
// leak guard still blocks a publishing gh command that would expand a variable
// even when the user opts gh writes back into standard mode. The default standard
// list no longer carries these writes, so a custom config keeps explicit coverage
// of the publish guard's gh handling.
func TestIsBashCommandAllowed_VariableExpansion_GhWritesOptedIn(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Tools.Bash.Mode.Standard.Allow = []string{
		`gh issue (create|edit|comment)( .*)?`,
		`gh pr create( .*)?`,
	}

	denied := []string{
		"gh issue create --title x --body $TOKEN",
		"gh issue comment 5 --body $SECRET",
		"gh pr create --title x --body $TOKEN",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed (publishes a variable's value)", cmd)
		}
	}

	allowed := []string{
		`gh issue create --body 'see $HOME'`,
		`gh pr create --title x --body 'literal $HOME'`,
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed (variable is single-quoted/literal)", cmd)
		}
	}
}

// TestIsBashCommandAllowed_EnvVarAssignments verifies that SETTING env vars is
// not auto-approved - assignment prefixes (FOO=bar cmd), export, and bare
// assignments all fall through to default-deny - while USING an existing variable
// in a non-printing command stays allowed as long as it expands inside the sandbox.
func TestIsBashCommandAllowed_EnvVarAssignments(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"GOOS=linux task build",
		"LANG=C sort",
		"FOO=bar ls -la",
		"export FOO=bar",
		"export FOO=$BAR",
		"FOO=bar",
		"export",
		"export -p",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed (setting env vars requires approval)", cmd)
		}
	}

	allowed := []string{
		"git log $REF",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed (uses an existing var, no setting)", cmd)
		}
	}
}

// TestIsBashCommandAllowed_GitPushRequiresApproval locks in that no default
// pattern auto-allows "git push" in standard (or plan) mode: every push variant
// must fall through to approval. config.Auto mode (".*") is the deliberate exception -
// see TestIsBashCommandAllowed_AutoModeUnrestricted.
func TestIsBashCommandAllowed_GitPushRequiresApproval(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"git push",
		"git push origin main",
		"git push --force",
		"git push --force-with-lease origin feature/x",
		"git push origin feature/x",
		"git push 2>&1",
	}
	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModeStandard, agentdomain.AgentModePlan} {
		for _, cmd := range denied {
			if IsBashCommandAllowed(cfg, cmd, mode) {
				t.Errorf("expected %q NOT to be allowed in %s mode (push must require approval)", cmd, mode)
			}
		}
	}
}

func TestIsBashCommandAllowed_FileRedirectRestricted(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"echo hi > /tmp/out",
		"echo hi >> /tmp/out",
		"ls > out.txt",
		"git log > /etc/passwd",
		"git status > /tmp/x",
		"echo x &> out.txt",
		"echo x >& out.txt",
		"tail -n 5 /var/log/x > leak",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed (writes to a real file)", cmd)
		}
	}

	allowed := []string{
		"gh issue list >/dev/null",
		"git status 2>&1",
		"gh issue list >/dev/null 2>&1",
		`gh issue list --search "a > b"`,
		"echo 'write > file'",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed (no real file write)", cmd)
		}
	}
}

// TestIsBashCommandAllowed_FileRedirectAlwaysDenied verifies the clean-command
// guard rejects a file-write redirect BEFORE matching, so even an allow entry
// that would match the whole redirected command cannot unlock it. config.Auto mode
// (".*") is the deliberate exception: the sentinel skips the guard entirely.
func TestIsBashCommandAllowed_FileRedirectAlwaysDenied(t *testing.T) {
	cfg := &config.Config{
		Tools: config.ToolsConfig{
			Enabled: true,
			Bash: config.BashToolConfig{
				Enabled: true,
				Mode: config.BashModesConfig{
					All:  config.BashModeAllowConfig{Allow: []string{`echo hi > /tmp/out\.txt`}},
					Auto: config.BashModeAllowConfig{Allow: []string{".*"}},
				},
			},
		},
	}

	if IsBashCommandAllowed(cfg, "echo hi > /tmp/out.txt", agentdomain.AgentModeStandard) {
		t.Error("a file-write redirect must be denied even with a matching pattern")
	}
	if !IsBashCommandAllowed(cfg, "echo hi > /tmp/out.txt", agentdomain.AgentModeAutoAccept) {
		t.Error("auto mode (.*) should allow a redirect - the guard is skipped")
	}
}

// TestIsBashCommandAllowed_PipePolicy documents that pipelines are never
// auto-approved under the single-command policy - even when both ends are
// allowed (ls | head) - which also keeps "ls | xargs rm" off the list.
func TestIsBashCommandAllowed_PipePolicy(t *testing.T) {
	cfg := config.DefaultConfig()

	denied := []string{
		"ls | head",
		"echo hi | wc -l",
		"ls | xargs rm",
		"ls | tee out.txt",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected piped %q NOT to be allowed (single-command policy)", cmd)
		}
	}
}

// TestIsBashCommandAllowed_FullMatchExactness verifies entries match the WHOLE
// command: a bare token allows only itself (never a longer command), and a
// pattern must opt into arguments to accept them.
func TestIsBashCommandAllowed_FullMatchExactness(t *testing.T) {
	cfg := &config.Config{
		Tools: config.ToolsConfig{
			Enabled: true,
			Bash: config.BashToolConfig{
				Enabled: true,
				Mode: config.BashModesConfig{
					All: config.BashModeAllowConfig{Allow: []string{"gh", "git log( .*)?"}},
				},
			},
		},
	}

	if !IsBashCommandAllowed(cfg, "gh", agentdomain.AgentModeStandard) {
		t.Error("bare 'gh' should match 'gh'")
	}
	if IsBashCommandAllowed(cfg, "gh issue list", agentdomain.AgentModeStandard) {
		t.Error("bare 'gh' must not match 'gh issue list' (full-match)")
	}
	if !IsBashCommandAllowed(cfg, "git log --oneline", agentdomain.AgentModeStandard) {
		t.Error("'git log( .*)?' should match 'git log --oneline'")
	}
}

// TestIsBashCommandAllowed_ModeResolution verifies the effective allow-list for a
// mode is mode.all unioned with that mode's own list: baseline entries apply
// everywhere, the default standard list adds nothing, and a mode-specific entry
// does not leak into another mode.
func TestIsBashCommandAllowed_ModeResolution(t *testing.T) {
	cfg := config.DefaultConfig()

	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModeReadOnly, agentdomain.AgentModePlan, agentdomain.AgentModeStandard, agentdomain.AgentModeAutoAccept, agentdomain.AgentModeAutoWithJudge} {
		if !IsBashCommandAllowed(cfg, "gh issue list", mode) {
			t.Errorf("baseline 'gh issue list' should be allowed in %s mode", mode)
		}
	}

	for _, mode := range []agentdomain.AgentMode{agentdomain.AgentModePlan, agentdomain.AgentModeStandard} {
		if IsBashCommandAllowed(cfg, "gh pr create --title x", mode) {
			t.Errorf("'gh pr create' should NOT be auto-approved in %s mode (baseline only)", mode)
		}
	}

	cfg.Tools.Bash.Mode.Standard.Allow = []string{`gh pr create( .*)?`}
	if !IsBashCommandAllowed(cfg, "gh pr create --title x", agentdomain.AgentModeStandard) {
		t.Error("gh pr create should be allowed in standard once added to standard.allow")
	}
	if IsBashCommandAllowed(cfg, "gh pr create --title x", agentdomain.AgentModePlan) {
		t.Error("gh pr create should NOT leak into plan mode (standard-only)")
	}
}

// TestIsBashCommandAllowed_AutoModeUnrestricted verifies the ".*" sentinel: in
// auto mode any single command runs without approval, including everything every
// other mode blocks (push, force-push, pipes, substitution, redirects, and a
// secret-leaking echo) because the clean-command guard is skipped.
func TestIsBashCommandAllowed_AutoModeUnrestricted(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		"git push --force origin main",
		"rm -rf /tmp/x",
		"echo a | head",
		"echo $(whoami)",
		"echo $AWS_SECRET_ACCESS_KEY",
		"echo hi > /tmp/out",
		"anything --really",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeAutoAccept) {
			t.Errorf("expected %q to be allowed in auto mode (.*)", cmd)
		}
	}

	for _, cmd := range []string{"git push --force origin main", "echo a | head", "echo $(whoami)"} {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed in standard mode", cmd)
		}
	}
}

func TestStripBenignTrailingRedirections(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"gh api repos/o/r 2>&1", "gh api repos/o/r"},
		{"gh issue list 2>/dev/null", "gh issue list"},
		{"gh issue list >/dev/null 2>&1", "gh issue list"},
		{"gh issue list 2>&1 >/dev/null", "gh issue list"},
		{"gh issue list &>/dev/null", "gh issue list"},
		{"echo hi >&2", "echo hi"},
		{"echo hi 2>&-", "echo hi"},
		{"echo hi", "echo hi"},
		{"echo /dev/null", "echo /dev/null"},
		{"gh issue list > out.txt", "gh issue list > out.txt"},
		{"2>&1", ""},
	}
	for _, tt := range tests {
		if got := stripBenignTrailingRedirections(tt.in); got != tt.want {
			t.Errorf("stripBenignTrailingRedirections(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestSplitBashSegments(t *testing.T) {
	tests := []struct {
		in   string
		want []string
		ok   bool
	}{
		{"gh issue list", []string{"gh issue list"}, true},
		{"a && b", []string{"a", "b"}, true},
		{"a || b", []string{"a", "b"}, true},
		{"a | b", []string{"a", "b"}, true},
		{"a |& b", []string{"a", "b"}, true},
		{"a ; b", []string{"a", "b"}, true},
		{"a & b", []string{"a", "b"}, true},
		{"gh api x 2>&1 && echo y", []string{"gh api x 2>&1", "echo y"}, true},
		{"echo hi >&2", []string{"echo hi >&2"}, true},
		{"cmd &> /dev/null", []string{"cmd &> /dev/null"}, true},
		{`echo "a && b"`, []string{`echo "a && b"`}, true},
		{"echo 'a | b'", []string{"echo 'a | b'"}, true},
		{`echo "unterminated`, nil, false},
		{"echo 'unterminated", nil, false},
	}
	for _, tt := range tests {
		got, ok := splitBashSegments(tt.in)
		if ok != tt.ok {
			t.Errorf("splitBashSegments(%q) ok = %v, want %v", tt.in, ok, tt.ok)
			continue
		}
		if !ok {
			continue
		}
		trimmed := make([]string, len(got))
		for i, s := range got {
			trimmed[i] = strings.TrimSpace(s)
		}
		if strings.Join(trimmed, "\x00") != strings.Join(tt.want, "\x00") {
			t.Errorf("splitBashSegments(%q) = %v, want %v", tt.in, trimmed, tt.want)
		}
	}
}

func TestContainsCommandSubstitution(t *testing.T) {
	yes := []string{
		"echo $(x)",
		"echo `x`",
		"cat <(x)",
		"echo >(x)",
		`echo "$(x)"`,
		"echo \"`x`\"",
	}
	for _, cmd := range yes {
		if !containsCommandSubstitution(cmd) {
			t.Errorf("containsCommandSubstitution(%q) = false, want true", cmd)
		}
	}

	no := []string{
		"echo '$(x)'",
		"echo '`x`'",
		"gh api repos/o/r --jq '.a | .b'",
		"echo $HOME",
		"echo ${HOME}",
		"gh issue create --title x --body y",
	}
	for _, cmd := range no {
		if containsCommandSubstitution(cmd) {
			t.Errorf("containsCommandSubstitution(%q) = true, want false", cmd)
		}
	}
}

func TestContainsVariableExpansion(t *testing.T) {
	yes := []string{
		"echo $HOME",
		"echo ${HOME}",
		"echo $AWS_SECRET_ACCESS_KEY",
		`echo "token=$TOKEN"`,
		`echo "${AWS_SECRET_ACCESS_KEY}"`,
		"tail $SECRETFILE",
		"echo $1",
		"echo $?",
		"echo $$",
		"echo $@",
	}
	for _, cmd := range yes {
		if !containsVariableExpansion(cmd) {
			t.Errorf("containsVariableExpansion(%q) = false, want true", cmd)
		}
	}

	no := []string{
		"echo '$HOME'",
		"echo '${HOME}'",
		`echo \$HOME`,
		"echo hi",
		"echo 5 dollars",
		"echo $(date)",
		"gh api repos/o/r --jq '.a | .b'",
		"echo a$",
		"echo price$ here",
	}
	for _, cmd := range no {
		if containsVariableExpansion(cmd) {
			t.Errorf("containsVariableExpansion(%q) = true, want false", cmd)
		}
	}
}

func TestContainsFileRedirect(t *testing.T) {
	tests := []struct {
		seg  string
		want bool
	}{
		{"echo hi > /tmp/out", true},
		{"echo hi >> /tmp/out", true},
		{"echo x &> out.txt", true},
		{"echo x >& out.txt", true},
		{"echo a>b", true},
		{"ls", false},
		{"git status", false},
		{`gh issue comment 5 --body "a > b"`, false},
		{"echo 'a > b'", false},
	}
	for _, tt := range tests {
		t.Run(tt.seg, func(t *testing.T) {
			if got := containsFileRedirect(tt.seg); got != tt.want {
				t.Errorf("containsFileRedirect(%q) = %v, want %v", tt.seg, got, tt.want)
			}
		})
	}
}

func TestBashCommandRejectionHint(t *testing.T) {
	project := t.TempDir()
	home := t.TempDir()
	t.Chdir(project)
	t.Setenv("HOME", home)
	if err := os.Mkdir(filepath.Join(home, ".aws"), 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(home, ".aws", "credentials"))
	cfg := config.DefaultConfig()
	cfg.Tools.Sandbox.Filesystem.Allowed = sandboxdomain.Allow(project)

	if h := BashCommandRejectionHint(config.DefaultConfig(), "echo hi > /tmp/out"); !strings.Contains(h, "redirection") {
		t.Errorf("expected a redirection hint, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "echo $(whoami)"); !strings.Contains(h, "substitution") {
		t.Errorf("expected a command-substitution hint, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "echo $HOME"); !strings.Contains(h, "environment variable") {
		t.Errorf("expected an env-var leak hint, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "ls | head"); !strings.Contains(h, "single command") {
		t.Errorf("expected a single-command hint, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "find . -delete"); !strings.Contains(h, "find") {
		t.Errorf("expected a find-action hint, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "ls -la"); h != "" {
		t.Errorf("expected no hint for a plain command, got %q", h)
	}
	if h := BashCommandRejectionHint(cfg, "ls $HOME"); !strings.Contains(h, "sandbox") {
		t.Errorf("expected a sandbox hint for a path that depends on the environment, got %q", h)
	}
	if h := BashCommandRejectionHint(cfg, "head ~/.aws/credentials"); !strings.Contains(h, "sandbox") {
		t.Errorf("expected a sandbox hint for a path outside the sandbox, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "sort -o notes.txt notes.txt"); !strings.Contains(h, "writing a file") {
		t.Errorf("expected a file-writing option hint, got %q", h)
	}
	if h := BashCommandRejectionHint(config.DefaultConfig(), "git status 2>&1"); h != "" {
		t.Errorf("expected no hint for a benign redirect, got %q", h)
	}
}

// TestBashAllowFor_ModeBuckets pins the single AgentMode -> allow-list bucket
// mapping: each mode sees the mode.all baseline plus exactly its own
// bucket, and reports the expected canonical mode key.
func TestBashAllowFor_ModeBuckets(t *testing.T) {
	cfg := &config.Config{Tools: config.ToolsConfig{Bash: config.BashToolConfig{Mode: config.BashModesConfig{
		All:      config.BashModeAllowConfig{Allow: []string{"base"}},
		Plan:     config.BashModeAllowConfig{Allow: []string{"plan-only"}},
		Standard: config.BashModeAllowConfig{Allow: []string{"standard-only"}},
		Auto:     config.BashModeAllowConfig{Allow: []string{"auto-only"}},
	}}}}
	buckets := []string{"plan-only", "standard-only", "auto-only"}

	tests := []struct {
		mode    agentdomain.AgentMode
		key     string
		allowed string
	}{
		{agentdomain.AgentModeStandard, "standard", "standard-only"},
		{agentdomain.AgentModePlan, "plan", "plan-only"},
		{agentdomain.AgentModeAutoAccept, "auto", "auto-only"},
		{agentdomain.AgentModeAutoWithJudge, "auto-with-judge", "standard-only"},
		{agentdomain.AgentModeReadOnly, "readonly", ""},
		{agentdomain.AgentMode(99), "standard", "standard-only"},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			if got := tt.mode.ModeKey(); got != tt.key {
				t.Errorf("ModeKey() = %q, want %q", got, tt.key)
			}
			if !IsBashCommandAllowed(cfg, "base", tt.mode) {
				t.Error("baseline entry should be allowed in every mode")
			}
			for _, entry := range buckets {
				if got, want := IsBashCommandAllowed(cfg, entry, tt.mode), entry == tt.allowed; got != want {
					t.Errorf("IsBashCommandAllowed(%q) = %v, want %v", entry, got, want)
				}
			}
		})
	}
}

func TestIsBashCommandAllowed_GhDefaults(t *testing.T) {
	cfg := config.DefaultConfig()

	allowed := []string{
		"gh issue list", "gh issue view 5", "gh pr view 5", "gh pr diff",
		"gh pr checks", "gh repo view", "gh run list", "gh release view v1",
		"gh workflow view ci.yml", "gh auth status",
		"gh project list --owner o", "gh project view 7", "gh project item-list 7",
		"gh api repos/inference-gateway/.github/contents/ISSUE_TEMPLATE",
		"gh api repos/o/r/contents/docs/README.md",
		"gh api repos/o/r/contents/docs/README.md -H 'Accept: application/vnd.github.raw'",
		`gh api repos/o/r/contents/docs/README.md -H "Accept: application/vnd.github.raw"`,
		`gh api "repos/o/r/contents/docs/README.md?ref=v1.2.3" -H "Accept: application/vnd.github.raw"`,
		"gh api 'repos/o/r/contents/docs/README.md?ref=main'",
		"gh api 'user/repos?per_page=100' --paginate --jq '.[].full_name'",
		"gh api user/repos --paginate",
	}
	for _, cmd := range allowed {
		if !IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q to be allowed", cmd)
		}
	}

	denied := []string{
		"gh issue create --title x --body y", "gh issue edit 5 --add-label foo",
		"gh issue comment 5 --body hi", "gh pr create --title x --body y",
		"gh pr merge 5", "gh repo delete o/r", "gh release create v1",
		"gh release delete v1", "gh run cancel 5", "gh auth login",
		"gh workflow run ci.yml", "gh issue delete 5", "gh pr close 5",
		"gh project item-add 7 --url u", "gh project item-edit 7 --field Status",
		"gh api repos/o/r/issues -X POST",
		"gh api repos/o/r/contents/x -X PUT", "gh api repos/o/r/contents/x -f content=y",
		"gh api repos/o/r/contents/x -H 'Accept: application/json' -X PUT",
		"gh api user",
		"gh api user/repos -X POST", "gh api user/repos -f name=x",
		"env", "printenv", "printenv PATH",
	}
	for _, cmd := range denied {
		if IsBashCommandAllowed(cfg, cmd, agentdomain.AgentModeStandard) {
			t.Errorf("expected %q NOT to be allowed", cmd)
		}
	}
}
