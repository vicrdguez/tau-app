package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const wireCallTimeout = 20 * time.Second

// Share idle connections, not session state. Dial directly; TLS uses the
// platform trust roots. In particular neither redirects nor an environment
// proxy get to redirect a device's token to a different address.
var tauHTTP = &http.Client{
	Transport: &http.Transport{
		DialContext:           (&net.Dialer{Timeout: wireCallTimeout}).DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: wireCallTimeout,
		IdleConnTimeout:       90 * time.Second,
	},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type wireTransport struct {
	base  string
	token string
}

func newWireTransport(base, token string) (*wireTransport, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" ||
		strings.Contains(base, "#") {
		return nil, errors.New("expected an HTTP(S) server URL without credentials, query or fragment")
	}
	return &wireTransport{base: strings.TrimRight(u.String(), "/"), token: token}, nil
}

func (w *wireTransport) post(ctx context.Context, name string, body []byte) (*http.Response, error) {
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return nil, errors.New("invalid Tau call name")
		}
	}
	if len(body) == 0 {
		return nil, errors.New("missing Tau request body")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.base+"/v1/"+name, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.GetBody = nil // the transport cannot replay an exact, persisted POST
	req.Header.Set("Content-Type", "application/json")
	if name != "pair" && w.token != "" {
		req.Header.Set("Authorization", "Bearer "+w.token)
	}
	return tauHTTP.Do(req)
}

type wireProtocolProblem uint8

const (
	wireProtocolInvalid wireProtocolProblem = iota
	wireProtocolMissing
	wireProtocolVersion
)

// No raw header survives classification. An HTTP peer can reflect arbitrary
// data, including credentials, in a header.
type wireProtocolError struct {
	kind    wireProtocolProblem
	version uint8
}

func (e wireProtocolError) Error() string {
	switch e.kind {
	case wireProtocolMissing:
		return "missing Tau-Protocol header"
	case wireProtocolVersion:
		return fmt.Sprintf("server speaks protocol %d; this client speaks %s", e.version, wireProtocol)
	default:
		return "invalid Tau-Protocol header"
	}
}

func checkWireProtocol(header http.Header) error {
	values := header.Values("Tau-Protocol")
	switch len(values) {
	case 0:
		return wireProtocolError{kind: wireProtocolMissing}
	case 1:
		value := strings.TrimSpace(values[0])
		if value == wireProtocol {
			return nil
		}
		if len(value) <= 3 {
			if n, err := strconv.ParseUint(value, 10, 8); err == nil && strconv.FormatUint(n, 10) == value {
				return wireProtocolError{kind: wireProtocolVersion, version: uint8(n)}
			}
		}
	}
	return wireProtocolError{kind: wireProtocolInvalid}
}

// call blocks in the caller's goroutine. The default deadline covers the
// whole reply, not merely time to its first byte.
func (w *wireTransport) call(ctx context.Context, name string, body []byte) wireReply {
	ctx, cancel := context.WithTimeout(ctx, wireCallTimeout)
	defer cancel()
	resp, err := w.post(ctx, name, body)
	if err != nil {
		return wireReply{err: err}
	}
	defer resp.Body.Close()
	if err := checkWireProtocol(resp.Header); err != nil {
		return wireReply{err: err}
	}
	reply := readWireReply(resp.Body)
	reply.status = resp.StatusCode
	return reply
}

// handshake succeeds only with a non-nil call list. The original reply lets
// the session distinguish an authorization refusal from a connection failure.
func (w *wireTransport) handshake(ctx context.Context) ([]string, wireReply) {
	reply := w.call(ctx, "", []byte("{}"))
	if reply.kind != wireRefused || reply.code != "unknown_call" {
		return nil, reply
	}
	var names []*string
	if ok, err := reply.decodeDetail("calls", &names); !ok || err != nil || names == nil {
		return nil, reply
	}
	calls := make([]string, 0, len(names))
	for _, name := range names {
		if name == nil {
			return nil, reply
		}
		calls = append(calls, *name)
	}
	return calls, reply
}
