package main

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

const installerHelperArg = "--auralux-update-helper"
const helperPattern = "AuraluxUpdate-*.exe"
const commitUpdate = "install\n"

var errPrepareUpdate = errors.New("无法准备更新助手")

// A private pipe is the only source of the signed manifest and the final
// commit. Closing it before committing cancels the waiting helper.
type installerSession struct {
	cmd     *exec.Cmd
	control io.WriteCloser
}

func (s *installerSession) alive() bool {
	if s == nil || s.cmd == nil || s.cmd.Process == nil {
		return false
	}
	h, err := syscall.OpenProcess(0x00100000, false, uint32(s.cmd.Process.Pid))
	if err != nil {
		return false
	}
	defer syscall.CloseHandle(h)
	event, err := syscall.WaitForSingleObject(h, 0)
	return err == nil && event == syscall.WAIT_TIMEOUT
}

func (s *installerSession) abort() {
	if s == nil {
		return
	}
	_ = s.control.Close()
	go func() {
		_ = s.cmd.Wait()
		_ = os.Remove(s.cmd.Path)
	}()
}

func (s *installerSession) commit() error {
	_, err := io.WriteString(s.control, commitUpdate)
	_ = s.control.Close()
	_ = s.cmd.Process.Release()
	return err
}

func verifiedTarget(raw []byte, key *ecdsa.PublicKey) (manifest, error) {
	m, err := verifyManifest(raw, key)
	if err != nil || !supported(appVersion) || !newer(m.Version, appVersion) {
		return manifest{}, errInvalid
	}
	return m, nil
}

// The helper runs from the app cache so setup can replace the player EXE.
// Verify and deny write/delete sharing on that copy through CreateProcess.
func stageUpdateHelper(dir string) (*os.File, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	src, err := os.Open(self)
	if err != nil {
		return nil, err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(dir, helperPattern)
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, hash), src)
	closeErr := tmp.Close()
	if err == nil && closeErr == nil {
		if f := verifiedInstallerFile(tmp.Name(), n, fmt.Sprintf("sha256:%x", hash.Sum(nil))); f != nil {
			return f, nil
		}
	}
	_ = os.Remove(tmp.Name())
	return nil, errPrepareUpdate
}

func prepareInstaller(ctx context.Context, r stableRelease) (*installerSession, error) {
	key, err := pinnedUpdateKey()
	if err != nil {
		return nil, err
	}
	raw := r.target.wire()
	target, err := verifiedTarget(raw, key)
	if err != nil || r.version() != target.Version {
		return nil, errInvalid
	}
	f := verifiedInstaller(cacheSetupDir(), r)
	if f == nil {
		return nil, errIntegrity
	}
	defer f.Close()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	helper, err := stageUpdateHelper(cacheSetupDir())
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(helper.Name(), installerHelperArg)
	cmd.Dir = executableDir()
	in, err := cmd.StdinPipe()
	if err != nil {
		helper.Close()
		os.Remove(helper.Name())
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	helper.Close()
	if err != nil {
		in.Close()
		if out != nil {
			out.Close()
		}
		os.Remove(helper.Name())
		return nil, err
	}
	session := &installerSession{cmd, in}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ready := make(chan bool, 1)
	go func() {
		_, err := in.Write(raw)
		var reply [1]byte
		if err == nil {
			_, err = io.ReadFull(out, reply[:])
		}
		ready <- err == nil && reply[0] == 'R'
	}()
	select {
	case ok := <-ready:
		if ok && ctx.Err() == nil {
			return session, nil
		}
	case <-ctx.Done():
	}
	session.abort()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errPrepareUpdate
}

func cleanupUpdateHelpers() {
	dir := cacheSetupDir()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if ok, _ := filepath.Match(helperPattern, e.Name()); ok && e.Type().IsRegular() {
			// A just-restarted player may race its own helper's last instructions.
			path := filepath.Join(dir, e.Name())
			for attempt := 0; attempt < 5; attempt++ {
				if err := os.Remove(path); err == nil || os.IsNotExist(err) {
					break
				}
				time.Sleep(200 * time.Millisecond)
			}
		}
	}
}

func matchesHost(self, host string) bool {
	if !regularPlayer(host) {
		return false
	}
	if installMode == "installed" {
		if v, err := playerFileVersion(host); err != nil || v != appVersion {
			return false
		}
	}
	src, err := os.Open(self)
	if err != nil {
		return false
	}
	defer src.Close()
	h := sha256.New()
	n, err := io.Copy(h, src)
	if err != nil {
		return false
	}
	lock := verifiedInstallerFile(host, n, fmt.Sprintf("sha256:%x", h.Sum(nil)))
	if lock == nil {
		return false
	}
	lock.Close()
	return true
}

func startUpdatedPlayer(path string) error {
	cmd := exec.Command(path)
	cmd.Dir = filepath.Dir(path)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func runInstallerHelper(args []string) bool {
	if len(args) == 0 || args[0] != installerHelperArg {
		return false
	}
	if len(args) != 1 {
		return true
	}
	key, err := pinnedUpdateKey()
	if err != nil {
		return true
	}
	if err = serveUpdate(key, os.Stdin, os.Stdout); err != nil {
		messageBox(0, tr("更新未安装")+"\n"+err.Error(), "Auralux Player", MB_OK|MB_ICONERROR)
	}
	return true
}

func serveUpdate(key *ecdsa.PublicKey, control io.Reader, reply io.Writer) error {
	// Fail closed before READY. The still-running player reports preparation
	// errors. Never accept a path, expected hash or PID from a command line.
	parent, err := syscall.OpenProcess(0x00100000|0x1000, false, uint32(os.Getppid()))
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(parent)
	host, err := processImage(parent)
	if err != nil {
		return nil
	}
	self, err := os.Executable()
	if err != nil || !matchesHost(self, host) {
		return nil
	}
	input := bufio.NewReaderSize(control, manifestLimit+1)
	raw, err := input.ReadSlice('\n')
	if err != nil || len(raw) > manifestLimit {
		return nil
	}
	raw = append([]byte(nil), raw...)
	target, err := verifiedTarget(raw, key)
	if err != nil {
		return nil
	}
	path := filepath.Join(cacheSetupDir(), target.File)
	lock := verifiedInstallerFile(path, target.Size, "sha256:"+target.SHA256)
	if lock == nil {
		return nil
	}
	defer lock.Close()
	if _, err = io.WriteString(reply, "R"); err != nil {
		return nil
	}
	committed := make(chan bool, 1)
	go func() {
		var command [len(commitUpdate)]byte
		_, err := io.ReadFull(input, command[:])
		committed <- err == nil && string(command[:]) == commitUpdate
	}()
	select {
	case ok := <-committed:
		if !ok {
			return nil
		}
	case <-time.After(2 * time.Minute):
		return nil
	}
	if err = waitForExit(parent, 30*time.Second); err != nil {
		return err
	}
	if !matchesHost(self, host) {
		return errInvalid
	}
	if _, err = verifiedTarget(raw, key); err != nil {
		return err
	}
	return applyVerifiedUpdate(host, target, lock, runSilentSetup, startUpdatedPlayer)
}

func applyVerifiedUpdate(host string, target manifest, lock *os.File, setup func(string, string) error, restart func(string) error) error {
	path := lock.Name()
	if !regularPlayer(host) || filepath.Base(path) != setupName(target.Version) || !newer(target.Version, appVersion) {
		return errInvalid
	}
	// Re-open under the existing lock to check the exact path once more.
	final := verifiedInstallerFile(path, target.Size, "sha256:"+target.SHA256)
	if final == nil {
		return errIntegrity
	}
	defer final.Close()
	if err := setup(path, filepath.Dir(host)); err != nil {
		return err
	}
	version, err := playerFileVersion(host)
	if err != nil || version != target.Version || !regularPlayer(host) {
		return errors.New(tr("更新后版本不符"))
	}
	if err = restart(host); err != nil {
		return fmt.Errorf("%s: %w", tr("请手动启动播放器"), err)
	}
	final.Close()
	lock.Close()
	if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
		appendAppLog("WARN", "Update cache: "+err.Error())
	}
	return nil
}
