package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http/httptrace"
	"net/url"
	"slices"
	"sync/atomic"
	"syscall"

	"tau/internal/local"
)

// ErrPlainHTTP means no credentials were exchanged: a non-loopback HTTP
// address requires explicit confirmation from the person pairing.
var ErrPlainHTTP = errors.New("pairing over plain HTTP requires confirmation")

// PairError is a safe Connect outcome. It contains no response text, header
// values, request URL, credentials, or wrapped transport or storage errors.
// Callers can use errors.Is(err, PairCodeRefused), or errors.As for a switch.
type PairError uint8

const (
	PairUnreachable PairError = iota + 1 // no HTTP connection was acquired for pair
	PairReplyLost                        // pair may have used the device name
	PairCodeRefused                      // unauthorized on pair, not on handshake
	PairHostRefused
	PairProtocolMismatch
	PairCredentialStorage
	PairRefused // other explicit refusal of the pair call
	PairInvalidAddress
)

// PairDetail adds only bounded facts to a PairError. It never wraps the
// source error or carries the wire's text, headers, or URL.
type PairDetail struct {
	PairError
	Reason  PairReason
	Version uint8 // only meaningful for PairOtherVersion
}

func (e PairDetail) Unwrap() error { return e.PairError }

type PairReason uint8

const (
	PairWrongOrExpired PairReason = iota + 1
	PairBodyTooLarge
	PairBodyDoesNotFit
	PairConnectionRefused
	PairNetworkUnreachable
	PairLookupFailed
	PairTimedOut
	PairOtherVersion
	PairProtocolMissing
	PairProtocolInvalid
)

func (e PairError) Error() string {
	switch e {
	case PairUnreachable:
		return "No tau server answered. Check the address and that tau is running."
	case PairReplyLost:
		return "No reply from the server. If the code was accepted, pair with a new name and revoke the old one: tau device revoke <old name>."
	case PairCodeRefused:
		return "That code does not work. A code works once, for 10 minutes, and five wrong tries cancel every pending code. Run tau device pair <name> again."
	case PairHostRefused:
		return "This Host or Origin is not allowed. If you reach the server through a proxy, start it with tau --allow-host <name>."
	case PairProtocolMismatch:
		return "This address did not return Tau protocol 1. Check the server address."
	case PairCredentialStorage:
		return "Cannot save this device's credentials. Check the credential store before pairing a new name."
	case PairRefused:
		return "The server refused to pair this device."
	case PairInvalidAddress:
		return "Use an HTTP(S) server address without credentials, query or fragment."
	default:
		return "Pairing failed."
	}
}

// Pair is a one-shot operation; callers must run it off the main thread.
// Only a valid reply followed by a successful handshake selects the profile.
func Pair(ctx context.Context, p local.Profile, address, code string, plainHTTPOK bool) (local.Server, error) {
	base, err := local.CanonicalURL(address)
	if err != nil {
		return local.Server{}, PairInvalidAddress
	}
	u, _ := url.Parse(base)
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
	default:
		if u.Scheme == "http" && !plainHTTPOK {
			return local.Server{}, ErrPlainHTTP
		}
	}
	w, err := newWireTransport(base, "")
	if err != nil {
		return local.Server{}, PairInvalidAddress
	}
	body, _ := json.Marshal(struct {
		Code string `json:"code"`
	}{code})

	// No HTTP connection means no code could have been sent. Once a
	// connection is acquired, even a failed write could have sent bytes.
	var gotConn atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) { gotConn.Store(true) }}
	reply := w.call(httptrace.WithClientTrace(ctx, trace), "pair", body)
	if err := pairEndpointError(reply); err != nil {
		return local.Server{}, err
	}
	var credentials struct{ Device, Token string }
	switch reply.kind {
	case wireDone:
		if reply.decodeResult(&credentials) != nil || credentials.Device == "" || credentials.Token == "" {
			return local.Server{}, PairReplyLost
		}
	case wireRefused:
		return local.Server{}, pairRefusal(reply)
	default:
		if !gotConn.Load() {
			return local.Server{}, pairConnectionFailure(reply.err)
		}
		return local.Server{}, PairReplyLost
	}

	// This transport is not shared yet, and the token is neither logged nor in the URL.
	w.token = credentials.Token
	if calls, reply := w.handshake(ctx); calls == nil {
		if err := pairEndpointError(reply); err != nil {
			return local.Server{}, err
		}
		// The code was already exchanged; a later failure is never a bad
		// code or an unreachable server before send.
		return local.Server{}, PairReplyLost
	}
	s, err := p.Remember(base, credentials.Device, credentials.Token)
	if err != nil {
		return local.Server{}, PairCredentialStorage
	}
	return s, nil
}

func pairEndpointError(r wireReply) error {
	var protocol wireProtocolError
	if errors.As(r.err, &protocol) {
		detail := PairDetail{PairError: PairProtocolMismatch, Reason: PairProtocolInvalid}
		switch protocol.kind {
		case wireProtocolMissing:
			detail.Reason = PairProtocolMissing
		case wireProtocolVersion:
			detail.Reason, detail.Version = PairOtherVersion, protocol.version
		}
		return detail
	}
	if r.kind == wireRefused && r.code == "unauthorized" && r.message == "This Host or Origin is not allowed." {
		return PairHostRefused
	}
	return nil
}

// Match complete, known sentences only, and only for their own refusal code.
// In particular, a reworded Host rejection is still ambiguous under §6.1.
func pairRefusal(r wireReply) error {
	switch r.code {
	case "unauthorized":
		if r.message == "The pairing code is wrong or expired." {
			return PairDetail{PairError: PairCodeRefused, Reason: PairWrongOrExpired}
		}
		return PairCodeRefused
	case "too_large":
		if r.message == "The body is over 1 MiB." {
			return PairDetail{PairError: PairRefused, Reason: PairBodyTooLarge}
		}
	case "bad_request":
		if r.message == "The body does not fit the call." {
			return PairDetail{PairError: PairRefused, Reason: PairBodyDoesNotFit}
		}
	}
	return PairRefused
}

// Only use these facts when no connection was acquired for Pair. The raw
// transport error can include the user-supplied URL, a path or a DNS name.
func pairConnectionFailure(err error) error {
	detail := PairDetail{PairError: PairUnreachable}
	var network net.Error
	var dns *net.DNSError
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		detail.Reason = PairConnectionRefused
	case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
		detail.Reason = PairNetworkUnreachable
	case errors.As(err, &network) && network.Timeout():
		detail.Reason = PairTimedOut
	case errors.As(err, &dns):
		detail.Reason = PairLookupFailed
	default:
		return PairUnreachable
	}
	return detail
}

func dialWire(ctx context.Context, s local.Server) (*wireTransport, handshakeResult) {
	token, err := s.Token()
	if err != nil {
		return nil, handshakeResult{message: "Cannot load this server's device token."}
	}
	w, err := newWireTransport(s.URL(), token)
	if err != nil {
		return nil, handshakeResult{message: err.Error(), incompatible: true}
	}
	calls, reply := w.handshake(ctx)
	if calls == nil {
		var protocol wireProtocolError
		return nil, handshakeResult{
			refusal: replyRefusal(reply), message: failureMessage(reply.err),
			incompatible: errors.As(reply.err, &protocol),
		}
	}
	open := slices.Contains(calls, "open")
	return w, handshakeResult{ready: true, projectActivity: slices.Contains(calls, "projectActivity"), probeOpen: open, compactOpen: open && slices.Contains(calls, "history"), capabilities: Capabilities{
		PutAttachment: slices.Contains(calls, "putAttachment"),
		GetAttachment: slices.Contains(calls, "getAttachment"),
		ServerChat:    slices.Contains(calls, "serverChat"),
	}}
}
