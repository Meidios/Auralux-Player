package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

func testKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
func testManifest(v string, b []byte) manifest {
	return manifest{Channel: "stable", Platform: "windows-x64", Product: "auralux", Version: v, File: setupName(v), Size: int64(len(b)), SHA256: fmt.Sprintf("%x", sha256.Sum256(b))}
}
func signFixture(t *testing.T, k *ecdsa.PrivateKey, m manifest) []byte {
	t.Helper()
	h := m.signingHash()
	r, s, err := ecdsa.Sign(rand.Reader, k, h[:])
	if err != nil {
		t.Fatal(err)
	}
	m.Signature = fmt.Sprintf("%064x%064x", r, s)
	return m.wire()
}

func TestUpdateSignedWire(t *testing.T) {
	pin, err := pinnedUpdateKey()
	if err != nil {
		t.Fatal(err)
	}
	m, err := verifyManifest(github200, pin)
	if err != nil || m.Version != "2.0.0" || m.Size != 5133731 || m.SHA256 != "bf678eb4a40714dbd6a409096a02aea17f8eb69cad7bad924636ac6089bc9a93" {
		t.Fatal("official wire incompatible", err)
	}
	key := testKey(t)
	m = testManifest("2.10.1", []byte("signed fixture"))
	for _, notes := range []*[]string{nil, {}, {"中文 <&> \u2028\u2029 \\u2028 \\\u2029\n"}} {
		m.Changelog = notes
		raw := signFixture(t, key, m)
		if _, err := verifyManifest(raw, &key.PublicKey); err != nil {
			t.Fatal(err)
		}
		if notes != nil && len(*notes) > 0 && !bytes.Contains(raw, []byte("中文 <&> \u2028\u2029 \\\\u2028 \\\\\u2029\\n")) {
			t.Fatal("incorrect JS escaping")
		}
	}
	raw := signFixture(t, key, m)
	if _, err := verifyManifest(raw, pin); err == nil {
		t.Fatal("accepted a different key")
	}
	for _, bad := range [][]byte{
		raw[:len(raw)-1], append([]byte("\xef\xbb\xbf"), raw...), append(bytes.Clone(raw), '\n'),
		bytes.Replace(raw, []byte("{"), []byte(`{"product":"auralux",`), 1),
		bytes.Replace(raw, []byte("{"), []byte(`{"url":"https://example.invalid",`), 1),
		bytes.Replace(raw, []byte(`"size":`), []byte(`"size": `), 1),
		bytes.Replace(raw, []byte("中文"), []byte("伪造"), 1),
		bytes.Repeat([]byte{' '}, manifestLimit+1),
	} {
		if _, err := verifyManifest(bad, &key.PublicKey); err == nil {
			t.Fatal("accepted invalid wire")
		}
	}
	for _, change := range []func(*manifest){
		func(m *manifest) { m.Product = "zipmerge" }, func(m *manifest) { m.Channel = "beta" }, func(m *manifest) { m.Platform = "windows-arm64" },
		func(m *manifest) { m.Version = "3.0.0"; m.File = setupName(m.Version) }, func(m *manifest) { m.Version = "2.01.1"; m.File = setupName(m.Version) },
		func(m *manifest) { m.File = "../app.exe" }, func(m *manifest) { m.Size = 0 }, func(m *manifest) { m.Size = maxSetupSize + 1 },
		func(m *manifest) { m.SHA256 = strings.ToUpper(m.SHA256) }, func(m *manifest) { m.Changelog = &[]string{strings.Repeat("字", 1366)} },
		func(m *manifest) { lines := make([]string, 65); m.Changelog = &lines },
	} {
		bad := m
		change(&bad)
		if _, err := verifyManifest(signFixture(t, key, bad), &key.PublicKey); err == nil {
			t.Fatal("accepted disallowed signed metadata")
		}
	}
	if checkTarget("2.10.0", "2.9.9") != errObsolete || checkTarget("2.9.9", "2.10.0") != nil || checkTarget("2.0.0", "3.0.0") != errInvalid {
		t.Fatal("release order")
	}
}

func mockSources(files map[string][]byte) *http.Client {
	return &http.Client{Transport: mockReleaseHTTP(func(req *http.Request) (*http.Response, error) {
		data, ok := files[req.URL.String()]
		if !ok {
			return nil, errors.New("offline")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
	})}
}
func mockGitHub(m manifest, raw []byte) githubMetadata {
	return githubMetadata{Tag: "v" + m.Version, Assets: []releaseAsset{
		{Name: m.File, State: "uploaded", URL: githubURL(m.Version, m.File), Size: m.Size, Digest: "sha256:" + m.SHA256},
		{Name: "latest.json", State: "uploaded", URL: githubURL(m.Version, "latest.json"), Size: int64(len(raw)), Digest: fmt.Sprintf("sha256:%x", sha256.Sum256(raw))},
	}}
}

func TestUpdateSourceSelection(t *testing.T) {
	key := testKey(t)
	ctx := context.Background()
	pkg := []byte("installer")
	m := testManifest("2.10.0", pkg)
	m.Changelog = &[]string{"signed notes"}
	raw := signFixture(t, key, m)
	other := signFixture(t, key, testManifest("2.9.1", pkg))
	conflict := signFixture(t, key, testManifest(m.Version, []byte("different")))
	newerCOS := signFixture(t, key, testManifest("2.10.1", pkg))
	for _, tc := range []struct {
		name            string
		cos             []byte
		github          bool
		version         string
		fromCOS, fromGH bool
		failure         error
	}{
		{"both", raw, true, m.Version, true, true, nil},
		{"offline COS", nil, true, m.Version, false, true, nil},
		{"bad COS", []byte("{}"), true, m.Version, false, true, nil},
		{"offline GitHub", raw, false, m.Version, true, false, nil},
		{"COS behind", other, true, m.Version, false, true, nil},
		{"GitHub behind", newerCOS, true, "2.10.1", true, false, nil},
		{"conflict", conflict, true, "", false, false, errConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{}
			if tc.github {
				files[latestAPI], _ = json.Marshal(mockGitHub(m, raw))
				files[githubURL(m.Version, "latest.json")] = raw
			}
			if tc.cos != nil {
				files[cosBase+"latest.json"] = tc.cos
			}
			r, err := checkSources(ctx, mockSources(files), &key.PublicKey)
			if err != tc.failure || r.version() != tc.version || r.cos != tc.fromCOS || r.github != tc.fromGH {
				t.Fatal(r.Tag, r.cos, r.github, err)
			}
			if tc.version == m.Version && r.Body != "signed notes" {
				t.Fatal("wrong notes")
			}
		})
	}
	if _, err := checkSources(ctx, mockSources(nil), &key.PublicKey); err == nil {
		t.Fatal("offline reported current")
	}
	for _, change := range []func(*githubMetadata){
		func(g *githubMetadata) { g.Assets = g.Assets[:1] }, func(g *githubMetadata) { g.Draft = true }, func(g *githubMetadata) { g.Prerelease = true },
		func(g *githubMetadata) { g.Assets[1].URL = "https://example.invalid/latest.json" },
		func(g *githubMetadata) { g.Assets[0].URL = "https://example.invalid/setup.exe" },
		func(g *githubMetadata) { g.Assets[0].Digest = "sha256:" + strings.Repeat("0", 64) },
		func(g *githubMetadata) { g.Assets[0].Size++ }, func(g *githubMetadata) { g.Assets = append(g.Assets, g.Assets[0]) },
	} {
		g := mockGitHub(m, raw)
		change(&g)
		data, _ := json.Marshal(g)
		if _, err := checkGitHub(ctx, mockSources(map[string][]byte{latestAPI: data, githubURL(m.Version, "latest.json"): raw}), &key.PublicKey); err == nil {
			t.Fatal("invalid GitHub metadata accepted")
		}
	}
}

func TestUpdateFallbackAndCancel(t *testing.T) {
	pkg := []byte("trusted installer")
	r := fixtureRelease(pkg)
	r.cos = true
	for _, mode := range []string{"offline", "corrupt", "cancel", "both bad", "different version"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			c := &http.Client{Transport: mockReleaseHTTP(func(req *http.Request) (*http.Response, error) {
				calls++
				data := bytes.Repeat([]byte{'?'}, len(pkg))
				switch req.URL.String() {
				case cosURL(r.version()):
					if mode == "offline" {
						return nil, errors.New("offline")
					}
				case githubURL(r.version(), r.target.File):
					if mode != "both bad" {
						data = pkg
					}
				default:
					t.Fatal("unexpected URL")
				}
				return fixtureClient(200, data).Transport.RoundTrip(req)
			})}
			chosen := r
			chosen.github = mode != "different version"
			dir := t.TempDir()
			path, err := fetchSetup(ctx, c, chosen, dir, func(n int64) {
				if mode == "cancel" {
					cancel()
				}
			})
			if mode == "offline" || mode == "corrupt" {
				b, e := os.ReadFile(path)
				if err != nil || e != nil || calls != 2 || !bytes.Equal(b, pkg) {
					t.Fatal(err, e, calls)
				}
				return
			}
			files, _ := os.ReadDir(dir)
			if err == nil || len(files) != 0 || path != "" || (mode != "both bad" && calls != 1) {
				t.Fatal("unsafe retry or partial file", calls, err)
			}
		})
	}
}

func TestUpdateProbeProtocol(t *testing.T) {
	ctx := context.Background()
	k := testKey(t)
	pkg := []byte("test")
	const live = "--meidios-update-probe"
	const info = "--meidios-update-probe-info"
	run := func(args []string, files map[string][]byte) ([]byte, error) {
		return runProbe(ctx, args, mockSources(files), &k.PublicKey)
	}
	got, err := run([]string{info}, nil)
	if err != nil || string(got) != `{"channel":"stable","platform":"windows-x64","product":"auralux","protocol":"Meidios.UpdateProbe.v1","running":"`+appVersion+`"}`+"\n" {
		t.Fatal("info", err)
	}
	for _, args := range [][]string{nil, {info, "2.0.1"}, {live, "--url"}, {"--version"}} {
		if _, err := run(args, nil); err == nil {
			t.Fatal("override accepted")
		}
	}
	files := map[string][]byte{cosBase + "latest.json": signFixture(t, k, testManifest(appVersion, pkg))}
	line, err := run([]string{live}, files)
	if err != nil || !bytes.Contains(line, []byte(`"phase":"current"`)) || !bytes.Contains(line, []byte(`"downloaded":false`)) {
		t.Fatal("current", err)
	}
	m := testManifest("2.10.0", pkg)
	files[cosBase+"latest.json"] = signFixture(t, k, m)
	for _, bad := range [][]byte{nil, []byte("fake"), []byte("test!")} {
		files[cosURL(m.Version)] = bad
		if b, err := run([]string{live}, files); err == nil || b != nil {
			t.Fatal("bad probe download accepted")
		}
	}
	files[cosURL(m.Version)] = pkg
	line, err = run([]string{live}, files)
	want := fmt.Sprintf(`{"channel":"stable","downloaded":true,"file":"%s","phase":"available","platform":"windows-x64","product":"auralux","protocol":"Meidios.UpdateProbe.v1","running":"%s","sha256":"%s","size":4,"version":"2.10.0"}`+"\n", m.File, appVersion, m.SHA256)
	if err != nil || string(line) != want {
		t.Fatal("available mismatch", err)
	}
}

func TestUpdateTransportPolicy(t *testing.T) {
	ctx := context.Background()
	for status, want := range map[int]error{404: errMissing, 403: errDenied, 429: errRate, 503: errHTTP} {
		if _, err := fetchRelease(ctx, fixtureClient(status, nil)); err != want {
			t.Fatal(status, err)
		}
	}
	c := &http.Client{Transport: mockReleaseHTTP(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "release-assets.githubusercontent.com" {
			return fixtureClient(200, []byte("ok")).Transport.RoundTrip(req)
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://release-assets.githubusercontent.com/asset"}}, Body: http.NoBody}, nil
	})}
	for _, u := range []string{cosBase + "latest.json", cosURL("2.1.0"), latestAPI} {
		if _, err := readMetadata(ctx, c, u, 100); !errors.Is(err, errInvalid) {
			t.Fatal("redirect followed")
		}
	}
	if _, err := readMetadata(ctx, c, githubURL("2.1.0", "latest.json"), 100); err != nil {
		t.Fatal("blocked release CDN")
	}
}
