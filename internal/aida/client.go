package aida

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"time"
)

const (
	requestTimeout = 30 * time.Second
	recalcInterval = time.Minute
	maxRedirects   = 5

	defaultUserAgent = "aida-mcp"
)

// Config says where AIDA runs and who logs in.
type Config struct {
	URL       string // host root, or any address that includes the version path
	User      string
	Password  string
	UserAgent string // optional
}

// Client reads the records of one user. It logs in on first use, keeps the
// session, and sends one request at a time. It is safe for concurrent use.
type Client struct {
	http      *http.Client
	log       *slog.Logger
	now       func() time.Time
	entry     *url.URL // address without the version path
	user      string
	password  string
	userAgent string

	sem chan struct{} // held while using the fields below

	root       *url.URL // address with the version path, nil if unknown
	session    string
	loginErr   error // set once a login was refused for good
	recalcedAt time.Time
}

// New creates a client. It uses the transport of hc and does not connect yet.
func New(cfg Config, hc *http.Client, log *slog.Logger) (*Client, error) {
	if cfg.User == "" || cfg.Password == "" {
		return nil, errors.New("user and password must be set")
	}
	entry, root, err := parseAddress(cfg.URL)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	h := *hc
	h.Jar = jar // a session is only valid with the cookie from its login
	h.Timeout = requestTimeout
	h.CheckRedirect = sameHostOnly
	return &Client{
		http:      &h,
		log:       log,
		now:       time.Now,
		entry:     entry,
		root:      root,
		user:      cfg.User,
		password:  cfg.Password,
		userAgent: cmp.Or(cfg.UserAgent, defaultUserAgent),
		sem:       make(chan struct{}, 1),
	}, nil
}

// Close logs out of AIDA if there is a session.
func (c *Client) Close(ctx context.Context) error {
	if err := c.lock(ctx); err != nil {
		return err
	}
	defer c.unlock()
	return c.logout(ctx)
}

func (c *Client) lock(ctx context.Context) error {
	select {
	case c.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) unlock() { <-c.sem }

// read recalculates the accounts if needed, then loads one resource into out.
func (c *Client) read(ctx context.Context, op, resource string, query url.Values, out any) error {
	if err := c.lock(ctx); err != nil {
		return err
	}
	defer c.unlock()

	if err := c.recalculate(ctx); err != nil {
		return err
	}
	return c.call(ctx, op, http.MethodGet, pathRPC+"/"+resource, query, nil, out)
}

// recalculate makes AIDA bring the accounts up to date, as its dashboard does.
func (c *Client) recalculate(ctx context.Context) error {
	if !c.recalcedAt.IsZero() && c.now().Sub(c.recalcedAt) < recalcInterval {
		return nil
	}
	body := map[string]string{"__knopf": "RechneBisHeute"}
	if err := c.call(ctx, "recalculate accounts", http.MethodPost, pathRPC, nil, body, nil); err != nil {
		return err
	}
	c.recalcedAt = c.now()
	return nil
}

// call sends an authenticated request. It recovers once from an expired session
// and once from a changed version path.
func (c *Client) call(ctx context.Context, op, method, path string, query url.Values, body, out any) error {
	var relogged, relocated bool
	for {
		err := c.ensureSession(ctx)
		if err != nil {
			return err
		}
		err = c.send(ctx, op, method, path, query, body, out)
		switch {
		case hasStatus(err, http.StatusUnauthorized) && !relogged:
			c.log.InfoContext(ctx, "AIDA session expired, logging in again")
			relogged, c.session = true, ""
		case hasStatus(err, http.StatusNotFound) && !relocated:
			relocated = true
			if !c.relocate(ctx) {
				return err
			}
			c.session = ""
		default:
			return err
		}
	}
}

func sameHostOnly(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return errors.New("too many redirects")
	}
	if first := via[0].URL; req.URL.Scheme != first.Scheme || req.URL.Host != first.Host {
		return errors.New("refusing redirect to another host")
	}
	return nil
}
