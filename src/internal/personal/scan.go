// Package personal looks for personal data in a project's files: numbers that states and
// banks give to people, and the columns of data files that hold contact details, birth
// dates or health. It finds what is likely personal data; it cannot show that there is none.
package personal

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Finding is one kind of personal data in one file, without the data.
type Finding struct {
	File    string
	Line    int    // the first line with it
	Lines   int    // how many lines have it
	Kind    string // such as us-ssn
	What    string
	Country string // empty when the data is of no one country
	Laws    []string
	Masked  string // the shape of the first value
}

// AllowMarker, on the line or the line above, says that a value is meant to be there. It is
// written in two pieces, as in the guardrails, which would report this file otherwise.
const AllowMarker = "probaci:" + "allow-personal-data"

// maxScan is the largest file the scan reads.
const maxScan = 64 << 20

type scan struct {
	in   map[string]bool
	file string
	out  []Finding
	seen map[string]int // kind and the finding of it in this file
	last map[string]int // kind and the last line counted
}

// Scan reads files (relative to root) for the data of the regions, all of them when none is
// named. It returns how many files it read, and those it did not: binary, too large or
// unreadable.
func Scan(root string, files, regions []string) ([]Finding, int, []string) {
	in := selected(regions)
	var out []Finding
	var unread []string
	read := 0
	for _, f := range files {
		if strings.HasPrefix(f, ".probaci/runs/") {
			continue
		}
		p := filepath.Join(root, filepath.FromSlash(f))
		fi, err := os.Stat(p)
		if err == nil && fi.IsDir() {
			continue
		}
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxScan {
			unread = append(unread, f)
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(b, 0) >= 0 {
			unread = append(unread, f)
			continue
		}
		read++
		s := &scan{in: in, file: f, seen: map[string]int{}, last: map[string]int{}}
		allowed := s.lines(b)
		s.table(strings.ToLower(filepath.Ext(f)), b, allowed)
		slices.SortStableFunc(s.out, func(a, b Finding) int { return a.Line - b.Line })
		out = append(out, s.out...)
	}
	return out, read, unread
}

// Suspicious reports whether a line of a file may hold what the scan looks for, so that a
// marker beside it hides something. It asks for no word nearby, and in a data file, whose
// columns are judged together, any line with a value will do.
func Suspicious(file, line string) bool {
	line = strings.ReplaceAll(line, AllowMarker, "")
	switch strings.ToLower(filepath.Ext(file)) {
	case ".csv", ".tsv", ".json", ".jsonl", ".ndjson", ".sql":
		return strings.ContainsFunc(line, unicode.IsLetter) || strings.ContainsFunc(line, unicode.IsDigit)
	}
	return slices.ContainsFunc(kinds, func(k kind) bool { return len(k.find(line)) > 0 })
}

func (s *scan) add(line int, kind, what, place, about, value string) {
	if i, ok := s.seen[kind]; ok {
		if s.last[kind] != line {
			s.out[i].Lines++
			s.last[kind] = line
		}
		return
	}
	s.seen[kind], s.last[kind] = len(s.out), line
	s.out = append(s.out, Finding{File: s.file, Line: line, Lines: 1, Kind: kind, What: what, Country: countries[place].name, Laws: lawsOf(place, about, s.in), Masked: mask(value)})
}

// mask keeps the shape of a value: letters and digits become stars.
func mask(v string) string {
	m := []rune(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			return '*'
		case strings.ContainsRune(" -./()+@", r):
			return r
		}
		return '*'
	}, v))
	if len(m) > 24 {
		return string(m[:24]) + "..."
	}
	return string(m)
}

// Around a value, this many bytes before it and after it may hold the word that names it.
const before, after = 64, 32

// lines looks for identifiers in the text and returns the lines that are allowed.
func (s *scan) lines(b []byte) map[int]bool {
	allowed := map[int]bool{}
	n, marked := 0, false
	for raw := range bytes.Lines(b) {
		n++
		mark := bytes.Contains(raw, []byte(AllowMarker))
		if mark || marked {
			allowed[n] = true
		}
		marked = mark
		if allowed[n] || !enoughDigits(raw) {
			continue
		}
		line := string(raw)
		plain := words(line)
		var taken [][]int
		for _, k := range kinds {
			if !s.wants(k) || len(k.words) > 0 && !names(k.words, plain) {
				continue
			}
			for _, m := range k.find(line) {
				near := line[from(line, m[0]-before):m[0]] + " " + line[m[1]:to(line, m[1]+after)]
				if len(k.words) > 0 && !names(k.words, words(near)) {
					continue
				}
				if slices.ContainsFunc(taken, func(t []int) bool { return m[0] < t[1] && t[0] < m[1] }) {
					continue
				}
				taken = append(taken, m)
				s.identifier(n, k, line[m[0]:m[1]])
			}
		}
	}
	return allowed
}

func (s *scan) wants(k kind) bool { return k.place == "" || s.in[k.place] }

func (s *scan) identifier(line int, k kind, value string) {
	place := k.place
	if k.id == "iban" {
		if place = value[:2]; !s.in[place] {
			return
		}
	}
	s.add(line, k.id, k.what, place, k.about, value)
}

// from and to keep a cut within the line and between two characters.
func from(line string, i int) int {
	i = max(i, 0)
	for i < len(line) && !utf8.RuneStart(line[i]) {
		i++
	}
	return i
}

func to(line string, i int) int {
	if i >= len(line) {
		return len(line)
	}
	for !utf8.RuneStart(line[i]) {
		i--
	}
	return i
}

// enoughDigits spares the lines that can hold no identifier.
func enoughDigits(b []byte) bool {
	n := 0
	for _, c := range b {
		if c >= '0' && c <= '9' {
			if n++; n == 4 {
				return true
			}
		}
	}
	return false
}

// find returns where the line has values of this kind that stand alone, pass the check and
// are no specimen.
func (k kind) find(line string) [][]int {
	var out [][]int
	for at := 0; at < len(line); {
		m := k.form.FindStringIndex(line[at:])
		if m == nil {
			break
		}
		start, end := at+m[0], at+m[1]
		if k.id == "iban" {
			end = ibanEnd(line, start, end)
		}
		if !alone(line, start, end) {
			at = start + 1
			continue
		}
		v := line[start:end]
		if (k.check == nil || k.check(v)) && !specimen(v) {
			out = append(out, []int{start, end})
		}
		at = end
	}
	return out
}

// ibanEnd leaves out a word that follows an account number and looks like a part of it.
func ibanEnd(line string, start, end int) int {
	n, want := 0, ibanLength[line[start:start+2]]
	for i := start; i < end; i++ {
		if line[i] != ' ' {
			n++
		}
		if n == want {
			return i + 1
		}
	}
	return end
}

// alone reports whether a value is no part of a longer word, number, path or address.
func alone(line string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(line[:start])
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_-./+%#&\\", r) {
			return false
		}
	}
	if end == len(line) {
		return true
	}
	r, size := utf8.DecodeRuneInString(line[end:])
	if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_+%/\\", r) {
		return false
	}
	if r != '.' && r != '-' || end+size == len(line) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(line[end+size:])
	return !unicode.IsLetter(next) && !unicode.IsDigit(next)
}

// words writes a text as words with one space around each, so that patientSSN and
// patient_ssn both have the word ssn.
func words(s string) string {
	var out strings.Builder
	out.WriteByte(' ')
	rs := []rune(s)
	space := true
	for i, r := range rs {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) {
			if !space {
				out.WriteByte(' ')
				space = true
			}
			continue
		}
		begins := unicode.IsUpper(r) && i > 0 && (unicode.IsLower(rs[i-1]) || unicode.IsUpper(rs[i-1]) && i+1 < len(rs) && unicode.IsLower(rs[i+1]))
		if begins && !space {
			out.WriteByte(' ')
		}
		out.WriteRune(r)
		space = false
	}
	if !space {
		out.WriteByte(' ')
	}
	return out.String()
}

// names reports whether one of the words is in a text that words made. Scripts that write
// no spaces between words are searched as they are.
func names(list []string, text string) bool {
	low := strings.ToLower(text)
	return slices.ContainsFunc(list, func(w string) bool {
		switch {
		case w != strings.ToLower(w):
			return strings.Contains(text, " "+w+" ")
		case strings.ContainsFunc(w, func(r rune) bool {
			return unicode.In(r, unicode.Han, unicode.Katakana, unicode.Hangul, unicode.Thai, unicode.Devanagari)
		}):
			return strings.Contains(low, w)
		}
		return strings.Contains(low, words(w))
	})
}

// Message says what a finding is, for people.
func (f Finding) Message() string {
	of, more := "", ""
	if f.Country != "" {
		of = " of " + f.Country
	}
	if f.Lines > 1 {
		more = fmt.Sprintf(" on %d lines", f.Lines)
	}
	return fmt.Sprintf("likely personal data: %s%s (%s)%s; laws on such data: %s", f.What, of, f.Masked, more, strings.Join(f.Laws, ", "))
}
