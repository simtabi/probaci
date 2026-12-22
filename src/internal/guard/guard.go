// Package guard detects changes that weaken checks. It compares the working tree
// with the merge base of the configured base branch and reports a Violation for
// each weakening. A violation is lifted only by an entry in the approvals file,
// pinned to the exact content it approves, in a commit made by someone who is not
// a configured agent identity (and, optionally, signed).
package guard

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/simtabi/local-ci/src/internal/config"
	"github.com/simtabi/local-ci/src/internal/gitx"
	"github.com/simtabi/local-ci/src/internal/report"
	"github.com/simtabi/local-ci/src/internal/secrets"
)

// Rule IDs. Documented in docs/guardrails.md and `local-ci explain guardrails`.
const (
	RuleConfigWeakened  = "config-weakened"
	RuleTestDeleted     = "test-file-deleted"
	RuleTestsRemoved    = "tests-removed"
	RuleSkipAdded       = "skip-marker-added"
	RuleFocusAdded      = "focus-marker-added"
	RuleLintDisable     = "lint-disable-added"
	RuleThreshold       = "threshold-lowered"
	RuleIgnoreWidened   = "ignore-widened"
	RuleSnapshotDeleted = "snapshot-deleted"
	RuleRecordingEdited = "recording-edited"
	RuleTestCountDrop   = "test-count-dropped"
	RuleTestsMissing    = "tests-not-executed"
	RulePaidEgress      = "paid-api-egress"
	RuleApprovalInvalid = "approval-invalid"
	RuleHiddenEdit      = "hidden-edit"
)

// Input is what a guardrail check needs.
type Input struct {
	Root   string
	Config *config.Config
	// Base is the commit to compare with, from ResolveBase. Empty resolves it here.
	Base string
	// Staged judges the index, which is what a commit would contain.
	Staged bool
	// Committed judges HEAD, whatever the files on disk hold.
	Committed bool
}

// Result lists violations and what was compared.
type Result struct {
	Base       string             `json:"base"`
	Files      int                `json:"files_compared"`
	Violations []report.Violation `json:"violations"`
	Approvals  int                `json:"approvals_applied"`
	// NotChecked says why nothing was compared. Empty means the rules ran.
	NotChecked string `json:"not_checked,omitempty"`
}

// Base is what a change is judged against.
type Base struct {
	Commit  string            // the fork point; "" when there is nothing to compare with
	Missing string            // why Commit is empty
	Rules   config.Guardrails // the settings in force at Commit, not the change's own
}

// ResolveBase finds the commit a change started from and the guardrail settings
// there, so that a change cannot choose what it is compared with or relax the
// rules it is judged by. The branch name comes from the default branch's config;
// the working config names it only when the default branch has none yet.
func ResolveBase(root string, cfg *config.Config) Base {
	b := Base{Rules: cfg.Guardrails.WithDefaults()}
	switch {
	case !gitx.IsRepo(root):
		b.Missing = "not a git repository"
		return b
	case gitx.HEAD(root) == "":
		b.Missing = "the repository has no commits yet"
		return b
	}
	if ref := gitx.DefaultRef(root); ref != "" {
		if r, ok := rulesAt(root, ref); ok {
			b.Rules.BaseBranch = r.BaseBranch
		}
	}
	name := b.Rules.BaseBranch
	if b.Commit = gitx.ForkPoint(root, name); b.Commit == "" {
		b.Missing = fmt.Sprintf("no commit shared with the base branch %q; fetch it with its history, or set guardrails.base_branch to the branch changes merge into", name)
		return b
	}
	if r, ok := rulesAt(root, b.Commit); ok {
		b.Rules = r
		b.Rules.BaseBranch = name
	}
	return b
}

// rulesAt reads the guardrail settings committed at rev, or false if the project
// had no config there. A config that no longer parses counts as having set nothing.
func rulesAt(root, rev string) (config.Guardrails, bool) {
	raw, ok := gitx.Show(root, rev, config.FileName)
	if !ok {
		return config.Guardrails{}, false
	}
	c := lenient(raw)
	if c == nil {
		c = &config.Config{}
	}
	return c.Guardrails.WithDefaults(), true
}

type matcher struct {
	text string
	re   *regexp.Regexp
}

func compile(list []string) []matcher {
	var out []matcher
	for _, m := range list {
		if strings.TrimSpace(m) == "" {
			continue // an older config at the base may hold one; it would match everything
		}
		pat := regexp.QuoteMeta(m)
		if c := m[0]; c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			pat = `(?:^|[^A-Za-z0-9_.$])` + pat
		}
		out = append(out, matcher{m, regexp.MustCompile(pat)})
	}
	return out
}

var (
	skipM  = compile(skipMarkers)
	focusM = compile(focusMarkers)
	lintM  = compile(lintDisables)
)

// Check runs every diff-based rule.
func Check(in Input) (*Result, error) {
	res := &Result{Base: in.Base}
	if res.Base == "" {
		b := ResolveBase(in.Root, in.Config)
		if b.Commit == "" {
			res.NotChecked = b.Missing
			return res, nil
		}
		res.Base = b.Commit
	}
	base := res.Base
	rules, merged := rulesAt(in.Root, base)
	if !merged {
		rules = in.Config.Guardrails.WithDefaults()
	}
	list := gitx.NameStatus
	if in.Staged {
		list = gitx.StagedStatus
	} else if in.Committed {
		list = gitx.CommittedStatus
	}
	status, err := list(in.Root, base)
	if err != nil {
		return nil, err
	}
	extraSkip := compile(rules.ExtraSkipMarkers)
	extraLint := compile(rules.ExtraLintDisables)
	if !merged {
		// A change that adds the config cannot also name some other protected file
		// as its approvals file to get it past the rules.
		rules.ApprovalsFile = config.DefaultApprovalsFile
	}
	files := make([]string, 0, len(status))
	for f := range status {
		files = append(files, f)
	}
	sort.Strings(files)
	res.Files = len(files)
	var v []report.Violation
	hidden, err := gitx.Hidden(in.Root)
	if err != nil {
		return nil, err
	}
	for _, f := range hidden {
		v = append(v, report.Violation{Rule: RuleHiddenEdit, File: f, Message: "git is told to ignore edits to this file (assume-unchanged or skip-worktree), so no diff shows them; undo it with git update-index --no-assume-unchanged --no-skip-worktree"})
	}
	for _, f := range files {
		st := status[f]
		if strings.HasPrefix(f, ".local-ci/runs/") || f == ".local-ci/last" {
			continue
		}
		isTest := IsTestFile(f)
		prot := Protected(f, rules.Protected)
		if st == "D" {
			switch {
			case isTest:
				v = append(v, report.Violation{Rule: RuleTestDeleted, File: f, Message: "test file deleted"})
			case isSnapshot(f):
				v = append(v, report.Violation{Rule: RuleSnapshotDeleted, File: f, Message: "snapshot deleted"})
			case prot:
				v = append(v, report.Violation{Rule: RuleConfigWeakened, File: f, Message: "protected file deleted"})
			}
			continue
		}
		if f == config.FileName {
			v = append(v, configWeakening(in, base, f)...)
			continue
		}
		if strings.HasPrefix(f, ".local-ci/recordings/") && st == "M" {
			v = append(v, report.Violation{Rule: RuleRecordingEdited, File: f, Message: "a recorded API response was edited; recordings are evidence and must be re-recorded, not changed"})
			continue
		}
		if fixture := strings.HasPrefix(f, "testdata/") || strings.Contains(f, "/testdata/"); skipScan(f) || fixture && f != rules.ApprovalsFile {
			// Not code, or fixtures that no test runner runs. The secret scan reads
			// them all the same, and takes a marker there as permission.
			added, _, err := diffLines(in, base, f, st)
			if err != nil {
				return nil, err
			}
			v = append(v, allowedSecrets(f, added)...)
			continue
		}
		if f == rules.ApprovalsFile {
			continue // judged by ApplyApprovals; its entries name paths and are not exclusions
		}
		added, removed, err := diffLines(in, base, f, st)
		if err != nil {
			return nil, err
		}
		for _, a := range added {
			if m := find(a.text, skipM, extraSkip); m != "" && (isTest || looksLikeTest(a.text)) {
				v = append(v, report.Violation{Rule: RuleSkipAdded, File: f, Line: a.n, Message: "added " + m + " (a skipped test still counts as passing)"})
			}
			if m := find(a.text, focusM); m != "" && isTest {
				v = append(v, report.Violation{Rule: RuleFocusAdded, File: f, Line: a.n, Message: "added " + m + " (focus silently drops every other test)"})
			}
			if m := find(a.text, lintM, extraLint); m != "" {
				v = append(v, report.Violation{Rule: RuleLintDisable, File: f, Line: a.n, Message: "added " + m})
			}
		}
		if isTest {
			if dropped := countDecl(removed) - countDecl(added); dropped > 0 {
				v = append(v, report.Violation{Rule: RuleTestsRemoved, File: f, Message: fmt.Sprintf("%d test declaration(s) removed", dropped)})
			}
		}
		if prot && !isTest {
			v = append(v, thresholds(f, added, removed)...)
			v = append(v, ignores(f, added)...)
		}
		if isSnapshot(f) && countPrefix(removed, "exports[") > countPrefix(added, "exports[") {
			v = append(v, report.Violation{Rule: RuleSnapshotDeleted, File: f, Message: "snapshot entries removed"})
		}
	}
	res.Violations = v
	n, err := ApplyApprovals(in.Root, rules, base, res.Violations)
	if in.Staged || in.Committed {
		// An approval names the content on disk. It covers the index or the commit only
		// while the two are the same.
		against := []string{"diff", "--quiet"}
		if in.Committed {
			against = append(against, "HEAD")
		}
		for i := range res.Violations {
			if x := &res.Violations[i]; x.Approved && x.File != "" {
				if _, derr := gitx.Run(in.Root, append(slices.Clone(against), "--", x.File)...); derr != nil {
					x.Approved = false
					n--
				}
			}
		}
	}
	res.Approvals = n
	if err != nil {
		res.Violations = append(res.Violations, report.Violation{Rule: RuleApprovalInvalid, File: rules.ApprovalsFile, Message: err.Error()})
	}
	return res, nil
}

// CompareTests flags a drop in executed tests versus the last passing run of the
// same tier on the base branch. Only full-tier-selection runs are compared: a
// --job or --changed-only run legitimately executes fewer tests.
func CompareTests(prev, cur *report.Record, maxDrop int) []report.Violation {
	if prev == nil || cur == nil || cur.Selection.Partial || prev.Selection.Partial {
		return nil
	}
	var v []report.Violation
	if cur.TestCount+maxDrop < prev.TestCount {
		v = append(v, report.Violation{Rule: RuleTestCountDrop, Message: fmt.Sprintf("%d tests ran, %d ran in the last passing %s run %s (max drop %d)", cur.TestCount, prev.TestCount, prev.Tier, prev.ID, maxDrop)})
	}
	now := map[string]bool{}
	for _, t := range cur.TestsExecuted {
		now[t] = true
	}
	var missing []string
	for _, t := range prev.TestsExecuted {
		if !now[t] {
			missing = append(missing, t)
		}
	}
	if len(missing) > maxDrop {
		show := missing
		if len(show) > 5 {
			show = show[:5]
		}
		v = append(v, report.Violation{Rule: RuleTestsMissing, Message: fmt.Sprintf("%d test(s) from the last passing run did not run: %s", len(missing), strings.Join(show, ", "))})
	}
	return v
}

type line struct {
	n    int
	text string
}

var hunkRe = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

// diffLines returns added and removed lines for one file versus base.
func diffLines(in Input, base, file, status string) (added, removed []line, err error) {
	root := in.Root
	if status == "A" && !in.Staged && !in.Committed {
		if _, tracked := gitx.Show(root, base, file); !tracked {
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if err != nil {
				if fi, serr := os.Stat(filepath.Join(root, filepath.FromSlash(file))); os.IsNotExist(serr) || (serr == nil && fi.IsDir()) {
					return nil, nil, nil // gone since it was listed, a dangling link, or a nested repository
				}
				return nil, nil, err
			}
			if len(b) > 2<<20 && bytes.IndexByte(b[:8000], 0) >= 0 {
				return nil, nil, nil // a large binary has no lines to judge
			}
			for i, l := range strings.Split(string(b), "\n") {
				added = append(added, line{i + 1, l})
			}
			return added, nil, nil
		}
	}
	// --text and --no-textconv: attributes, some of them outside the repository, can
	// otherwise make git print "Binary files differ" for a test file.
	args := []string{"diff", "-U0", "--no-color", "--no-ext-diff", "--text", "--no-textconv"}
	if in.Staged {
		args = append(args, "--cached")
	}
	args = append(args, base)
	if in.Committed {
		args = append(args, "HEAD")
	}
	out, err := gitx.Run(root, append(args, "--", file)...)
	if err != nil {
		return nil, nil, err
	}
	inHunk := false
	n := 0
	for _, l := range strings.Split(out, "\n") {
		if m := hunkRe.FindStringSubmatch(l); m != nil {
			n, _ = strconv.Atoi(m[1])
			inHunk = true
			continue
		}
		switch {
		case !inHunk: // the file header
		case strings.HasPrefix(l, "+"):
			added = append(added, line{n, l[1:]})
			n++
		case strings.HasPrefix(l, "-"):
			removed = append(removed, line{0, l[1:]})
		}
	}
	return added, removed, nil
}

func find(s string, lists ...[]matcher) string {
	for _, l := range lists {
		for _, m := range l {
			if m.re.MatchString(s) {
				return m.text
			}
		}
	}
	return ""
}

// allowedSecrets reports a marker that makes the secret scan pass over a value.
// Text that only names the marker is not reported.
func allowedSecrets(f string, added []line) []report.Violation {
	var v []report.Violation
	for i, a := range added {
		if !strings.Contains(a.text, secrets.AllowMarker) {
			continue
		}
		if secrets.Suspicious(a.text) || i+1 < len(added) && added[i+1].n == a.n+1 && secrets.Suspicious(added[i+1].text) {
			v = append(v, report.Violation{Rule: RuleLintDisable, File: f, Line: a.n, Message: "added " + secrets.AllowMarker + " beside something that looks like a credential"})
		}
	}
	return v
}

func countDecl(ls []line) int {
	n := 0
	for _, l := range ls {
		if testDecl.MatchString(l.text) {
			n++
		}
	}
	return n
}

func countPrefix(ls []line, p string) int {
	n := 0
	for _, l := range ls {
		if strings.HasPrefix(strings.TrimSpace(l.text), p) {
			n++
		}
	}
	return n
}

// looksLikeTest lets a skip marker in a non-test-named file still count when the
// line itself is clearly test code (Rust inline #[cfg(test)] modules, for one).
func looksLikeTest(s string) bool {
	return strings.Contains(s, "#[") || strings.Contains(s, "@pytest") || strings.Contains(s, "XCT")
}

func thresholds(f string, added, removed []line) []report.Violation {
	type entry struct {
		key, name string
		val       float64
		n         int
	}
	read := func(l []line) []entry {
		var out []entry
		for _, a := range l {
			t := strings.TrimSpace(a.text)
			if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") || strings.HasPrefix(t, ";") {
				continue // commented out is not set
			}
			for _, m := range thresholdKey.FindAllStringSubmatch(a.text, -1) {
				val, _ := strconv.ParseFloat(m[2], 64)
				out = append(out, entry{strings.ToLower(m[1]), m[1], val, a.n})
			}
		}
		return out
	}
	// A key can be there several times, so the strictest old value is compared with
	// the strictest new one, the next with the next, and so on. For max-* keys a
	// higher number is the weaker setting; for the others, phpstan's level too, a lower.
	group := func(l []entry) map[string][]entry {
		out := map[string][]entry{}
		for _, e := range l {
			out[e.key] = append(out[e.key], e)
		}
		for key, es := range out {
			slices.SortStableFunc(es, func(a, b entry) int {
				if strings.HasPrefix(key, "max") {
					return cmp.Compare(a.val, b.val)
				}
				return cmp.Compare(b.val, a.val)
			})
		}
		return out
	}
	was, now := group(read(removed)), group(read(added))
	var v []report.Violation
	for _, key := range slices.Sorted(maps.Keys(was)) {
		old := was[key]
		for i, e := range now[key] {
			o := old[min(i, len(old)-1)] // one more than before must not be weaker than any before
			if weaker := e.val < o.val; weaker != strings.HasPrefix(key, "max") && e.val != o.val {
				v = append(v, report.Violation{Rule: RuleThreshold, File: f, Line: e.n, Message: fmt.Sprintf("%s changed from %g to %g", e.name, o.val, e.val)})
			}
		}
		if len(now[key]) < len(old) {
			e := old[len(now[key])]
			v = append(v, report.Violation{Rule: RuleThreshold, File: f, Message: fmt.Sprintf("%s (was %g) removed", e.name, e.val)})
		}
	}
	return v
}

func ignores(f string, added []line) []report.Violation {
	base := path.Base(f)
	ignoreFile := strings.HasSuffix(base, "ignore") || strings.HasSuffix(base, "ignore.yml") || strings.HasSuffix(base, "-baseline.neon") || base == "phpstan-baseline.neon"
	var v []report.Violation
	for _, a := range added {
		t := strings.TrimSpace(a.text)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		if ignoreFile || ignoreWords.MatchString(t) || insideIgnoreList(t) {
			v = append(v, report.Violation{Rule: RuleIgnoreWidened, File: f, Line: a.n, Message: "exclusion added: " + clip(t, 80)})
		}
	}
	return v
}

// insideIgnoreList is a weak signal: a bare list item added to a protected config
// is usually a new exclusion (an extra path under exclude:). It is only applied
// to protected files, which are lint and coverage configs.
func insideIgnoreList(t string) bool {
	return strings.HasPrefix(t, "- ") && (strings.Contains(t, "/") || strings.Contains(t, "*"))
}

func clip(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func skipScan(f string) bool {
	ext := strings.ToLower(path.Ext(f))
	switch ext {
	case ".md", ".txt", ".rst", ".adoc", ".png", ".jpg", ".gif", ".svg", ".pdf", ".lock", ".sum":
		return true
	}
	return false
}

func isSnapshot(f string) bool {
	return strings.HasSuffix(f, ".snap") || strings.Contains(f, "__snapshots__/")
}

var testNameRe = regexp.MustCompile(`(^|/)(test_[^/]+\.py|[^/]+_test\.(go|py|exs|dart)|[^/]+\.(test|spec)\.[jt]sx?|[^/]+(Test|Tests|Spec)\.(php|java|kt|cs|swift|rb)|[^/]+_spec\.rb)$|(^|/)(tests?|spec|__tests__)/`)

// IsTestFile reports whether a path is test code by name or location.
func IsTestFile(f string) bool { return testNameRe.MatchString(f) }

// Protected reports whether f matches a protected glob. "**" matches any number
// of directories.
func Protected(f string, globs []string) bool {
	for _, g := range globs {
		if globMatch(g, f) {
			return true
		}
	}
	return false
}

func globMatch(pattern, name string) bool {
	re := globToRegexp(pattern)
	return re.MatchString(name)
}

var globCache sync.Map // glob -> *regexp.Regexp; the MCP server runs checks in parallel

func globToRegexp(g string) *regexp.Regexp {
	if re, ok := globCache.Load(g); ok {
		return re.(*regexp.Regexp)
	}
	var b strings.Builder
	b.WriteString("^")
	if !strings.Contains(g, "/") {
		b.WriteString("(?:.*/)?") // a bare name matches at any depth, like .gitignore
	}
	for i := 0; i < len(g); i++ {
		switch {
		case strings.HasPrefix(g[i:], "**/"):
			b.WriteString("(?:.*/)?")
			i += 2
		case strings.HasPrefix(g[i:], "/**") && i+3 == len(g):
			b.WriteString("(?:/.*)?")
			i += 2
		case strings.HasPrefix(g[i:], "**"):
			b.WriteString(".*")
			i++
		case g[i] == '*':
			b.WriteString("[^/]*")
		case g[i] == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(g[i])))
		}
	}
	b.WriteString("$")
	re := regexp.MustCompile(b.String())
	globCache.Store(g, re)
	return re
}

// GlobMatch is exported for --changed-only path filters.
func GlobMatch(pattern, name string) bool { return globMatch(pattern, name) }

// ---------- .local-ci.yml semantics ----------

func lenient(raw string) *config.Config {
	var c config.Config
	if yaml.Unmarshal([]byte(raw), &c) != nil {
		return nil
	}
	return &c
}

func configWeakening(in Input, base, f string) []report.Violation {
	oldRaw, existed := gitx.Show(in.Root, base, f)
	if !existed {
		return nil // a new config cannot weaken an older one
	}
	newRaw := ""
	if in.Staged {
		newRaw, _ = gitx.Show(in.Root, "", f)
	} else if in.Committed {
		newRaw, _ = gitx.Show(in.Root, "HEAD", f)
	} else {
		b, err := os.ReadFile(filepath.Join(in.Root, f))
		if err != nil {
			return nil
		}
		newRaw = string(b)
	}
	o, n := lenient(oldRaw), lenient(newRaw)
	if o == nil || n == nil {
		return []report.Violation{{Rule: RuleConfigWeakened, File: f, Message: "config no longer parses"}}
	}
	return DiffConfig(o, n)
}

// DiffConfig lists every way n is weaker than o. A field no rule here knows to be
// harmless or stricter is reported when it changes, so a field added later is
// covered from the start. Both sides are compared with their defaults filled in.
func DiffConfig(before, after *config.Config) []report.Violation {
	o, n := *before, *after
	o.ApplyDefaults()
	n.ApplyDefaults()
	var v []report.Violation
	add := func(format string, a ...any) {
		v = append(v, report.Violation{Rule: RuleConfigWeakened, File: config.FileName, Message: fmt.Sprintf(format, a...)})
	}
	nj := map[string]config.Job{}
	for _, j := range n.Jobs {
		nj[j.Name] = j
	}
	for _, oj := range o.Jobs {
		if j, ok := nj[oj.Name]; ok {
			diffJob(add, &o, &n, oj, j)
		} else {
			add("job %s removed", oj.Name)
		}
	}
	diffRunner(add, &o, &n)
	diffCoverage(add, o.Coverage, n.Coverage)
	diffGuardrails(add, o.Guardrails, n.Guardrails)
	diffAI(add, o.AI, n.AI)
	for _, k := range changedKeys(o.Services, n.Services) {
		add("service %s changed or removed", k)
	}
	for _, k := range changedKeys(o.Secrets, n.Secrets) {
		add("the source of secret %s changed or was removed", k)
	}
	for _, k := range changedKeys(o.VMs, n.VMs) {
		add("vm %s changed or removed", k)
	}
	// Images count through the jobs that use them; project is only a label.
	for _, f := range changedFields(o, n, "Version", "Project", "Images", "Runner", "Tiers", "Jobs", "Services", "Secrets", "Guardrails", "Coverage", "AI", "VMs") {
		add("%s changed", f)
	}
	return v
}

type addFunc func(format string, a ...any)

func diffJob(add addFunc, o, n *config.Config, oj, j config.Job) {
	for _, t := range oj.Tiers {
		if !contains(j.Tiers, t) {
			add("job %s no longer runs in %s", oj.Name, t)
		}
	}
	if j.Run != oj.Run || j.Builtin != oj.Builtin {
		add("job %s command changed", oj.Name)
	}
	if j.Retries > oj.Retries {
		add("job %s retries raised to %d", oj.Name, j.Retries)
	}
	netRank := map[string]int{"": 0, "none": 0, "registry": 1, "open": 2}
	if netRank[j.Network] > netRank[oj.Network] {
		add("job %s network widened from %q to %q", oj.Name, oj.Network, j.Network)
	}
	switch {
	case len(j.Paths) == 0: // runs whatever changed
	case len(oj.Paths) == 0:
		add("job %s now only runs when some files change", oj.Name)
	default:
		for _, p := range missing(oj.Paths, j.Paths) {
			add("job %s no longer runs when %s changes", oj.Name, p)
		}
	}
	for _, p := range missing(oj.AffectedBy, j.AffectedBy) {
		add("job %s is no longer affected by %s", oj.Name, p)
	}
	if was, now := o.JobTimeout(oj), n.JobTimeout(j); now > was {
		add("job %s timeout raised from %s to %s", oj.Name, was, now)
	}
	if was, now := o.Image(oj), n.Image(j); was != now {
		add("job %s image changed from %s to %s", oj.Name, was, now)
	}
	// Tool only makes a missing program fail sooner; Explain is prose.
	for _, f := range changedFields(oj, j, "Name", "Tiers", "Run", "Builtin", "Retries", "Network", "Paths", "AffectedBy", "Timeout", "Image", "Tool", "Explain") {
		add("job %s %s changed", oj.Name, f)
	}
}

func diffRunner(add addFunc, o, n *config.Config) {
	if o.Runner.Isolation != "host" && n.Runner.Isolation != o.Runner.Isolation {
		add("runner isolation changed to %s", n.Runner.Isolation)
	}
	for _, h := range missing(n.Runner.Registry, o.Runner.Registry) {
		add("registry allowlist widened with %s", h)
	}
	for _, t := range []string{"pre-commit", "pre-push", "full"} {
		if was, now := o.TierBudget(t), n.TierBudget(t); now > was {
			add("%s budget raised from %s to %s", t, was, now)
		}
	}
	// The timeout counts through the jobs that use it; the rest is only speed.
	for _, f := range changedFields(o.Runner, n.Runner, "Isolation", "Registry", "Timeout", "Runtime", "CPUs", "Memory", "Parallel") {
		add("runner %s changed", f)
	}
}

func diffCoverage(add addFunc, o, n *config.Coverage) {
	if o == nil {
		return
	}
	if n == nil || n.Min < o.Min {
		add("coverage threshold lowered")
		return
	}
	for _, f := range changedFields(*o, *n, "Min") {
		add("coverage %s changed", f)
	}
}

func diffGuardrails(add addFunc, o, n config.Guardrails) {
	for _, p := range missing(o.Protected, n.Protected) {
		add("protected path %s removed", p)
	}
	for _, a := range missing(o.AgentIdentities, n.AgentIdentities) {
		add("agent identity %s removed", a)
	}
	for _, m := range missing(o.ExtraSkipMarkers, n.ExtraSkipMarkers) {
		add("skip marker %s removed", m)
	}
	for _, m := range missing(o.ExtraLintDisables, n.ExtraLintDisables) {
		add("lint disable marker %s removed", m)
	}
	if n.MaxTestDrop > o.MaxTestDrop {
		add("max_test_drop raised from %d to %d", o.MaxTestDrop, n.MaxTestDrop)
	}
	if o.RequireSignedApprovals && !n.RequireSignedApprovals {
		add("signed approvals no longer required")
	}
	if n.ApprovalsFile != o.ApprovalsFile {
		add("approvals file moved")
	}
	if n.BaseBranch != o.BaseBranch {
		add("base branch changed")
	}
	for _, f := range changedFields(o, n, "Protected", "AgentIdentities", "ExtraSkipMarkers", "ExtraLintDisables", "MaxTestDrop", "RequireSignedApprovals", "ApprovalsFile", "BaseBranch") {
		add("guardrails %s changed", f)
	}
}

func diffAI(add addFunc, o, n config.AI) {
	egRank := map[string]int{"fail": 0, "block": 1, "warn": 2}
	if egRank[n.Egress] > egRank[o.Egress] {
		add("ai.egress relaxed to %s", n.Egress)
	}
	if n.Mode != o.Mode && n.Mode != "offline" {
		add("ai.mode set to %s", n.Mode)
	}
	if n.Record && !o.Record {
		add("ai.record turned on")
	}
	for _, h := range missing(o.PaidHosts, n.PaidHosts) {
		add("paid host %s removed", h)
	}
	if e := n.Eval; e != nil && e.Enabled {
		if o.Eval == nil || !o.Eval.Enabled {
			add("eval job enabled")
		} else {
			if e.MaxUSD > o.Eval.MaxUSD || e.MaxRequests > o.Eval.MaxRequests {
				add("eval caps raised")
			}
			for _, f := range changedFields(*o.Eval, *e, "Enabled", "MaxUSD", "MaxRequests") {
				add("eval %s changed", f)
			}
		}
	}
	if o.Goldens != nil && !reflect.DeepEqual(o.Goldens, n.Goldens) {
		add("ai.goldens changed or removed")
	}
	for _, f := range changedFields(o, n, "Egress", "Mode", "Record", "PaidHosts", "Eval", "Goldens") {
		add("ai.%s changed", f)
	}
}

// changedFields returns the YAML names of the fields that differ between two
// values of one struct type, leaving out the named Go fields.
func changedFields(o, n any, skip ...string) []string {
	ov, nv := reflect.ValueOf(o), reflect.ValueOf(n)
	var out []string
	for i := range ov.NumField() {
		f := ov.Type().Field(i)
		if !f.IsExported() || contains(skip, f.Name) {
			continue
		}
		a, b := ov.Field(i), nv.Field(i)
		if k := f.Type.Kind(); (k == reflect.Slice || k == reflect.Map) && a.Len() == 0 && b.Len() == 0 {
			continue // absent and empty mean the same
		}
		if !reflect.DeepEqual(a.Interface(), b.Interface()) {
			name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
			out = append(out, name)
		}
	}
	return out
}

// changedKeys returns the keys of o whose value in n is different or absent.
func changedKeys[T any](o, n map[string]T) []string {
	var out []string
	for k, a := range o {
		if b, ok := n[k]; !ok || !reflect.DeepEqual(a, b) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// missing returns the entries of l that are not in other.
func missing(l, other []string) []string {
	var out []string
	for _, s := range l {
		if !contains(other, s) {
			out = append(out, s)
		}
	}
	return out
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ---------- approvals ----------

// Approvals is the human approval file.
type Approvals struct {
	Approvals []Approval `yaml:"approvals"`
}

// Approval lifts violations matching Rule (or "*") on Path, pinned to the
// file's current content hash (or "deleted").
type Approval struct {
	Path   string `yaml:"path"`
	Rule   string `yaml:"rule"`
	SHA256 string `yaml:"sha256"`
	Base   string `yaml:"base,omitempty"`
	Reason string `yaml:"reason"`
	By     string `yaml:"by"`
}

// FileHash is the value an approval pins: sha256 of the file, or "deleted".
func FileHash(root, f string) string {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
	if err != nil {
		return "deleted"
	}
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ApplyApprovals marks approved violations. The approvals file counts only when
// it is committed unchanged, its last commit was neither written nor made by an
// agent identity, and (if required) that commit is signed. rules are the settings
// at the base commit.
func ApplyApprovals(root string, rules config.Guardrails, base string, vs []report.Violation) (int, error) {
	af := rules.ApprovalsFile
	abs := filepath.Join(root, filepath.FromSlash(af))
	if _, err := os.Stat(abs); err != nil {
		return 0, nil
	}
	if out, _ := gitx.Run(root, "status", "--porcelain", "--", af); out != "" {
		return 0, fmt.Errorf("%s has uncommitted changes; approvals count only once a person commits them", af)
	}
	sha, author, committer := gitx.LastCommit(root, af)
	// The content comes from the commit whose author is judged, not from disk.
	raw, committed := gitx.Show(root, "HEAD", af)
	if sha == "" || !committed {
		return 0, fmt.Errorf("%s is not committed", af)
	}
	for _, id := range rules.AgentIdentities {
		for _, who := range []string{author, committer} {
			if id != "" && strings.Contains(strings.ToLower(who), strings.ToLower(id)) {
				return 0, fmt.Errorf("%s was last committed by %s, a configured agent identity; a person must commit approvals", af, who)
			}
		}
	}
	if rules.RequireSignedApprovals && !gitx.VerifyCommit(root, sha) {
		return 0, fmt.Errorf("%s was last changed in unsigned commit %s and signed approvals are required", af, sha[:12])
	}
	var a Approvals
	if err := yaml.Unmarshal([]byte(raw), &a); err != nil {
		return 0, fmt.Errorf("%s: %w", af, err)
	}
	n := 0
	for i := range vs {
		for _, ap := range a.Approvals {
			if ap.Rule != "*" && ap.Rule != vs[i].Rule {
				continue
			}
			if vs[i].File != "" {
				if !globMatch(ap.Path, vs[i].File) || ap.SHA256 != FileHash(root, vs[i].File) {
					continue
				}
			} else if ap.Base == "" || ap.Base != base {
				continue
			}
			vs[i].Approved = true
			n++
			break
		}
	}
	return n, nil
}

// Unapproved filters approved violations out.
func Unapproved(vs []report.Violation) []report.Violation {
	var out []report.Violation
	for _, v := range vs {
		if !v.Approved {
			out = append(out, v)
		}
	}
	return out
}
