package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

type releaseAsset struct {
	Name   string
	URL    string `json:"browser_download_url"`
	Size   int64
	Digest string
	State  string
}
type githubMetadata struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Assets            []releaseAsset
}

func githubURL(v, name string) string { return releasesURL + "/download/v" + v + "/" + name }
func cosURL(v string) string          { return cosBase + "releases/" + v + "/" + setupName(v) }

// Never deserialize network input into stableRelease. Only verified
// manifests can reach the UI, cache validation or download path.
type stableRelease struct {
	Tag, Body   string
	target      manifest
	cos, github bool
}

func (r stableRelease) version() string { return strings.TrimPrefix(r.Tag, "v") }
func (r stableRelease) page() string    { return releasesURL + "/tag/" + r.Tag }
func (r stableRelease) setup() (releaseAsset, bool) {
	m := r.target
	if !supported(m.Version) || r.Tag != "v"+m.Version || m.File != setupName(m.Version) || m.Size <= 0 || m.Size > maxSetupSize || !validDigest(m.SHA256) || (!r.cos && !r.github) {
		return releaseAsset{}, false
	}
	u := githubURL(m.Version, m.File)
	if r.cos {
		u = cosURL(m.Version)
	}
	return releaseAsset{Name: m.File, Size: m.Size, Digest: "sha256:" + m.SHA256, URL: u}, true
}

func checkTarget(running, target string) error {
	if !supported(running) || !supported(target) {
		return errInvalid
	}
	if newer(running, target) {
		return errObsolete
	}
	return nil
}

func checkedRelease(raw []byte, key *ecdsa.PublicKey, cos bool) (stableRelease, error) {
	m, err := verifyManifest(raw, key)
	if err != nil {
		return stableRelease{}, err
	}
	if err := checkTarget(appVersion, m.Version); err != nil {
		return stableRelease{}, err
	}
	r := stableRelease{Tag: "v" + m.Version, target: m, cos: cos, github: !cos}
	if m.Changelog != nil {
		r.Body = strings.Join(*m.Changelog, "\n")
	}
	return r, nil
}

func checkCOS(ctx context.Context, c *http.Client, key *ecdsa.PublicKey) (stableRelease, error) {
	raw, err := readMetadata(ctx, c, cosBase+"latest.json", manifestLimit)
	if err != nil {
		return stableRelease{}, err
	}
	return checkedRelease(raw, key, true)
}

func (g githubMetadata) asset(name string, limit int64) (releaseAsset, bool, error) {
	var found releaseAsset
	for _, a := range g.Assets {
		if a.Name != name {
			continue
		}
		if found.Name != "" || a.State != "uploaded" || a.Size <= 0 || a.Size > limit || a.URL != releasesURL+"/download/"+g.Tag+"/"+name || !strings.HasPrefix(a.Digest, "sha256:") || !validDigest(a.Digest[7:]) {
			return releaseAsset{}, false, errInvalid
		}
		found = a
	}
	return found, found.Name != "", nil
}

func checkGitHub(ctx context.Context, c *http.Client, key *ecdsa.PublicKey) (stableRelease, error) {
	b, err := readMetadata(ctx, c, latestAPI, 1<<20)
	if err != nil {
		return stableRelease{}, err
	}
	var g githubMetadata
	if json.Unmarshal(b, &g) != nil || g.Draft || g.Prerelease || !strings.HasPrefix(g.Tag, "v") || !supported(g.Tag[1:]) {
		return stableRelease{}, errInvalid
	}
	installer, ok, err := g.asset(setupName(g.Tag[1:]), maxSetupSize)
	if err != nil || !ok {
		return stableRelease{}, errInvalid
	}
	meta, has, err := g.asset("latest.json", manifestLimit)
	if err != nil {
		return stableRelease{}, err
	}
	var raw []byte
	if has {
		raw, err = readMetadata(ctx, c, meta.URL, manifestLimit)
		if err != nil {
			return stableRelease{}, err
		}
		if int64(len(raw)) != meta.Size || fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) != meta.Digest {
			return stableRelease{}, errInvalid
		}
	} else if g.Tag == "v2.0.0" {
		raw = github200
	} else {
		return stableRelease{}, errInvalid
	}
	r, err := checkedRelease(raw, key, false)
	if err != nil {
		return stableRelease{}, err
	}
	a, ok := r.setup()
	if !ok || g.Tag != r.Tag || installer.Size != a.Size || installer.Digest != a.Digest || installer.URL != a.URL {
		return stableRelease{}, errInvalid
	}
	return r, nil
}

func fetchRelease(ctx context.Context, c *http.Client) (stableRelease, error) {
	key, err := pinnedUpdateKey()
	if err != nil {
		return stableRelease{}, err
	}
	return checkSources(ctx, c, key)
}

func checkSources(ctx context.Context, c *http.Client, key *ecdsa.PublicKey) (stableRelease, error) {
	// Bound the entire check, including the second GitHub request.
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	type result struct {
		r   stableRelease
		err error
	}
	ch := make(chan result, 1)
	go func() { r, e := checkGitHub(check, c, key); ch <- result{r, e} }()
	cos, ce := checkCOS(check, c, key)
	gh := <-ch
	if ctx.Err() != nil {
		return stableRelease{}, ctx.Err()
	}
	if ce != nil {
		if gh.err == nil {
			return gh.r, nil
		}
		// Prefer actionable trust failures over incidental transport errors.
		if gh.err == errInvalid || gh.err == errObsolete || ce == errMissing {
			return stableRelease{}, gh.err
		}
		return stableRelease{}, ce
	}
	if gh.err != nil || newer(cos.version(), gh.r.version()) {
		return cos, nil
	}
	if newer(gh.r.version(), cos.version()) {
		return gh.r, nil
	}
	if cos.target.SHA256 != gh.r.target.SHA256 || cos.target.Size != gh.r.target.Size {
		return stableRelease{}, errConflict
	}
	cos.github = true
	return cos, nil
}
