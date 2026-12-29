package personal

import (
	"regexp"
	"strings"
)

// A kind is an identifier. It is reported when its form and its check agree and, unless it
// says itself what it is, one of its words stands beside it.
type kind struct {
	id, what, place, about string
	form                   *regexp.Regexp
	check                  func(string) bool // nil when the number has no check
	words                  []string          // lower case matches any spelling, upper case only itself
}

func k(place, id, what, form string, check func(string) bool, words ...string) kind {
	return kind{id: strings.ToLower(place) + "-" + id, what: what, place: place, about: "id", form: regexp.MustCompile(form), check: check, words: words}
}

var kinds = []kind{
	k("US", "ssn", "Social Security number", `\d{3}([- ]?)\d{2}[- ]?\d{4}`, usSSN, "ssn", "social security", "social sec"),
	k("US", "itin", "taxpayer number (ITIN)", `9\d{2}[- ]?\d{2}[- ]?\d{4}`, usITIN, "itin", "taxpayer id"),
	{id: "us-mbi", what: "Medicare number (MBI)", place: "US", about: "health", form: regexp.MustCompile(`[1-9][AC-HJKMNP-RT-Y][0-9AC-HJKMNP-RT-Y]\d-?[AC-HJKMNP-RT-Y][0-9AC-HJKMNP-RT-Y]\d-?[AC-HJKMNP-RT-Y]{2}\d{2}`), words: []string{"mbi", "medicare", "beneficiary"}},
	k("CA", "sin", "Social Insurance Number", `[1-79]\d{2}[- ]?\d{3}[- ]?\d{3}`, luhnOnly, "SIN", "social insurance", "assurance sociale"),
	k("MX", "curp", "CURP", `[A-Z][AEIOUX][A-Z]{2}\d{6}[HMX][A-Z]{5}[0-9A-Z]\d`, mxCURP),
	k("BR", "cpf", "CPF", `\d{3}\.?\d{3}\.?\d{3}-?\d{2}`, brCPF, "cpf"),
	k("AR", "cuil", "CUIL", `2[0347]-?\d{8}-?\d`, arCUIL, "cuil", "cuit"),
	k("CL", "rut", "RUT", `\d{1,2}\.?\d{3}\.?\d{3}-[0-9Kk]`, clRUT, "rut", "RUN", "rol único", "rol unico"),
	k("EC", "ci", "identity card", `\d{9}-?\d`, ecCI, "cédula", "cedula"),
	k("UY", "ci", "identity card", `\d\.?\d{3}\.?\d{3}-?\d`, uyCI, "cédula", "cedula"),
	k("GB", "nhs", "NHS number", `[1-9]\d{2}[- ]?\d{3}[- ]?\d{4}`, gbNHS, "nhs"),
	k("GB", "nino", "National Insurance number", `[A-CEGHJ-PR-TW-Z][A-CEGHJ-NPR-TW-Z] ?\d{2} ?\d{2} ?\d{2} ?[A-D]`, gbNINO, "nino", "national insurance"),
	k("AT", "svnr", "social insurance number", `\d{4} ?\d{6}`, atSVNR, "svnr", "sozialversicherung", "sozialversicherungsnummer", "versicherungsnummer"),
	k("BE", "nn", "national number", `\d{2}[. ]?\d{2}[. ]?\d{2}[- ]?\d{3}[. -]?\d{2}`, beNN, "rijksregisternummer", "registre national", "rijksregister", "niss", "insz"),
	k("BG", "egn", "EGN", `\d{10}`, bgEGN, "egn", "егн"),
	k("HR", "oib", "OIB", `\d{11}`, func(s string) bool { return mod1110(digits(s)) }, "oib"),
	k("CZ", "rc", "birth number", `\d{6}/?\d{4}`, czRC, "rodné číslo", "rodne cislo", "rodné č"),
	k("SK", "rc", "birth number", `\d{6}/?\d{4}`, czRC, "rodné číslo", "rodne cislo", "rodné č"),
	k("DK", "cpr", "CPR number", `\d{6}-\d{4}`, dkCPR, "cpr", "personnummer"),
	k("EE", "ik", "isikukood", `[1-8]\d{10}`, baltic, "isikukood"),
	k("LT", "ak", "asmens kodas", `[1-8]\d{10}`, baltic, "asmens kodas", "asmens kod"),
	k("LV", "pk", "personas kods", `\d{6}-?[0-2]\d{4}`, lvPK, "personas kods", "personas kod"),
	k("FI", "hetu", "henkilötunnus", `\d{6}[-+A-FU-Y]\d{3}[0-9A-FHJ-NPR-Y]`, fiHETU, "hetu", "henkilötunnus", "sotu", "personbeteckning"),
	k("FR", "nir", "social security number (NIR)", `[12] ?\d{2} ?\d{2} ?(?:\d{2}|2[AB]) ?\d{3} ?\d{3} ?\d{2}`, frNIR, "nir", "sécurité sociale", "securite sociale", "numéro de sécu", "insee"),
	k("DE", "idnr", "tax number", `[1-9]\d ?\d{3} ?\d{3} ?\d{3}`, deIdNr, "steuer id", "steueridentifikationsnummer", "steuerid", "idnr", "steuerliche identifikationsnummer"),
	k("GR", "amka", "AMKA", `\d{11}`, grAMKA, "amka", "αμκα"),
	k("HU", "taj", "TAJ number", `\d{3}[- ]?\d{3}[- ]?\d{3}`, huTAJ, "taj", "taj szám"),
	k("HU", "tax", "tax number", `8\d{9}`, huTax, "adóazonosító", "adoazonosito"),
	k("IE", "pps", "PPS number", `\d{7}[A-W][A-IW]?`, iePPS, "pps", "ppsn", "personal public service"),
	k("IT", "cf", "codice fiscale", `[A-Z]{6}\d[0-9LMNPQRSTUV][A-EHLMPRST][0-7LMNPQRSTUV][0-9LMNPQRSTUV][A-Z][0-9LMNPQRSTUV]{3}[A-Z]`, itCF),
	k("LU", "id", "national number", `(?:19|20)\d{11}`, luID, "matricule", "cns", "numéro d'identification national"),
	k("NL", "bsn", "BSN", `\d{4}\.?\d{2}\.?\d{3}`, nlBSN, "bsn", "burgerservicenummer", "sofinummer"),
	k("PL", "pesel", "PESEL", `\d{11}`, plPESEL, "pesel"),
	k("PT", "nif", "NIF", `[123]\d{2} ?\d{3} ?\d{3}`, ptNIF, "nif", "contribuinte"),
	k("RO", "cnp", "CNP", `[1-8]\d{12}`, roCNP, "cnp", "cod numeric personal"),
	k("SI", "emso", "EMŠO", `\d{7}50\d{4}`, emso, "emšo", "emso"),
	k("ES", "dni", "DNI or NIE", `(?:\d{8}|[XYZ]-?\d{7})-?[A-HJ-NP-TV-Z]`, esDNI, "dni", "nie", "nif", "documento nacional"),
	k("SE", "pnr", "personnummer", `(?:19|20)?\d{6}[-+]?\d{4}`, sePNR, "personnummer", "personnr", "samordningsnummer"),
	k("NO", "fnr", "fødselsnummer", `\d{6} ?\d{5}`, noFNR, "fødselsnummer", "fodselsnummer", "fnr", "personnummer"),
	k("IS", "kt", "kennitala", `\d{6}-?\d{4}`, isKT, "kennitala"),
	k("CH", "ahv", "AHV number", `756\.\d{4}\.\d{4}\.\d{2}`, chAHV),
	k("CH", "ahv-plain", "AHV number", `756\d{10}`, chAHV, "ahv", "avs", "sozialversicherungsnummer"),
	k("RS", "jmbg", "JMBG", `\d{7}[7-9]\d{5}`, emso, "jmbg", "јмбг"),
	k("TR", "tckn", "T.C. kimlik number", `[1-9]\d{10}`, trTCKN, "kimlik", "tckn", "tckimlik"),
	k("UA", "rnokpp", "taxpayer number", `\d{10}`, uaRNTRC, "рнокпп", "rnokpp", "rntrc", "ідентифікаційний код"),
	k("RU", "inn", "INN", `\d{12}`, ruINN, "инн", "inn"),
	k("RU", "snils", "SNILS", `\d{3}-?\d{3}-?\d{3}[- ]?\d{2}`, ruSNILS, "снилс", "snils"),
	k("IL", "id", "identity number", `\d{9}`, luhnOnly, "teudat zehut", "תעודת זהות", "israeli id", "mispar zehut"),
	k("EG", "id", "national number", `[23]\d{13}`, egID, "national id", "الرقم القومي"),
	k("AE", "id", "Emirates ID", `784-\d{4}-\d{7}-\d`, aeID),
	k("AE", "id-plain", "Emirates ID", `784\d{12}`, aeID, "emirates id", "eid"),
	k("SA", "id", "national ID or iqama", `[12]\d{9}`, luhnOnly, "iqama", "saudi id", "national id", "رقم الهوية"),
	k("ZA", "id", "identity number", `\d{13}`, zaID, "id number", "identity number", "south african id", "rsa id"),
	k("KE", "pin", "KRA PIN", `A\d{9}[A-Z]`, nil, "kra", "kra pin"),
	k("GH", "card", "Ghana Card", `GHA-\d{9}-\d`, nil, "ghana card", "ghanacard", "nia"),
	k("IN", "aadhaar", "Aadhaar number", `[2-9]\d{3}[- ]?\d{4}[- ]?\d{4}`, inAadhaar, "aadhaar", "aadhar", "आधार", "uidai"),
	k("IN", "pan", "PAN", `[A-Z]{3}P[A-Z]\d{4}[A-Z]`, nil, "PAN", "permanent account"),
	k("CN", "id", "resident identity number", `[1-8]\d{16}[0-9X]`, cnRIC, "身份证", "身份證", "resident identity", "id card", "idcard", "shenfenzheng"),
	k("HK", "id", "HKID", `[A-Z]{1,2}\d{6}\([0-9A]\)`, hkID, "hkid", "身份證", "identity card", "id card"),
	k("TW", "id", "national ID", `[A-Z][12]\d{8}`, twID, "身分證", "身份證", "national id", "taiwan id"),
	k("JP", "mynumber", "My Number", `\d{4}[- ]?\d{4}[- ]?\d{4}`, jpMyNumber, "マイナンバー", "個人番号", "my number", "kojin bango"),
	k("KR", "rrn", "resident registration number", `\d{6}-[0-9]\d{6}`, krRRN, "주민등록번호", "주민번호", "rrn", "resident registration", "jumin"),
	k("SG", "nric", "NRIC or FIN", `[STFG]\d{7}[A-Z]`, sgNRIC, "nric", "FIN", "singpass", "uinfin"),
	k("MY", "nric", "MyKad number", `\d{6}-?\d{2}-?\d{4}`, myIC, "mykad", "nric", "kad pengenalan", "ic number"),
	k("ID", "nik", "NIK", `\d{16}`, idNIK, "nik", "ktp", "induk kependudukan"),
	k("TH", "id", "identity number", `[1-8]-?\d{4}-?\d{5}-?\d{2}-?\d`, thPIN, "thai id", "เลขประจำตัวประชาชน", "บัตรประชาชน", "citizen id"),
	k("AU", "tfn", "Tax File Number", `\d{3} ?\d{3} ?\d{3}`, auTFN, "TFN", "tax file"),
	{id: "au-medicare", what: "Medicare number", place: "AU", about: "health", form: regexp.MustCompile(`[2-6]\d{3} ?\d{5} ?\d`), check: auMedicare, words: []string{"medicare"}},
	k("NZ", "ird", "IRD number", `\d{2,3}-?\d{3}-?\d{3}`, nzIRD, "IRD", "inland revenue"),
	{id: "nz-nhi", what: "NHI number", place: "NZ", about: "health", form: regexp.MustCompile(`[A-HJ-NP-Z]{3}\d{4}`), check: nzNHI, words: []string{"nhi", "national health index"}},
	{id: "iban", what: "bank account (IBAN)", about: "money", form: regexp.MustCompile(`[A-Z]{2}\d{2}(?: ?[0-9A-Z]{4}){2,7}(?: ?[0-9A-Z]{1,3})?`), check: iban},
	{id: "card", what: "payment card number", about: "money", form: regexp.MustCompile(`\d(?:[- ]?\d){12,18}`), check: card, words: []string{"card", "cardnumber", "creditcard", "credit card", "debit", "visa", "mastercard", "amex", "PAN", "kreditkarte", "tarjeta", "carte bancaire", "kartennummer", "cc number", "ccnum"}},
	{id: "passport", what: "machine readable zone of a passport", about: "id", form: regexp.MustCompile(`[0-9A-Z<]{9}\d[A-Z<]{3}\d{7}[MFX<]\d{7}[0-9A-Z<]{14}[0-9<]\d`), check: passport},
}

// ibanLength is how long an account number is in the countries this scan names.
var ibanLength = map[string]int{
	"AT": 20, "BE": 16, "BG": 22, "HR": 21, "CY": 28, "CZ": 24, "DK": 18, "EE": 20, "FI": 18, "FR": 27, "DE": 22, "GR": 27, "HU": 28, "IE": 22, "IT": 27,
	"LV": 21, "LT": 20, "LU": 20, "MT": 31, "NL": 18, "PL": 28, "PT": 25, "RO": 24, "SK": 24, "SI": 19, "ES": 24, "SE": 24,
	"NO": 15, "IS": 26, "LI": 21, "GB": 22, "CH": 21, "RS": 22, "UA": 29, "TR": 26, "AL": 28, "BR": 29, "CR": 22, "MU": 30, "EG": 29,
	"AE": 23, "SA": 24, "BH": 22, "QA": 29, "IL": 23,
}

// specimens are numbers that their issuers or the makers of payment systems print as
// examples. Those with few different digits or a run such as 123456 need no entry.
var specimens = func() map[string]bool {
	out := map[string]bool{}
	for _, s := range strings.Fields(`078051120 219099999 1EG4TE5MK72 1EG4TE5MK73
378282246310005 371449635398431 6011000990139424 30569309025904 38520000023237 3566002020360505 6200000000000005 2223003122003222
AT611904300234573201 BE68539007547034 CH9300762011623852957 DE89370400440532013000 DK5000400440116243 ES9121000418450200051332 FR1420041010050500013M02606
GB29NWBK60161331926819 IE29AIBK93115212345678 IT60X0542811101000000123456 NL91ABNA0417164300 NO9386011117947 PL61109010140000071219812874 PT50000201231234567890154`) {
		out[s] = true
	}
	return out
}()

// specimen reports whether a value is an example rather than somebody's.
func specimen(s string) bool {
	s = squeeze(s)
	if specimens[s] || strings.Contains(s, "MUSTERMANN") || strings.Contains(s, "SPECIMEN") {
		return true
	}
	d := digits(s)
	seen := map[int]bool{}
	up, down, same := 1, 1, 1
	for i, x := range d {
		seen[x] = true
		if i == 0 {
			continue
		}
		step := func(run *int, ok bool) {
			if ok {
				*run++
			} else {
				*run = 1
			}
		}
		step(&up, x == (d[i-1]+1)%10)
		step(&down, d[i-1] == (x+1)%10)
		step(&same, x == d[i-1])
		if n := min(6, len(d)); n > 2 && (up >= n || down >= n || same >= n) {
			return true
		}
	}
	return len(d) >= 13 && len(seen) <= 4 || len(d) >= 8 && len(seen) <= 2
}

var separators = strings.NewReplacer(" ", "", "-", "", ".", "", "/", "", "(", "", ")", "")

func squeeze(s string) string { return separators.Replace(s) }
