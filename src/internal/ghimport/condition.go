package ghimport

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// truth is the answer to a condition; maybe when only GitHub can tell.
type truth int

const (
	maybe truth = iota
	no
	yes
)

func truthOf(b bool) truth {
	if b {
		return yes
	}
	return no
}

func (t truth) not() truth { return [...]truth{maybe, yes, no}[t] }

// picture is what a local run stands for when a condition asks.
type picture struct {
	event    string            // the event, "" when the workflow has several and none is a pull request
	os       string            // runner.os, "" when it is not known
	matrix   values            // the job's combination
	computed bool              // the combination is not all known
	needs    map[string]string // results of needed jobs that are known, by id in lower case
	steps    map[string]bool   // ids of earlier steps, which passed, or the job would have stopped
}

// describe says it in words.
func (p picture) describe() string {
	if p.event == "" {
		return "any event"
	}
	return "the event " + p.event
}

// value looks up a name such as github.event_name. ok is false when it is not known.
// Names on GitHub are the same in upper and lower case.
func (p picture) value(name string) (v any, ok bool) {
	name = strings.ToLower(name)
	pull := strings.HasPrefix(p.event, "pull_request")
	switch name {
	case "true":
		return true, true
	case "false":
		return false, true
	case "null":
		return nil, true
	case "github.event_name":
		return p.event, p.event != ""
	case "github.event.pull_request.draft":
		if pull {
			return false, true
		}
		return nil, p.event != ""
	case "github.ref":
		return "refs/pull/1/merge", pull
	case "github.ref_type":
		return "branch", pull
	case "runner.os":
		return p.os, p.os != ""
	}
	parts := strings.Split(name, ".")
	switch {
	case parts[0] == "matrix":
		v, ok, isPart := p.matrix.find(strings.Join(parts[1:], "."))
		_, isList := v.(list)
		if isList || isPart || exprRe.MatchString(asText(v)) {
			return nil, false
		}
		return v, ok || !p.computed && p.matrix != nil // null when this combination lacks it
	case len(parts) == 3 && parts[0] == "needs" && parts[2] == "result":
		result, ok := p.needs[parts[1]]
		return result, ok
	case len(parts) == 3 && parts[0] == "steps" && (parts[2] == "outcome" || parts[2] == "conclusion"):
		return "success", p.steps[parts[1]]
	}
	return nil, false
}

// truth evaluates an if:. Locally a job stops at its first failure, so at any point
// where a condition is asked everything before it has passed.
func (p picture) truth(cond string) truth {
	if len(cond) > maxCondition {
		return maybe
	}
	c := strings.TrimSpace(cond)
	if strings.HasPrefix(c, "${{") && strings.HasSuffix(c, "}}") {
		c = strings.TrimSpace(c[3 : len(c)-2])
	}
	if c == "" {
		return yes
	}
	e := &expression{rest: c, picture: p}
	e.next()
	res := e.or()
	if e.broken || e.tok != "" {
		return maybe
	}
	return res.truth
}

// maxCondition is how long a condition may be, in bytes; GitHub stops at 21,000
// characters. Brackets are read by recursion, which needs a limit.
const maxCondition = 21_000

// shown is a condition for a note.
func shown(cond string) string {
	if len(cond) > 200 {
		return strings.ToValidUTF8(cond[:200], "") + "..."
	}
	return cond
}

// operand is part of an expression. Its truth can be known when its value is not.
type operand struct {
	truth truth
	value any
	known bool
}

func operandOf(v any) operand {
	switch x := v.(type) {
	case bool:
		return operand{truthOf(x), v, true}
	case float64:
		return operand{truthOf(x != 0), v, true}
	case string:
		return operand{truthOf(x != ""), v, true}
	}
	return operand{no, nil, true}
}

// expression reads the part of GitHub's expression language that conditions use.
type expression struct {
	picture picture
	rest    string
	tok     string // "" at the end
	broken  bool   // something it does not read
}

var tokenRe = regexp.MustCompile(`^(?:'(?:[^']|'')*'|[0-9]+(?:\.[0-9]+)?|[A-Za-z_][A-Za-z0-9_.-]*|&&|\|\||[=!<>]=|[!<>(),])`)

func (e *expression) next() {
	e.rest = strings.TrimSpace(e.rest)
	e.tok = tokenRe.FindString(e.rest)
	e.broken = e.broken || e.tok == "" && e.rest != ""
	e.rest = e.rest[len(e.tok):]
}

// take moves past tok if it is next.
func (e *expression) take(tok string) bool {
	if e.tok != tok {
		return false
	}
	e.next()
	return true
}

func (e *expression) or() operand {
	left := e.and()
	for e.take("||") {
		right := e.and()
		switch {
		case left.truth == no:
			left = right
		case left.truth == maybe && right.truth == yes:
			left = operand{truth: yes}
		case left.truth == maybe:
			left = operand{}
		}
	}
	return left
}

func (e *expression) and() operand {
	left := e.compare()
	for e.take("&&") {
		right := e.compare()
		switch {
		case left.truth == yes:
			left = right
		case left.truth == maybe && right.truth == no:
			left = operand{truth: no}
		case left.truth == maybe:
			left = operand{}
		}
	}
	return left
}

func (e *expression) compare() operand {
	left := e.unary()
	for op := e.tok; slices.Contains([]string{"==", "!=", "<", "<=", ">", ">="}, op); op = e.tok {
		e.next()
		right := e.unary()
		if !left.known || !right.known {
			left = operand{}
			continue
		}
		left = operandOf(compareValues(op, left.value, right.value))
	}
	return left
}

// compareValues compares as GitHub does: text without regard to case, and values
// of different kinds as numbers.
func compareValues(op string, a, b any) bool {
	order, comparable := 0, true
	x, isText := a.(string)
	y, bothText := b.(string)
	if isText && bothText {
		order = strings.Compare(strings.ToLower(x), strings.ToLower(y))
	} else {
		m, ok1 := number(a)
		n, ok2 := number(b)
		comparable = ok1 && ok2
		if m < n {
			order = -1
		} else if m > n {
			order = 1
		}
	}
	switch op {
	case "==":
		return comparable && order == 0
	case "!=":
		return !comparable || order != 0
	case "<":
		return comparable && order < 0
	case "<=":
		return comparable && order <= 0
	case ">":
		return comparable && order > 0
	}
	return comparable && order >= 0
}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case bool:
		if x {
			return 1, true
		}
	case string:
		if x != "" {
			n, err := strconv.ParseFloat(x, 64)
			return n, err == nil
		}
	}
	return 0, true
}

func (e *expression) unary() operand {
	if e.take("!") {
		t := e.unary().truth.not()
		return operand{t, t == yes, t != maybe}
	}
	if e.take("(") {
		in := e.or()
		e.broken = e.broken || !e.take(")")
		return in
	}
	tok := e.tok
	e.next()
	switch {
	case tok == "" || strings.ContainsAny(tok[:1], "&|=<>),"):
		e.broken = true
		return operand{}
	case tok[0] == '\'':
		return operandOf(strings.ReplaceAll(tok[1:len(tok)-1], "''", "'"))
	case tok[0] >= '0' && tok[0] <= '9':
		n, _ := strconv.ParseFloat(tok, 64)
		return operandOf(n)
	case e.take("("):
		return e.call(tok)
	}
	if v, ok := e.picture.value(tok); ok {
		return operandOf(v)
	}
	return operand{}
}

// call reads the arguments of a function and gives its result.
func (e *expression) call(name string) operand {
	var args []string
	known := true
	for !e.broken && !e.take(")") {
		if len(args) > 0 && !e.take(",") {
			e.broken = true
		}
		a := e.or()
		known = known && a.known
		args = append(args, strings.ToLower(asText(a.value)))
	}
	name = strings.ToLower(name)
	switch name {
	case "success", "always":
		return operandOf(true)
	case "failure", "cancelled":
		return operandOf(false)
	}
	if known && len(args) == 2 {
		switch name {
		case "contains":
			return operandOf(strings.Contains(args[0], args[1]))
		case "startswith":
			return operandOf(strings.HasPrefix(args[0], args[1]))
		case "endswith":
			return operandOf(strings.HasSuffix(args[0], args[1]))
		}
	}
	return operand{}
}

// asksForOutcome reports a condition that holds, or may, after a failure as well.
func asksForOutcome(cond string) bool {
	return strings.Contains(cond, "always()") || strings.Contains(cond, "cancelled()") || strings.Contains(cond, "failure()")
}

// condition says whether a step with this if: runs locally, and what to report.
func (p picture) condition(cond string) (runs bool, note string) {
	t := p.truth(cond)
	cond = shown(cond)
	switch {
	case t == no && (strings.Contains(cond, "failure()") || strings.Contains(cond, "cancelled()")):
		return false, "left out: it runs only after a failure (if: " + cond + ")"
	case t == no:
		return false, "left out: if: " + cond + " is false for " + p.describe() + ", which a local run stands for"
	case t == maybe:
		return true, "if: " + cond + " is not evaluated; the step always runs locally"
	case strings.Contains(cond, "always()") || strings.Contains(cond, "cancelled()"):
		return true, "if: " + cond + ": locally the step is skipped when an earlier one fails"
	}
	return true, ""
}
