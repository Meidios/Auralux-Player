package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// Copy only an exact signed match. Never execute or modify a Downloads file.
func copyDownloadedSetup(ctx context.Context, dir string, asset releaseAsset, dst *os.File, progress func(int64)) (bool, error) {
	if dir == "" {
		return false, nil
	}
	path := filepath.Join(dir, asset.Name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != asset.Size {
		return false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, nil
	}
	defer f.Close()
	digest := sha256.New()
	buf := make([]byte, 64<<10)
	var n int64
	r := io.LimitReader(f, asset.Size+1)
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		count, readErr := r.Read(buf)
		if count > 0 {
			if _, err := dst.Write(buf[:count]); err != nil {
				return false, err
			}
			digest.Write(buf[:count])
			n += int64(count)
			if progress != nil {
				progress(n)
			}
		}
		if readErr == io.EOF && n == asset.Size && "sha256:"+hex.EncodeToString(digest.Sum(nil)) == asset.Digest {
			return true, nil
		}
		if readErr != nil {
			break
		}
	}
	if err := dst.Truncate(0); err != nil {
		return false, err
	}
	if _, err := dst.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	if progress != nil {
		progress(0)
	}
	return false, nil
}

func cachedInstallerPath(dir string, r stableRelease) string {
	a, ok := r.setup()
	if !ok || !newer(r.version(), appVersion) {
		return ""
	}
	path := filepath.Join(dir, a.Name)
	if st, err := os.Lstat(path); err != nil || !st.Mode().IsRegular() || st.Size() != a.Size {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, a.Size+1))
	if err != nil || n != a.Size || "sha256:"+hex.EncodeToString(h.Sum(nil)) != a.Digest {
		return ""
	}
	return path
}

func fetchSetup(ctx context.Context, c *http.Client, r stableRelease, dir string, progress func(int64)) (string, error) {
	return fetchSetupFrom(ctx, c, r, dir, "", progress)
}

func fetchSetupFrom(ctx context.Context, c *http.Client, r stableRelease, dir, downloads string, progress func(int64)) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	a, ok := r.setup()
	if !ok || !newer(r.version(), appVersion) {
		return "", errInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	// A verified cache is reusable across windows and process restarts. The
	// manifest remains the source of truth for the version, size and digest.
	if path := cachedInstallerPath(dir, r); path != "" {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return path, nil
	}
	f, err := os.CreateTemp(dir, "Auralux-*.part")
	if err != nil {
		return "", err
	}
	name := f.Name()
	defer func() { f.Close(); os.Remove(name) }()
	copied, err := copyDownloadedSetup(ctx, downloads, a, f, progress)
	if err != nil {
		return "", err
	}
	if !copied {
		err = streamSetup(ctx, c, a, f, progress)
	}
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
		// The cache is application-owned. Replace only the stale file in this
		// directory, never a user-selected download outside the cache. MoveFileEx
		// keeps the replacement atomic when the destination already exists.
		if replaceErr := replaceInstallerCache(name, path); replaceErr != nil {
			return "", replaceErr
		}
	}
	return path, nil
}
