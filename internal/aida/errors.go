package aida

import (
	"errors"
	"fmt"
)

var (
	// ErrLoginRejected means AIDA refused the credentials. The client does not
	// try them again, so that it cannot lock the account.
	ErrLoginRejected = errors.New("AIDA rejected the login; check AIDA_USER and AIDA_PASSWORD, then restart the server")
	// ErrPasswordExpired means the password must be changed in the web client.
	ErrPasswordExpired = errors.New("the AIDA password has expired; change it in the web client, then restart the server")
	// ErrTwoFactor means the account needs a second factor to log in.
	ErrTwoFactor = errors.New("the AIDA account requires two-factor login, which is not supported")
	// ErrNoVersion means the versioned base path could not be found.
	ErrNoVersion = errors.New("could not find the AIDA version path; set AIDA_URL to the full address shown in the browser after opening AIDA")
)

// errBadAnswer marks a successful response that reports a failure or cannot be
// understood.
var errBadAnswer = errors.New("AIDA")

// statusError is a response with an unexpected HTTP status.
type statusError struct {
	op   string
	code int
}

// statusError implements error
var _ error = statusError{}

func (e statusError) Error() string {
	return fmt.Sprintf("%s: AIDA answered with HTTP status %d", e.op, e.code)
}

func hasStatus(err error, code int) bool {
	se, ok := errors.AsType[statusError](err)
	return ok && se.code == code
}
