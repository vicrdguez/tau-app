package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tau/go/internal/local"
)

const (
	pairTestCode  = "ABCD-EFGH"
	pairTestToken = "tau.laptop.test-secret"
)

type rejectingTokens struct {
	local.Tokens
	saves atomic.Int32
}

func (s *rejectingTokens) Save(_, _, token string) error {
	s.saves.Add(1)
	return fmt.Errorf("adapter echoed %s in a private credential path", token)
}

func TestPairUnreachableBeforeSend(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	p := local.Memory()
	_, err = Pair(ctx, p, address, pairTestCode, false)
	checkPairError(t, err, PairUnreachable)
	if strings.Contains(err.Error(), "revoke") {
		t.Fatal("pre-send failure should not suggest the device name was used")
	}
}

func TestPairInvalidAddressDoesNotEchoUserInfo(t *testing.T) {
	_, err := Pair(context.Background(), local.Memory(), "https://user:"+pairTestToken+"@localhost", pairTestCode, false)
	checkPairError(t, err, PairInvalidAddress)
}

func TestPairFailureCategories(t *testing.T) {
	const credentials = `{"result":{"device":"laptop","token":"` + pairTestToken + `"}}`
	const hostRefusal = `{"refused":{"code":"unauthorized","message":"This Host or Origin is not allowed."}}`
	const hostileRefusal = `{"refused":{"code":"unauthorized","message":"` + pairTestCode + " " + pairTestToken + `"}}`
	const goodHandshake = `{"refused":{"code":"unknown_call","message":"","calls":["inbox"]}}`
	const cut = "" // close the connection after observing the entire request
	for _, tt := range []struct {
		name, pair, handshake string
		badProtocolAt         string
		want                  PairError
		stores                bool
	}{
		{name: "FC13_reply_lost", pair: cut, want: PairReplyLost},
		{name: "unknown", pair: `{"unknown":{"code":"error","message":"` + pairTestCode + `"}}`, want: PairReplyLost},
		{name: "invalid_credentials_reply", pair: `{"result":{"device":"laptop"}}`, want: PairReplyLost},
		{name: "code_refused_with_hostile_text", pair: hostileRefusal, want: PairCodeRefused},
		{name: "other_refusal", pair: `{"refused":{"code":"bad_request","message":"` + pairTestCode + `"}}`, want: PairRefused},
		{name: "host_refused", pair: hostRefusal, want: PairHostRefused},
		{name: "protocol_header_with_hostile_text", pair: credentials, badProtocolAt: "/v1/pair", want: PairProtocolMismatch},
		{name: "handshake_reply_lost", pair: credentials, handshake: cut, want: PairReplyLost},
		{name: "handshake_not_a_code_refusal", pair: credentials, handshake: hostileRefusal, want: PairReplyLost},
		{name: "host_refused_in_handshake", pair: credentials, handshake: hostRefusal, want: PairHostRefused},
		{name: "protocol_mismatch_in_handshake", pair: credentials, handshake: goodHandshake, badProtocolAt: "/v1/", want: PairProtocolMismatch},
		{name: "credential_storage", pair: credentials, handshake: goodHandshake, want: PairCredentialStorage, stores: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var pairs, handshakes atomic.Int32
			h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error("could not read pairing request")
					return
				}
				if r.Method != http.MethodPost || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" ||
					r.Header.Get("Content-Type") != "application/json" {
					t.Error("expected exact JSON POST without query or Origin")
				}
				response := tt.pair
				switch r.URL.Path {
				case "/v1/pair":
					pairs.Add(1)
					if string(b) != `{"code":"`+pairTestCode+`"}` || r.Header.Get("Authorization") != "" {
						t.Error("pair must send only the code and no authorization")
					}
				case "/v1/":
					handshakes.Add(1)
					response = tt.handshake
					if string(b) != "{}" || r.Header.Get("Authorization") != "Bearer "+pairTestToken {
						t.Error("handshake must send only the bearer token and empty JSON")
					}
				default:
					t.Error("unexpected pairing path")
					return
				}
				if response == cut {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
					return
				}
				protocol := "1"
				if r.URL.Path == tt.badProtocolAt {
					protocol = pairTestCode + " " + pairTestToken
				}
				w.Header().Set("Tau-Protocol", protocol)
				fmt.Fprint(w, response)
			}))
			defer h.Close()
			t.Setenv("TAU_TOKEN_DIR", "")
			tokens := &rejectingTokens{}
			p, err := local.Open(filepath.Join(t.TempDir(), "profile"), tokens)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			server, err := Pair(ctx, p, h.URL, pairTestCode, false)
			checkPairError(t, err, tt.want)
			if tt.want == PairReplyLost {
				copy := err.Error()
				if !strings.Contains(copy, "new name") || !strings.Contains(copy, "revoke") {
					t.Fatal("uncertain pairing must explain how to recover the possibly used name")
				}
			}
			if _, ok, err := p.Current(); err != nil || ok || server.URL() != "" {
				t.Fatalf("failure must not select or return a server: current=%v returned=%v error=%v", ok, server.URL() != "", err)
			}
			var wantHandshake, wantSave int32
			if tt.pair == credentials && tt.badProtocolAt != "/v1/pair" {
				wantHandshake = 1
			}
			if tt.stores {
				wantSave = 1
			}
			if pairs.Load() != 1 || handshakes.Load() != wantHandshake || tokens.saves.Load() != wantSave {
				t.Fatalf("pair attempts=%d, handshake attempts=%d, saves=%d; want 1, %d, %d",
					pairs.Load(), handshakes.Load(), tokens.saves.Load(), wantHandshake, wantSave)
			}
		})
	}
}

func checkPairError(t *testing.T, err error, want PairError) {
	t.Helper()
	for e := err; e != nil; e = errors.Unwrap(e) {
		for _, form := range []string{e.Error(), fmt.Sprintf("%#v", e)} {
			if strings.Contains(form, pairTestCode) || strings.Contains(form, pairTestToken) {
				t.Error("pair error contains credential-bearing text")
				break
			}
		}
	}
	var outcome PairError
	if !errors.As(err, &outcome) || outcome != want || !errors.Is(err, want) {
		t.Fatalf("pair error category = %T(%d); want PairError(%d)", err, outcome, want)
	}
}
