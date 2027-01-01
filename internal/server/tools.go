package server

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jannes-dailidow/aida-mcp/internal/aida"
)

const minutesPerDay = 24 * 60

type tools struct {
	src Source
}

func addTools(s *mcp.Server, t tools) {
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_bookings",
		Description: "Get clock-ins and clock-outs per day, with target and actual times, absences and public holidays. Returns the last 7 days, or one whole month if month is given. Use get_balance for current balances.",
		Annotations: readOnly("Bookings"),
	}, t.bookings)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_balance",
		Description: "Get the current time account balances, such as flextime and today's target and actual time. For past days use get_bookings, for vacation days use get_vacation.",
		Annotations: readOnly("Time balances"),
	}, t.balance)
	mcp.AddTool(s, &mcp.Tool{
		Name:        "get_vacation",
		Description: "Get all accounts that AIDA keeps in days, which are normally the vacation accounts: entitlement, taken, planned, available and remaining. For the dates of taken vacation use get_bookings with a month.",
		Annotations: readOnly("Vacation"),
	}, t.vacation)
}

func readOnly(title string) *mcp.ToolAnnotations {
	return &mcp.ToolAnnotations{Title: title, ReadOnlyHint: true, OpenWorldHint: new(false)}
}

type bookingsInput struct {
	Month string `json:"month,omitempty" jsonschema:"month to read as YYYY-MM, for example 2030-05; leave out for the last 7 days"`
}

type bookingsOutput struct {
	Days []day `json:"days" jsonschema:"oldest first"`
}

type day struct {
	Date     string              `json:"date" jsonschema:"YYYY-MM-DD"`
	Weekday  string              `json:"weekday"`
	Bookings []booking           `json:"bookings,omitempty"`
	Accounts map[string]duration `json:"accounts,omitempty" jsonschema:"time accounts of this day by title"`
	Absences []absence           `json:"absences,omitempty" jsonschema:"reasons for absence and public holidays"`
	Anomaly  bool                `json:"anomaly,omitempty" jsonschema:"true if AIDA flags the day as needing attention, such as a missing booking"`
}

type booking struct {
	Time      string `json:"time" jsonschema:"local time as HH:MM"`
	Direction string `json:"direction" jsonschema:"arrival, departure, or other; see code"`
	Code      string `json:"code" jsonschema:"AIDA label: Ko = Kommen, Ge = Gehen, PA = a break starts and lasts until the next arrival"`
	Shift     string `json:"shift,omitempty" jsonschema:"previous_day or next_day if AIDA marks the booking so"`
}

type duration struct {
	Minutes int    `json:"minutes"`
	Hours   string `json:"hours" jsonschema:"the same value as H:MM"`
}

type absence struct {
	Text     string    `json:"text"`
	Duration *duration `json:"duration,omitempty"`
}

func (t tools) bookings(ctx context.Context, _ *mcp.CallToolRequest, in bookingsInput) (*mcp.CallToolResult, bookingsOutput, error) {
	days, err := t.loadDays(ctx, in.Month)
	if err != nil {
		return nil, bookingsOutput{}, err
	}
	out := bookingsOutput{make([]day, 0, len(days))}
	for _, d := range days {
		out.Days = append(out.Days, newDay(d))
	}
	return nil, out, nil
}

func (t tools) loadDays(ctx context.Context, month string) ([]aida.Day, error) {
	if month == "" {
		return t.src.RecentBookings(ctx)
	}
	m, err := time.Parse("2006-01", month)
	if err != nil {
		return nil, fmt.Errorf("month %q is not valid; use YYYY-MM, for example 2030-05", month)
	}
	return t.src.MonthBookings(ctx, m.Year(), m.Month())
}

func newDay(d aida.Day) day {
	out := day{Date: d.Date, Anomaly: d.Anomaly}
	if t, err := time.Parse("2006-01-02", d.Date); err == nil {
		out.Weekday = t.Weekday().String()
	}
	for _, b := range d.Bookings {
		out.Bookings = append(out.Bookings, booking{b.Time.Format("15:04"), string(b.Direction), b.Code, string(b.Shift)})
	}
	for _, a := range d.Accounts {
		if a.Unit != aida.UnitHours {
			continue
		}
		if out.Accounts == nil {
			out.Accounts = map[string]duration{}
		}
		title := a.Title
		for n := 2; ; n++ {
			if _, taken := out.Accounts[title]; !taken {
				break
			}
			title = fmt.Sprintf("%s (%d)", a.Title, n)
		}
		out.Accounts[title] = newDuration(a.Minutes)
	}
	for _, a := range d.Absences {
		entry := absence{a.Text, nil}
		if a.Minutes != nil {
			entry.Duration = new(newDuration(*a.Minutes))
		}
		out.Absences = append(out.Absences, entry)
	}
	return out
}

type balanceOutput struct {
	CalculatedAt string         `json:"calculated_at" jsonschema:"local time at which AIDA calculated the values"`
	Accounts     []hoursAccount `json:"accounts"`
}

type hoursAccount struct {
	Title   string `json:"title"`
	Date    string `json:"date" jsonschema:"day the value is for, as YYYY-MM-DD"`
	Minutes int    `json:"minutes" jsonschema:"negative if time is owed"`
	Hours   string `json:"hours" jsonschema:"the same value as H:MM"`
}

func (t tools) balance(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, balanceOutput, error) {
	accounts, err := t.src.Accounts(ctx)
	if err != nil {
		return nil, balanceOutput{}, err
	}
	out := balanceOutput{accounts.CalculatedAt, nil}
	for _, a := range accounts.Items {
		if a.Unit == aida.UnitHours {
			out.Accounts = append(out.Accounts, hoursAccount{a.Title, a.Date, a.Minutes, clock(a.Minutes)})
		}
	}
	if len(out.Accounts) == 0 {
		return nil, balanceOutput{}, errors.New("AIDA returned no time accounts for this user")
	}
	return nil, out, nil
}

type vacationOutput struct {
	CalculatedAt string        `json:"calculated_at" jsonschema:"local time at which AIDA calculated the values"`
	Accounts     []daysAccount `json:"accounts"`
}

type daysAccount struct {
	Title string  `json:"title"`
	Date  string  `json:"date" jsonschema:"day the value is for, as YYYY-MM-DD"`
	Days  float64 `json:"days"`
}

func (t tools) vacation(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, vacationOutput, error) {
	accounts, err := t.src.Accounts(ctx)
	if err != nil {
		return nil, vacationOutput{}, err
	}
	out := vacationOutput{accounts.CalculatedAt, nil}
	for _, a := range accounts.Items {
		if a.Unit == aida.UnitDays {
			out.Accounts = append(out.Accounts, daysAccount{a.Title, a.Date, float64(a.Minutes) / minutesPerDay})
		}
	}
	if len(out.Accounts) == 0 {
		return nil, vacationOutput{}, errors.New("AIDA returned no accounts in days for this user, so its vacation may be kept in hours; see get_balance")
	}
	return nil, out, nil
}

func newDuration(minutes int) duration {
	return duration{minutes, clock(minutes)}
}

// clock formats minutes as H:MM, with a leading minus if negative.
func clock(minutes int) string {
	sign := ""
	if minutes < 0 {
		sign, minutes = "-", -minutes
	}
	return fmt.Sprintf("%s%d:%02d", sign, minutes/60, minutes%60)
}
