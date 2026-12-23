package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const appVersion = "2.0.1"
const projectURL = "https://github.com/Meidios/Auralux-Player"
const releasesURL = projectURL + "/releases"
const latestAPI = "https://api.github.com/repos/Meidios/Auralux-Player/releases/latest"
const maxSetupSize = 512 << 20

var stableVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

func newer(a, b string) bool {
	if !stableVersion.MatchString(a) || !stableVersion.MatchString(b) {
		return false
	}
	aa, bb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range aa {
		x, _ := strconv.Atoi(aa[i])
		y, _ := strconv.Atoi(bb[i])
		if x != y {
			return x > y
		}
	}
	return false
}

var (
	errConflict  = errors.New("两个更新源的安装包不一致")
	errMissing   = errors.New("未找到更新清单")
	errDenied    = errors.New("更新源拒绝访问")
	errRate      = errors.New("检查过于频繁")
	errHTTP      = errors.New("更新源暂不可用")
	errIntegrity = errors.New("安装包大小或 SHA-256 不符，已丢弃下载")
)

func allowRedirect(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Fragment == "" && (u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com")
}

var updateTransport = &http.Transport{
	Proxy:                  http.ProxyFromEnvironment,
	DialContext:            (&net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:      true,
	TLSHandshakeTimeout:    8 * time.Second,
	ResponseHeaderTimeout:  12 * time.Second,
	IdleConnTimeout:        30 * time.Second,
	MaxResponseHeaderBytes: 64 << 10,
	DisableCompression:     true,
}

func updateClient(download bool) *http.Client {
	timeout := 15 * time.Second
	if download {
		timeout = 15 * time.Minute
	}
	return &http.Client{Transport: updateTransport, Timeout: timeout}
}

func getUpdate(ctx context.Context, c *http.Client, u string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errInvalid
	}
	req.Header.Set("User-Agent", "AuraluxPlayer/"+appVersion)
	req.Header.Set("Cache-Control", "no-cache")
	if u == latestAPI {
		req.Header.Set("Accept", "application/vnd.github+json")
	}
	client := *c
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if !strings.HasPrefix(u, releasesURL+"/download/") || len(via) > 5 || !allowRedirect(next.URL) {
			return errInvalid
		}
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == http.StatusOK {
		return res, nil
	}
	res.Body.Close()
	switch res.StatusCode {
	case 404:
		return nil, errMissing
	case 401, 403:
		if res.Header.Get("X-RateLimit-Remaining") == "0" {
			return nil, errRate
		}
		return nil, errDenied
	case 429:
		return nil, errRate
	}
	return nil, errHTTP
}

func readMetadata(ctx context.Context, c *http.Client, u string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := getUpdate(ctx, c, u)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.ContentLength > limit {
		return nil, errInvalid
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit || (res.ContentLength >= 0 && int64(len(b)) != res.ContentLength) {
		return nil, errInvalid
	}
	return b, nil
}

// Both the player and the probe verify the actual byte stream. The probe
// supplies io.Discard so it never creates an executable or a cache entry.
func streamSetup(ctx context.Context, c *http.Client, a releaseAsset, dst io.Writer, progress func(int64)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(30*time.Second, cancel)
	defer idle.Stop()
	res, err := getUpdate(ctx, c, a.URL)
	if err != nil {
		if err == errMissing {
			return errHTTP
		}
		return err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != a.Size {
		return errIntegrity
	}
	h := sha256.New()
	reader := io.LimitReader(res.Body, a.Size+1)
	writer := io.MultiWriter(dst, h)
	buf := make([]byte, 64<<10)
	var n int64
	for {
		count, readErr := reader.Read(buf)
		if count > 0 {
			idle.Reset(30 * time.Second)
			if _, err = writer.Write(buf[:count]); err != nil {
				return err
			}
			n += int64(count)
			if progress != nil {
				progress(n)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if n != a.Size || "sha256:"+hex.EncodeToString(h.Sum(nil)) != a.Digest {
		return errIntegrity
	}
	return nil
}

func fetchSetup(ctx context.Context, c *http.Client, r stableRelease, dir string, progress func(int64)) (string, error) {
	a, ok := r.setup()
	if !ok || !newer(r.version(), appVersion) {
		return "", errInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "Auralux-*.part")
	if err != nil {
		return "", err
	}
	name := f.Name()
	defer func() { f.Close(); os.Remove(name) }()
	err = streamSetup(ctx, c, a, f, progress)
	var local *os.PathError
	if err != nil && ctx.Err() == nil && r.cos && r.github && !errors.As(err, &local) {
		if e := f.Truncate(0); e != nil {
			return "", e
		}
		if _, e := f.Seek(0, io.SeekStart); e != nil {
			return "", e
		}
		if progress != nil {
			progress(0)
		}
		a.URL = githubURL(r.version(), a.Name)
		err = streamSetup(ctx, c, a, f, progress)
	}
	if err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	path := filepath.Join(dir, a.Name)
	if err = os.Rename(name, path); err != nil {
		return "", err
	}
	return path, nil
}
