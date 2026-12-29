# Personal data

The `personal-data` job looks in a project's files for data that is likely to be about real people, and names the laws on such data.

> It finds likely personal data in files. No scan proves that there is none, or that a project complies with a law, and nothing here is legal advice.

## What it does

`probaci config init` adds the job to the full tier:

```yaml
jobs:
  - name: personal-data
    kind: custom
    builtin: personal-data
    tiers: [full]
```

It reads each file of the run as the secret scan does: not a binary, not one over 64 MiB, not the files of a submodule. The log lists what it did not read. `probaci explain personal-data` says what to do about a finding.

A finding has the file, the first line, the kind, the country, how many lines have it and the laws. **It never has the value**: each letter and digit is a star, in the terminal, the JSON, the logs and the web UI. There is one finding for a kind in a file.

```text
data/customers.csv:2 us-ssn likely personal data: Social Security number of the United States (***-**-****) on 40 lines; laws on such data: HIPAA, FERPA, COPPA, CCPA
```

## Numbers

A number is reported when all of this is true:

- It has the form of its kind and stands alone, not inside a longer number, word, path or address.
- Its check digit is right, where the kind has one. Social Security, ITIN, National Insurance and CPR numbers, KRA PINs, Indian PANs, MyKad, NIK, Egyptian and Medicare (MBI) numbers and the Ghana Card have none that the scan checks; their form, and dates or reserved ranges in them, are checked.
- A word that names it is near: up to 64 bytes before it or 32 after it on the line, or in the name of its column. `patientSSN` and `patient_ssn` have the word `ssn`.
- It is no example: a run such as 123456, one digit repeated, or a number that its issuer or a payment company prints as a sample.

A bank account (IBAN), a codice fiscale, a CURP, an AHV number with dots, an Emirates ID with dashes and the machine readable zone of a passport need no word, because their form and check digits say what they are.

## Data files

In `.csv`, `.tsv`, `.json`, `.jsonl`, `.ndjson` and `.sql` files (`INSERT`, and `COPY` as PostgreSQL writes it) a column is judged by its name and its values.

| Column | Reported when |
|---|---|
| Email, telephone, date of birth, a person's name, street address, student number | at least 3 different values fit, and more than half of all |
| Health: diagnosis, medical record number, blood type and similar | the file also has people in it, by one of the columns above or a number |
| Origin, religion, politics, trade union, sexual orientation | the same |

Addresses at `example.com` and the like, 555 numbers, the numbers that Ofcom keeps for films, and names such as Jane Doe do not count. Two rows of made-up people in a test are not reported. Data that a generator made and that looks real is, because nothing tells them apart.

## Settings

```yaml
personal_data:
  regions: [EU, US, KE]
  exclude: ["tests/fixtures/generated/**"]
```

| Key | Meaning |
|---|---|
| `regions` | `EU` for its 27 members, or the codes in the table below. All of them when absent. Contact, health and card data is looked for whatever the regions are. |
| `exclude` | globs from the project root of files that are not read |

For one value, put `probaci:allow-personal-data` in a comment on the line above it or on its line. The guardrails report such a comment, a region that is taken out and a file that is left out, and a person approves it.

## When it finds something

1. Replace the data with made-up values.
2. The old values are still in git's history and in each clone. If they were pushed, treat them as disclosed and ask whoever answers for data protection in your organisation what has to follow.
3. If the value is nobody's, allow it as above.

## Countries and laws

The law named is the general one on personal data of the country that gives out the number. Whether it applies depends on who you are, where the people are and why you have the data.

| Code | Country | Numbers looked for | Law named |
|---|---|---|---|
| AE | United Arab Emirates | Emirates ID | Federal Decree-Law No. 45 of 2021 |
| AL | Albania | none of its own | Law No. 124/2024 |
| AR | Argentina | CUIL | Law 25.326 |
| AT | Austria | social insurance number | GDPR |
| AU | Australia | Tax File Number, Medicare number | Privacy Act 1988 |
| BE | Belgium | national number | GDPR |
| BG | Bulgaria | EGN | GDPR |
| BH | Bahrain | none of its own | Law No. 30 of 2018 |
| BR | Brazil | CPF | LGPD, Law No. 13.709 |
| CA | Canada | Social Insurance Number | PIPEDA |
| CH | Switzerland | AHV number | Federal Act on Data Protection |
| CL | Chile | RUT | Law No. 21,719 |
| CN | China | resident identity number | Personal Information Protection Law |
| CO | Colombia | none of its own | Law 1581 of 2012 |
| CR | Costa Rica | none of its own | Law 8968 |
| CY | Cyprus | none of its own | GDPR |
| CZ | Czechia | birth number | GDPR |
| DE | Germany | tax number | GDPR |
| DK | Denmark | CPR number | GDPR |
| EC | Ecuador | identity card | Organic Law on Personal Data Protection |
| EE | Estonia | isikukood | GDPR |
| EG | Egypt | national number | Law No. 151 of 2020 |
| ES | Spain | DNI or NIE | GDPR |
| FI | Finland | henkilötunnus | GDPR |
| FR | France | social security number (NIR) | GDPR |
| GB | United Kingdom | NHS number, National Insurance number | UK GDPR and Data Protection Act 2018 |
| GH | Ghana | Ghana Card | Data Protection Act, 2012 (Act 843) |
| GR | Greece | AMKA | GDPR |
| HK | Hong Kong | HKID | Personal Data (Privacy) Ordinance |
| HR | Croatia | OIB | GDPR |
| HU | Hungary | TAJ number, tax number | GDPR |
| ID | Indonesia | NIK | Law No. 27 of 2022 |
| IE | Ireland | PPS number | GDPR |
| IL | Israel | identity number | Protection of Privacy Law |
| IN | India | Aadhaar number, PAN | Digital Personal Data Protection Act, 2023 |
| IS | Iceland | kennitala | GDPR (EEA) |
| IT | Italy | codice fiscale | GDPR |
| JP | Japan | My Number | Act on the Protection of Personal Information |
| KE | Kenya | KRA PIN | Data Protection Act, 2019 |
| KR | South Korea | resident registration number | Personal Information Protection Act |
| LI | Liechtenstein | none of its own | GDPR (EEA) |
| LK | Sri Lanka | none of its own | Personal Data Protection Act |
| LT | Lithuania | asmens kodas | GDPR |
| LU | Luxembourg | national number | GDPR |
| LV | Latvia | personas kods | GDPR |
| MA | Morocco | none of its own | Law 09-08 |
| MT | Malta | none of its own | GDPR |
| MU | Mauritius | none of its own | Data Protection Act 2017 |
| MX | Mexico | CURP | Ley Federal de Protección de Datos Personales en Posesión de los Particulares |
| MY | Malaysia | MyKad number | Personal Data Protection Act 2010 |
| NG | Nigeria | none of its own | Nigeria Data Protection Act 2023 |
| NL | Netherlands | BSN | GDPR |
| NO | Norway | fødselsnummer | GDPR (EEA) |
| NZ | New Zealand | IRD number, NHI number | Privacy Act 2020 |
| PE | Peru | none of its own | Law 29733 |
| PH | Philippines | none of its own | Data Privacy Act of 2012 |
| PL | Poland | PESEL | GDPR |
| PT | Portugal | NIF | GDPR |
| QA | Qatar | none of its own | Law No. 13 of 2016 |
| RO | Romania | CNP | GDPR |
| RS | Serbia | JMBG | Law on Personal Data Protection |
| RU | Russia | INN, SNILS | Federal Law No. 152-FZ |
| RW | Rwanda | none of its own | Law No. 058/2021 |
| SA | Saudi Arabia | national ID or iqama | Personal Data Protection Law |
| SE | Sweden | personnummer | GDPR |
| SG | Singapore | NRIC or FIN | Personal Data Protection Act 2012 |
| SI | Slovenia | EMŠO | GDPR |
| SK | Slovakia | birth number | GDPR |
| TH | Thailand | identity number | Personal Data Protection Act |
| TR | Türkiye | T.C. kimlik number | Law No. 6698 |
| TW | Taiwan | national ID | Personal Data Protection Act |
| UA | Ukraine | taxpayer number | Law No. 2297-VI on Personal Data Protection |
| UG | Uganda | none of its own | Data Protection and Privacy Act, 2019 |
| US | United States | Social Security number, taxpayer number (ITIN), Medicare number (MBI) | see below |
| UY | Uruguay | identity card | Law 18.331 |
| VN | Vietnam | none of its own | Law No. 91/2025/QH15 |
| ZA | South Africa | identity number | POPIA, Act 4 of 2013 |
| ZM | Zambia | none of its own | Data Protection Act 2021 |

The laws of the United States go by the kind of data:

| Data | Laws named |
|---|---|
| Social Security and taxpayer numbers, passports | HIPAA, FERPA, COPPA, CCPA |
| Contact details, names, dates of birth | HIPAA, FERPA, COPPA, CCPA |
| Health, Medicare numbers | HIPAA, CCPA |
| Bank accounts and cards | GLBA, HIPAA, CCPA |
| Student numbers | FERPA |
| Origin, religion, politics, trade union, sexual orientation | CCPA |

Health data and the last row above are special categories under Art. 9 GDPR, and are named so.

## What it does not find

- A number without its word, or with the word on another line of a text file.
- Personal data in prose, pictures, PDF files, spreadsheets, archives and databases.
- Numbers of countries that are not in the table, or have none in it. Contact columns are still found there. More than 170 countries have a law on personal data.
- What is only in git's history. The job reads the files of the run.

---

[← Docs index](../../README.md#documentation)
