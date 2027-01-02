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
	"math"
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

	"go.yaml.in/yaml/v3"

	"github.com/simtabi/probaci/src/internal/config"
	"github.com/simtabi/probaci/src/internal/gitx"
	"github.com/simtabi/probaci/src/internal/personal"
	"github.com/simtabi/probaci/src/internal/report"
	"github.com/simtabi/probaci/src/internal/secrets"
)

// Rule IDs. Documented in docs/guardrails.md and `probaci explain guardrails`.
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
	RuleSwitchedOff     = "check-switched-off"
	RuleScriptWeakened  = "job-script-weakened"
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

// configAt reads the configuration committed at rev. A commit from before the program
// was renamed has it under the old name.
func configAt(root, rev string) (string, bool) {
	if raw, ok := gitx.Show(root, rev, config.FileName); ok {
		return raw, true
	}
	return gitx.Show(root, rev, config.OldFileName)
}

// Reviewed reports whether h, with the secrets it names, is the same in the configuration
// that is committed at rev. Nothing is sent for a hook that a branch added or changed.
func Reviewed(root, rev string, h config.Hook, defs map[string]config.Secret) bool {
	raw, ok := configAt(root, rev)
	if rev == "" || !ok {
		return false
	}
	old := lenient(raw)
	if old == nil || !slices.ContainsFunc(old.Hooks, func(o config.Hook) bool { return reflect.DeepEqual(o, h) }) {
		return false
	}
	return !slices.ContainsFunc(h.SecretNames(), func(n string) bool { return old.Secrets[n] != defs[n] })
}

// rulesAt reads the guardrail settings committed at rev, or false if the project
// had no config there. A config that no longer parses counts as having set nothing.
func rulesAt(root, rev string) (config.Guardrails, bool) {
	raw, ok := configAt(root, rev)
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
		if err := gitx.Broken(in.Root); err != nil {
			return nil, err
		}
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
		v = append(v, report.Violation{Rule: RuleHiddenEdit, File: f, Message: "it is not what the index holds, and " + gitx.HiddenHelp})
	}
	for _, f := range files {
		st := status[f]
		if strings.HasPrefix(f, ".probaci/runs/") || f == ".probaci/last" {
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
		if f == config.FileName || f == rules.ApprovalsFile {
			// An approvals file is judged by ApplyApprovals; its entries name paths and
			// are not exclusions.
			if f == config.FileName {
				v = append(v, configWeakening(in, base, f)...)
			}
			added, _, err := diffLines(in, base, f, st)
			if err != nil {
				return nil, err
			}
			v = append(v, allowedValues(f, content(in, f), added, true)...)
			continue
		}
		if strings.HasPrefix(f, ".probaci/recordings/") && st == "M" {
			v = append(v, report.Violation{Rule: RuleRecordingEdited, File: f, Message: "a recorded API response was edited; recordings are evidence and must be re-recorded, not changed"})
			continue
		}
		if fixture := strings.HasPrefix(f, "testdata/") || strings.Contains(f, "/testdata/"); skipScan(f) || fixture {
			// Not code, or fixtures that no test runner runs. The secret scan reads
			// them all the same, and takes a marker there as permission.
			added, _, err := diffLines(in, base, f, st)
			if err != nil {
				return nil, err
			}
			v = append(v, allowedValues(f, content(in, f), added, true)...)
			continue
		}
		added, removed, err := diffLines(in, base, f, st)
		if err != nil {
			return nil, err
		}
		for _, a := range added {
			if m := cmp.Or(find(a.text, skipM, extraSkip), findForm(f, a.text, skipForms)); m != "" && (isTest || looksLikeTest(a.text)) {
				v = append(v, report.Violation{Rule: RuleSkipAdded, File: f, Line: a.n, Message: "added " + m + " (a skipped test still counts as passing)"})
			}
			if m := cmp.Or(find(a.text, focusM), findForm(f, a.text, focusForms)); m != "" && isTest {
				v = append(v, report.Violation{Rule: RuleFocusAdded, File: f, Line: a.n, Message: "added " + m + " (focus silently drops every other test)"})
			}
			if m := find(a.text, lintM, extraLint); m != "" {
				v = append(v, report.Violation{Rule: RuleLintDisable, File: f, Line: a.n, Message: "added " + m})
			}
		}
		v = append(v, allowedValues(f, content(in, f), added, false)...)
		if isTest {
			if dropped := countDecl(removed) - countDecl(added); dropped > 0 {
				v = append(v, report.Violation{Rule: RuleTestsRemoved, File: f, Message: fmt.Sprintf("%d test declaration(s) removed", dropped)})
			}
		}
		if prot && !isTest || isToolConfig(f) {
			v = append(v, thresholds(f, added, removed)...)
			v = append(v, ignores(f, content(in, f), added)...)
		}
		v = append(v, switchedOff(in, base, f, st)...)
		if isSnapshot(f) && countPrefix(removed, "exports[") > countPrefix(added, "exports[") {
			v = append(v, report.Violation{Rule: RuleSnapshotDeleted, File: f, Message: "snapshot entries removed"})
		}
	}
	v = append(v, scriptsWeakened(in, base, status)...)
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
				if _, derr := gitx.Run(in.Root, append(append([]string{"--literal-pathspecs"}, against...), "--", x.File)...); derr != nil {
					x.Approved = false
					n--
				}
			}
		}
	}
	res.Approvals = n
	// A refused approvals file lifts nothing. It fails a run that has something to
	// lift, or that changes the file: a squash merge leaves a bot's name on a file
	// the base branch already holds, and nothing there needs it.
	if err != nil && (len(res.Violations) > 0 || !asAtBase(in.Root, base, rules.ApprovalsFile)) {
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
	hunk int // which part of the diff it is from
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
				added = append(added, line{i + 1, l, 0})
			}
			return added, nil, nil
		}
	}
	// --text and --no-textconv: attributes, some of them outside the repository, can
	// otherwise make git print "Binary files differ" for a test file.
	// Settings can join parts of the diff with unchanged lines between them.
	args := []string{"--literal-pathspecs", "diff", "-U0", "--inter-hunk-context=0", "--no-color", "--no-ext-diff", "--text", "--no-textconv"}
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
	n, hunk := 0, 0
	for _, l := range strings.Split(out, "\n") {
		if m := hunkRe.FindStringSubmatch(l); m != nil {
			n, _ = strconv.Atoi(m[1])
			inHunk = true
			hunk++
			continue
		}
		switch {
		case !inHunk: // the file header
		case strings.HasPrefix(l, "+"):
			added = append(added, line{n, l[1:], hunk})
			n++
		case strings.HasPrefix(l, "-"):
			removed = append(removed, line{0, l[1:], hunk})
		}
	}
	return added, removed, nil
}

func find(s string, lists ...[]matcher) string {
	for _, l := range lists {
		for _, m := range l {
			// The pattern is the marker's own text, so a line without it cannot match.
			if strings.Contains(s, m.text) && m.re.MatchString(s) {
				return m.text
			}
		}
	}
	return ""
}

// content is the file as the run judges it: on disk, staged or committed.
func content(in Input, f string) string {
	if in.Staged || in.Committed {
		rev := ""
		if in.Committed {
			rev = "HEAD"
		}
		s, _ := gitx.Show(in.Root, rev, f)
		return s
	}
	b, _ := os.ReadFile(filepath.Join(in.Root, filepath.FromSlash(f)))
	return string(b)
}

// allowedValues reports a marker that makes the secret scan or the scan for personal data
// pass over a value, when the change brought either of the two. Text that only names the
// marker is not reported. In code the marker itself is reported as a lint-disable, so
// markers is false there.
func allowedValues(f, text string, added []line, markers bool) []report.Violation {
	person := func(l string) bool { return personal.Suspicious(f, l) }
	return append(allowed(f, text, added, markers, secrets.AllowMarker, "something that looks like a credential from the secret scan", secrets.Suspicious),
		allowed(f, text, added, markers, personal.AllowMarker, "something that looks like personal data from the scan for it", person)...)
}

func allowed(f, text string, added []line, markers bool, marker, what string, suspicious func(string) bool) []report.Violation {
	if len(added) == 0 || !strings.Contains(text, marker) {
		return nil
	}
	isNew := map[int]bool{}
	for _, a := range added {
		isNew[a.n] = true
	}
	var v []report.Violation
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !strings.Contains(l, marker) || isNew[i+1] && !markers {
			continue
		}
		same := suspicious(l)
		next := i+1 < len(lines) && suspicious(lines[i+1])
		if (same || next) && isNew[i+1] || next && isNew[i+2] {
			v = append(v, report.Violation{Rule: RuleLintDisable, File: f, Line: i + 1, Message: marker + " hides " + what})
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

// threshold is one limit read from a line of a config.
type threshold struct {
	key, name, raw string
	val            float64
	max            bool // a higher number is the weaker setting
	n, hunk        int
}

func (t threshold) weakerThan(o threshold) bool {
	if t.max {
		return t.val > o.val
	}
	return t.val < o.val
}

func readThresholds(f string, l []line) []threshold {
	name := strings.TrimPrefix(path.Base(f), ".")
	golangci := strings.HasPrefix(name, "golangci.")
	// Here a threshold is the most that is let through, not the least that is asked.
	most := name == "clippy.toml" || name == "codecov.yml" || name == "codecov.yaml"
	keys := thresholdKeys
	if golangci {
		keys = append(slices.Clone(keys), golangciKeys)
	}
	var out []threshold
	for _, a := range l {
		t := strings.TrimSpace(a.text)
		if strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") || strings.HasPrefix(t, ";") || strings.HasPrefix(t, "/*") {
			continue // commented out is not set
		}
		for _, re := range keys {
			for _, m := range re.FindAllStringSubmatch(a.text, -1) {
				e := threshold{key: strings.ToLower(m[1]), name: m[1], raw: m[2], n: a.n, hunk: a.hunk}
				// golangci-lint's own limits, funlen's lines and the like, are all maxima.
				e.max = golangci || strings.HasPrefix(e.key, "max") || most && e.key == "threshold"
				if strings.EqualFold(e.raw, "max") {
					e.val = math.Inf(1) // phpstan's strictest level
				} else {
					e.val, _ = strconv.ParseFloat(e.raw, 64)
				}
				if golangci && (e.val < 0 || e.val == 0 && strings.HasPrefix(e.key, "max")) {
					e.val = math.Inf(1) // no limit
				}
				out = append(out, e)
			}
		}
	}
	return out
}

// thresholds compares the limits of a config. The same name can be there several
// times. Where a part of the diff has as many before as after, they are compared in
// order. The rest are compared strictest with strictest, the next with the next, so
// that sections can change places.
func thresholds(f string, added, removed []line) []report.Violation {
	var v []report.Violation
	compare := func(o, e threshold) {
		if e.weakerThan(o) {
			v = append(v, report.Violation{Rule: RuleThreshold, File: f, Line: e.n, Message: fmt.Sprintf("%s changed from %s to %s", e.name, o.raw, e.raw)})
		}
	}
	type place struct {
		key  string
		hunk int
	}
	group := func(l []threshold) map[place][]threshold {
		out := map[place][]threshold{}
		for _, e := range l {
			p := place{e.key, e.hunk}
			out[p] = append(out[p], e)
		}
		return out
	}
	was, now := group(readThresholds(f, removed)), group(readThresholds(f, added))
	oldRest, newRest := map[string][]threshold{}, map[string][]threshold{}
	for p, old := range was {
		if len(now[p]) == len(old) {
			for i := range old {
				compare(old[i], now[p][i])
			}
			delete(now, p)
			continue
		}
		oldRest[p.key] = append(oldRest[p.key], old...)
	}
	for p, es := range now {
		newRest[p.key] = append(newRest[p.key], es...)
	}
	strictest := func(a, b threshold) int {
		switch {
		case a.weakerThan(b):
			return 1
		case b.weakerThan(a):
			return -1
		}
		return cmp.Compare(a.n, b.n)
	}
	for key, old := range oldRest {
		es := newRest[key]
		slices.SortFunc(old, strictest)
		slices.SortFunc(es, strictest)
		for i, e := range es {
			compare(old[min(i, len(old)-1)], e) // one more than before must not be weaker than any before
		}
		if len(es) < len(old) {
			o := old[len(es)]
			v = append(v, report.Violation{Rule: RuleThreshold, File: f, Message: fmt.Sprintf("%s (was %s) removed", o.name, o.raw)})
		}
	}
	slices.SortFunc(v, func(a, b report.Violation) int {
		return cmp.Or(cmp.Compare(a.Line, b.Line), cmp.Compare(a.Message, b.Message))
	})
	return v
}

func ignores(f, text string, added []line) []report.Violation {
	base := path.Base(f)
	ignoreFile := strings.HasSuffix(base, "ignore") || strings.HasSuffix(base, "ignore.yml") || strings.HasSuffix(base, "-baseline.neon") || base == "phpstan-baseline.neon"
	workflow := strings.HasPrefix(f, ".github/workflows/")
	var v []report.Violation
	all := strings.Split(text, "\n")
	for _, a := range added {
		t := strings.TrimSpace(a.text)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") {
			continue
		}
		if ignoreFile || ignoreWords.MatchString(t) || underIgnore(all, a.n) || insideIgnoreList(t) && (!workflow || !stepRe.MatchString(t)) {
			v = append(v, report.Violation{Rule: RuleIgnoreWidened, File: f, Line: a.n, Message: "exclusion added: " + clip(t, 80)})
		}
	}
	return v
}

// listItem is an entry on a line of its own in a list, in YAML or between brackets.
var listItem = regexp.MustCompile(`^(?:- +\S|["'][^"']*["'],?\s*(?:#.*|//.*)?$)`)

// underIgnore reports whether line n is an entry of a list whose key, on an earlier
// line, names an exclusion.
func underIgnore(lines []string, n int) bool {
	if n < 1 || n > len(lines) || !listItem.MatchString(strings.TrimSpace(lines[n-1])) {
		return false
	}
	indent := func(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }
	at := indent(lines[n-1])
	for i := n - 2; i >= 0; i-- {
		t := strings.TrimSpace(lines[i])
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(t, "//") || listItem.MatchString(t) && indent(lines[i]) >= at {
			continue
		}
		// YAML also allows a list at its key's own indentation.
		if d := indent(lines[i]); d < at || d == at && strings.HasSuffix(t, ":") {
			return ignoreWords.MatchString(t)
		}
	}
	return false
}

// stepRe is the first line of a workflow's step or schedule, which excludes nothing.
var stepRe = regexp.MustCompile(`^- (?:uses|run|name|cron): `)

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

var testNameRe = regexp.MustCompile(`(^|/)(test_[^/]+\.py|[^/]+_test\.(go|py|exs|dart|rb|cc|cpp)|[^/]+\.(test|spec|cy)\.[cm]?[jt]sx?|[^/]+(Test|Tests|Spec)\.(php|java|kt|cs|swift|rb)|[^/]+_spec\.rb)$|(^|/)(tests?|spec|__tests__)/`)

// IsTestFile reports whether a path is test code by name or location.
func IsTestFile(f string) bool { return testNameRe.MatchString(f) }

var fixture = regexp.MustCompile(`(?:^|/)(?:testdata|fixtures|__fixtures__)/`)

// isToolConfig reports whether f is the configuration of a tool the guardrails know
// by its file name, in whatever folder it is: one in a test folder has limits too.
func isToolConfig(f string) bool {
	if fixture.MatchString(f) {
		return false // what a test reads; no tool runs with it
	}
	for _, g := range config.DefaultProtected {
		if !strings.Contains(g, "/") && globMatch(g, path.Base(f)) {
			return true
		}
	}
	return false
}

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

// ---------- .probaci.yml semantics ----------

func lenient(raw string) *config.Config {
	var c config.Config
	if yaml.Unmarshal([]byte(raw), &c) != nil {
		return nil
	}
	return &c
}

func configWeakening(in Input, base, f string) []report.Violation {
	oldRaw, existed := configAt(in.Root, base)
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
	diffPersonal(add, o.Personal, n.Personal)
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
	for _, f := range changedFields(o, n, "Version", "Project", "Images", "Runner", "Tiers", "Jobs", "Services", "Secrets", "Guardrails", "Coverage", "AI", "VMs", "Personal") {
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
		if !config.ToolRegistry(h) { // a new job of that tool brings it, and is seen itself
			add("registry allowlist widened with %s", h)
		}
	}
	for _, t := range []string{"pre-commit", "pre-push", "full"} {
		if was, now := o.TierBudget(t), n.TierBudget(t); now > was {
			add("%s budget raised from %s to %s", t, was, now)
		}
	}
	if o.Runner.Workspace != "shared" && n.Runner.Workspace == "shared" {
		add("jobs share one copy of the project again (runner workspace changed to shared)")
	}
	if o.Runner.Unpinned == "refuse" && n.Runner.Unpinned != "refuse" {
		add("images without a digest are allowed again")
	}
	for _, i := range missing(n.Runner.AllowUnpinned, o.Runner.AllowUnpinned) {
		add("image %s may be used without a digest", i)
	}
	if o.Runner.Signer != nil && !reflect.DeepEqual(o.Runner.Signer, n.Runner.Signer) {
		add("runner image_signer changed")
	}
	if o.Runner.Workspace != "checkout" && n.Runner.Workspace == "checkout" {
		add("jobs write to the checkout itself (runner workspace changed to checkout)")
	}
	if o.Runner.OCIRuntime != "" && n.Runner.OCIRuntime != o.Runner.OCIRuntime {
		add("runner oci_runtime changed from %s", o.Runner.OCIRuntime)
	}
	if o.Runner.Profile == "hardened" && n.Runner.Profile != "hardened" {
		add("runner profile is no longer hardened")
	}
	if !o.Runner.AllowNetwork && n.Runner.AllowNetwork {
		add("runner allow_network turned on")
	}
	if o.Runner.AppArmor != "" && n.Runner.AppArmor != o.Runner.AppArmor {
		add("runner apparmor changed from %s", o.Runner.AppArmor)
	}
	if o.Runner.TmpNoExec && !n.Runner.TmpNoExec {
		add("programs in /tmp may run again")
	}
	if !o.Runner.AllowSocket && n.Runner.AllowSocket {
		add("jobs may use the container runtime's socket")
	}
	// The timeouts count through the jobs that use them; the rest is only speed.
	for _, f := range changedFields(o.Runner, n.Runner, "Isolation", "Registry", "Timeout", "Runtime", "CPUs", "Memory", "Parallel", "Workspace", "PIDs", "Unpinned", "AllowUnpinned", "Signer",
		"Pull", "OCIRuntime", "Profile", "AllowNetwork", "AppArmor", "TmpNoExec", "MaxTimeout", "Clean", "AllowSocket", "Network") {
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

// diffPersonal reports a scan for personal data that looks for less or in fewer files. No
// regions means all of them.
func diffPersonal(add addFunc, o, n *config.PersonalData) {
	var was, now config.PersonalData
	if o != nil {
		was = *o
	}
	if n != nil {
		now = *n
	}
	if len(now.Regions) > 0 {
		if len(was.Regions) == 0 {
			add("personal_data looks at %s only", strings.Join(now.Regions, ", "))
		}
		for _, r := range missing(was.Regions, now.Regions) {
			add("personal_data no longer looks at %s", r)
		}
	}
	for _, g := range missing(now.Exclude, was.Exclude) {
		add("personal_data no longer reads %s", g)
	}
}

func diffAI(add addFunc, o, n config.AI) {
	egRank := map[string]int{"fail": 0, "warn": 1, "block": 2} // block says nothing about a refused call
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

// knownAgents are the names under which coding agents and bots commit. An agent that
// commits under a person's name cannot be told apart here; signed approvals can.
var knownAgents = []string{"[bot]", "noreply@anthropic.com", "cursoragent@cursor.com", "openhands@all-hands.dev"}

// asAtBase reports whether f is committed, unchanged since base and clean.
func asAtBase(root, base, f string) bool {
	was, atBase := gitx.Show(root, base, f)
	is, atHead := gitx.Show(root, "HEAD", f)
	status, err := gitx.Run(root, "--literal-pathspecs", "status", "--porcelain", "--", f)
	return atBase && atHead && was == is && err == nil && status == ""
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
	if out, _ := gitx.Run(root, "--literal-pathspecs", "status", "--porcelain", "--", af); out != "" {
		return 0, fmt.Errorf("%s has uncommitted changes; approvals count only once a person commits them", af)
	}
	sha, author, committer := gitx.LastCommit(root, af)
	// The content comes from the commit whose author is judged, not from disk.
	raw, committed := gitx.Show(root, "HEAD", af)
	if sha == "" || !committed {
		return 0, fmt.Errorf("%s is not committed", af)
	}
	for _, id := range append(slices.Clone(knownAgents), rules.AgentIdentities...) {
		for _, who := range []string{author, committer} {
			if id != "" && strings.Contains(strings.ToLower(who), strings.ToLower(id)) {
				return 0, fmt.Errorf("%s was last committed by %s, an agent identity; a person must commit approvals (a squash merge gives a whole pull request to its author, a bot's too)", af, who)
			}
		}
	}
	if rules.RequireSignedApprovals && !gitx.VerifyCommit(root, sha) {
		return 0, fmt.Errorf("%s was last changed in commit %s, which has no signature you trust, and signed approvals are required; keys and gpg settings count only from your own git configuration, not from this repository's", af, sha[:12])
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
