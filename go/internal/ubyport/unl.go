package ubyport

import (
	"strings"
	"time"
	_ "time/tzdata" // Europe/Prague must load on a slim image

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
)

const unlFieldSep = "|"

// unlExportLayout is the export timestamp of record A, written as Czech local time.
const unlExportLayout = "2006.01.02 15:04:05"

// unlField makes one value safe for a UNL field: no separator or CR, LF as
// ", ", outer whitespace trimmed and cut to max characters.
func unlField(s string, max int) string {
	s = strings.ReplaceAll(s, unlFieldSep, "")
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.ReplaceAll(s, "\n", ", ")
	return truncRunes(strings.TrimSpace(s), max)
}

// unlDate turns a stored YYYY-MM-DD date into the UNL DD.MM.YYYY form; "" when
// the value is not a date.
func unlDate(s string) string {
	iso := parseISODate(s)
	if iso == "" {
		return ""
	}
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return ""
	}
	return t.Format("02.01.2006")
}

// unlStripSpaces removes every whitespace character, as the UNL document and
// visa numbers are written without spaces.
func unlStripSpaces(s string) string {
	return strings.Join(strings.Fields(s), "")
}

func unlExportTime(t time.Time) time.Time {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		return t.UTC()
	}
	return t.In(loc)
}

// BuildUNL writes the UbyPort "Příloha č. 3" UNL file for one stay: record A
// for the apartment, then one record U per non-Czech guest. The result is
// Windows-1250 with CRLF line ends; characters outside the code page become "?".
func BuildUNL(apt Apartment, res Reservation, guests []Guest, exportedAt time.Time) ([]byte, error) {
	var sb strings.Builder
	sb.WriteString(strings.Join([]string{
		"A", "2",
		unlField(apt.UbyIdub, 14),
		unlField(pyUpper(apt.UbyMark), 5),
		unlField(apt.UbyName, 35),
		unlField(apt.UbyContact, 50),
		unlField(apt.AddrOkres, 32),
		unlField(apt.AddrObec, 48),
		unlField(apt.AddrObecCast, 48),
		unlField(apt.AddrStreet, 48),
		unlField(pyUpper(apt.AddrHouseNo), 5),
		unlField(pyUpper(apt.AddrOrientNo), 4),
		unlField(normaliseZip(apt.AddrZip), 5),
		unlExportTime(exportedAt).Format(unlExportLayout),
		"", "",
	}, unlFieldSep))
	sb.WriteString("\r\n")

	for _, g := range guests {
		if strings.EqualFold(strings.TrimSpace(g.Nationality), "CZE") {
			continue
		}
		from := unlDate(g.StayFrom)
		if from == "" {
			from = unlDate(res.DateFrom)
		}
		to := unlDate(g.StayTo)
		if to == "" {
			to = unlDate(res.DateTo)
		}
		sb.WriteString(strings.Join([]string{
			"U",
			from,
			to,
			unlField(pyUpper(g.Surname), 50),
			unlField(pyUpper(g.FirstName), 24),
			"",
			unlDate(g.BirthDate),
			"", "",
			unlField(pyUpper(g.Nationality), 3),
			unlField(formatResidence(g), maxResidence),
			unlField(pyUpper(unlStripSpaces(g.DocNumber)), 30),
			unlField(pyUpper(unlStripSpaces(g.VisaNumber)), 15),
			unlField(g.Purpose, 2),
			"",
			unlField(g.Note, maxResidence),
		}, unlFieldSep))
		sb.WriteString("\r\n")
	}

	return encoding.ReplaceUnsupported(charmap.Windows1250.NewEncoder()).Bytes([]byte(sb.String()))
}
