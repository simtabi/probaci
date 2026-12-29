package personal

import (
	"strconv"
	"strings"
)

// digits returns the digits of s as numbers.
func digits(s string) []int {
	out := make([]int, 0, len(s))
	for i := range len(s) {
		if s[i] >= '0' && s[i] <= '9' {
			out = append(out, int(s[i]-'0'))
		}
	}
	return out
}

// num is the number that d spells.
func num(d []int) int {
	n := 0
	for _, x := range d {
		n = n*10 + x
	}
	return n
}

// weigh multiplies the first digits with weights and adds them up.
func weigh(d []int, weights ...int) int {
	sum := 0
	for i, w := range weights {
		sum += d[i] * w
	}
	return sum
}

func luhn(d []int) bool {
	sum := 0
	for i := range d {
		x := d[len(d)-1-i]
		if i%2 == 1 {
			if x *= 2; x > 9 {
				x -= 9
			}
		}
		sum += x
	}
	return sum%10 == 0
}

// mod1110 is ISO 7064 with a check digit in the last place.
func mod1110(d []int) bool {
	p := 10
	for _, x := range d[:len(d)-1] {
		if p = (p + x) % 10; p == 0 {
			p = 10
		}
		p = p * 2 % 11
	}
	return (11-p)%10 == d[len(d)-1]
}

var (
	verhoeffD = [10][10]int{{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, {1, 2, 3, 4, 0, 6, 7, 8, 9, 5}, {2, 3, 4, 0, 1, 7, 8, 9, 5, 6}, {3, 4, 0, 1, 2, 8, 9, 5, 6, 7}, {4, 0, 1, 2, 3, 9, 5, 6, 7, 8}, {5, 9, 8, 7, 6, 0, 4, 3, 2, 1}, {6, 5, 9, 8, 7, 1, 0, 4, 3, 2}, {7, 6, 5, 9, 8, 2, 1, 0, 4, 3}, {8, 7, 6, 5, 9, 3, 2, 1, 0, 4}, {9, 8, 7, 6, 5, 4, 3, 2, 1, 0}}
	verhoeffP = [8][10]int{{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, {1, 5, 7, 6, 2, 8, 3, 0, 9, 4}, {5, 8, 0, 3, 7, 9, 6, 1, 4, 2}, {8, 9, 1, 6, 0, 4, 3, 5, 2, 7}, {9, 4, 5, 3, 1, 2, 6, 8, 7, 0}, {4, 2, 8, 6, 5, 7, 3, 9, 0, 1}, {2, 7, 9, 3, 8, 0, 6, 4, 1, 5}, {7, 0, 4, 6, 9, 1, 3, 2, 5, 8}}
)

func verhoeff(d []int) bool {
	c := 0
	for i := range d {
		c = verhoeffD[c][verhoeffP[i%8][d[len(d)-1-i]]]
	}
	return c == 0
}

// day reports whether month and day exist. The year is left out, as many numbers hold two
// digits of it only.
func day(month, d int) bool {
	return month >= 1 && month <= 12 && d >= 1 && d <= [...]int{31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}[month-1]
}

// mod97 reads letters as 10 to 35 and returns the remainder, as IBANs are checked.
func mod97(s string) int {
	r := 0
	for i := range len(s) {
		if c := s[i]; c >= 'A' {
			r = (r*100 + int(c-'A') + 10) % 97
		} else {
			r = (r*10 + int(c-'0')) % 97
		}
	}
	return r
}

// check11 returns the digit that brings sum to a multiple of eleven; ten stands for one that is no digit.
func check11(sum, ten int) int {
	switch c := (11 - sum%11) % 11; c {
	case 10:
		return ten
	default:
		return c
	}
}

// machine is the check digit of a passport's machine readable zone.
func machine(s string) int {
	sum := 0
	for i := range len(s) {
		v := 0
		switch c := s[i]; {
		case c >= '0' && c <= '9':
			v = int(c - '0')
		case c >= 'A' && c <= 'Z':
			v = int(c-'A') + 10
		}
		sum += v * [...]int{7, 3, 1}[i%3]
	}
	return sum % 10
}

func usSSN(s string) bool {
	d := digits(s)
	area := num(d[:3])
	return area != 0 && area != 666 && area < 900 && num(d[3:5]) != 0 && num(d[5:]) != 0
}

func usITIN(s string) bool {
	g := num(digits(s)[3:5])
	return g >= 50 && g <= 99 && g != 66 && g != 89 && g != 93
}

func brCPF(s string) bool {
	d := digits(s)
	return check11(weigh(d, 10, 9, 8, 7, 6, 5, 4, 3, 2), 0) == d[9] && check11(weigh(d, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2), 0) == d[10]
}

func arCUIL(s string) bool {
	d := digits(s)
	return check11(weigh(d, 5, 4, 3, 2, 7, 6, 5, 4, 3, 2), -1) == d[10]
}

func clRUT(s string) bool {
	d := digits(s)
	k := strings.HasSuffix(strings.ToUpper(s), "K")
	last := 10
	if !k {
		last, d = d[len(d)-1], d[:len(d)-1]
	}
	sum := 0
	for i := range d {
		sum += d[len(d)-1-i] * (2 + i%6)
	}
	return num(d) < 50_000_000 && check11(sum, 10) == last
}

func ecCI(s string) bool {
	d := digits(s)
	p := num(d[:2])
	return (p >= 1 && p <= 24 || p == 30) && d[2] < 6 && luhn(d)
}

func uyCI(s string) bool {
	d := digits(s)
	return (10-weigh(d, 2, 9, 8, 7, 6, 3, 4)%10)%10 == d[7]
}

func mxCURP(s string) bool {
	const order = "0123456789ABCDEFGHIJKLMNÑOPQRSTUVWXYZ"
	at := map[rune]int{}
	i := 0
	for _, r := range order {
		at[r] = i
		i++
	}
	sum := 0
	for i, r := range s[:17] {
		sum += at[r] * (18 - i)
	}
	d := digits(s[4:10])
	return day(num(d[2:4]), num(d[4:6])) && (10-sum%10)%10 == int(s[17]-'0')
}

func gbNHS(s string) bool {
	d := digits(s)
	return num(d[:3]) != 999 && check11(weigh(d, 10, 9, 8, 7, 6, 5, 4, 3, 2), -1) == d[9]
}

func gbNINO(s string) bool {
	switch s[:2] {
	case "BG", "GB", "KN", "NK", "NT", "TN", "ZZ":
		return false
	}
	return true
}

func atSVNR(s string) bool {
	d := digits(s)
	return d[0] != 0 && day((num(d[6:8])-1)%12+1, num(d[4:6])) && weigh(d, 3, 7, 9, 0, 5, 8, 4, 2, 1, 6)%11 == d[3]
}

func beNN(s string) bool {
	d := digits(s)
	n, c := num(d[:9]), num(d[9:])
	return day(num(d[2:4])%20, num(d[4:6])) && (97-n%97 == c || 97-(2_000_000_000+n)%97 == c)
}

func bgEGN(s string) bool {
	d := digits(s)
	return day(num(d[2:4])%20, num(d[4:6])) && weigh(d, 2, 4, 8, 5, 10, 9, 7, 3, 6)%11%10 == d[9]
}

func czRC(s string) bool {
	d := digits(s)
	m := num(d[2:4]) % 50
	if m > 20 {
		m -= 20
	}
	return day(m, num(d[4:6])) && (num(d)%11 == 0 || num(d[:9])%11 == 10 && d[9] == 0)
}

func dkCPR(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[:2]))
}

// baltic is the number of Estonia and Lithuania.
func baltic(s string) bool {
	d := digits(s)
	c := weigh(d, 1, 2, 3, 4, 5, 6, 7, 8, 9, 1) % 11
	if c == 10 {
		c = weigh(d, 3, 4, 5, 6, 7, 8, 9, 1, 2, 3) % 11 % 10
	}
	return day(num(d[3:5]), num(d[5:7])) && c == d[10]
}

func fiHETU(s string) bool {
	d := digits(s[:6] + s[7:10])
	return day(num(d[2:4]), num(d[:2])) && "0123456789ABCDEFHJKLMNPRSTUVWXY"[num(d)%31] == s[10]
}

func frNIR(s string) bool {
	s = squeeze(s)
	corsica := strings.NewReplacer("2A", "19", "2B", "18").Replace(s[5:7])
	d := digits(s[:5] + corsica + s[7:])
	m := num(d[3:5])
	return (m >= 1 && m <= 12 || m >= 20 && m <= 42) && 97-num(d[:13])%97 == num(d[13:])
}

func deIdNr(s string) bool {
	d := digits(s)
	var seen [10]int
	for _, x := range d[:10] {
		seen[x]++
	}
	twice := 0
	for _, n := range seen {
		if n > 3 {
			return false
		}
		if n > 1 {
			twice++
		}
	}
	return d[0] != 0 && twice == 1 && mod1110(d)
}

func grAMKA(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[:2])) && luhn(d)
}

func huTAJ(s string) bool {
	d := digits(s)
	return weigh(d, 3, 7, 3, 7, 3, 7, 3, 7)%10 == d[8]
}

func huTax(s string) bool {
	d := digits(s)
	return weigh(d, 1, 2, 3, 4, 5, 6, 7, 8, 9)%11 == d[9]
}

func iePPS(s string) bool {
	sum := weigh(digits(s[:7]), 8, 7, 6, 5, 4, 3, 2)
	if len(s) == 9 && s[8] != 'W' {
		sum += int(s[8]-'A'+1) * 9
	}
	return "WABCDEFGHIJKLMNOPQRSTUV"[sum%23] == s[7]
}

func itCF(s string) bool {
	odd := [...]int{1, 0, 5, 7, 9, 13, 15, 17, 19, 21, 2, 4, 18, 20, 11, 3, 6, 8, 12, 14, 16, 10, 22, 25, 24, 23}
	sum := 0
	for i := range 15 {
		v := 0
		if c := s[i]; c >= 'A' {
			v = int(c - 'A')
		} else {
			v = int(c - '0')
		}
		if i%2 == 0 {
			v = odd[v]
		}
		sum += v
	}
	return int(s[15]-'A') == sum%26
}

func lvPK(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[:2])) && (1+weigh(d, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9))%11%10 == d[10]
}

func luID(s string) bool {
	d := digits(s)
	return day(num(d[4:6]), num(d[6:8])) && luhn(d[:12])
}

func nlBSN(s string) bool {
	d := digits(s)
	return num(d) > 0 && weigh(d, 9, 8, 7, 6, 5, 4, 3, 2, -1)%11 == 0
}

func plPESEL(s string) bool {
	d := digits(s)
	return day(num(d[2:4])%20, num(d[4:6])) && (10-weigh(d, 1, 3, 7, 9, 1, 3, 7, 9, 1, 3)%10)%10 == d[10]
}

func ptNIF(s string) bool {
	d := digits(s)
	return check11(weigh(d, 9, 8, 7, 6, 5, 4, 3, 2), 0) == d[8]
}

func roCNP(s string) bool {
	d := digits(s)
	c := weigh(d, 2, 7, 9, 1, 4, 6, 3, 5, 8, 2, 7, 9) % 11
	if c == 10 {
		c = 1
	}
	return day(num(d[3:5]), num(d[5:7])) && c == d[12]
}

// emso is the number of the countries that were Yugoslavia.
func emso(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[:2])) && check11(weigh(d, 7, 6, 5, 4, 3, 2, 7, 6, 5, 4, 3, 2), -1) == d[12]
}

func esDNI(s string) bool {
	s = squeeze(s)
	n, _ := strconv.Atoi(strings.NewReplacer("X", "0", "Y", "1", "Z", "2").Replace(s[:len(s)-1]))
	return "TRWAGMYFPDXBNJZSQVHLCKE"[n%23] == s[len(s)-1]
}

func sePNR(s string) bool {
	d := digits(s)
	d = d[len(d)-10:]
	return day(num(d[2:4]), num(d[4:6])%60) && luhn(d)
}

func noFNR(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[:2])%40) && check11(weigh(d, 3, 7, 6, 1, 8, 9, 4, 5, 2), -1) == d[9] && check11(weigh(d, 5, 4, 3, 2, 7, 6, 5, 4, 3, 2), -1) == d[10]
}

func isKT(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[:2])) && (d[9] == 9 || d[9] == 0) && check11(weigh(d, 3, 2, 7, 6, 5, 4, 3, 2), -1) == d[8]
}

func chAHV(s string) bool {
	d := digits(s)
	return (10-weigh(d, 1, 3, 1, 3, 1, 3, 1, 3, 1, 3, 1, 3)%10)%10 == d[12]
}

func trTCKN(s string) bool {
	d := digits(s)
	odd, even := d[0]+d[2]+d[4]+d[6]+d[8], d[1]+d[3]+d[5]+d[7]
	return ((odd*7-even)%10+10)%10 == d[9] && (odd+even+d[9])%10 == d[10]
}

func uaRNTRC(s string) bool {
	d := digits(s)
	return ((weigh(d, -1, 5, 7, 9, 4, 6, 10, 5, 7)%11)+11)%11%10 == d[9]
}

func ruINN(s string) bool {
	d := digits(s)
	return weigh(d, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8)%11%10 == d[10] && weigh(d, 3, 7, 2, 4, 10, 3, 5, 9, 4, 6, 8)%11%10 == d[11]
}

func ruSNILS(s string) bool {
	d := digits(s)
	return weigh(d, 9, 8, 7, 6, 5, 4, 3, 2, 1)%101%100 == num(d[9:])
}

func luhnOnly(s string) bool { return luhn(digits(s)) }

func zaID(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[4:6])) && d[10] < 3 && luhn(d)
}

func inAadhaar(s string) bool { return verhoeff(digits(s)) }

func cnRIC(s string) bool {
	d := digits(s[:17])
	sum := weigh(d, 7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2)
	y := num(d[6:10])
	return y >= 1900 && y < 2100 && day(num(d[10:12]), num(d[12:14])) && "10X98765432"[sum%11] == s[17]
}

func jpMyNumber(s string) bool {
	d := digits(s)
	r := weigh(d, 6, 5, 4, 3, 2, 7, 6, 5, 4, 3, 2) % 11
	if r <= 1 {
		return d[11] == 0
	}
	return 11-r == d[11]
}

func krRRN(s string) bool {
	d := digits(s)
	return day(num(d[2:4]), num(d[4:6])) && (11-weigh(d, 2, 3, 4, 5, 6, 7, 8, 9, 2, 3, 4, 5)%11)%10 == d[12]
}

func sgNRIC(s string) bool {
	sum := weigh(digits(s), 2, 7, 6, 5, 4, 3, 2)
	if s[0] == 'T' || s[0] == 'G' {
		sum += 4
	}
	if s[0] == 'S' || s[0] == 'T' {
		return "JZIHGFEDCBA"[sum%11] == s[8]
	}
	return "XWUTRQPNMLK"[sum%11] == s[8]
}

func myIC(s string) bool {
	d := digits(s)
	p := num(d[6:8])
	return day(num(d[2:4]), num(d[4:6])) && (p >= 1 && p <= 16 || p >= 21 && p <= 59 || p >= 71)
}

func idNIK(s string) bool {
	d := digits(s)
	return num(d[:2]) >= 11 && num(d[:2]) <= 97 && day(num(d[8:10]), num(d[6:8])%40) && num(d[12:]) != 0
}

func thPIN(s string) bool {
	d := digits(s)
	return (11-weigh(d, 13, 12, 11, 10, 9, 8, 7, 6, 5, 4, 3, 2)%11)%10 == d[12]
}

func hkID(s string) bool {
	s = strings.NewReplacer("(", "", ")", "").Replace(s)
	sum := 36 * 9
	if s[1] >= 'A' {
		sum, s = (int(s[0]-'A')+10)*9, s[1:]
	}
	sum += (int(s[0]-'A') + 10) * 8
	sum += weigh(digits(s[1:7]), 7, 6, 5, 4, 3, 2)
	last := 10
	if s[7] != 'A' {
		last = int(s[7] - '0')
	}
	return (sum+last)%11 == 0
}

func twID(s string) bool {
	code := strings.IndexByte("ABCDEFGHJKLMNPQRSTUVXYWZIO", s[0]) + 10
	return (code/10+code%10*9+weigh(digits(s[1:]), 8, 7, 6, 5, 4, 3, 2, 1, 1))%10 == 0
}

func auTFN(s string) bool {
	return weigh(digits(s), 1, 4, 3, 7, 5, 8, 6, 9, 10)%11 == 0
}

func auMedicare(s string) bool {
	d := digits(s)
	return weigh(d, 1, 3, 7, 9, 1, 3, 7, 9)%10 == d[8]
}

func nzIRD(s string) bool {
	d := digits(s)
	if len(d) == 8 {
		d = append([]int{0}, d...)
	}
	c := check11(weigh(d, 3, 2, 7, 6, 5, 4, 3, 2), 10)
	if c == 10 {
		c = check11(weigh(d, 7, 4, 3, 2, 5, 2, 7, 6), 10)
	}
	return num(d) >= 10_000_000 && num(d) <= 150_000_000 && c == d[8]
}

func nzNHI(s string) bool {
	sum := 0
	for i := range 3 {
		sum += (strings.IndexByte("ABCDEFGHJKLMNPQRSTUVWXYZ", s[i]) + 1) * (7 - i)
	}
	d := digits(s[3:])
	sum += weigh(d, 4, 3, 2)
	return sum%11 != 0 && (11-sum%11)%10 == d[3]
}

func egID(s string) bool {
	d := digits(s)
	g := num(d[7:9])
	return day(num(d[3:5]), num(d[5:7])) && (g >= 1 && g <= 35 || g == 88)
}

func aeID(s string) bool {
	d := digits(s)
	return num(d[3:7]) >= 1900 && num(d[3:7]) < 2100 && luhn(d)
}

func iban(s string) bool {
	s = squeeze(s)
	return ibanLength[s[:2]] == len(s) && mod97(s[4:]+s[:4]) == 1
}

func card(s string) bool {
	d := digits(s)
	p := num(d[:4])
	known := d[0] == 4 && (len(d) == 13 || len(d) == 16 || len(d) == 19) ||
		len(d) == 16 && (p >= 5100 && p < 5600 || p >= 2221 && p <= 2720 || p == 6011 || p >= 6440 && p < 6600 || p >= 3528 && p <= 3589 || p >= 6200 && p < 6300 || p >= 6060 && p <= 6089) ||
		len(d) == 15 && (p/100 == 34 || p/100 == 37) ||
		len(d) == 14 && (p >= 3000 && p <= 3059 || p/100 == 36 || p/100 == 38)
	return known && luhn(d)
}

// passport checks the second line of a passport's machine readable zone.
func passport(s string) bool {
	ok := func(from, to int) bool { return machine(s[from:to]) == int(s[to]-'0') }
	return s[10:13] != "UTO" && s[10:13] != "XXX" && ok(0, 9) && ok(13, 19) && ok(21, 27) && machine(s[0:10]+s[13:20]+s[21:43]) == int(s[43]-'0')
}
