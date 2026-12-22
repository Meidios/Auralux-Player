package main

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var errOutputInterrupted = errors.New("Output interrupted. Choose OUT to reconnect or switch devices.")

// Only mark the session here. Re-entering the driver from ASIONOTIFYPROC
// can deadlock. The UI thread handles teardown during its next device check.
var asioSequence atomic.Uint64
var asioNotifyCallback = syscall.NewCallback(func(kind, token uintptr) uintptr {
	const notifyReset = 2
	if e := globalEngine.Load(); e != nil && uint32(kind) == notifyReset && token != 0 {
		e.asioSession.CompareAndSwap(uint64(token), uint64(token)|1)
	}
	return 0
})

func (e *AudioEngine) asioInitErrorLocked(index, code int) error {
	var info bassASIODeviceInfo
	e.pASIOGetDeviceInfo.Call(uintptr(index), uintptr(unsafe.Pointer(&info)))
	name := wideCString(info.Name)
	base := fmt.Sprintf("Could not initialize ASIO device %s (BASSASIO error %d)", name, code)
	if name == "" {
		base = fmt.Sprintf("Could not initialize ASIO device %d (BASSASIO error %d)", index, code)
	}
	if code != 3 {
		return errors.New(base)
	}
	if strings.Contains(strings.ToLower(name), "realtek") {
		for i := 1; i < 64; i++ {
			var d bassDeviceInfo
			if ok, _, _ := e.pGetDeviceInfo.Call(uintptr(i), uintptr(unsafe.Pointer(&d))); ok != 0 && d.Flags&BASS_DEVICE_ENABLED != 0 && strings.Contains(strings.ToLower(cString(d.Name)), "realtek") {
				return errors.New(base + ". Check whether the driver is busy, then retry.")
			}
		}
		return errors.New("Check the Realtek output jack and retry. No active Windows output named Realtek was found.\n" + base)
	}
	return errors.New(base + ". Check the connection and other audio hosts, then retry.")
}

type asioWatch struct {
	seen  uint64
	since time.Time
	polls int
}

// Ignore silence, looping positions and single long scheduling gaps. Count
// actual callback progress, including while monitoring a different signal.
func (w *asioWatch) stalled(now time.Time, active bool, value uint64) bool {
	if !active {
		*w = asioWatch{}
		return false
	}
	if w.since.IsZero() || w.seen != value {
		*w = asioWatch{seen: value, since: now}
		return false
	}
	w.polls++
	return w.polls >= 3 && now.Sub(w.since) >= 2*time.Second
}

// A paused device and a user-paused track need different recovery. Report the
// former once and leave restarting/rerouting to the user's output selection.
func (e *AudioEngine) checkDevices() (outputLost, inputLost bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.ready.Load() || e.closing.Load() {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	reset := e.asioSession.Load()&1 != 0
	if e.asioStarted && !reset {
		running, _, _ := e.pASIOIsStarted.Call()
		now := time.Now()
		outputStalled := e.asioOutputWatch.stalled(now, e.outputMode == OUTPUT_ASIO && e.isPlayingLocked(), e.outputBlocks.Load())
		inputStalled := e.asioInputWatch.stalled(now, e.inputMode == INPUT_ASIO, e.samplesSeen.Load())
		reset = running == 0 || outputStalled || inputStalled
	}
	if reset {
		outputLost = e.outputMode == OUTPUT_ASIO && !e.outputInterrupted
		inputLost = e.inputMode == INPUT_ASIO
		// Release stale bindings before freeing a shared input push stream.
		// Keep the decoder and its position. Never reroute or start monitoring.
		e.freeASIODriverLocked()
	}
	if e.outputMode == OUTPUT_SYSTEM && !e.outputInterrupted && e.selectedDevice >= 0 {
		if ok, _, _ := e.pSetDevice.Call(uintptr(e.selectedDevice)); ok == 0 {
			outputLost = true
		} else {
			state, _, _ := e.pIsStarted.Call()
			outputLost = state == 0
			// BASS may report the device as started for one poll after
			// ChannelIsActive already reports a device pause.
			if !outputLost && e.stream != 0 {
				channel, _, _ := e.pChannelIsActive.Call(uintptr(e.stream))
				outputLost = channel == BASS_ACTIVE_PAUSED_DEVICE
			}
		}
	}
	if e.inputMode == INPUT_SYSTEM {
		state, _, _ := e.pChannelIsActive.Call(uintptr(e.inputHandle))
		inputLost = state == BASS_ACTIVE_STOPPED
	}
	if inputLost {
		e.stopInputLocked(true)
	}
	if outputLost {
		e.outputInterrupted = true
	}
	return
}

// A driver change does not require reopening the file. Keep the decode stream,
// its loop, position, and meter history even when both drivers fail.
func (e *AudioEngine) rebindASIOLocked(index int) error {
	old := e.asioDevice
	play := e.isPlayingLocked()
	if e.inputMode == INPUT_ASIO {
		e.stopInputLocked(true)
	}
	connect := func(device int) error {
		e.freeASIODriverLocked()
		if err := e.initASIODriverLocked(device); err != nil {
			return err
		}
		if e.stream != 0 {
			if err := e.configureASIOStreamLocked(); err != nil {
				return err
			}
			if play {
				return e.playASIOLocked()
			}
		}
		return nil
	}
	failure := connect(index)
	if failure == nil {
		e.outputInterrupted = false
		return nil
	}
	if old >= 0 && old != index {
		if err := connect(old); err == nil {
			e.outputInterrupted = false
			return fmt.Errorf("%w. Previous ASIO output restored.", failure)
		} else {
			failure = fmt.Errorf("%w. Previous ASIO output also failed: %v", failure, err)
		}
	}
	e.freeASIODriverLocked()
	e.outputInterrupted = true
	return fmt.Errorf("%w. Choose OUT to reconnect.", failure)
}

// System and ASIO require different stream flags. Retain the old handle until
// the candidate has been opened, positioned, connected and (if needed) started.
func (e *AudioEngine) changeBackendLocked(mode, device int) error {
	oldMode, oldDevice := e.outputMode, e.selectedDevice
	old := e.currentPreparedStreamLocked()
	play := e.isPlayingLocked()
	previousInterrupted := e.outputInterrupted
	var next preparedPlaybackStream
	var err error
	if old.stream != 0 {
		e.outputMode, e.selectedDevice = mode, device
		next, err = e.preparePlaybackStreamLocked(old.path, old.loop)
		e.outputMode, e.selectedDevice = oldMode, oldDevice
		if err == nil {
			pos, _, _ := e.pChannelGetPos.Call(uintptr(old.stream), BASS_POS_BYTE)
			if pos == ^uintptr(0) {
				err = errors.New("Could not read the track position.")
			} else if ok, _, _ := e.pChannelSetPos.Call(uintptr(next.stream), pos, BASS_POS_BYTE); ok == 0 {
				err = errors.New("Could not restore the track position.")
			}
		}
		if err != nil {
			if next.stream != 0 {
				e.freePreparedStreamLocked(next)
			}
			if mode == OUTPUT_ASIO && e.inputMode != INPUT_ASIO {
				e.freeASIODriverLocked()
			}
			e.pSetDevice.Call(uintptr(oldDevice))
			return err
		}
	}
	if oldMode == OUTPUT_ASIO {
		if e.inputMode == INPUT_ASIO {
			e.stopInputLocked(false)
		}
		e.stopASIOStreamLocked()
	} else if play {
		if ok, _, _ := e.pChannelPause.Call(uintptr(old.stream)); ok == 0 {
			e.freePreparedStreamLocked(next)
			if e.inputMode != INPUT_ASIO {
				e.freeASIODriverLocked()
			}
			return errors.New("Could not pause the previous output.")
		}
	}
	e.detachCurrentProcessingLocked()
	e.outputMode, e.selectedDevice = mode, device
	e.installPreparedStreamLocked(next)
	e.outputInterrupted = false
	if next.stream != 0 {
		e.attachCurrentProcessingLocked()
		err = e.connectPlaybackLocked(play)
	}
	if err == nil {
		if oldMode == OUTPUT_ASIO {
			e.freeASIODriverLocked()
		}
		e.freePreparedStreamLocked(old)
		return nil
	}

	if mode == OUTPUT_ASIO && e.inputMode == INPUT_ASIO {
		e.resetASIOOutputLocked()
	} else if mode == OUTPUT_ASIO {
		e.freeASIODriverLocked()
	}
	e.detachCurrentProcessingLocked()
	e.freePreparedStreamLocked(next)
	e.outputMode, e.selectedDevice = oldMode, oldDevice
	e.pSetDevice.Call(uintptr(oldDevice))
	e.installPreparedStreamLocked(old)
	e.attachCurrentProcessingLocked()
	e.outputInterrupted = previousInterrupted
	if !previousInterrupted {
		if restore := e.connectPlaybackLocked(play); restore != nil {
			e.outputInterrupted = true
			return fmt.Errorf("%w. Previous output failed: %v. Choose OUT to retry.", err, restore)
		}
	}
	return err
}

func (e *AudioEngine) connectPlaybackLocked(play bool) error {
	if e.outputMode == OUTPUT_ASIO {
		if !play && e.inputMode == INPUT_ASIO && e.asioStarted {
			// Binding to a running driver would immediately consume the file.
			if e.channels < 1 || e.channels > 2 {
				return errors.New("ASIO requires a mono or stereo file.")
			}
			return nil
		}
		if err := e.configureASIOStreamLocked(); err != nil {
			return err
		}
		if play {
			return e.playASIOLocked()
		}
	} else if play {
		if ok, _, _ := e.pChannelPlay.Call(uintptr(e.stream), 0); ok == 0 {
			return fmt.Errorf("Could not resume playback (BASS error %d)", e.lastError())
		}
	}
	return nil
}
