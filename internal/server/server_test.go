package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jannes-dailidow/aida-mcp/internal/aida"
)

type fakeSource struct {
	days     []aida.Day
	accounts aida.Accounts
	err      error
	asked    string
}

// fakeSource implements Source
var _ Source = (*fakeSource)(nil)

func (f *fakeSource) RecentBookings(context.Context) ([]aida.Day, error) {
	f.asked = "recent"
	return f.days, f.err
}

func (f *fakeSource) MonthBookings(_ context.Context, year int, month time.Month) ([]aida.Day, error) {
	f.asked = time.Date(year, month, 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
	return f.days, f.err
}

func (f *fakeSource) Accounts(context.Context) (aida.Accounts, error) {
	return f.accounts, f.err
}

func testSource() *fakeSource {
	at := func(h, m int) time.Time { return time.Date(2030, 5, 6, h, m, 0, 0, time.UTC) }
	return &fakeSource{
		days: []aida.Day{{
			"2030-05-06",
			[]aida.Booking{{at(8, 5), aida.Arrival, "Ko", aida.ShiftNone}, {at(16, 30), aida.Departure, "Ge", aida.ShiftNext}},
			[]aida.Account{{"Saldo", "2030-05-06", aida.UnitHours, -65}, {"Urlaub", "2030-05-06", aida.UnitDays, 1440}},
			[]aida.Absence{{"Feiertag", new(468)}, {"Notiz", nil}},
			true,
		}},
		accounts: aida.Accounts{"2030-05-06T07:08:09", []aida.Account{
			{"Gleitzeit", "2030-05-06", aida.UnitHours, 754},
			{"Urlaub Rest", "2030-05-06", aida.UnitDays, 18000},
		}},
	}
}

func serve(t *testing.T, src Source) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(NewHandler(src, "test", slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)
	return srv
}

func connect(t *testing.T, src Source) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	s, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: serve(t, src).URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func call(t *testing.T, s *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func text(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) != 1 {
		t.Fatalf("content = %v, want one block", res.Content)
	}
	c, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content is %T, want text", res.Content[0])
	}
	return c.Text
}

func parse(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestToolList(t *testing.T) {
	res, err := connect(t, testSource()).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s is not marked read-only", tool.Name)
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s has no output schema", tool.Name)
		}
	}
	if got := strings.Join(names, " "); got != "get_balance get_bookings get_vacation" {
		t.Errorf("tools = %q", got)
	}
}

func TestToolResults(t *testing.T) {
	const days = `{"days":[{"date":"2030-05-06","weekday":"Monday",` +
		`"bookings":[{"time":"08:05","direction":"arrival","code":"Ko"},{"time":"16:30","direction":"departure","code":"Ge","shift":"next_day"}],` +
		`"accounts":{"Saldo":{"minutes":-65,"hours":"-1:05"}},` +
		`"absences":[{"text":"Feiertag","duration":{"minutes":468,"hours":"7:48"}},{"text":"Notiz"}],"anomaly":true}]}`
	tests := map[string]struct {
		tool  string
		args  map[string]any
		want  string
		asked string
	}{
		"recent":   {"get_bookings", nil, days, "recent"},
		"month":    {"get_bookings", map[string]any{"month": "2030-04"}, days, "2030-04"},
		"balance":  {"get_balance", nil, `{"calculated_at":"2030-05-06T07:08:09","accounts":[{"title":"Gleitzeit","date":"2030-05-06","minutes":754,"hours":"12:34"}]}`, ""},
		"vacation": {"get_vacation", nil, `{"calculated_at":"2030-05-06T07:08:09","accounts":[{"title":"Urlaub Rest","date":"2030-05-06","days":12.5}]}`, ""},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			src := testSource()
			res := call(t, connect(t, src), tt.tool, tt.args)
			if res.IsError {
				t.Fatalf("tool error: %s", text(t, res))
			}
			want := parse(t, tt.want)
			if got := text(t, res); !reflect.DeepEqual(parse(t, got), want) {
				t.Errorf("text\ngot  %s\nwant %s", got, tt.want)
			}
			structured, err := json.Marshal(res.StructuredContent)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(parse(t, string(structured)), want) {
				t.Errorf("structured content\ngot  %s\nwant %s", structured, tt.want)
			}
			if src.asked != tt.asked {
				t.Errorf("asked for %q, want %q", src.asked, tt.asked)
			}
		})
	}
}

func TestAccountsWithTheSameTitle(t *testing.T) {
	d := newDay(aida.Day{Date: "2030-05-06", Accounts: []aida.Account{
		{"Konto", "2030-05-06", aida.UnitHours, 1},
		{"Konto", "2030-05-06", aida.UnitHours, 2},
	}})
	if d.Accounts["Konto"].Minutes != 1 || d.Accounts["Konto (2)"].Minutes != 2 {
		t.Errorf("accounts = %v", d.Accounts)
	}
}

func TestForeignHostOnLoopback(t *testing.T) {
	srv := serve(t, testSource())
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "public.example"
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want %d", resp.StatusCode, http.StatusForbidden)
	}
}

func TestNoBookingsIsAnEmptyList(t *testing.T) {
	res := call(t, connect(t, &fakeSource{}), "get_bookings", nil)
	if got := text(t, res); res.IsError || got != `{"days":[]}` {
		t.Errorf("got %s, error %v", got, res.IsError)
	}
}

func TestToolErrors(t *testing.T) {
	broken := &fakeSource{err: errors.New("AIDA is down")}
	tests := map[string]struct {
		src  *fakeSource
		tool string
		args map[string]any
		want string
	}{
		"bad month":   {testSource(), "get_bookings", map[string]any{"month": "May"}, "use YYYY-MM"},
		"bookings":    {broken, "get_bookings", nil, "AIDA is down"},
		"balance":     {broken, "get_balance", nil, "AIDA is down"},
		"vacation":    {broken, "get_vacation", nil, "AIDA is down"},
		"no balance":  {&fakeSource{}, "get_balance", nil, "no time accounts"},
		"no vacation": {&fakeSource{}, "get_vacation", nil, "no accounts in days"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			res := call(t, connect(t, tt.src), tt.tool, tt.args)
			if got := text(t, res); !res.IsError || !strings.Contains(got, tt.want) {
				t.Errorf("got %q, error %v, want %q", got, res.IsError, tt.want)
			}
		})
	}
}

func TestOrigin(t *testing.T) {
	srv := serve(t, testSource())
	const list = `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for origin, want := range map[string]int{"": http.StatusOK, srv.URL: http.StatusOK, "https://evil.example": http.StatusForbidden} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/mcp", strings.NewReader(list))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("origin %q: status %d, want %d", origin, resp.StatusCode, want)
		}
		if want == http.StatusOK && !json.Valid(body) {
			t.Errorf("origin %q: body is not JSON: %s", origin, body)
		}
	}
}

func TestHealth(t *testing.T) {
	srv := serve(t, &fakeSource{err: errors.New("must not be asked")})
	resp, err := srv.Client().Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("status = %d", resp.StatusCode)
	}
}

func TestClock(t *testing.T) {
	for minutes, want := range map[int]string{0: "0:00", 5: "0:05", -5: "-0:05", 468: "7:48", -754: "-12:34", 6000: "100:00"} {
		if got := clock(minutes); got != want {
			t.Errorf("clock(%d) = %q, want %q", minutes, got, want)
		}
	}
}
