package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

var errUSBTransition = errors.New("MEDIA device not ready")

// Use the exact MEDIA device name, never an endpoint alias. Only inspect
// presence. The operator performs the physical disconnect and reconnect.
func usbPresence(ctx context.Context, media string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command",
		`$ErrorActionPreference='Stop'
$devices = @(Get-PnpDevice -PresentOnly -Class MEDIA | Where-Object { $_.FriendlyName -eq $env:AURALUX_USB_MEDIA })
if ($devices.Count -eq 1 -and $devices[0].Status -ne 'OK') { 'transition' } else { $devices.Count }`)
	cmd.Env = append(os.Environ(), "AURALUX_USB_MEDIA="+media)
	b, err := cmd.Output()
	if err != nil {
		return false, err
	}
	switch strings.TrimSpace(string(b)) {
	case "transition":
		return false, errUSBTransition
	case "0":
		return false, nil
	case "1":
		return true, nil
	default:
		return false, fmt.Errorf("ambiguous or unhealthy MEDIA device: %s", media)
	}
}

func TestUSBPresence(t *testing.T) {
	name := os.Getenv("AURALUX_CHECK_MEDIA")
	if name == "" {
		t.Skip("requires AURALUX_CHECK_MEDIA for read-only PnP check")
	}
	ok, err := usbPresence(context.Background(), name)
	if err != nil || !ok {
		t.Fatal("device not ready", err)
	}
}

func runPhysicalDisconnect(t *testing.T, e *AudioEngine, driver, media string, pump func(time.Duration)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if os.Getenv("AURALUX_ASIO_DUPLEX") == "1" {
		if err := e.StartASIOInput(e.CurrentASIODevice()); err != nil {
			t.Fatal(err)
		}
	}
	if os.Getenv("AURALUX_USB_PAUSE") == "1" {
		if err := e.PlayPause(); err != nil {
			t.Fatal(err)
		}
	}
	pump(300 * time.Millisecond)
	if e.IsPlaying() == (os.Getenv("AURALUX_USB_PAUSE") == "1") || e.InputActive() != (os.Getenv("AURALUX_ASIO_DUPLEX") == "1") {
		t.Fatal("unexpected initial transport state")
	}
	type probe struct {
		present bool
		err     error
	}
	events := make(chan probe)
	go func() {
		for ctx.Err() == nil {
			ok, err := usbPresence(ctx, media)
			select {
			case events <- probe{ok, err}:
			case <-ctx.Done():
				return
			}
			time.Sleep(500 * time.Millisecond)
		}
	}()
	log := func(s string) { fmt.Println(time.Now().Format(time.RFC3339Nano), s) }
	stream, gen := e.stream, e.streamGeneration
	var ready, absent, interrupted, prompted bool
	var saved float64
	for ctx.Err() == nil {
		pump(100 * time.Millisecond)
		if out, in := e.checkDevices(); out || in {
			if !ready || interrupted || !out || in != (os.Getenv("AURALUX_ASIO_DUPLEX") == "1") || e.IsPlaying() || e.InputActive() || e.asioInitialized || e.MatchesPlaybackEnd(gen, stream) {
				t.Fatalf("unsafe transition or duplicate event: out=%v in=%v", out, in)
			}
			interrupted = true
			saved = e.PositionSeconds()
			log(fmt.Sprintf("engine offline, retained %.6fs", saved))
		}
		select {
		case p := <-events:
			if errors.Is(p.err, errUSBTransition) {
				continue
			}
			if p.err != nil {
				t.Fatal(p.err)
			}
			switch {
			case !ready:
				if !p.present {
					t.Fatal("MEDIA device missing before unplug")
				}
				ready = true
				log("READY - unplug the selected test device, wait for RECONNECT")
			case !p.present && !absent:
				absent = true
				log("MEDIA absent")
			case absent && p.present:
				if !prompted {
					t.Fatal("device returned before engine loss could be verified")
				}
				log("MEDIA present again")
				pump(2 * time.Second)
				index := -1
				for _, d := range e.ASIODevices() {
					if strings.EqualFold(d.Name, driver) {
						if index >= 0 {
							t.Fatal("ambiguous driver after re-enumeration")
						}
						index = d.Index
					}
				}
				if index < 0 {
					t.Fatal("driver not found after reconnect")
				}
				if err := e.SwitchASIODevice(index); err != nil {
					t.Fatal(err)
				}
				if e.IsPlaying() || e.InputActive() || e.stream != stream || e.streamGeneration != gen || math.Abs(e.PositionSeconds()-saved) > .001 {
					t.Fatal("automatic start or changed decoder position")
				}
				before := e.outputBlocks.Load()
				if err := e.Play(); err != nil {
					t.Fatal(err)
				}
				pump(500 * time.Millisecond)
				if out, in := e.checkDevices(); out || in || !e.IsPlaying() || e.InputActive() || e.outputBlocks.Load() <= before {
					t.Fatal("explicit playback failed after reconnect")
				}
				log("explicit reopen and resume verified")
				return
			}
		default:
		}
		if interrupted && absent && !prompted {
			if e.Play() == nil {
				t.Fatal("play accepted while offline")
			}
			prompted = true
			log("RECONNECT - plug the selected test device back in")
		}
	}
	t.Fatalf("no complete physical cycle: ready=%v absent=%v interrupted=%v", ready, absent, interrupted)
}
