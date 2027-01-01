package aida

import (
	"context"
	"maps"
	"math"
	"net/url"
	"slices"
)

// Unit says how to read the minutes of an [Account].
type Unit string

const (
	UnitHours Unit = "hours"
	UnitDays  Unit = "days" // a day is always 1440 minutes, whatever the working time
)

// Account is the value of one time account on one date. The title is configured
// by the company that runs AIDA.
type Account struct {
	Title   string
	Date    string // YYYY-MM-DD
	Unit    Unit
	Minutes int
}

// Accounts holds the current account values.
type Accounts struct {
	CalculatedAt string // wall time of the server, without zone
	Items        []Account
}

// Accounts reads the current balances, including vacation.
func (c *Client) Accounts(ctx context.Context) (Accounts, error) {
	var data struct {
		TimeOfValues string
		Accounts     []accountGroup
	}
	query := url.Values{"requesttype": {"OWN"}, "listenr": {"101"}, "ampel": {"true"}}
	if err := c.read(ctx, "read accounts", "konten_benutzer", query, &data); err != nil {
		return Accounts{}, err
	}
	var items []Account
	for _, g := range data.Accounts {
		if len(g.Values) > 0 {
			items = append(items, g.on(slices.Max(slices.Collect(maps.Keys(g.Values))))...)
		}
	}
	return Accounts{data.TimeOfValues, items}, nil
}

// accountGroup is a table: Title and Type describe the columns of every row in
// Values, which is keyed by date.
type accountGroup struct {
	Type   []string         `json:"type"`
	Title  []string         `json:"title"`
	Values map[string][]any `json:"values"`
}

// on returns the named hour and day accounts of one date.
func (g accountGroup) on(date string) []Account {
	var out []Account
	for i, v := range g.Values[date] {
		if i >= len(g.Title) || i >= len(g.Type) || g.Title[i] == "" {
			continue
		}
		unit := Unit(g.Type[i])
		minutes, ok := v.(float64)
		if !ok || (unit != UnitHours && unit != UnitDays) {
			continue
		}
		out = append(out, Account{g.Title[i], date, unit, int(math.Round(minutes))})
	}
	return out
}
