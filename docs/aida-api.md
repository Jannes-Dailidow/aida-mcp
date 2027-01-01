# The AIDA backend

The JSON backend of the AIDA web client has no public documentation. These notes come from the web client's own code and
traffic, and from `scripts/aida.ts` in
[AIDA-ORGA-Browser-Extension](https://github.com/macmoritz/AIDA-ORGA-Browser-Extension) (commit `007dfd7`).

## Addresses

`https://<host>/<version>/rs/<module>/...`, for example with the version `01.02.03`. The version changes with AIDA
updates. Responses carry it in the `x-context-root` header, also at the host root.

| Module | Purpose |
| --- | --- |
| `de.aidaorga.aida.ewas.central` | Login, sessions, translations |
| `de.aidaorga.aida.ewas.taims` | Working time records, under `/rpc` |

## Responses

JSON with the prefix `while(1);`. The payload is in `Data`. Failed calls can answer with status 200 and set `Data.Fehler`
and `Data.Text`.

## Session

- Login: `POST .../ewas.central/sessions/` with `{"principalName": "...", "password": "..."}`. `Data` has `sessionId`,
  `passwordExpired` and `twoFaRequired`. The response sets the cookie `ClientID`.
- Further requests send the session ID in `X-EWAS-SESSIONID` and the cookie. Without the cookie, AIDA answers 401.
- Logout: `DELETE .../ewas.central/sessions/<sessionId>`.
- The web client treats 401 as "login required".

## Requests

All below `.../ewas.taims/rpc`. `requesttype=OWN` limits the answer to the user's own records.

| Purpose | Request |
| --- | --- |
| Recalculate the accounts up to today | `POST` with `{"__knopf": "RechneBisHeute"}` |
| Last 7 days | `GET /buchungen_7Tage` |
| One month | `GET /buchungen_benutzer?requesttype=OWN&monat=YYYYMM&buch_korr=&korrektur=&konten=true` |
| Accounts and vacation | `GET /konten_benutzer?requesttype=OWN&listenr=101&ampel=true` |

## Account tables

An account table has the parallel arrays `title` and `type`, which describe the columns, and `values`, which maps a date
to a row. Unused columns have an empty title. Some tables have only `values`.

| `type` | Value |
| --- | --- |
| `hours` | Minutes |
| `days` | Minutes, with 1440 per day whatever the working time |
| `amount` | Cents |
| `localdate`, `date` | Date |
| `bool` | 0 or 1 |

Look columns up by the titles of the same table. Titles are configured per company.

`dailyAccValue` is a list of tables in `buchungen_benutzer`, but a list of `{"Accounts": [table]}` in `buchungen_7Tage`.
The latter covers only one of the seven days.

## Bookings

`Date` is local time without a zone. `TypeInfo` is the kind of booking:

| `TypeInfo` | Label | Meaning |
| --- | --- | --- |
| 0 | value of `Type` | Leaving for a reason, such as `PA` for a break; the next arrival ends it |
| 1, 2 | Ko, Ge | Arrival, departure |
| 3, 4 | Kf, Gf | Arrival, departure; the variant is unknown |
| 5, 6 | Kü, Gü | Arrival, departure; the variant is unknown |
| 99 | Aa | Unknown; the web client shows the user as absent |

The web client marks bookings with `day` 1 as `<` and `day` 3 as `>`. We read that as previous and next day. Values 0 and
2 have no mark.

## Not verified yet

- How a rejected login and an expired session are reported.
- The character set on the wire. The client accepts UTF-8 and falls back to Latin-1.
- The meaning of `Trafficlightstatus`.

## Ideas

- `get_finishing_time`: when the daily target is reached. Break rule: at least 30 minutes after 6 hours of work and 45
  minutes after 9 hours; longer booked breaks count in full.
- Clocking in and out changes official records, so it would need an explicit confirmation for every booking.
