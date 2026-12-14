package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

const phoneTestAPI = "https://api.github.com/repos/vicrdguez/tau-app/releases"

type phoneFeed map[string]any

func phoneReleaseFixture(tag string, run int, prerelease bool) phoneFeed {
	apk := fmt.Sprintf("tau-phone-%s-%d.apk", tag[1:], 100+run)
	return phoneFeed{
		"tag_name": tag, "draft": false, "prerelease": prerelease,
		"published_at": "2026-12-09T06:46:05Z",
		"body":         fmt.Sprintf("Release notes\n\n<!-- tau-release: {\"sha\":\"0123456789abcdef0123456789abcdef01234567\",\"run_id\":30000000001,\"run_number\":%d} -->\n", run),
		"url":          "https://not-github.invalid/feed",
		"assets": []phoneFeed{
			{"name": apk, "state": "uploaded", "browser_download_url": "https://github.com/vicrdguez/tau-app/releases/download/" + tag + "/" + apk},
			{"name": "SHA256SUMS", "state": "uploaded"},
		},
	}
}

func phoneFeedJSON(t *testing.T, entries ...phoneFeed) string {
	t.Helper()
	return phoneJSON(t, entries)
}

func phoneJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

type phoneReleaseRoundTrip func(*http.Request) (*http.Response, error)

func (f phoneReleaseRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type phoneFeedReply struct {
	latest bool
	body   string
	reader io.Reader
	status int
	header http.Header
	err    error
}

type phoneFeedBody struct {
	io.Reader
	closed bool
}

func (b *phoneFeedBody) Close() error {
	b.closed = true
	return nil
}

func fakePhoneFeed(t *testing.T, replies ...phoneFeedReply) http.RoundTripper {
	t.Helper()
	calls, page := 0, 0
	var deadline time.Time
	t.Cleanup(func() {
		if calls != len(replies) {
			t.Errorf("made %d API requests, want %d", calls, len(replies))
		}
	})
	return phoneReleaseRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > len(replies) {
			t.Fatalf("unexpected extra API request: %s %s", r.Method, r.URL)
		}
		reply := replies[calls-1]
		wantURL := phoneTestAPI + "/latest"
		if !reply.latest {
			page++
			wantURL = fmt.Sprintf("%s?per_page=100&page=%d", phoneTestAPI, page)
		}
		if r.URL.String() != wantURL || r.Method != http.MethodGet || r.Body != nil || r.Host != "api.github.com" {
			t.Fatalf("unexpected API request: %s %s (Host %q, body %v)", r.Method, r.URL, r.Host, r.Body)
		}
		for name := range r.Header {
			if name != "Accept" && name != "X-Github-Api-Version" {
				t.Fatalf("unexpected outbound header %q", name)
			}
		}
		if requestDeadline, ok := r.Context().Deadline(); !ok || time.Until(requestDeadline) > 15*time.Second {
			t.Fatal("API request has no short deadline")
		} else if calls == 1 {
			deadline = requestDeadline
		} else if !deadline.Equal(requestDeadline) {
			t.Fatal("API request did not share the lookup deadline")
		}
		if reply.err != nil {
			return nil, reply.err
		}
		if reply.status == 0 {
			reply.status = http.StatusOK
		}
		if reply.reader == nil {
			reply.reader = strings.NewReader(reply.body)
		}
		body := &phoneFeedBody{Reader: reply.reader}
		t.Cleanup(func() {
			if !body.closed {
				t.Error("API response body was not closed")
			}
		})
		return &http.Response{StatusCode: reply.status, Header: reply.header, Body: body}, nil
	})
}

func TestPhoneReleaseUpdateTransitions(t *testing.T) {
	beta9 := phoneReleaseFixture("v0.1.1-beta.9", 9, true)
	beta20 := phoneReleaseFixture("v0.1.1-beta.20", 20, true)
	stable := phoneReleaseFixture("v0.1.1", 30, false)
	stable["published_at"] = "2026-12-10T06:46:05Z"
	stable["body"] = strings.ReplaceAll(stable["body"].(string), "0123456789abcdef0123456789abcdef01234567", "fedcba9876543210fedcba9876543210fedcba98")
	stable["created_at"], beta20["created_at"] = "2026-12-08T06:46:05Z", "2026-12-09T06:46:05Z"
	olderTag := phoneReleaseFixture("v0.1.0", 31, false)
	olderTag["published_at"] = "2026-12-08T06:46:05Z"
	oldStable := phoneReleaseFixture("v0.1.0", 8, false)
	for _, tc := range []struct {
		name           string
		beta           bool
		installed      int
		feed           string
		version, asset string
	}{
		{"beta uses numeric code, not lexical order", true, 109, phoneFeedJSON(t, beta20, beta9, oldStable), "0.1.1-beta.20", "tau-phone-0.1.1-beta.20-120.apk"},
		{"beta includes higher code stable from an older source", true, 120, phoneFeedJSON(t, stable, beta20), "0.1.1", "tau-phone-0.1.1-130.apk"},
		{"code wins over tag order and release dates", true, 108, phoneFeedJSON(t, beta20, olderTag), "0.1.0", "tau-phone-0.1.0-131.apk"},
		{"maximum Android code is eligible", true, 2_099_999_999, phoneFeedJSON(t, phoneReleaseFixture("v0.1.1", 2_099_999_900, false)), "0.1.1", "tau-phone-0.1.1-2100000000.apk"},
		{"switching to stable never downgrades", false, 109, phoneFeedJSON(t, beta20, oldStable), "", ""},
		{"stable selects stable", false, 120, phoneFeedJSON(t, stable, phoneReleaseFixture("v0.1.2-beta.40", 40, true)), "0.1.1", "tau-phone-0.1.1-130.apk"},
		{"same code is up to date", true, 130, phoneFeedJSON(t, stable, beta20), "", ""},
		{"no releases", true, 0, `[]`, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := []phoneFeedReply{{body: tc.feed}}
			if !tc.beta {
				replies = append([]phoneFeedReply{{latest: true, status: 404}}, replies...)
			}
			got, err := checkPhoneUpdateWithTransport(t.Context(), tc.installed, tc.beta, fakePhoneFeed(t, replies...))
			if err != nil {
				t.Fatal(err)
			}
			if tc.version == "" {
				if got != nil {
					t.Fatalf("got %+v, want no update", got)
				}
				return
			}
			want := phoneUpdate{Version: tc.version, URL: "https://github.com/vicrdguez/tau-app/releases/download/v" + tc.version + "/" + tc.asset}
			if got == nil || *got != want {
				t.Fatalf("got %+v, want %+v", got, want)
			}
		})
	}
}

func TestPhoneReleaseUpdateStableLatest(t *testing.T) {
	stable := phoneReleaseFixture("v0.1.1", 30, false)
	latest := phoneFeedReply{latest: true, body: phoneJSON(t, stable)}
	want := phoneUpdate{Version: "0.1.1", URL: "https://github.com/vicrdguez/tau-app/releases/download/v0.1.1/tau-phone-0.1.1-130.apk"}
	for _, tc := range []struct {
		name      string
		installed int
		want      *phoneUpdate
	}{
		{"newer", 129, &want},
		{"current", 130, nil},
		{"no downgrade", 131, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkPhoneUpdateWithTransport(t.Context(), tc.installed, false, fakePhoneFeed(t, latest))
			if err != nil || (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("got %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestPhoneReleaseUpdateStableLatestFailures(t *testing.T) {
	for _, tc := range []struct {
		name    string
		replies []phoneFeedReply
		wantErr string
	}{
		{"no stable", []phoneFeedReply{{latest: true, status: 404}, {body: `[]`}}, ""},
		{"repository unavailable", []phoneFeedReply{{latest: true, status: 404}, {status: 404}}, "404"},
		{"API unavailable", []phoneFeedReply{{latest: true, status: 503}}, "503"},
		{"malformed latest JSON", []phoneFeedReply{{latest: true, body: `[]`}}, "JSON"},
		{"missing latest release", []phoneFeedReply{{latest: true, body: `null`}}, "release"},
		{"malformed latest release", []phoneFeedReply{{latest: true, body: `{"draft":false,"prerelease":false,"published_at":"yesterday"}`}}, "published_at"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkPhoneUpdateWithTransport(t.Context(), 100, false, fakePhoneFeed(t, tc.replies...))
			if tc.wantErr == "" {
				if got != nil || err != nil {
					t.Fatalf("got %+v, %v; want no update", got, err)
				}
			} else if got != nil || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %+v, %v; want error containing %q", got, err, tc.wantErr)
			}
		})
	}
}

func TestPhoneReleaseUpdateIgnoresIncomplete(t *testing.T) {
	unpublished := phoneReleaseFixture("v0.2.0", 40, false)
	unpublished["published_at"] = nil
	missingAPK := phoneReleaseFixture("v0.2.1", 41, false)
	missingAPK["assets"] = missingAPK["assets"].([]phoneFeed)[1:]
	missingSums := phoneReleaseFixture("v0.2.2", 42, false)
	missingSums["assets"] = missingSums["assets"].([]phoneFeed)[:1]
	uploadingAPK := phoneReleaseFixture("v0.2.3", 43, false)
	uploadingAPK["assets"].([]phoneFeed)[0]["state"] = "starter"
	uploadingSums := phoneReleaseFixture("v0.2.4", 44, false)
	uploadingSums["assets"].([]phoneFeed)[1]["state"] = "starter"
	feed := phoneFeedJSON(t, phoneFeed{"draft": true}, phoneFeed{"draft": false, "prerelease": true},
		unpublished, missingAPK, missingSums, uploadingAPK, uploadingSums, phoneReleaseFixture("v0.1.1", 30, false))
	got, err := checkPhoneUpdateWithTransport(t.Context(), 100, false, fakePhoneFeed(t,
		phoneFeedReply{latest: true, body: phoneJSON(t, missingSums)}, phoneFeedReply{body: feed}))
	if err != nil || got == nil || got.Version != "0.1.1" {
		t.Fatalf("got %+v, %v; want completed v0.1.1 only", got, err)
	}
}

func TestPhoneReleaseUpdateRejectsMalformedEntry(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(release, apk phoneFeed)
	}{
		{"no draft flag", func(r, _ phoneFeed) { delete(r, "draft") }},
		{"no prerelease flag", func(r, _ phoneFeed) { delete(r, "prerelease") }},
		{"noncanonical tag", func(r, _ phoneFeed) { r["tag_name"] = "v0.01.1" }},
		{"invalid published timestamp", func(r, _ phoneFeed) { r["published_at"] = "yesterday" }},
		{"inconsistent prerelease flag", func(r, _ phoneFeed) { r["prerelease"] = true }},
		{"inconsistent beta number", func(r, _ phoneFeed) { r["tag_name"], r["prerelease"] = "v0.1.2-beta.44", true }},
		{"missing marker", func(r, _ phoneFeed) { r["body"] = "Release notes" }},
		{"embedded marker", func(r, _ phoneFeed) { r["body"] = strings.ReplaceAll(r["body"].(string), "\n<!--", "\nnotes <!--") }},
		{"duplicate marker", func(r, _ phoneFeed) { r["body"] = r["body"].(string) + r["body"].(string) }},
		{"invalid marker JSON", func(r, _ phoneFeed) { r["body"] = `<!-- tau-release: {oops} -->` }},
		{"invalid marker SHA", func(r, _ phoneFeed) {
			r["body"] = strings.ReplaceAll(r["body"].(string), "0123456789abcdef0123456789abcdef01234567", strings.Repeat("0", 40))
		}},
		{"invalid marker run ID", func(r, _ phoneFeed) { r["body"] = strings.ReplaceAll(r["body"].(string), "30000000001", "0") }},
		{"unexpected marker field", func(r, _ phoneFeed) { r["body"] = strings.ReplaceAll(r["body"].(string), "{", `{"other":1,`) }},
		{"zero code offset", func(r, _ phoneFeed) {
			r["body"] = strings.ReplaceAll(r["body"].(string), `"run_number":30`, `"run_number":0`)
		}},
		{"code exceeds Android limit", func(r, _ phoneFeed) {
			r["body"] = strings.ReplaceAll(r["body"].(string), `"run_number":30`, `"run_number":2099999901`)
		}},
		{"missing assets list", func(r, _ phoneFeed) { delete(r, "assets") }},
		{"duplicate APK", func(r, apk phoneFeed) { r["assets"] = append(r["assets"].([]phoneFeed), apk) }},
		{"duplicate checksum manifest", func(r, _ phoneFeed) { assets := r["assets"].([]phoneFeed); r["assets"] = append(assets, assets[1]) }},
		{"wrong APK code", func(_, apk phoneFeed) { apk["name"] = "tau-phone-0.1.1-131.apk" }},
		{"unknown upload state", func(_, apk phoneFeed) { apk["state"] = "done" }},
		{"foreign APK host", func(_, apk phoneFeed) {
			apk["browser_download_url"] = strings.ReplaceAll(apk["browser_download_url"].(string), "github.com", "github.com@evil.invalid")
		}},
		{"insecure APK scheme", func(_, apk phoneFeed) {
			apk["browser_download_url"] = strings.ReplaceAll(apk["browser_download_url"].(string), "https://", "http://")
		}},
		{"wrong APK path", func(_, apk phoneFeed) {
			apk["browser_download_url"] = strings.ReplaceAll(apk["browser_download_url"].(string), "/v0.1.1/", "/latest/")
		}},
		{"APK URL query", func(_, apk phoneFeed) {
			apk["browser_download_url"] = apk["browser_download_url"].(string) + "?secret=1"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := phoneReleaseFixture("v0.1.1", 30, false)
			tc.edit(r, r["assets"].([]phoneFeed)[0])
			got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, phoneFeedReply{body: phoneFeedJSON(t, r)}))
			if got != nil || err == nil || !strings.Contains(err.Error(), "release") {
				t.Fatalf("got %+v, %v; want a release error and no update", got, err)
			}
		})
	}
}

func TestPhoneReleaseUpdatePagination(t *testing.T) {
	first := phoneFeedReply{
		body: phoneFeedJSON(t, phoneReleaseFixture("v0.1.0", 7, false)),
		header: http.Header{
			"Link":       {`<https://api.github.com/repositories/123/releases?per_page=100&page=2>; rel="next", <https://api.github.com/repositories/123/releases?per_page=100&page=3>; rel="last"`},
			"Set-Cookie": {"private=do-not-return; Secure; Path=/"},
		},
	}
	second := phoneFeedReply{
		body:   phoneFeedJSON(t, phoneReleaseFixture("v0.1.1-beta.9", 9, true)),
		header: http.Header{"Link": {`<http://user:secret@other.invalid/wrong?per_page=1&page=99>; rel="next"`}},
	}
	third := phoneFeedReply{
		body:   phoneFeedJSON(t, phoneReleaseFixture("v0.1.1", 8, false), phoneReleaseFixture("v0.1.1-beta.10", 10, true)),
		header: http.Header{"Link": {`<https://api.github.com/repositories/123/releases?per_page=100&page=2>; rel="prev"`}},
	}
	t.Run("stable fallback compares later pages", func(t *testing.T) {
		got, err := checkPhoneUpdateWithTransport(t.Context(), 100, false, fakePhoneFeed(t,
			phoneFeedReply{latest: true, status: 404}, first, second, third))
		if err != nil || got == nil || got.Version != "0.1.1" {
			t.Fatalf("got %+v, %v; want 0.1.1", got, err)
		}
	})
	latest := phoneFeedReply{latest: true, body: phoneJSON(t, phoneReleaseFixture("v0.1.1", 8, false))}
	t.Run("beta checks past an old stable and stops at Latest", func(t *testing.T) {
		withNext := third
		withNext.header = http.Header{"Link": {`<https://api.github.com/repositories/123/releases?per_page=100&page=4>; rel="next"`}}
		got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, first, latest, second, withNext))
		if err != nil || got == nil || got.Version != "0.1.1-beta.10" {
			t.Fatalf("got %+v, %v; want 0.1.1-beta.10", got, err)
		}
	})
	third.status = http.StatusServiceUnavailable
	got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, first, latest, second, third))
	if got != nil || err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("got %+v, %v; want error, not a partial result", got, err)
	}
}

func TestPhoneReleaseUpdateBetaStopsOnLongHistory(t *testing.T) {
	// The first 100 releases in a 500-release GitHub history. The whole
	// page still matters: the highest code is after both potential anchors.
	stable := phoneReleaseFixture("v0.1.1", 499, false)
	entries := []phoneFeed{stable, phoneReleaseFixture("v0.1.2-beta.498", 498, true), phoneReleaseFixture("v0.1.2-beta.500", 500, true)}
	for run := 497; run > 400; run-- {
		entries = append(entries, phoneReleaseFixture(fmt.Sprintf("v0.1.2-beta.%d", run), run, true))
	}
	first := phoneFeedReply{
		body:   phoneFeedJSON(t, entries...),
		header: http.Header{"Link": {fmt.Sprintf(`<%s?per_page=100&page=2>; rel="next", <%s?per_page=100&page=5>; rel="last"`, phoneTestAPI, phoneTestAPI)}},
	}
	latest := phoneFeedReply{latest: true, body: phoneJSON(t, stable)}
	for _, tc := range []struct {
		name      string
		installed int
		replies   []phoneFeedReply
		want      string
	}{
		{"installed beta needs one request", 598, []phoneFeedReply{first}, "0.1.2-beta.500"},
		{"current beta needs one request", 600, []phoneFeedReply{first}, ""},
		{"absent installed release stops at confirmed Latest", 100, []phoneFeedReply{first, latest}, "0.1.2-beta.500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkPhoneUpdateWithTransport(t.Context(), tc.installed, true, fakePhoneFeed(t, tc.replies...))
			if err != nil || (tc.want == "" && got != nil) || (tc.want != "" && (got == nil || got.Version != tc.want)) {
				t.Fatalf("got %+v, %v; want version %q (empty means no update)", got, err, tc.want)
			}
		})
	}
}

func TestPhoneReleaseUpdateBetaMissingAnchors(t *testing.T) {
	oldStable := phoneReleaseFixture("v0.1.0", 7, false)
	incompleteInstalled := phoneReleaseFixture("v0.1.1-beta.9", 9, true)
	incompleteInstalled["assets"].([]phoneFeed)[1]["state"] = "starter"
	incompleteStable := phoneReleaseFixture("v0.1.1", 10, false)
	incompleteStable["assets"].([]phoneFeed)[1]["state"] = "starter"
	first := phoneFeedReply{
		body:   phoneFeedJSON(t, oldStable, incompleteInstalled, incompleteStable),
		header: http.Header{"Link": {fmt.Sprintf(`<%s?per_page=100&page=2>; rel="next"`, phoneTestAPI)}},
	}
	second := phoneFeedReply{body: phoneFeedJSON(t, phoneReleaseFixture("v0.1.2-beta.11", 11, true))}
	incompleteLatest := phoneReleaseFixture("v0.1.0", 7, false)
	incompleteLatest["assets"].([]phoneFeed)[1]["state"] = "starter"
	for _, tc := range []struct {
		name   string
		latest phoneFeedReply
	}{
		{"no Latest", phoneFeedReply{latest: true, status: 404}},
		{"incomplete Latest", phoneFeedReply{latest: true, body: phoneJSON(t, incompleteLatest)}},
		{"Latest incomplete in list", phoneFeedReply{latest: true, body: phoneJSON(t, phoneReleaseFixture("v0.1.1", 10, false))}},
		{"Latest unavailable", phoneFeedReply{latest: true, status: 503}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkPhoneUpdateWithTransport(t.Context(), 109, true, fakePhoneFeed(t, first, tc.latest, second))
			if err != nil || got == nil || got.Version != "0.1.2-beta.11" {
				t.Fatalf("got %+v, %v; want higher code on a later page", got, err)
			}
		})
	}
}

func TestPhoneReleaseUpdateFeedFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply phoneFeedReply
		want  string
	}{
		{"object", phoneFeedReply{body: `{"releases":[]}`}, "JSON"},
		{"null", phoneFeedReply{body: `null`}, "list"},
		{"null entry", phoneFeedReply{body: `[null]`}, "release"},
		{"truncated", phoneFeedReply{body: `[{"draft":true}`}, "JSON"},
		{"trailing JSON", phoneFeedReply{body: `[] []`}, "JSON"},
		{"malformed pagination", phoneFeedReply{body: `[]`, header: http.Header{"Link": {`<broken; rel="next"`}}}, "pagination"},
		{"redirect refused", phoneFeedReply{status: 302, header: http.Header{"Location": {"https://other.invalid/collect"}}}, "302"},
		{"repository unavailable", phoneFeedReply{status: 404}, "404"},
		{"rate limited", phoneFeedReply{status: 429}, "429"},
		{"transport error", phoneFeedReply{err: errors.New("connection reset")}, "connection reset"},
		{"body read error", phoneFeedReply{reader: iotest.ErrReader(errors.New("read failed"))}, "read failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, tc.reply))
			if got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %+v, %v; want error containing %q", got, err, tc.want)
			}
		})
	}
}

type phoneFeedSpaces struct{}

func (phoneFeedSpaces) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestPhoneReleaseUpdateLargeHistory(t *testing.T) {
	const pages = 10
	replies := make([]phoneFeedReply, 0, pages)
	// Size representative of verbose API asset metadata; not used by lookup.
	metadata := strings.Repeat("x", 2<<10)
	total := 0
	for page := 1; page <= pages; page++ {
		entries := make([]phoneFeed, 100)
		for i := range entries {
			run := (page-1)*len(entries) + i + 1
			r := phoneReleaseFixture(fmt.Sprintf("v0.1.1-beta.%d", run), run, true)
			if page == 1 && i == 0 {
				r = phoneReleaseFixture("v0.1.0", 1010, false)
			}
			if page == pages && i == len(entries)-1 {
				r = phoneReleaseFixture("v0.1.1", 1020, false)
			}
			assets := r["assets"].([]phoneFeed)
			for len(assets) < 9 {
				assets = append(assets, phoneFeed{"name": fmt.Sprintf("desktop-%d.bin", len(assets)), "state": "uploaded"})
			}
			for _, asset := range assets {
				asset["description"] = metadata
			}
			r["assets"] = assets
			entries[i] = r
		}
		reply := phoneFeedReply{body: phoneFeedJSON(t, entries...)}
		if page < pages {
			reply.header = http.Header{"Link": {fmt.Sprintf(`<%s?per_page=100&page=%d>; rel="next"`, phoneTestAPI, page+1)}}
		}
		total += len(reply.body)
		replies = append(replies, reply)
	}
	if total <= 16<<20 {
		t.Fatalf("test history only has %d bytes; must exceed the old aggregate limit", total)
	}
	// Latest is absent from this unordered history, so it cannot bound the scan.
	latest := phoneFeedReply{latest: true, body: phoneJSON(t, phoneReleaseFixture("v0.1.2", 1030, false))}
	replies = slices.Insert(replies, 1, latest)
	got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, replies...))
	if got == nil || got.Version != "0.1.1" || err != nil {
		t.Fatalf("got %+v, %v; want the highest-code release on the last page", got, err)
	}
}

func TestPhoneReleaseUpdateBoundsPageBytes(t *testing.T) {
	first := phoneFeedReply{
		body:   phoneFeedJSON(t, phoneReleaseFixture("v0.1.0", 30, false)),
		header: http.Header{"Link": {`<https://api.github.com/repos/vicrdguez/tau-app/releases?per_page=100&page=2>; rel="next"`}},
	}
	oversized := phoneFeedReply{reader: io.MultiReader(strings.NewReader(`[]`), phoneFeedSpaces{})}
	got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, first, phoneFeedReply{latest: true, status: 404}, oversized))
	if got != nil || err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("got %+v, %v; want error, not a partial result, for an oversized page", got, err)
	}
}

func TestPhoneReleaseUpdateBoundsPagination(t *testing.T) {
	pages := make([]phoneFeedReply, 100)
	for i := range pages {
		pages[i] = phoneFeedReply{
			body:   `[]`,
			header: http.Header{"Link": {`<https://api.github.com/repos/vicrdguez/tau-app/releases?per_page=100&page=2>; rel="next"`}},
		}
	}
	got, err := checkPhoneUpdateWithTransport(t.Context(), 100, true, fakePhoneFeed(t, pages...))
	if got != nil || err == nil || !strings.Contains(err.Error(), "page limit") {
		t.Fatalf("got %+v, %v; want error for exhausting the page budget", got, err)
	}
}

func TestPhoneReleaseUpdateCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := phoneReleaseRoundTrip(func(r *http.Request) (*http.Response, error) {
		cancel()
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		default:
			t.Fatal("API request did not inherit caller cancellation")
			return nil, nil
		}
	})
	got, err := checkPhoneUpdateWithTransport(ctx, 100, true, transport)
	if got != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %+v, %v; want context.Canceled", got, err)
	}
}
