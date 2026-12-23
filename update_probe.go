package main

import (
	"context"
	"crypto/ecdsa"
	"encoding/json"
	"io"
	"net/http"
)

func runProbe(ctx context.Context, args []string, c *http.Client, key *ecdsa.PublicKey) ([]byte, error) {
	if len(args) != 1 || !supported(appVersion) || key == nil {
		return nil, errInvalid
	}
	report := map[string]any{"protocol": "Meidios.UpdateProbe.v1", "product": productID, "channel": updateChannel, "platform": updatePlatform, "running": appVersion}
	switch args[0] {
	case "--meidios-update-probe-info":
	case "--meidios-update-probe":
		// Probe only COS. A GitHub fallback would mask a broken COS release.
		r, err := checkCOS(ctx, c, key)
		if err != nil {
			return nil, err
		}
		a, ok := r.setup()
		if !ok {
			return nil, errInvalid
		}
		available := newer(r.version(), appVersion)
		phase := "current"
		if available {
			if err = streamSetup(ctx, c, a, io.Discard, nil); err != nil {
				return nil, err
			}
			phase = "available"
		}
		report["version"], report["file"], report["size"], report["sha256"] = r.version(), a.Name, a.Size, r.target.SHA256
		report["phase"], report["downloaded"] = phase, available
	default:
		return nil, errInvalid
	}
	data, err := json.Marshal(report)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}
