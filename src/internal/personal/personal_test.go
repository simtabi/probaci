package personal

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The numbers here are made at run time. Their check digits are computed by the formulas
// below, which are written apart from those of the scan.

func roll(n int) string {
	var b strings.Builder
	for range n {
		b.WriteByte(byte('0' + rand.IntN(10)))
	}
	return b.String()
}

func pick(from string) string { return string(from[rand.IntN(len(from))]) }

func pad(n, width int) string { return fmt.Sprintf("%0*d", width, n) }

func at(s string, i int) int { return int(s[i] - '0') }

func dot(s string, weights ...int) (sum int) {
	for i, w := range weights {
		sum += at(s, i) * w
	}
	return sum
}

func ymd() string { return roll(2) + pad(1+rand.IntN(12), 2) + pad(1+rand.IntN(28), 2) }

func dmy() string { return pad(1+rand.IntN(28), 2) + pad(1+rand.IntN(12), 2) + roll(2) }

func luhnEnd(s string) string {
	for d := range 10 {
		sum := 0
		for i, c := range s + pad(d, 1) {
			v := int(c - '0')
			if (len(s)-i)%2 == 1 {
				v = v*2/10 + v*2%10
			}
			sum += v
		}
		if sum%10 == 0 {
			return s + pad(d, 1)
		}
	}
	return ""
}

// elevenEnd adds what makes the weighted sum a multiple of eleven, or nothing if no digit does.
func elevenEnd(s string, weights ...int) string {
	for d := range 10 {
		if (dot(s, weights...)+d)%11 == 0 {
			return s + pad(d, 1)
		}
	}
	return ""
}

func remainder(digits string, by int) int {
	r := 0
	for _, c := range digits {
		r = (r*10 + int(c-'0')) % by
	}
	return r
}

func letters(s string) string {
	var b strings.Builder
	for _, c := range s {
		if c >= 'A' && c <= 'Z' {
			b.WriteString(pad(int(c-'A')+10, 2))
		} else {
			b.WriteRune(c)
		}
	}
	return b.String()
}

func ibanOf(country string, n int) string {
	body := roll(n)
	return country + pad(98-remainder(letters(body+country+"00"), 97), 2) + body
}

var made = map[string]func() string{
	"us-ssn": func() string {
		return pad(100+rand.IntN(500), 3) + "-" + pad(1+rand.IntN(99), 2) + "-" + pad(1000+rand.IntN(8999), 4)
	},
	"ca-sin": func() string { return luhnEnd(pick("14567") + roll(7)) },
	"br-cpf": func() string {
		s := roll(9)
		for range 2 {
			sum := 0
			for i := range s {
				sum += at(s, i) * (len(s) + 1 - i)
			}
			s += pad(sum*10%11%10, 1)
		}
		return s[:3] + "." + s[3:6] + "." + s[6:9] + "-" + s[9:]
	},
	"gb-nhs": func() string { return elevenEnd(pick("4567")+roll(8), 10, 9, 8, 7, 6, 5, 4, 3, 2) },
	"hr-oib": func() string {
		s := roll(10)
		m := 10
		for _, c := range s {
			m = (m + int(c-'0')) % 10
			if m == 0 {
				m = 10
			}
			m = m * 2 % 11
		}
		return s + pad((11-m)%10, 1)
	},
	"nl-bsn": func() string {
		s := pick("123456789") + roll(7)
		c := dot(s, 9, 8, 7, 6, 5, 4, 3, 2) % 11
		if c == 10 {
			return ""
		}
		return s + pad(c, 1)
	},
	"pl-pesel": func() string {
		s := ymd() + roll(4)
		return s + pad((1000-dot(s, 1, 3, 7, 9, 1, 3, 7, 9, 1, 3))%10, 1)
	},
	"fr-nir": func() string {
		s := pick("12") + roll(2) + pad(1+rand.IntN(12), 2) + pad(1+rand.IntN(95), 2) + pad(1+rand.IntN(900), 3) + roll(3)
		return s + pad(97-remainder(s, 97), 2)
	},
	"es-dni": func() string { s := roll(8); return s + string("TRWAGMYFPDXBNJZSQVHLCKE"[remainder(s, 23)]) },
	"se-pnr": func() string { return luhnEnd(ymd() + roll(3)) },
	"fi-hetu": func() string {
		day, n := dmy(), pad(2+rand.IntN(890), 3)
		return day + "-" + n + string("0123456789ABCDEFHJKLMNPRSTUVWXY"[remainder(day+n, 31)])
	},
	"tr-tckn": func() string {
		s := pick("123456789") + roll(8)
		s += pad((dot(s, 7, -1, 7, -1, 7, -1, 7, -1, 7)+100)%10, 1)
		return s + pad(dot(s, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1)%10, 1)
	},
	"za-id": func() string { return luhnEnd(ymd() + roll(4) + pick("01") + "8") },
	"cn-id": func() string {
		s := "110101" + pick("12") + "9" + ymd() + roll(3)
		s = s[:6] + "19" + s[8:]
		sum := 0
		for i := range s {
			sum += at(s, i) * (1 << (17 - i) % 11)
		}
		return s + string("10X98765432"[sum%11])
	},
	"kr-rrn": func() string {
		s := ymd() + pick("1234") + roll(5)
		s += pad((11-dot(s, 2, 3, 4, 5, 6, 7, 8, 9, 2, 3, 4, 5)%11)%10, 1)
		return s[:6] + "-" + s[6:]
	},
	"jp-mynumber": func() string {
		s := roll(11)
		if r := dot(s, 6, 5, 4, 3, 2, 7, 6, 5, 4, 3, 2) % 11; r > 1 {
			return s + pad(11-r, 1)
		}
		return s + "0"
	},
	"au-tfn": func() string {
		s := pick("12345678") + roll(7)
		for d := range 10 {
			if dot(s+pad(d, 1), 1, 4, 3, 7, 5, 8, 6, 9, 10)%11 == 0 {
				return s + pad(d, 1)
			}
		}
		return ""
	},
	"th-id": func() string {
		s := pick("12345678") + roll(11)
		return s + pad((11-dot(s, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2)%11)%10, 1)
	},
	"sg-nric": func() string { s := roll(7); return "S" + s + string("JZIHGFEDCBA"[dot(s, 2, 7, 6, 5, 4, 3, 2)%11]) },
	"it-cf": func() string {
		s := "RSSMRA" + roll(2) + pick("ABCDEHLMPRST") + pad(1+rand.IntN(28), 2) + "H" + roll(3)
		odd := map[byte]int{}
		for i, v := range []int{1, 0, 5, 7, 9, 13, 15, 17, 19, 21, 2, 4, 18, 20, 11, 3, 6, 8, 12, 14, 16, 10, 22, 25, 24, 23} {
			odd[byte('A'+i)] = v
			if i < 10 {
				odd[byte('0'+i)] = v
			}
		}
		sum := 0
		for i := range s {
			switch {
			case i%2 == 0:
				sum += odd[s[i]]
			case s[i] >= 'A':
				sum += int(s[i] - 'A')
			default:
				sum += at(s, i)
			}
		}
		return s + string(rune('A'+sum%26))
	},
	"card": func() string { return luhnEnd("4" + roll(14)) },
	"iban": func() string { return ibanOf("DE", 18) },
	"passport": func() string {
		check := func(s string) string {
			sum := 0
			for i, c := range s {
				v := 0
				if c >= '0' && c <= '9' {
					v = int(c - '0')
				} else if c != '<' {
					v = int(c-'A') + 10
				}
				sum += v * []int{7, 3, 1}[i%3]
			}
			return pad(sum%10, 1)
		}
		no, born, until := pick("CFGHJK")+roll(8), ymd(), ymd()
		a, b, c, d := no+check(no), born+check(born), until+check(until), "<<<<<<<<<<<<<<0"
		return a + "D<<" + b + "F" + c + d + check(a+b+c+d)
	},
}

// value makes a number of a kind that is not one the scan takes for an example.
func value(t *testing.T, id string) string {
	t.Helper()
	for range 200 {
		if v := made[id](); v != "" && !specimen(v) {
			return v
		}
	}
	t.Fatal("no " + id)
	return ""
}

func word(t *testing.T, id string) string {
	t.Helper()
	for _, k := range kinds {
		if k.id == id {
			if len(k.words) == 0 {
				return ""
			}
			return k.words[0]
		}
	}
	t.Fatal("no kind " + id)
	return ""
}

func scanFiles(t *testing.T, files map[string]string, regions ...string) []Finding {
	t.Helper()
	dir := t.TempDir()
	for f, text := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found, read, unread := Scan(dir, slices.Sorted(maps.Keys(files)), regions)
	if read != len(files) || len(unread) != 0 {
		t.Fatalf("%d of %d read, not %v", read, len(files), unread)
	}
	return found
}

func ids(fs []Finding) string {
	var out []string
	for _, f := range fs {
		out = append(out, f.Kind)
	}
	return strings.Join(out, " ")
}

// A number is reported with its word beside it, and not without the word, not with a wrong
// digit, and not as a part of something longer.
func TestIdentifiers(t *testing.T) {
	if len(made) < 20 {
		t.Fatalf("only %d kinds", len(made))
	}
	for id := range made {
		t.Run(id, func(t *testing.T) {
			v, w := value(t, id), word(t, id)
			got := scanFiles(t, map[string]string{"a.txt": "first\n" + w + ": " + v + "\n"})
			if ids(got) != id || got[0].Line != 2 || len(got[0].Laws) == 0 {
				t.Fatalf("%+v", got)
			}
			if text := fmt.Sprintf("%+v %s", got[0], got[0].Message()); strings.Contains(text, v) || strings.ContainsAny(got[0].Masked, "0123456789") {
				t.Error("the value is in the finding")
			}
			if w != "" {
				if got := scanFiles(t, map[string]string{"a.txt": "total " + v + "\n"}); strings.Contains(ids(got), id) {
					t.Errorf("without its word: %+v", got)
				}
			}
			if got := scanFiles(t, map[string]string{"a.txt": w + ": 7" + v + "\n" + w + ": x_" + v + "\n"}); strings.Contains(ids(got), id) {
				t.Errorf("as a part: %+v", got)
			}
			if id == "us-ssn" { // it has no check digit, only numbers that are never given
				if got := scanFiles(t, map[string]string{"a.txt": "ssn: 666" + v[3:] + "\nssn: 9" + v[1:] + "\nssn: " + v[:7] + "0000\n"}); strings.Contains(ids(got), id) {
					t.Errorf("a number that is never given: %+v", got)
				}
				return
			}
			// Of all changes of one digit, a check digit must reject nearly all.
			wrong, passed := 0, 0
			for i := range v {
				if v[i] < '0' || v[i] > '9' {
					continue
				}
				bad := v[:i] + pad((at(v, i)+1)%10, 1) + v[i+1:]
				wrong++
				if got := scanFiles(t, map[string]string{"a.txt": w + ": " + bad + "\n"}); strings.Contains(ids(got), id) {
					passed++
				}
			}
			if wrong < 5 || passed*5 > wrong {
				t.Errorf("%d of %d wrong numbers pass", passed, wrong)
			}
		})
	}
}

func TestTheWordStandsNearAndIsAWord(t *testing.T) {
	v := value(t, "us-ssn")
	for line, want := range map[string]string{
		"patientSSN = '" + v + "'":                        "us-ssn",
		`{"customer_ssn": "` + v + `"}`:                   "us-ssn",
		v + " is the Social Security number":              "us-ssn",
		"ssn" + strings.Repeat(" and more", 12) + " " + v: "",
		"classname " + v:                                  "",
	} {
		if got := ids(scanFiles(t, map[string]string{"a.txt": line})); got != want {
			t.Errorf("%q, not %q", got, want)
		}
	}
	sin := value(t, "ca-sin")
	if got := ids(scanFiles(t, map[string]string{"a.txt": "x = sin(" + sin + ")"})); strings.Contains(got, "ca-sin") {
		t.Error("the sine is taken for a Social Insurance Number")
	}
}

func TestExamplesAreNoOnes(t *testing.T) {
	same := strings.Repeat("4", 1) + strings.Repeat("1", 15)
	run := "123456789"
	for _, line := range []string{"card " + same, "SIN " + run[:9], "ssn 123-45-6789", "nhs 987 654 3210", "bsn " + strings.Repeat("1", 9)} {
		if got := scanFiles(t, map[string]string{"a.txt": line}); len(got) != 0 {
			t.Errorf("%+v", got)
		}
	}
	for s := range specimens {
		for _, k := range []string{"card ", "ssn ", "medicare ", ""} {
			if got := scanFiles(t, map[string]string{"a.txt": k + s}); len(got) != 0 {
				t.Errorf("an example of its issuer: %+v", got)
			}
		}
	}
}

func TestRegions(t *testing.T) {
	text := "ssn " + value(t, "us-ssn") + "\nbsn " + value(t, "nl-bsn") + "\nnhs " + value(t, "gb-nhs") + "\n" + value(t, "iban") + "\n"
	for regions, want := range map[string]string{"": "us-ssn nl-bsn gb-nhs iban", "US": "us-ssn", "EU": "nl-bsn iban", "GB US": "us-ssn gb-nhs", "NL": "nl-bsn"} {
		if got := ids(scanFiles(t, map[string]string{"a.txt": text}, strings.Fields(regions)...)); got != want {
			t.Errorf("%s: %q, not %q", regions, got, want)
		}
	}
	for _, r := range Regions() {
		if !Known(r) {
			t.Error(r)
		}
	}
	if Known("ZZ") || Known("") || len(Regions()) < 60 {
		t.Error(len(Regions()))
	}
	for _, k := range kinds {
		if k.place != "" && (!Known(k.place) || k.place != "US" && countries[k.place].law == "") {
			t.Errorf("%s names no known country", k.id)
		}
	}
	for c := range ibanLength {
		if !Known(c) {
			t.Error(c)
		}
	}
}

func TestLaws(t *testing.T) {
	for _, c := range []struct {
		place, about string
		regions      []string
		want         string
	}{
		{"US", "id", nil, "HIPAA FERPA COPPA CCPA"},
		{"FR", "id", nil, "GDPR"},
		{"BR", "id", nil, "LGPD, Law No. 13.709"},
		{"", "health", []string{"EU"}, "GDPR Art. 9"},
		{"", "health", []string{"US", "GB"}, "CCPA HIPAA UK GDPR and Data Protection Act 2018"},
		{"", "money", nil, "CCPA GDPR GLBA HIPAA the law of the country the person is in"},
	} {
		if got := strings.Join(lawsOf(c.place, c.about, selected(c.regions)), " "); got != c.want {
			t.Errorf("%s %s: %q, not %q", c.place, c.about, got, c.want)
		}
	}
}

func TestAllowed(t *testing.T) {
	v := "ssn " + value(t, "us-ssn") + "\n"
	if got := scanFiles(t, map[string]string{"a.txt": "# " + AllowMarker + "\n" + v, "b.txt": strings.TrimSpace(v) + " # " + AllowMarker + "\n"}); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	if got := scanFiles(t, map[string]string{"a.txt": "# " + AllowMarker + "\n\n" + v}); len(got) != 1 {
		t.Errorf("two lines below: %+v", got)
	}
}

func TestOneFindingForAKindInAFile(t *testing.T) {
	text := ""
	for range 5 {
		text += "ssn " + value(t, "us-ssn") + "\n"
	}
	got := scanFiles(t, map[string]string{"a.txt": text})
	if len(got) != 1 || got[0].Lines != 5 || !strings.Contains(got[0].Message(), "on 5 lines") {
		t.Errorf("%+v", got)
	}
}

func TestUnread(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.bin"), []byte("ssn\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, read, unread := Scan(dir, []string{"a.bin", "gone"}, nil); len(got) != 0 || read != 0 || len(unread) != 2 {
		t.Error(got, read, unread)
	}
}

// people makes rows of made up customers in the forms of data files.
func people(t *testing.T, form string, n int) string {
	t.Helper()
	first, last := []string{"Wanjiru", "Åsa", "Mateus", "Chloé", "Priya"}, []string{"Kamau", "Lindqvist", "Nogueira", "Girard", "Raman"}
	var b strings.Builder
	switch form {
	case "csv":
		b.WriteString("id,first_name,last_name,e-mail,phone,dob,SSN,diagnosis\n")
	case "json":
		b.WriteString("[\n")
	case "sql":
		b.WriteString("CREATE TABLE `people` (\n  `id` int,\n  `first_name` text,\n  `last_name` text,\n  `email` text,\n  `phone` text,\n  `dob` date,\n  `ssn` text,\n  `diagnosis` text\n);\nINSERT INTO `people` VALUES\n")
	case "copy":
		b.WriteString("COPY public.people (id, first_name, last_name, email, phone, dob, ssn, diagnosis) FROM stdin;\n")
	}
	for i := range n {
		mail := strings.ToLower(last[i]) + roll(2) + "@posteo.net"
		tel := "+49 30 " + pad(2300000+rand.IntN(999), 7) + pick("2468")
		born := "19" + pad(50+i, 2) + "-03-1" + pad(i, 1)
		row := []any{i, first[i], last[i], mail, tel, born, value(t, "us-ssn"), "it's asthma"}
		switch form {
		case "csv":
			fmt.Fprintf(&b, "%d,%s,%s,%s,%s,%s,%s,%s\n", row...)
		case "json":
			fmt.Fprintf(&b, "{\"id\": %d, \"first_name\": %q,\n \"lastName\": %q, \"contact\": {\"email\": [%q]}, \"phone\": %q, \"birthDate\": %q, \"ssn\": %q, \"diagnosis\": %q}", row...)
			b.WriteString(map[bool]string{true: ",\n", false: "\n]\n"}[i+1 < n])
		case "sql":
			row[7] = "it''s asthma"
			fmt.Fprintf(&b, "(%d,'%s','%s','%s','%s','%s','%s','%s')", row...)
			b.WriteString(map[bool]string{true: ",\n", false: ";\n"}[i+1 < n])
		case "copy":
			fmt.Fprintf(&b, "%d\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", row...)
		}
	}
	if form == "copy" {
		b.WriteString("\\.\n")
	}
	return b.String()
}

func TestDataFiles(t *testing.T) {
	want := []string{"birth-date", "email", "health", "person-name", "phone", "us-ssn"}
	for form, file := range map[string]string{"csv": "a.csv", "json": "a.json", "sql": "a.sql", "copy": "a.sql"} {
		got := scanFiles(t, map[string]string{file: people(t, form, 5)})
		kinds := strings.Fields(ids(got))
		slices.Sort(kinds)
		if !slices.Equal(kinds, want) {
			t.Errorf("%s: %v", form, kinds)
		}
		start := map[string]int{"csv": 2, "json": 2, "sql": 12, "copy": 2}[form]
		for _, f := range got {
			lines := 5
			if form == "json" && f.Kind == "person-name" { // the two names are on two lines
				lines = 10
			}
			if f.Lines != lines || f.Line < start || f.Line > start+1 {
				t.Errorf("%s: line %d, %d lines: %s", form, f.Line, f.Lines, f.Kind)
			}
		}
		// Contact details in one or two rows are a sample. A number that is somebody's is
		// not, nor is the health of that person.
		if got := ids(scanFiles(t, map[string]string{file: people(t, form, 2)})); got != "us-ssn health" {
			t.Errorf("%s with two rows: %s", form, got)
		}
	}
}

// Columns that only sound like people, and data that is of nobody.
func TestDataFilesWithoutPeople(t *testing.T) {
	for name, text := range map[string]string{
		"a.csv":  "name,email,phone\nleft-pad,a@example.com,555-0100\nright-pad,b@example.org,212-555-0123\nlodash,c@shop.test,07700 900123\n",
		"b.csv":  "country,religion,share\nKenya,Christian,85\nIndia,Hindu,80\nJapan,Shinto,70\n",
		"c.csv":  "first_name,last_name\nstring,string\nfoo,bar\nJohn,Doe\nJane,Doe\nTest,User\nFoo,Bar\nAdmin,Demo\n",
		"d.json": `{"dependencies": [{"name": "a", "version": "1.0.0"}, {"name": "b", "version": "2.0.0"}, {"name": "c", "version": "3.0.0"}]}`,
		"e.sql":  "INSERT INTO users (email, dob) VALUES ('a@example.com', '1970-01-01'), ('b@example.com', '1980-01-01'), ('c@example.com', '1990-01-01');\n",
		"f.csv":  "diagnosis,code\nasthma,J45\ndiabetes,E11\nanaemia,D64\n",
		"g.csv":  "a,b\n\"broken\nc,d\n",
		"h.json": "{ not json",
	} {
		if got := scanFiles(t, map[string]string{name: text}); len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
