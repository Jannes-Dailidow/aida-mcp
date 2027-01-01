package aida

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const (
	pathSessions = "rs/de.aidaorga.aida.ewas.central/sessions/"
	pathRPC      = "rs/de.aidaorga.aida.ewas.taims/rpc"

	headerSession = "X-EWAS-SESSIONID"
	headerVersion = "X-Context-Root"
)

var versionPattern = regexp.MustCompile(`^\d+(\.\d+)+$`)

// parseAddress splits an AIDA address into the part before the version path and
// the part up to it. The second is nil if raw has no version.
func parseAddress(raw string) (*url.URL, *url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		// the error would repeat the address, which may hold a password
		return nil, nil, errors.New("AIDA address is not a valid URL")
	}
	if u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, nil, errors.New("AIDA address must look like https://host/")
	}
	origin := &url.URL{Scheme: u.Scheme, Host: u.Host, Path: "/"}
	segments := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i, s := range segments {
		if versionPattern.MatchString(s) {
			entry := origin.JoinPath(segments[:i]...).JoinPath("/")
			return entry, entry.JoinPath(s), nil
		}
	}
	return origin.JoinPath(segments...).JoinPath("/"), nil, nil
}

// locate finds the version path of the running AIDA release.
func (c *Client) locate(ctx context.Context) error {
	resp, err := c.do(ctx, "open AIDA", http.MethodGet, c.entry, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if v := strings.Trim(resp.Header.Get(headerVersion), "/"); versionPattern.MatchString(v) {
		c.root = c.entry.JoinPath(v)
		return nil
	}
	if _, root, err := parseAddress(resp.Request.URL.String()); err == nil && root != nil {
		c.root = root
		return nil
	}
	if resp.StatusCode >= 500 {
		return statusError{"open AIDA", resp.StatusCode}
	}
	return ErrNoVersion
}

// relocate looks up the version again and reports whether it has changed. The
// known one stays if the lookup fails.
func (c *Client) relocate(ctx context.Context) bool {
	old := c.root.String()
	if err := c.locate(ctx); err != nil {
		c.log.WarnContext(ctx, "could not look up the AIDA version", "error", err)
		return false
	}
	return c.root.String() != old
}

func (c *Client) ensureSession(ctx context.Context) error {
	if c.session != "" {
		return nil
	}
	if c.loginErr != nil {
		return c.loginErr
	}
	if c.root == nil {
		if err := c.locate(ctx); err != nil {
			return err
		}
	}
	err := c.login(ctx)
	if hasStatus(err, http.StatusNotFound) && c.relocate(ctx) {
		err = c.login(ctx)
	}
	return err
}

func (c *Client) login(ctx context.Context) error {
	credentials := struct {
		PrincipalName string `json:"principalName"`
		Password      string `json:"password"`
	}{c.user, c.password}
	var data struct {
		SessionID       string `json:"sessionId"`
		PasswordExpired bool   `json:"passwordExpired"`
		TwoFaRequired   bool   `json:"twoFaRequired"`
	}
	err := c.send(ctx, "log in", http.MethodPost, pathSessions, nil, credentials, &data)
	switch {
	case isRefusal(err):
		c.loginErr = ErrLoginRejected
	case err != nil:
		return err
	case data.TwoFaRequired:
		c.loginErr = ErrTwoFactor
	case data.PasswordExpired:
		c.loginErr = ErrPasswordExpired
	case data.SessionID == "":
		c.loginErr = ErrLoginRejected
	}
	if c.loginErr != nil {
		return c.loginErr
	}
	c.session = data.SessionID
	return nil
}

// isRefusal reports whether AIDA processed a login and did not accept it. An
// unclear answer counts as one, because repeating it could lock the account.
func isRefusal(err error) bool {
	if se, ok := errors.AsType[statusError](err); ok {
		return se.code != http.StatusNotFound && se.code < 500
	}
	return errors.Is(err, errBadAnswer)
}

func (c *Client) logout(ctx context.Context) error {
	if c.session == "" {
		return nil
	}
	err := c.send(ctx, "log out", http.MethodDelete, pathSessions+url.PathEscape(c.session), nil, nil, nil)
	c.session = ""
	return err
}
