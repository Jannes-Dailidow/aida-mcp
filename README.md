# aida-mcp

An [MCP](https://modelcontextprotocol.io) server for AIDA ORGA Zeiterfassung. It gives an MCP client read access to
your own working time records: bookings, time balances and vacation.

It is unofficial. AIDA has no public API, so the server uses the same backend as the AIDA web client, which can change
with any AIDA update. Make sure you are allowed to access the system this way.

## Tools

| Tool | Returns |
| --- | --- |
| `get_bookings` | Clock-ins and clock-outs, daily time accounts, absences and public holidays, for the last 7 days or one month (`month`, as `YYYY-MM`) |
| `get_balance` | Current time accounts, such as flextime |
| `get_vacation` | Vacation accounts in days |

No tool books or changes anything. Before reading, the server asks AIDA to recalculate the accounts up to today, as the
web client does when it opens its dashboard. After that succeeds, it waits at least a minute before asking again.

Account titles are configured by the company that runs AIDA and are passed on as they are.

## Security

**The server does not authenticate its callers.** It logs in to AIDA with one account, and everyone who can reach it can
read that account's records. Only run it behind a reverse proxy that authenticates every request to `/mcp`, and do not
expose its port in any other way.

Once AIDA answers a login with anything but a session, the server does not log in again until it is restarted, so that a
wrong password cannot lock the account. Only server errors, a wrong address and network errors are tried again.

## Configuration

| Variable | Meaning |
| --- | --- |
| `AIDA_URL` | Address of AIDA, `https` only. If the server cannot find the version path itself, use the full address from the browser |
| `AIDA_USER` | Login name |
| `AIDA_PASSWORD` | Password |
| `AIDA_USER_AGENT` | User agent for requests to AIDA, `aida-mcp` by default |
| `LISTEN_ADDR` | Address to listen on, `127.0.0.1:8080` by default and `:8080` in the container |

Logins with a second factor or single sign-on are not supported.

## Running

As a binary, with the variables set:

```sh
go install github.com/jannes-dailidow/aida-mcp/cmd/aida-mcp@latest
aida-mcp
```

As a container, with the variables in `.env` (see [env.example](env.example)):

```sh
docker build -t aida-mcp .
docker run --env-file .env -p 127.0.0.1:8080:8080 aida-mcp
```

| Path | Purpose |
| --- | --- |
| `/mcp` | MCP over Streamable HTTP, stateless |
| `/healthz` | Liveness check, does not contact AIDA |

## Behind a reverse proxy

- If the proxy reaches the server through a loopback address, it must send a localhost `Host` header. Any other host is
  answered with 403, as protection against DNS rebinding.
- Browser requests from another origin are answered with 403.
- MCP clients cannot follow a redirect to a login page. The proxy must accept credentials that the client sends with
  every request, such as a fixed `Authorization` header. The OAuth sign-in of MCP is not supported.

## Development

`just check` formats, applies `go fix`, vets and tests. What is known about the backend is in [docs/aida-api.md](docs/aida-api.md).

## License

[MIT](LICENSE)
