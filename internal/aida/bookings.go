package aida

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"time"
)

const (
	dateLayout = "2006-01-02"
	timeLayout = "2006-01-02T15:04:05"
)

// Day holds the records of one calendar day.
type Day struct {
	Date     string // YYYY-MM-DD
	Bookings []Booking
	Accounts []Account
	Absences []Absence
	Anomaly  bool
}

// Direction says what a [Booking] does to the presence of the user.
type Direction string

const (
	Arrival   Direction = "arrival"
	Departure Direction = "departure"
	Other     Direction = "other"
)

// Booking is one entry at the clock.
type Booking struct {
	Time      time.Time // wall time of the server, the zone means nothing
	Direction Direction
	Code      string // label in the web client, like Ko, Ge or PA
	Shift     Shift
}

// Shift marks a booking that the web client shows with < or >.
type Shift string

const (
	ShiftNone     Shift = ""
	ShiftPrevious Shift = "previous_day"
	ShiftNext     Shift = "next_day"
)

// Absence is a reason for absence or a public holiday.
type Absence struct {
	Text    string
	Minutes *int // nil if AIDA gives no value in hours
}

// RecentBookings reads the last seven days.
func (c *Client) RecentBookings(ctx context.Context) ([]Day, error) {
	var data dayRecords
	if err := c.read(ctx, "read bookings", "buchungen_7Tage", nil, &data); err != nil {
		return nil, err
	}
	days, err := data.days(nil)
	if err != nil {
		return nil, err
	}

	// this resource has the accounts of one day only, the months have them all
	accounts := map[string][]Account{}
	var loaded string
	for i, d := range days {
		if month := d.Date[:len("2006-01")]; month != loaded {
			t, err := time.Parse("2006-01", month)
			if err != nil {
				return nil, errors.New("read bookings: unexpected date format")
			}
			whole, err := c.MonthBookings(ctx, t.Year(), t.Month())
			if err != nil {
				return nil, err
			}
			for _, w := range whole {
				accounts[w.Date] = w.Accounts
			}
			loaded = month
		}
		days[i].Accounts = accounts[d.Date]
	}
	return days, nil
}

// MonthBookings reads one calendar month.
func (c *Client) MonthBookings(ctx context.Context, year int, month time.Month) ([]Day, error) {
	var data struct {
		dayRecords
		DailyAccValue []accountGroup `json:"dailyAccValue"`
	}
	query := url.Values{
		"requesttype": {"OWN"},
		"monat":       {fmt.Sprintf("%04d%02d", year, month)},
		"buch_korr":   {""},
		"korrektur":   {""},
		"konten":      {"true"},
	}
	if err := c.read(ctx, "read bookings", "buchungen_benutzer", query, &data); err != nil {
		return nil, err
	}
	return data.days(data.DailyAccValue)
}

// dayRecords is what both booking resources have in common.
type dayRecords struct {
	Bookings []struct {
		Date     string
		TypeInfo int
		Type     string
		Day      int `json:"day"`
	} `json:"bookings"`
	Symbols []struct {
		Date    string
		Anomaly bool `json:"anomaly"`
	} `json:"symbols"`
	ReasonsForAbsence []struct {
		Date  string
		Text  string `json:"text"`
		VType string `json:"vtype"`
		Value any    `json:"value"`
	} `json:"reasonsForAbsence"`
}

// days merges the records and account tables by date, oldest first.
func (r dayRecords) days(groups []accountGroup) ([]Day, error) {
	byDate := map[string]*Day{}
	day := func(date string) (*Day, error) {
		if _, err := time.Parse(dateLayout, date); err != nil {
			return nil, errors.New("read bookings: unexpected date format")
		}
		d, ok := byDate[date]
		if !ok {
			d = &Day{Date: date}
			byDate[date] = d
		}
		return d, nil
	}

	for _, b := range r.Bookings {
		t, err := time.Parse(timeLayout, b.Date)
		if err != nil {
			return nil, errors.New("read bookings: unexpected time format")
		}
		d, err := day(t.Format(dateLayout))
		if err != nil {
			return nil, err
		}
		direction, code := describe(b.TypeInfo, b.Type)
		d.Bookings = append(d.Bookings, Booking{t, direction, code, shift(b.Day)})
	}
	for _, s := range r.Symbols {
		d, err := day(s.Date)
		if err != nil {
			return nil, err
		}
		d.Anomaly = d.Anomaly || s.Anomaly
	}
	for _, a := range r.ReasonsForAbsence {
		d, err := day(a.Date)
		if err != nil {
			return nil, err
		}
		absence := Absence{a.Text, nil}
		if v, ok := a.Value.(float64); ok && a.VType == string(UnitHours) {
			absence.Minutes = new(int(math.Round(v)))
		}
		d.Absences = append(d.Absences, absence)
	}
	for _, g := range groups {
		for date := range g.Values {
			d, err := day(date)
			if err != nil {
				return nil, err
			}
			d.Accounts = append(d.Accounts, g.on(date)...)
		}
	}

	out := make([]Day, 0, len(byDate))
	for _, d := range byDate {
		slices.SortStableFunc(d.Bookings, func(a, b Booking) int { return a.Time.Compare(b.Time) })
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b Day) int { return cmp.Compare(a.Date, b.Date) })
	return out, nil
}

// describe maps a booking type the way the web client labels it.
func describe(typeInfo int, text string) (Direction, string) {
	switch typeInfo {
	case 0:
		return Other, text
	case 1:
		return Arrival, "Ko"
	case 2:
		return Departure, "Ge"
	case 3:
		return Arrival, "Kf"
	case 4:
		return Departure, "Gf"
	case 5:
		return Arrival, "Kü"
	case 6:
		return Departure, "Gü"
	case 99:
		return Other, "Aa"
	default:
		return Other, fmt.Sprintf("type %d", typeInfo)
	}
}

func shift(day int) Shift {
	switch day {
	case 1:
		return ShiftPrevious
	case 3:
		return ShiftNext
	default:
		return ShiftNone
	}
}
