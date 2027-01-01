package aida

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"unicode/utf8"
)

const maxResponseSize = 16 << 20

var securityPrefix = []byte("while(1);")

// send performs one request below the version path and decodes its Data into out.
func (c *Client) send(ctx context.Context, op, method, path string, query url.Values, body, out any) error {
	u := c.root.JoinPath(path)
	u.RawQuery = query.Encode()
	resp, err := c.do(ctx, op, method, u, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return statusError{op, resp.StatusCode}
	}
	if method == http.MethodDelete {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return fmt.Errorf("%s: read response: %w", op, err)
	}
	return decode(op, raw, out)
}

func (c *Client) do(ctx context.Context, op, method string, u *url.URL, body any) (*http.Response, error) {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), payload)
	if err != nil {
		return nil, fmt.Errorf("%s: invalid request", op)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json;charset=UTF-8")
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "de-DE")
	req.Header.Set("User-Agent", c.userAgent)
	if c.session != "" {
		req.Header.Set(headerSession, c.session)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		// url.Error repeats the address, which holds the session ID on logout
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	c.log.DebugContext(ctx, "AIDA request", "op", op, "method", method, "status", resp.StatusCode)
	return resp, nil
}

// decode unwraps a response body. Errors never quote the body.
func decode(op string, raw []byte, out any) error {
	raw = bytes.TrimPrefix(bytes.TrimSpace(raw), securityPrefix)
	if !utf8.Valid(raw) {
		raw = latin1ToUTF8(raw)
	}
	var envelope struct {
		Data json.RawMessage
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("%s: %w did not answer with JSON", op, errBadAnswer)
	}
	var failure struct {
		Fehler any
		Text   string
	}
	if json.Unmarshal(envelope.Data, &failure) == nil && isSet(failure.Fehler) {
		return fmt.Errorf("%s: %w reported an error: %q", op, errBadAnswer, failure.Text)
	}
	if out == nil {
		return nil
	}
	if len(envelope.Data) == 0 {
		return fmt.Errorf("%s: %w answered without data", op, errBadAnswer)
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("%s: %w answered in an unexpected format: %w", op, errBadAnswer, err)
	}
	return nil
}

func isSet(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	default:
		return true
	}
}

func latin1ToUTF8(b []byte) []byte {
	out := make([]rune, len(b))
	for i, c := range b {
		out[i] = rune(c)
	}
	return []byte(string(out))
}
