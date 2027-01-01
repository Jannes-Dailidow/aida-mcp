package aida

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testUser     = "4711"
	testPassword = "not-a-real-password"
	apiPath      = "/rs/de.aidaorga.aida.ewas."
)

// fakeAIDA is a minimal backend. The zero behaviour is a working server.
type fakeAIDA struct {
	*httptest.Server
	mu sync.Mutex

	version     string
	hideVersion bool
	loginStatus int    // answer to logins if set
	loginData   string // Data of a login if set
	recalcReply string
	replies     map[string]string // by resource name, whole body

	sessions int
	valid    string
	calls    []string
	queries  map[string]string
	agents   map[string]bool
}

func newFake(t *testing.T) *fakeAIDA {
	t.Helper()
	f := &fakeAIDA{
		version:     "01.02.03",
		recalcReply: `while(1);{"Data":{}}`,
		replies:     map[string]string{"konten_benutzer": `while(1);{"Data":{}}`},
		queries:     map[string]string{},
		agents:      map[string]bool{},
	}
	f.Server = httptest.NewTLSServer(f)
	t.Cleanup(f.Close)
	return f
}

// fakeAIDA implements http.Handler
var _ http.Handler = (*fakeAIDA)(nil)

func (f *fakeAIDA) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.agents[r.UserAgent()] = true
	if !f.hideVersion {
		w.Header().Set(headerVersion, f.version)
	}
	if r.URL.Path == "/" {
		f.calls = append(f.calls, "root")
		return
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/"+f.version+apiPath)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if path == "central/sessions/" && r.Method == http.MethodPost {
		f.login(w, r)
		return
	}
	cookie, err := r.Cookie("ClientID")
	if r.Header.Get(headerSession) != f.valid || f.valid == "" || err != nil || cookie.Value != "client of "+f.valid {
		f.calls = append(f.calls, "denied")
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case path == "central/sessions/"+f.valid && r.Method == http.MethodDelete:
		f.calls = append(f.calls, "logout")
		f.valid = ""
	case path == "taims/rpc" && r.Method == http.MethodPost:
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"__knopf":"RechneBisHeute"}` {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.calls = append(f.calls, "recalc")
		fmt.Fprint(w, f.recalcReply)
	default:
		name := strings.TrimPrefix(path, "taims/rpc/")
		body, ok := f.replies[name+r.URL.Query().Get("monat")]
		if !ok {
			body, ok = f.replies[name]
		}
		if !ok || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		f.calls = append(f.calls, name)
		f.queries[name] = r.URL.RawQuery
		fmt.Fprint(w, body)
	}
}

func (f *fakeAIDA) login(w http.ResponseWriter, r *http.Request) {
	f.calls = append(f.calls, "login")
	var c struct{ PrincipalName, Password string }
	if err := json.NewDecoder(r.Body).Decode(&c); err != nil || c.PrincipalName != testUser || c.Password != testPassword {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if f.loginStatus != 0 {
		w.WriteHeader(f.loginStatus)
		return
	}
	if f.loginData != "" {
		fmt.Fprintf(w, `while(1);{"Data":%s}`, f.loginData)
		return
	}
	f.sessions++
	f.valid = fmt.Sprintf("session-%d", f.sessions)
	http.SetCookie(w, &http.Cookie{Name: "ClientID", Value: "client of " + f.valid, Path: "/", Secure: true, HttpOnly: true})
	fmt.Fprintf(w, `while(1);{"Data":{"sessionId":%q}}`, f.valid)
}

func (f *fakeAIDA) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
}

// took returns the calls since the last time it was asked.
func (f *fakeAIDA) took() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := strings.Join(f.calls, " ")
	f.calls = nil
	return s
}

func (f *fakeAIDA) client(t *testing.T, path string) *Client {
	t.Helper()
	c, err := New(Config{f.URL + path, testUser, testPassword, ""}, f.Client(), slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantCalls(t *testing.T, f *fakeAIDA, want string) {
	t.Helper()
	if got := f.took(); got != want {
		t.Errorf("calls = %q, want %q", got, want)
	}
}

func TestSessionIsReusedAndRecalculationThrottled(t *testing.T) {
	f := newFake(t)
	c := f.client(t, "")
	now := time.Now()
	c.now = func() time.Time { return now }

	for range 2 {
		if _, err := c.Accounts(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	wantCalls(t, f, "root login recalc konten_benutzer konten_benutzer")

	now = now.Add(recalcInterval)
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "recalc konten_benutzer")

	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "logout")
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "")
}

func TestUserAgent(t *testing.T) {
	for configured, want := range map[string]string{"": "aida-mcp", "custom/1.0": "custom/1.0"} {
		f := newFake(t)
		c, err := New(Config{f.URL, testUser, testPassword, configured}, f.Client(), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Accounts(t.Context()); err != nil {
			t.Fatal(err)
		}
		if want := map[string]bool{want: true}; !reflect.DeepEqual(f.agents, want) {
			t.Errorf("user agents = %v, want %v", f.agents, want)
		}
	}
}

func TestExpiredSessionLogsInAgain(t *testing.T) {
	f := newFake(t)
	c := f.client(t, "")
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.took()
	f.set(func() { f.valid = "" })
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "denied login konten_benutzer")
}

func TestVersionChangeIsFollowed(t *testing.T) {
	for _, path := range []string{"", "/01.02.03/de.aidaorga.aida.ewas.central/"} {
		f := newFake(t)
		c := f.client(t, path)
		if _, err := c.Accounts(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.took()
		f.set(func() { f.version, f.valid = "01.02.04", "" })
		if _, err := c.Accounts(t.Context()); err != nil {
			t.Fatal(err)
		}
		wantCalls(t, f, "root login konten_benutzer")
	}
}

func TestPinnedVersionSkipsLookup(t *testing.T) {
	f := newFake(t)
	if _, err := f.client(t, "/01.02.03/").Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "login recalc konten_benutzer")
}

func TestOutdatedPinnedVersionIsLookedUp(t *testing.T) {
	f := newFake(t)
	if _, err := f.client(t, "/01.02.00/").Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	wantCalls(t, f, "root login recalc konten_benutzer")
}

func TestMissingResourceKeepsTheSession(t *testing.T) {
	f := newFake(t)
	delete(f.replies, "konten_benutzer")
	c := f.client(t, "")
	for range 2 {
		if _, err := c.Accounts(t.Context()); !hasStatus(err, http.StatusNotFound) {
			t.Errorf("err = %v, want status 404", err)
		}
	}
	wantCalls(t, f, "root login recalc root root")
}

func TestFailedLookupKeepsThePinnedVersion(t *testing.T) {
	f := newFake(t)
	c := f.client(t, "/01.02.03/")
	reply := f.replies["konten_benutzer"]
	f.set(func() { f.hideVersion = true; delete(f.replies, "konten_benutzer") })
	if _, err := c.Accounts(t.Context()); !hasStatus(err, http.StatusNotFound) {
		t.Errorf("err = %v, want status 404", err)
	}
	f.set(func() { f.replies["konten_benutzer"] = reply })
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Error(err)
	}
}

func TestLookupDuringOutage(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	_, err := (&fakeAIDA{Server: srv}).client(t, "").Accounts(t.Context())
	if !hasStatus(err, http.StatusServiceUnavailable) {
		t.Errorf("err = %v, want status 503", err)
	}
}

func TestSecondDenialIsReported(t *testing.T) {
	f := newFake(t)
	f.loginData = `{"sessionId":"never valid"}`
	if _, err := f.client(t, "").Accounts(t.Context()); !hasStatus(err, http.StatusUnauthorized) {
		t.Errorf("err = %v, want status 401", err)
	}
	wantCalls(t, f, "root login denied login denied")
}

func TestUnknownVersion(t *testing.T) {
	f := newFake(t)
	f.version = "../evil"
	if _, err := f.client(t, "").Accounts(t.Context()); !errors.Is(err, ErrNoVersion) {
		t.Errorf("err = %v, want %v", err, ErrNoVersion)
	}
}

func TestVersionFromRedirect(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/07.08/start/", http.StatusFound)
		}
	}))
	t.Cleanup(srv.Close)
	c := (&fakeAIDA{Server: srv}).client(t, "")
	if err := c.locate(t.Context()); err != nil {
		t.Fatal(err)
	}
	if want := srv.URL + "/07.08"; c.root.String() != want {
		t.Errorf("root = %s, want %s", c.root, want)
	}
}

func TestRefusedLoginIsNotRepeated(t *testing.T) {
	tests := map[string]struct {
		status int
		data   string
		want   error
	}{
		"unauthorized":     {http.StatusUnauthorized, "", ErrLoginRejected},
		"forbidden":        {http.StatusForbidden, "", ErrLoginRejected},
		"conflict":         {http.StatusConflict, "", ErrLoginRejected},
		"too many":         {http.StatusTooManyRequests, "", ErrLoginRejected},
		"no session":       {0, `{}`, ErrLoginRejected},
		"error in body":    {0, `{"Fehler":true,"Text":"x"}`, ErrLoginRejected},
		"unknown format":   {0, `[1]`, ErrLoginRejected},
		"expired password": {0, `{"sessionId":"x","passwordExpired":true}`, ErrPasswordExpired},
		"two factor":       {0, `{"sessionId":"x","twoFaRequired":true}`, ErrTwoFactor},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			f := newFake(t)
			f.loginStatus, f.loginData = tt.status, tt.data
			c := f.client(t, "")
			for range 3 {
				if _, err := c.Accounts(t.Context()); !errors.Is(err, tt.want) {
					t.Errorf("err = %v, want %v", err, tt.want)
				}
			}
			wantCalls(t, f, "root login")
		})
	}
}

func TestServerErrorAtLoginIsRetriedLater(t *testing.T) {
	f := newFake(t)
	f.loginStatus = http.StatusServiceUnavailable
	c := f.client(t, "")
	if _, err := c.Accounts(t.Context()); err == nil {
		t.Fatal("want an error")
	}
	f.set(func() { f.loginStatus = 0 })
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func TestFailedRecalculationStopsTheRead(t *testing.T) {
	f := newFake(t)
	f.recalcReply = `while(1);{"Data":{"Fehler":true,"Text":"gesperrt"}}`
	c := f.client(t, "")
	_, err := c.Accounts(t.Context())
	if err == nil || !strings.Contains(err.Error(), "gesperrt") {
		t.Errorf("err = %v, want the text from AIDA", err)
	}
	wantCalls(t, f, "root login recalc")
}

func TestParallelReadsShareOneLogin(t *testing.T) {
	f := newFake(t)
	c := f.client(t, "")
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if _, err := c.Accounts(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	calls := f.took()
	if strings.Count(calls, "login") != 1 || strings.Count(calls, "recalc") != 1 || strings.Count(calls, "konten") != 10 {
		t.Errorf("calls = %q", calls)
	}
}

func TestWaitingReadCanBeCancelled(t *testing.T) {
	f := newFake(t)
	c := f.client(t, "")
	c.sem <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Accounts(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want %v", err, context.Canceled)
	}
}

func TestRedirectToAnotherHostIsRefused(t *testing.T) {
	other := newFake(t)
	srv := httptest.NewTLSServer(http.RedirectHandler(other.URL, http.StatusTemporaryRedirect))
	t.Cleanup(srv.Close)
	c := (&fakeAIDA{Server: srv}).client(t, "/01.02.03/")
	if _, err := c.Accounts(t.Context()); err == nil {
		t.Error("want an error")
	}
	wantCalls(t, other, "")
}

func TestAddressErrorHidesPassword(t *testing.T) {
	_, err := New(Config{"https://u:geheim%zz@aida.example", "u", "p", ""}, http.DefaultClient, slog.New(slog.DiscardHandler))
	if err == nil || strings.Contains(err.Error(), "geheim") {
		t.Errorf("err = %v, want one without the password", err)
	}
}

func TestRedirectToPlainHTTPIsRefused(t *testing.T) {
	from := httptest.NewRequest(http.MethodGet, "https://aida.example/", nil)
	to := httptest.NewRequest(http.MethodGet, "http://aida.example/", nil)
	if sameHostOnly(to, []*http.Request{from}) == nil {
		t.Error("want an error")
	}
}

func TestErrorsAndLogsHideSecrets(t *testing.T) {
	f := newFake(t)
	c := f.client(t, "")
	var logs bytes.Buffer
	c.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.set(func() { f.valid = "" })
	if _, err := c.Accounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	session := c.session
	f.Server.Close()
	err := c.Close(t.Context())
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), session) {
		t.Errorf("error leaks the session: %v", err)
	}
	if logs.Len() == 0 {
		t.Error("nothing was logged")
	}
	for _, secret := range []string{"session-", testPassword} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("log leaks %q:\n%s", secret, logs.String())
		}
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	for _, cfg := range []Config{
		{"", "u", "p", ""},
		{"http://aida.example", "u", "p", ""},
		{"aida.example", "u", "p", ""},
		{"https://u:p@aida.example", "u", "p", ""},
		{"https://aida.example", "", "p", ""},
		{"https://aida.example", "u", "", ""},
	} {
		if _, err := New(cfg, http.DefaultClient, slog.New(slog.DiscardHandler)); err == nil {
			t.Errorf("New(%+v) = nil error", cfg)
		}
	}
}

func TestAccounts(t *testing.T) {
	f := newFake(t)
	f.replies["konten_benutzer"] = `while(1);{"Data":{"TimeOfValues":"2030-05-06T07:08:09","Accounts":[
		{"type":["hours","","localdate","hours"],"title":["Gleitzeit","","Start","Leer"],"values":{"2030-05-05":[1,"","",null],"2030-05-06":[-90,"","2030-01-01",null]}},
		{"type":["days"],"title":["Urlaub Rest"],"values":{"2030-05-06":[18000]}},
		{"values":{}},
		{"values":{"2030-05-06":[5]}}]}}`
	got, err := f.client(t, "").Accounts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := Accounts{"2030-05-06T07:08:09", []Account{
		{"Gleitzeit", "2030-05-06", UnitHours, -90},
		{"Urlaub Rest", "2030-05-06", UnitDays, 18000},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if q := f.queries["konten_benutzer"]; q != "ampel=true&listenr=101&requesttype=OWN" {
		t.Errorf("query = %q", q)
	}
}

const testRecords = `"bookings":[
	{"Date":"2030-05-06T16:30:00","TypeInfo":2,"day":2},
	{"Date":"2030-05-06T08:00:00","TypeInfo":1,"day":2},
	{"Date":"2030-05-06T12:00:00","TypeInfo":0,"Type":"PA","day":2},
	{"Date":"2030-05-07T00:30:00","TypeInfo":4,"day":1}],
	"symbols":[{"Date":"2030-05-06","anomaly":true},{"Date":"2030-05-06","anomaly":false}],
	"reasonsForAbsence":[{"Date":"2030-05-08","text":"Urlaub","vtype":"hours","value":468},{"Date":"2030-05-08","text":"Notiz","vtype":"text","value":"x"}]`

const testDaily = `{"type":["hours",""],"title":["Soll",""],"values":{"2030-05-06":[468,""]}}`

func wantDays() []Day {
	at := func(d, h, m int) time.Time { return time.Date(2030, 5, d, h, m, 0, 0, time.UTC) }
	return []Day{
		{"2030-05-06", []Booking{
			{at(6, 8, 0), Arrival, "Ko", ShiftNone},
			{at(6, 12, 0), Other, "PA", ShiftNone},
			{at(6, 16, 30), Departure, "Ge", ShiftNone},
		}, []Account{{"Soll", "2030-05-06", UnitHours, 468}}, nil, true},
		{"2030-05-07", []Booking{{at(7, 0, 30), Departure, "Gf", ShiftPrevious}}, nil, nil, false},
		{"2030-05-08", nil, nil, []Absence{{"Urlaub", new(468)}, {"Notiz", nil}}, false},
	}
}

func TestRecentBookings(t *testing.T) {
	f := newFake(t)
	f.replies["buchungen_7Tage"] = `while(1);{"Data":{` + testRecords + `}}`
	f.replies["buchungen_benutzer203005"] = `while(1);{"Data":{"dailyAccValue":[` + testDaily + `]}}`
	got, err := f.client(t, "").RecentBookings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if want := wantDays(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestRecentBookingsAcrossMonths(t *testing.T) {
	f := newFake(t)
	month := func(date string, minutes int) string {
		return fmt.Sprintf(`while(1);{"Data":{"dailyAccValue":[{"type":["hours"],"title":["Soll"],"values":{%q:[%d],"2030-01-01":[1]}}]}}`, date, minutes)
	}
	f.replies["buchungen_7Tage"] = `while(1);{"Data":{"symbols":[{"Date":"2030-04-30"},{"Date":"2030-05-01"},{"Date":"2030-05-02"}]}}`
	f.replies["buchungen_benutzer203004"] = month("2030-04-30", 10)
	f.replies["buchungen_benutzer203005"] = month("2030-05-01", 20)
	got, err := f.client(t, "").RecentBookings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := []Day{
		{"2030-04-30", nil, []Account{{"Soll", "2030-04-30", UnitHours, 10}}, nil, false},
		{"2030-05-01", nil, []Account{{"Soll", "2030-05-01", UnitHours, 20}}, nil, false},
		{"2030-05-02", nil, nil, nil, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	wantCalls(t, f, "root login recalc buchungen_7Tage buchungen_benutzer buchungen_benutzer")
}

func TestMonthBookings(t *testing.T) {
	f := newFake(t)
	f.replies["buchungen_benutzer"] = `while(1);{"Data":{` + testRecords + `,"dailyAccValue":[` + testDaily + `]}}`
	got, err := f.client(t, "").MonthBookings(t.Context(), 2030, time.May)
	if err != nil {
		t.Fatal(err)
	}
	if want := wantDays(); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if q := f.queries["buchungen_benutzer"]; q != "buch_korr=&konten=true&korrektur=&monat=203005&requesttype=OWN" {
		t.Errorf("query = %q", q)
	}
}

func TestDecode(t *testing.T) {
	type data struct{ Title string }
	tests := map[string]struct {
		body    string
		want    string
		wantErr bool
	}{
		"prefix":       {`while(1);{"Data":{"Title":"a"}}`, "a", false},
		"no prefix":    {`{"Data":{"Title":"a"}}`, "a", false},
		"utf-8":        {`while(1);{"Data":{"Title":"Überstunden"}}`, "Überstunden", false},
		"latin-1":      {"while(1);{\"Data\":{\"Title\":\"\xdcberstunden\"}}", "Überstunden", false},
		"html":         {`<html>`, "", true},
		"no data":      {`while(1);{}`, "", true},
		"wrong type":   {`while(1);{"Data":{"Title":1}}`, "", true},
		"failure":      {`while(1);{"Data":{"Fehler":1,"Text":"x"}}`, "", true},
		"failure null": {`while(1);{"Data":{"Fehler":null,"Title":"a"}}`, "a", false},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			var got data
			err := decode("test", []byte(tt.body), &got)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, want error %v", err, tt.wantErr)
			}
			if err == nil && got.Title != tt.want {
				t.Errorf("got %q, want %q", got.Title, tt.want)
			}
		})
	}
}
