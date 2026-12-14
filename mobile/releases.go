package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	phoneReleaseRepo     = "vicrdguez/tau-app"
	phoneReleaseAPI      = "https://api.github.com/repos/" + phoneReleaseRepo + "/releases"
	phoneReleaseDownload = "https://github.com/" + phoneReleaseRepo + "/releases/download/"
	phoneReleaseBytes    = 16 << 20 // Per response; history is bounded by pages and time.
	phoneReleasePages    = 100
	phoneCodeBase        = 100
	phoneMaxCode         = 2_100_000_000
)

var (
	// Release identity format shared with tools/release/decide.py.
	phoneReleaseTag    = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-beta\.([1-9][0-9]*))?$`)
	phoneReleaseMarker = regexp.MustCompile(`(?m)^<!-- tau-release: (.+) -->\r?$`)
	phoneReleaseSHA    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	phoneReleaseLink   = regexp.MustCompile(`^<[^<>]+>\s*;\s*rel="([^"\s]+)"\s*(?:,|$)`)

	errPhoneReleaseNotFound = errors.New("unexpected HTTP status 404")
)

type phoneUpdate struct{ Version, URL string }

// checkPhoneUpdate checks public GitHub releases; nil, nil means no newer
// eligible APK. The caller owns lifecycle, release-build gating and preferences.
func checkPhoneUpdate(ctx context.Context, installedCode int, beta bool) (*phoneUpdate, error) {
	// A private transport has no proxy, cookie jar, request credentials or
	// redirect handling. In particular, it does not use http.DefaultTransport.
	transport := &http.Transport{MaxResponseHeaderBytes: 64 << 10}
	defer transport.CloseIdleConnections()
	return checkPhoneUpdateWithTransport(ctx, installedCode, beta, transport)
}

func checkPhoneUpdateWithTransport(ctx context.Context, installedCode int, beta bool, transport http.RoundTripper) (*phoneUpdate, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	if !beta {
		// Tau's publisher marks the newest stable (and highest stable code) Latest.
		update, code, err := readPhoneLatestRelease(ctx, transport)
		if err != nil {
			return nil, fmt.Errorf("GitHub latest release: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("GitHub latest release: %w", err)
		}
		if update != nil {
			if code <= installedCode {
				return nil, nil
			}
			return update, nil
		}
	}

	// Like MyGo, rely on GitHub's newest-first list to treat pages after
	// a beta stop boundary (installed release or confirmed Latest stable)
	// as history. List order is not Android code order: compare codes on
	// every page read, and read to the end if neither boundary is found.
	var best, latest *phoneUpdate
	bestCode, latestCode := installedCode, 0
	checkedLatest := false
	for page := 1; page <= phoneReleasePages; page++ {
		releases, next, err := readPhoneReleasePage(ctx, transport, page)
		if err != nil {
			return nil, fmt.Errorf("GitHub releases page %d: %w", page, err)
		}
		foundInstalled := false
		stableCodes := map[string]int{}
		for i, release := range releases {
			update, code, err := release.phoneAPK(beta)
			if err != nil {
				return nil, fmt.Errorf("GitHub releases page %d, release %d: %w", page, i+1, err)
			}
			if update == nil {
				continue
			}
			if code > bestCode {
				best, bestCode = update, code
			}
			if beta && next {
				foundInstalled = foundInstalled || code == installedCode
				if !*release.Prerelease {
					stableCodes[update.Version] = code
				}
			}
		}
		if !foundInstalled && len(stableCodes) > 0 && !checkedLatest {
			checkedLatest = true
			// Latest is only a pagination hint here. If it can't be confirmed,
			// keep scanning rather than stop at an arbitrary older stable.
			latest, latestCode, _ = readPhoneLatestRelease(ctx, transport)
		}
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("checking GitHub releases: %w", err)
		}
		if !next || foundInstalled || (latest != nil && stableCodes[latest.Version] == latestCode) {
			return best, nil
		}
	}
	return nil, errors.New("GitHub release feed exceeded the page limit")
}

func readPhoneLatestRelease(ctx context.Context, transport http.RoundTripper) (*phoneUpdate, int, error) {
	var release phoneRelease
	_, err := readPhoneReleaseJSON(ctx, transport, "/latest", &release)
	if errors.Is(err, errPhoneReleaseNotFound) {
		// The list distinguishes no Latest release from an unavailable repo.
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	// An incomplete Latest is not a candidate; look for a completed stable in the list.
	return release.phoneAPK(false)
}

func readPhoneReleasePage(ctx context.Context, transport http.RoundTripper, page int) ([]phoneRelease, bool, error) {
	var releases []phoneRelease
	header, err := readPhoneReleaseJSON(ctx, transport, "?per_page=100&page="+strconv.Itoa(page), &releases)
	if err != nil {
		return nil, false, err
	}
	if releases == nil {
		return nil, false, errors.New("expected a release list")
	}
	// Only the presence of rel="next" is used. The feed never supplies a
	// request URL, even when GitHub emits links using a numeric repository ID.
	next := false
	for _, line := range header.Values("Link") {
		for links := strings.TrimSpace(line); links != ""; {
			match := phoneReleaseLink.FindStringSubmatch(links)
			if match == nil {
				return nil, false, errors.New("invalid release pagination Link header")
			}
			next = next || match[1] == "next"
			links = strings.TrimSpace(links[len(match[0]):])
		}
	}
	return releases, next, nil
}

func readPhoneReleaseJSON(ctx context.Context, transport http.RoundTripper, suffix string, dst any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, phoneReleaseAPI+suffix, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errPhoneReleaseNotFound
	default:
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, phoneReleaseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if len(data) > phoneReleaseBytes {
		return nil, errors.New("release response is too large")
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return nil, fmt.Errorf("invalid release JSON: %w", err)
	}
	return resp.Header, nil
}

type phoneRelease struct {
	Tag         string `json:"tag_name"`
	Draft       *bool  `json:"draft"`
	Prerelease  *bool  `json:"prerelease"`
	PublishedAt string `json:"published_at"`
	Body        string `json:"body"`
	Assets      []phoneReleaseAsset
}

type phoneReleaseAsset struct {
	Name, State string
	URL         string `json:"browser_download_url"`
}

func (r phoneRelease) phoneAPK(beta bool) (*phoneUpdate, int, error) {
	if r.Draft == nil {
		return nil, 0, errors.New("missing draft flag")
	}
	if *r.Draft {
		return nil, 0, nil
	}
	if r.Prerelease == nil {
		return nil, 0, errors.New("missing prerelease flag")
	}
	if (!beta && *r.Prerelease) || r.PublishedAt == "" {
		return nil, 0, nil
	}
	if _, err := time.Parse(time.RFC3339, r.PublishedAt); err != nil {
		return nil, 0, errors.New("invalid published_at timestamp")
	}

	tag := phoneReleaseTag.FindStringSubmatch(r.Tag)
	if tag == nil || (tag[4] != "") != *r.Prerelease {
		return nil, 0, errors.New("invalid release tag or conflicting prerelease flag")
	}
	run, err := phoneReleaseRun(r.Body)
	if err != nil {
		return nil, 0, err
	}
	if *r.Prerelease && tag[4] != strconv.Itoa(run) {
		return nil, 0, errors.New("beta tag does not match marker run number")
	}
	version, code := r.Tag[1:], phoneCodeBase+run
	name := fmt.Sprintf("tau-phone-%s-%d.apk", version, code)
	if r.Assets == nil {
		return nil, 0, errors.New("missing assets list")
	}
	var apk, sums *phoneReleaseAsset
	for i := range r.Assets {
		asset := &r.Assets[i]
		switch {
		case asset.Name == "":
			return nil, 0, errors.New("invalid release asset name")
		case asset.Name == "SHA256SUMS":
			if sums != nil {
				return nil, 0, errors.New("multiple SHA256SUMS assets")
			}
			sums = asset
		case strings.HasPrefix(asset.Name, "tau-phone-") && strings.HasSuffix(asset.Name, ".apk"):
			if asset.Name != name || apk != nil {
				return nil, 0, errors.New("APK asset does not uniquely match the release version and code")
			}
			apk = asset
		}
	}
	for _, asset := range []*phoneReleaseAsset{apk, sums} {
		if asset != nil && asset.State != "starter" && asset.State != "uploaded" {
			return nil, 0, errors.New("invalid release asset upload state")
		}
	}
	if apk == nil || sums == nil || apk.State != "uploaded" || sums.State != "uploaded" {
		return nil, 0, nil
	}
	url := phoneReleaseDownload + r.Tag + "/" + name
	if apk.URL != url {
		return nil, 0, errors.New("APK URL is not the public download for this tag")
	}
	return &phoneUpdate{Version: version, URL: url}, code, nil
}

func phoneReleaseRun(body string) (int, error) {
	matches := phoneReleaseMarker.FindAllStringSubmatch(body, 2)
	var fields map[string]json.RawMessage
	var sha string
	var id uint64
	var run int
	if len(matches) != 1 || json.Unmarshal([]byte(matches[0][1]), &fields) != nil || len(fields) != 3 ||
		json.Unmarshal(fields["sha"], &sha) != nil || !phoneReleaseSHA.MatchString(sha) || sha == strings.Repeat("0", 40) ||
		json.Unmarshal(fields["run_id"], &id) != nil || id == 0 ||
		json.Unmarshal(fields["run_number"], &run) != nil || run <= 0 || run > phoneMaxCode-phoneCodeBase {
		return 0, errors.New("missing or invalid Tau release marker")
	}
	return run, nil
}
