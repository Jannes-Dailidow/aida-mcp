package server

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jannes-dailidow/aida-mcp/internal/aida"
)

const instructions = `Reads the working time records of one employee from AIDA ORGA Zeiterfassung. Nothing can be booked or changed.
Account titles come from AIDA and are usually German: Soll = target time, Ist = actual time, Saldo = difference between the two. Other titles are chosen by the company.`

// Source is where the tools get their data.
type Source interface {
	RecentBookings(ctx context.Context) ([]aida.Day, error)
	MonthBookings(ctx context.Context, year int, month time.Month) ([]aida.Day, error)
	Accounts(ctx context.Context) (aida.Accounts, error)
}

// aida.Client implements Source
var _ Source = (*aida.Client)(nil)

// NewHandler serves the tools under /mcp and a liveness check under /healthz.
func NewHandler(src Source, version string, log *slog.Logger) http.Handler {
	s := mcp.NewServer(
		&mcp.Implementation{Name: "aida-mcp", Title: "AIDA Zeiterfassung", Version: version},
		&mcp.ServerOptions{Instructions: instructions, Logger: log},
	)
	addTools(s, tools{src})

	streamable := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, PropagateRequestCancellation: true, Logger: log},
	)
	mux := http.NewServeMux()
	mux.Handle("/mcp", http.NewCrossOriginProtection().Handler(streamable))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
}
