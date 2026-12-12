package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type updateRoundTrip func(*http.Request) (*http.Response, error)

func (f updateRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func updateResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status, Header: make(http.Header),
		ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)),
	}
}

const updateTestHash = "9edd4ccdef3a50624e21e2bc381d3e0c4be15a466d93e0c0713adfcb67ffd66f"

func TestCheckReleaseSources(t *testing.T) {
	official := fmt.Sprintf(`{"version":"1.9.46","versionCode":58,"apk":{"name":%q,"url":%q,"size":33667257,"sha256":%q}}`, websiteAPKName, websiteAPKURL, updateTestHash)
	releases := fmt.Sprintf(`[{"tag_name":"client-v1.9.47","draft":false,"prerelease":true},
		{"tag_name":"client-v1.9.46","draft":false,"prerelease":false,"body":"versionCode 58","assets":[
		{"name":"moontvplus-phone-1.9.46-release-signed.apk.json"},
		{"name":"moontvplus-phone-1.9.46-release-signed.apk","size":33667257,"digest":"sha256:%s"}]}]`, updateTestHash)
	sidecar := fmt.Sprintf(`{"Version":"1.9.46","VersionCode":58,"Size":33667257,"SHA256":%q,"PrefixSHA256":%q}`, updateTestHash, strings.Repeat("a", 64))

	for _, tc := range []struct {
		name        string
		installed   int64
		apiStatus   int
		webOK       bool
		website     string
		wantVersion string
		wantWebsite bool
		wantErr     error
	}{
		{name: "paginated API", installed: 57, apiStatus: 200, wantVersion: "1.9.46"},
		{name: "API already current", installed: 58, apiStatus: 200},
		{name: "rate limit and public web", installed: 57, apiStatus: 403, webOK: true, wantVersion: "1.9.46"},
		{name: "rate limit and website fallback", installed: 57, apiStatus: 403, website: official, wantVersion: "1.9.46", wantWebsite: true},
		{name: "website already current", installed: 58, apiStatus: 429, website: official, wantWebsite: true},
		{name: "website stale", installed: 59, apiStatus: 403, website: official, wantErr: errUpdateStale},
		{name: "foreign APK URL", installed: 57, apiStatus: 403, website: strings.Replace(official, updateHost, "example.com", 1), wantErr: errUpdateManifest},
		{name: "invalid digest", installed: 57, apiStatus: 403, website: strings.Replace(official, updateTestHash, "invalid", 1), wantErr: errUpdateManifest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			github := &http.Client{Transport: updateRoundTrip(func(req *http.Request) (*http.Response, error) {
				if req.Header.Get("Authorization") != "" || req.Header.Get("Accept-Encoding") != "identity" ||
					req.Header.Get("User-Agent") != "MoonTVPlus Android Updater" {
					t.Fatalf("unexpected request headers: %v", req.Header)
				}
				switch req.URL.String() {
				case releaseAPI + "?per_page=20&page=1":
					if tc.apiStatus != 200 {
						return updateResponse(tc.apiStatus, ""), nil
					}
					res := updateResponse(200, `[{"tag_name":"v1.0.0","draft":false,"prerelease":false}]`)
					res.Header.Set("Link", `<https://api.github.com/repositories/123/releases?page=2>; rel="next"`)
					return res, nil
				case releaseAPI + "?per_page=20&page=2":
					return updateResponse(200, releases), nil
				case releaseWeb:
					if tc.webOK {
						return updateResponse(200, `<section id="release-client-v1.9.46"><div class="markdown-body">versionCode 58</div></section>`), nil
					}
					return nil, context.DeadlineExceeded
				case (releaseManifest{Version: "1.9.46"}).assetURL("moontvplus-phone-1.9.46-release-signed.apk.json"):
					return updateResponse(200, sidecar), nil
				default:
					t.Fatalf("unexpected GitHub request: %s", req.URL)
					return nil, nil
				}
			})}
			website := &http.Client{Transport: updateRoundTrip(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != websiteManifestURL || tc.website == "" {
					t.Fatalf("unexpected website request: %s", req.URL)
				}
				return updateResponse(200, tc.website), nil
			})}
			got, err := checkReleaseSources(context.Background(), github, website, tc.installed)
			if !errors.Is(err, tc.wantErr) || got.Version != tc.wantVersion || got.fromWebsite != tc.wantWebsite {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestUpdateLooksPastInstalledRelease(t *testing.T) {
	client := &http.Client{Transport: updateRoundTrip(func(req *http.Request) (*http.Response, error) {
		version, build := "1.9.47", 59
		page := req.URL.Query().Get("page")
		if page == "1" {
			version, build = "1.9.46", 58
		}
		body := fmt.Sprintf(`[{"tag_name":"client-v%s","draft":false,"prerelease":false,"body":"versionCode %d","assets":[{"name":"moontvplus-phone-%s-release-signed.apk","size":33667257,"digest":"sha256:%s"}]}]`,
			version, build, version, updateTestHash)
		res := updateResponse(http.StatusOK, body)
		if page == "1" {
			res.Header.Set("Link", `<https://api.github.com/repositories/123/releases?page=2>; rel="next"`)
		}
		return res, nil
	})}
	got, err := githubAPIUpdate(t.Context(), client, 58)
	if err != nil || got.VersionCode != 59 {
		t.Fatalf("unexpected update: %+v, %v", got, err)
	}
}

func TestWebsiteDownloadChecksFullDigest(t *testing.T) {
	apk := bytes.Repeat([]byte{'a'}, probeBytes+1)
	m := releaseManifest{Version: "1.9.46", VersionCode: 58, Size: int64(len(apk)), SHA256: fmt.Sprintf("%x", sha256.Sum256(apk)), fromWebsite: true}
	for _, test := range []struct {
		name    string
		payload string
		wantErr bool
	}{
		{name: "full response without range", payload: string(apk)},
		{name: "same length altered tail", payload: string(apk[:probeBytes]) + "b", wantErr: true},
		{name: "short response", payload: string(apk[:probeBytes]), wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: updateRoundTrip(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != websiteAPKURL || req.Header.Get("Range") != "" {
					t.Fatalf("unexpected full download request: %s", req.URL)
				}
				return updateResponse(200, test.payload), nil
			})}
			file, err := os.Create(filepath.Join(t.TempDir(), "update.apk"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			err = fetchReleaseAPK(context.Background(), client, m, releaseProbe{address: websiteAPKURL}, file, func(string, int64) {})
			if (err != nil) != test.wantErr {
				t.Fatalf("download error = %v, want error = %t", err, test.wantErr)
			}
		})
	}
}
