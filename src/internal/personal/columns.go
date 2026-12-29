package personal

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// A column is a field of a data file, judged by its name and by what it holds.
type column struct {
	id, what, about string
	headers         []string
	value           func(string) bool
	person          bool // it says by itself that the rows are people
}

var columns = []column{
	{"email", "email addresses", "contact", []string{"email", "e mail", "mail address", "correo", "courriel"}, email, true},
	{"phone", "telephone numbers", "contact", []string{"phone", "mobile", "telephone", "cellphone", "phone number", "fax", "telefon", "téléphone", "teléfono", "telefone", "handy", "whatsapp"}, phone, true},
	{"birth-date", "dates of birth", "contact", []string{"dob", "birth date", "birthdate", "birthday", "date of birth", "born on", "geburtsdatum", "date de naissance", "fecha de nacimiento", "fecha nacimiento", "data de nascimento", "data di nascita", "geboortedatum"}, date, true},
	{"person-name", "names of people", "contact", []string{"first name", "last name", "firstname", "lastname", "surname", "full name", "fullname", "given name", "family name", "maiden name", "patient name", "customer name", "employee name", "student name", "vorname", "nachname", "prénom", "apellido", "apellidos", "sobrenome", "cognome"}, person, true},
	{"street-address", "home or postal addresses", "contact", []string{"street address", "home address", "postal address", "address line", "mailing address", "billing address", "shipping address"}, street, true},
	{"student-id", "student numbers", "student", []string{"student id", "student number", "pupil id"}, number, true},
	{"health", "health data", "health", []string{"diagnosis", "diagnoses", "icd code", "medical condition", "medical history", "medical record number", "mrn", "blood type", "blood group", "disability", "allergies", "medication", "prescription", "hiv status", "diagnose", "diagnostic"}, anything, false},
	{"special", "data on origin, belief, politics, union or sex life", "special", []string{"ethnicity", "ethnic origin", "racial origin", "religion", "religious belief", "political opinion", "political party", "party affiliation", "trade union", "union membership", "sexual orientation"}, anything, false},
}

// A cell is a value of a data file with the name of its column.
type cell struct {
	name, value string
	line        int
}

// enough is how many different values make a column of people. One or two are the sample
// rows of a test or a page.
const enough = 3

// table judges the columns of a data file. Other files have none.
func (s *scan) table(ext string, b []byte, allowed map[int]bool) {
	var cells []cell
	switch ext {
	case ".csv":
		cells = readCSV(b, 0)
	case ".tsv":
		cells = readCSV(b, '\t')
	case ".json", ".jsonl", ".ndjson":
		cells = readJSON(b)
	case ".sql":
		cells = readSQL(b)
	}
	type tally struct {
		column     column
		first      cell
		lines      map[int]bool
		values     map[string]bool
		held, good int
	}
	found := map[string]*tally{}
	header := map[string]string{}
	person := len(s.out) > 0 // a number of a person was found in the text
	for _, c := range cells {
		v := strings.TrimSpace(c.value)
		if v == "" || strings.EqualFold(v, "null") || allowed[c.line] {
			continue
		}
		h, ok := header[c.name]
		if !ok {
			h = words(c.name)
			header[c.name] = h
		}
		if ext != ".json" && ext != ".jsonl" && ext != ".ndjson" { // there the name is on the line
			person = s.numbered(c.line, h, v) || person
		}
		for _, col := range columns {
			if !names(col.headers, h) {
				continue
			}
			key := col.id + "\x00" + c.name
			t := found[key]
			if t == nil {
				t = &tally{column: col, lines: map[int]bool{}, values: map[string]bool{}}
				found[key] = t
			}
			t.held++
			if col.value(v) {
				if t.good++; t.good == 1 {
					t.first = cell{line: c.line, value: v}
				}
				t.lines[c.line], t.values[strings.ToLower(v)] = true, true
			}
			break
		}
	}
	for _, t := range found {
		person = person || t.column.person && len(t.values) >= enough && t.good*2 > t.held
	}
	for _, col := range columns { // in one order, whatever the map's
		var best *tally
		lines := map[int]bool{}
		for _, t := range found {
			if t.column.id != col.id || len(t.values) < enough && t.column.person || t.good*2 <= t.held || !t.column.person && !person {
				continue
			}
			for l := range t.lines {
				lines[l] = true
			}
			if best == nil || t.first.line < best.first.line || t.first.line == best.first.line && t.first.value < best.first.value {
				best = t
			}
		}
		if best != nil {
			s.add(best.first.line, col.id, col.what, "", col.about, best.first.value)
			s.out[s.seen[col.id]].Lines = len(lines)
		}
	}
}

// numbered looks for an identifier that fills a cell whose column names it.
func (s *scan) numbered(line int, header, v string) bool {
	for _, k := range kinds {
		if len(k.words) == 0 || !s.wants(k) || !names(k.words, header) && !names(k.words, strings.ToUpper(header)) {
			continue
		}
		if m := k.find(v); len(m) == 1 && m[0][0] == 0 && m[0][1] == len(v) {
			s.identifier(line, k, v)
			return true
		}
	}
	return false
}

func readCSV(b []byte, comma rune) []cell {
	first, _, _ := bytes.Cut(b, []byte("\n"))
	if comma == 0 {
		comma = ','
		if bytes.Count(first, []byte(";")) > bytes.Count(first, []byte(",")) {
			comma = ';'
		}
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(b, []byte("\ufeff"))))
	r.Comma, r.LazyQuotes, r.FieldsPerRecord, r.ReuseRecord = comma, true, -1, true
	head, err := r.Read()
	if err != nil {
		return nil
	}
	head = append([]string(nil), head...)
	var out []cell
	for {
		row, err := r.Read()
		var bad *csv.ParseError
		if errors.As(err, &bad) {
			continue
		}
		if err != nil {
			return out
		}
		for i := range min(len(row), len(head)) {
			line, _ := r.FieldPos(i)
			out = append(out, cell{name: head[i], value: row[i], line: line})
		}
	}
}

// readJSON returns the texts and numbers of a JSON file, or of one that has a value on each
// line, by the nearest name above them. It stops where the file is no JSON.
func readJSON(b []byte) []cell {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	type level struct {
		object, value bool // value: the name was read and its value comes next
		name          string
	}
	var up []level
	var out []cell
	line, counted := 1, 0
	for {
		t, err := d.Token()
		if err != nil {
			return out
		}
		at := int(d.InputOffset())
		line += bytes.Count(b[counted:at], []byte("\n"))
		counted = at
		var in *level
		if len(up) > 0 {
			in = &up[len(up)-1]
		}
		if open, ok := t.(json.Delim); ok {
			if open == '}' || open == ']' {
				up = up[:len(up)-1]
				continue
			}
			name := ""
			if in != nil {
				name, in.value = in.name, false
			}
			up = append(up, level{object: open == '{', name: name})
			continue
		}
		if in != nil && in.object && !in.value {
			in.name, _ = t.(string)
			in.value = true
			continue
		}
		if in == nil {
			continue
		}
		in.value = false
		switch v := t.(type) {
		case string:
			out = append(out, cell{in.name, v, line})
		case json.Number:
			out = append(out, cell{in.name, v.String(), line})
		}
	}
}

var (
	insertInto  = regexp.MustCompile("(?i)\\binsert\\s+(?:ignore\\s+)?into\\s+([\\w.\"`\\[\\]]+)\\s*(?:\\(([^()]*)\\))?\\s*values\\s*")
	copyFrom    = regexp.MustCompile("(?i)^copy\\s+[\\w.\"]+\\s*\\(([^()]*)\\)\\s+from\\s+stdin")
	createTable = regexp.MustCompile("(?i)^\\s*create\\s+table\\s+(?:if\\s+not\\s+exists\\s+)?([\\w.\"`\\[\\]]+)")
	tableColumn = regexp.MustCompile("^\\s*[\"`\\[]?(\\w+)[\"`\\]]?\\s+\\w")
)

// readSQL returns the values that a dump inserts: rows of INSERT, and of COPY as PostgreSQL
// writes them.
func readSQL(b []byte) []cell {
	var out []cell
	tables := map[string][]string{}
	making := ""
	var copying []string
	n, skip := 0, 0
	rest := b
	for raw := range bytes.Lines(b) {
		n++
		here := rest
		rest = rest[len(raw):]
		line := strings.TrimRight(string(raw), "\r\n")
		if copying != nil {
			if line == `\.` {
				copying = nil
				continue
			}
			for i, v := range strings.Split(line, "\t") {
				if i < len(copying) && v != `\N` {
					out = append(out, cell{copying[i], v, n})
				}
			}
			continue
		}
		if n <= skip {
			continue
		}
		if m := copyFrom.FindStringSubmatch(line); m != nil {
			copying = split(m[1])
			continue
		}
		if m := createTable.FindStringSubmatch(line); m != nil {
			making = unquoted(m[1])
			tables[making] = nil
			continue
		}
		if making != "" {
			if strings.HasPrefix(strings.TrimSpace(line), ")") {
				making = ""
			} else if m := tableColumn.FindStringSubmatch(line); m != nil {
				tables[making] = append(tables[making], m[1])
			}
			continue
		}
		if m := insertInto.FindSubmatchIndex(here); m != nil && m[0] < len(raw) {
			cols := tables[unquoted(string(here[m[2]:m[3]]))]
			if m[4] >= 0 {
				cols = split(string(here[m[4]:m[5]]))
			}
			start := n + bytes.Count(here[:m[1]], []byte("\n"))
			cells, end := tuples(here[m[1]:], cols, start)
			out = append(out, cells...)
			skip = end
		}
	}
	return out
}

// tuples reads the rows after VALUES until something else comes, and says on which line.
func tuples(b []byte, cols []string, line int) ([]cell, int) {
	var out []cell
	var v []byte
	depth, col := 0, 0
	quoted := false
	put := func() {
		if t := strings.TrimSpace(string(v)); col < len(cols) && t != "" {
			out = append(out, cell{cols[col], t, line})
		}
		v = v[:0]
	}
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case quoted && c == '\\' && i+1 < len(b):
			i++
			v = append(v, b[i])
		case quoted && c == '\'':
			if i+1 < len(b) && b[i+1] == '\'' {
				i++
				v = append(v, c)
			} else {
				quoted = false
			}
		case quoted:
			v = append(v, c)
		case c == '\'':
			quoted = true
		case c == '(':
			if depth++; depth == 1 {
				col, v = 0, v[:0]
			}
		case c == ')':
			if depth--; depth == 0 {
				put()
			}
			if depth < 0 {
				return out, line
			}
		case c == ',' && depth == 1:
			put()
			col++
		case depth >= 1:
			v = append(v, c)
		case c != ',' && !unicode.IsSpace(rune(c)):
			return out, line
		}
		if c == '\n' {
			line++
		}
	}
	return out, line
}

func unquoted(s string) string {
	return strings.NewReplacer("\"", "", "`", "", "[", "", "]", "").Replace(s)
}

func split(list string) []string {
	out := strings.Split(list, ",")
	for i := range out {
		out[i] = unquoted(strings.TrimSpace(out[i]))
	}
	return out
}

var (
	emailForm  = regexp.MustCompile(`^[\w.+-]+@([\w-]+\.)+[A-Za-z]{2,}$`)
	emailSpare = regexp.MustCompile(`(?i)@(?:.*\.)?(?:example\.\w+|\w+\.(?:example|test|invalid|local|localhost)|users\.noreply\.github\.com|test\.com|email\.com|domain\.com|acme\.com|foo\.com|bar\.com|mail\.com)$|^(?:no-?reply|test|user\d*|foo|admin|info|support|hello|contact|security)@`)
	phoneForm  = regexp.MustCompile(`^\+?[\d ().-]{8,22}$`)
	// 555 numbers of North America and the ranges Ofcom keeps for films and books.
	phoneSpare = regexp.MustCompile(`^1?\d{3}555\d{4}$|^555\d+$|^(?:44|0)7700900\d{3}$|^(?:44|0)2079460\d{3}$|^(?:44|0)1632960\d{3}$|^(?:44|0)8081570\d{3}$`)
	streetForm = regexp.MustCompile(`\d+.*\p{L}{3}|\p{L}{3}.*\d+`)
	nameSpare  = regexp.MustCompile(`(?i)\b(?:doe|test|foo|bar|baz|example|sample|user|admin|demo|dummy|mustermann|name|string|john|jane|alice|bob)\b`)
	longNumber = regexp.MustCompile(`^[A-Za-z]{0,3}-?\d{5,}$`)
)

func email(v string) bool { return emailForm.MatchString(v) && !emailSpare.MatchString(v) }

func phone(v string) bool {
	d := digits(v)
	if !phoneForm.MatchString(v) || len(d) < 8 || len(d) > 15 || specimen(v) {
		return false
	}
	return !phoneSpare.MatchString(squeeze(strings.TrimPrefix(v, "+")))
}

func date(v string) bool {
	if len(v) > 10 {
		v = v[:10]
	}
	for _, form := range []string{"2006-01-02", "02.01.2006", "01/02/2006", "02/01/2006", "2006/01/02", "02-01-2006", "20060102"} {
		if t, err := time.Parse(form, v); err == nil {
			return t.Year() >= 1900 && t.Year() <= time.Now().Year() && t.Format("01-02") != "01-01"
		}
	}
	return false
}

func person(v string) bool {
	letters := 0
	for _, r := range v {
		if unicode.IsLetter(r) || unicode.IsMark(r) {
			letters++
		} else if !strings.ContainsRune(" .'’-", r) {
			return false
		}
	}
	first := []rune(v)[0]
	return letters >= 2 && len(v) <= 60 && (unicode.IsUpper(first) || !unicode.IsLower(first)) && !nameSpare.MatchString(v)
}

func street(v string) bool {
	return len(v) <= 120 && streetForm.MatchString(v) && !strings.Contains(v, "://")
}

func number(v string) bool { return longNumber.MatchString(v) && !specimen(v) }

func anything(v string) bool {
	return strings.ContainsFunc(v, unicode.IsLetter) && len(v) <= 200 || len(v) >= 3
}
