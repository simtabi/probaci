package personal

import (
	"slices"
	"strings"
)

// EU stands for its 27 members in a list of regions.
const EU = "EU"

var members = strings.Fields("AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE")

const gdpr = "GDPR"

// country is a place whose law is named in a finding. The sources of the names are in
// docs/tools/personal-data.md.
type country struct{ name, law string }

var countries = map[string]country{
	"US": {"the United States", ""}, // its laws go by the kind of data, see usLaws
	"AT": {"Austria", gdpr}, "BE": {"Belgium", gdpr}, "BG": {"Bulgaria", gdpr}, "HR": {"Croatia", gdpr}, "CY": {"Cyprus", gdpr},
	"CZ": {"Czechia", gdpr}, "DK": {"Denmark", gdpr}, "EE": {"Estonia", gdpr}, "FI": {"Finland", gdpr}, "FR": {"France", gdpr},
	"DE": {"Germany", gdpr}, "GR": {"Greece", gdpr}, "HU": {"Hungary", gdpr}, "IE": {"Ireland", gdpr}, "IT": {"Italy", gdpr},
	"LV": {"Latvia", gdpr}, "LT": {"Lithuania", gdpr}, "LU": {"Luxembourg", gdpr}, "MT": {"Malta", gdpr}, "NL": {"the Netherlands", gdpr},
	"PL": {"Poland", gdpr}, "PT": {"Portugal", gdpr}, "RO": {"Romania", gdpr}, "SK": {"Slovakia", gdpr}, "SI": {"Slovenia", gdpr},
	"ES": {"Spain", gdpr}, "SE": {"Sweden", gdpr},
	"NO": {"Norway", gdpr + " (EEA)"}, "IS": {"Iceland", gdpr + " (EEA)"}, "LI": {"Liechtenstein", gdpr + " (EEA)"},
	"GB": {"the United Kingdom", "UK GDPR and Data Protection Act 2018"},
	"CH": {"Switzerland", "Federal Act on Data Protection"},
	"RS": {"Serbia", "Law on Personal Data Protection"},
	"UA": {"Ukraine", "Law No. 2297-VI on Personal Data Protection"},
	"RU": {"Russia", "Federal Law No. 152-FZ"},
	"TR": {"Türkiye", "Law No. 6698"},
	"AL": {"Albania", "Law No. 124/2024"},
	"BR": {"Brazil", "LGPD, Law No. 13.709"},
	"AR": {"Argentina", "Law 25.326"},
	"CL": {"Chile", "Law No. 21,719"},
	"CO": {"Colombia", "Law 1581 of 2012"},
	"CR": {"Costa Rica", "Law 8968"},
	"EC": {"Ecuador", "Organic Law on Personal Data Protection"},
	"MX": {"Mexico", "Ley Federal de Protección de Datos Personales en Posesión de los Particulares"},
	"PE": {"Peru", "Law 29733"},
	"UY": {"Uruguay", "Law 18.331"},
	"CA": {"Canada", "PIPEDA"},
	"ZA": {"South Africa", "POPIA, Act 4 of 2013"},
	"KE": {"Kenya", "Data Protection Act, 2019"},
	"NG": {"Nigeria", "Nigeria Data Protection Act 2023"},
	"GH": {"Ghana", "Data Protection Act, 2012 (Act 843)"},
	"UG": {"Uganda", "Data Protection and Privacy Act, 2019"},
	"RW": {"Rwanda", "Law No. 058/2021"},
	"ZM": {"Zambia", "Data Protection Act 2021"},
	"MU": {"Mauritius", "Data Protection Act 2017"},
	"MA": {"Morocco", "Law 09-08"},
	"EG": {"Egypt", "Law No. 151 of 2020"},
	"IN": {"India", "Digital Personal Data Protection Act, 2023"},
	"CN": {"China", "Personal Information Protection Law"},
	"HK": {"Hong Kong", "Personal Data (Privacy) Ordinance"},
	"TW": {"Taiwan", "Personal Data Protection Act"},
	"JP": {"Japan", "Act on the Protection of Personal Information"},
	"KR": {"South Korea", "Personal Information Protection Act"},
	"SG": {"Singapore", "Personal Data Protection Act 2012"},
	"MY": {"Malaysia", "Personal Data Protection Act 2010"},
	"TH": {"Thailand", "Personal Data Protection Act"},
	"ID": {"Indonesia", "Law No. 27 of 2022"},
	"PH": {"the Philippines", "Data Privacy Act of 2012"},
	"VN": {"Vietnam", "Law No. 91/2025/QH15"},
	"LK": {"Sri Lanka", "Personal Data Protection Act"},
	"AU": {"Australia", "Privacy Act 1988"},
	"NZ": {"New Zealand", "Privacy Act 2020"},
	"AE": {"the United Arab Emirates", "Federal Decree-Law No. 45 of 2021"},
	"SA": {"Saudi Arabia", "Personal Data Protection Law"},
	"BH": {"Bahrain", "Law No. 30 of 2018"},
	"QA": {"Qatar", "Law No. 13 of 2016"},
	"IL": {"Israel", "Protection of Privacy Law"},
}

// usLaws name what kind of data a law of the United States is about.
var usLaws = map[string][]string{
	"id":      {"HIPAA", "FERPA", "COPPA", "CCPA"},
	"health":  {"HIPAA", "CCPA"},
	"money":   {"GLBA", "HIPAA", "CCPA"},
	"student": {"FERPA"},
	"contact": {"HIPAA", "FERPA", "COPPA", "CCPA"},
	"special": {"CCPA"},
}

// Regions are the codes that a configuration may name.
func Regions() []string {
	out := []string{EU}
	for c := range countries {
		out = append(out, c)
	}
	slices.Sort(out)
	return out
}

// Known reports whether r is one of Regions.
func Known(r string) bool { return r == EU || countries[r].name != "" }

// selected spells out the regions asked for; none means all.
func selected(asked []string) map[string]bool {
	out := map[string]bool{}
	for _, r := range asked {
		if r == EU {
			for _, m := range members {
				out[m] = true
			}
			continue
		}
		out[r] = true
	}
	if len(asked) == 0 {
		for c := range countries {
			out[c] = true
		}
	}
	return out
}

// lawsOf names the laws that a kind of data falls under: those of its country, or for data
// without one, those of the regions asked for.
func lawsOf(place, about string, in map[string]bool) []string {
	if place != "" {
		if place == "US" {
			return usLaws[about]
		}
		return []string{countries[place].law}
	}
	var out []string
	if slices.ContainsFunc(append([]string{"NO", "IS", "LI"}, members...), func(m string) bool { return in[m] }) {
		law := gdpr
		if about == "health" || about == "special" {
			law += " Art. 9"
		}
		out = append(out, law)
	}
	if in["US"] {
		out = append(out, usLaws[about]...)
	}
	others := 0
	for c := range in {
		if l := countries[c].law; l != "" && !strings.HasPrefix(l, gdpr) {
			others++
			if len(in) <= 5 {
				out = append(out, l)
			}
		}
	}
	if others > 0 && len(in) > 5 {
		out = append(out, "the law of the country the person is in")
	}
	slices.Sort(out)
	return slices.Compact(out)
}
