package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/patrick-1984/ai-minion/internal/config"
	"github.com/patrick-1984/ai-minion/internal/worker/agent"
	"github.com/patrick-1984/ai-minion/internal/worker/service"
	"github.com/patrick-1984/ai-minion/internal/worker/store"
)

// maxConfigBytes is the size limit of the Worker config file (config.LoadFile
// enforces the same limit on the copy it reads).
const maxConfigBytes = 1 << 20

// upState is the Worker state directory of "worker up".
//
// When the command runs as root for another user, that user controls the
// directory tree: they can replace any directory of it, or of the path to it,
// by a link to another account between two steps. The state is then opened
// once through [service.OpenTrustedDir], the whole ancestry checked, and every
// later step works through that handle (config file, ownership). The config
// file is edited in a private scratch copy, because [config.ConfigFile] works
// on paths, and written back through the handle. Otherwise the user is the
// caller and the state is plain paths.
type upState struct {
	dir  string
	root *os.Root // nil unless root works for another user
	t    service.Target
	ch   service.Chowner
	tmp  string // scratch directory of the config copy
}

func openUpState(dir string, t service.Target, owned bool, deps workerUpDeps) (*upState, error) {
	st := &upState{dir: dir, t: t}
	if !owned {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create the state directory: %w", err)
		}
		return st, nil
	}
	st.ch = deps.chown
	if st.ch == nil {
		st.ch = nopChowner{}
	}
	root, err := service.OpenTrustedDir(service.DirSpec{
		Path: dir, Create: true, Mode: 0o700, UID: t.UID, GID: t.GID,
		Chown: st.ch, LinkOwner: deps.service.LinkOwner,
	})
	if err != nil {
		return nil, fmt.Errorf("open the state directory: %w", err)
	}
	st.root = root
	return st, nil
}

func (s *upState) close() {
	if s.root != nil {
		_ = s.root.Close()
	}
	if s.tmp != "" {
		_ = os.RemoveAll(s.tmp)
	}
}

func (s *upState) configPath() string { return filepath.Join(s.dir, workerConfigName) }

func (s *upState) saveHubFingerprint(fingerprint string) (string, error) {
	if s.root == nil {
		return writeWorkerSettings(s.dir, map[string]string{config.KeyHubFingerprint: fingerprint})
	}
	file, err := s.load()
	if err != nil {
		return "", err
	}
	file.Set(config.KeyHubFingerprint, fingerprint)
	return s.save(file)
}

// enrolled checks the target state without letting SQLite open files in a
// user-controlled directory as root. Copy the WAL too, since it can contain
// the latest enrollment. Each check copies into a new directory of the
// scratch directory: one run checks more than once (the invitation code, then
// the start).
func (s *upState) enrolled(ctx context.Context) (bool, error) {
	if s.root == nil {
		return enrolledReadOnly(ctx, s.dir)
	}
	scratch, err := s.scratch()
	if err != nil {
		return false, err
	}
	dir, err := os.MkdirTemp(scratch, "db-")
	if err != nil {
		return false, err
	}
	if err := s.copyDBFile(dir, store.DBFile); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if err := s.copyDBFile(dir, store.DBFile+"-wal"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	return enrolledReadOnly(ctx, dir)
}

func (s *upState) copyDBFile(dir, name string) error {
	src, err := s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("the Worker state file %s is not a regular file", filepath.Join(s.dir, name))
	}
	dst, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close())
}

// load reads the config file of the state.
func (s *upState) load() (*config.ConfigFile, error) {
	if s.root == nil {
		return config.LoadFile(s.configPath())
	}
	scratch, err := s.scratch()
	if err != nil {
		return nil, err
	}
	copyPath := filepath.Join(scratch, workerConfigName)
	if err := os.Remove(copyPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	info, err := s.root.Lstat(workerConfigName)
	if errors.Is(err, fs.ErrNotExist) {
		return config.LoadFile(copyPath)
	}
	if err != nil {
		return nil, fmt.Errorf("config file: %w", err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, fmt.Errorf("%s is a symbolic link; refusing to follow it while running as root", s.configPath())
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("config file %q is not a regular file", s.configPath())
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("config file %q has mode %04o; it may hold secrets, run: chmod 600 %s",
			s.configPath(), info.Mode().Perm(), s.configPath())
	}
	src, err := s.root.Open(workerConfigName)
	if err != nil {
		return nil, fmt.Errorf("config file: %w", err)
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(copyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(dst, io.LimitReader(src, maxConfigBytes+1))
	if cerr := dst.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("config file: %w", err)
	}
	f, err := config.LoadFile(copyPath)
	if err != nil {
		return nil, fmt.Errorf("%w (copy of %s)", err, s.configPath())
	}
	return f, nil
}

// update loads the config file, applies fn and saves it, holding the config
// lock of the "worker config" commands throughout (not when root works on
// another user's directory: no lock file is created there).
func (s *upState) update(fn func(*config.ConfigFile) error) (string, error) {
	if s.root == nil {
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			return "", err
		}
		release, err := lockConfigFile(filepath.Join(s.dir, configLockName))
		if err != nil {
			return "", err
		}
		defer release()
	}
	file, err := s.load()
	if err != nil {
		return "", err
	}
	if err := fn(file); err != nil {
		return "", err
	}
	return s.save(file)
}

// updateGuarded is [upState.update] whose reload, fn, check and save also run
// with the Worker's enrollment state lock held (the lock an enrollment commit
// takes), so that an enrollment another run commits meanwhile is either seen
// by check or comes after the save. check gets the server address the file
// named before fn, the file after fn and the stored enrollment (ok false:
// none); an error stops before the save. The
// owner helper's path (root on another user's directory) opens no database and
// takes no lock there: it is [upState.update] unchanged.
func (s *upState) updateGuarded(ctx context.Context, fn func(*config.ConfigFile) error,
	check func(prev string, file *config.ConfigFile, enr agent.Enrollment, ok bool) error) (string, error) {
	if s.root != nil {
		return s.update(fn)
	}
	if _, err := os.Stat(filepath.Join(s.dir, store.DBFile)); errors.Is(err, fs.ErrNotExist) {
		return s.update(fn) // no Worker state: nothing was enrolled
	}
	release, err := lockConfigFile(filepath.Join(s.dir, configLockName))
	if err != nil {
		return "", err
	}
	defer release()
	var path string
	err = func() error {
		ro, err := store.OpenReadOnlyContext(ctx, s.dir)
		if err != nil {
			return fmt.Errorf("open the Worker state in %s: %w", s.dir, err)
		}
		defer func() { _ = ro.Close() }()
		e := agent.NewEnrollments(ro, s.dir)
		for try := 0; ; try++ {
			gen, _, _, _, err := e.Snapshot(ctx)
			if err != nil && strings.Contains(err.Error(), "no such table") {
				// A state of a release before pairing: nothing was enrolled.
				file, err := s.load()
				if err == nil {
					err = fn(file)
				}
				if err == nil {
					path, err = s.save(file)
				}
				return err
			}
			if err != nil {
				return fmt.Errorf("read the enrollment: %w", err)
			}
			err = e.WithEnrollmentIfLive(ctx, gen, nil, func() error {
				file, err := s.load()
				if err != nil {
					return err
				}
				prev, _, err := file.Lookup(config.KeyServer)
				if err != nil {
					return err
				}
				if err := fn(file); err != nil {
					return err
				}
				enr, ok, err := e.Load(ctx)
				if err != nil {
					return fmt.Errorf("read the enrollment: %w", err)
				}
				if err := check(prev, file, enr, ok); err != nil {
					return err
				}
				path, err = s.save(file)
				return err
			})
			if !errors.Is(err, agent.ErrEnrollmentChanged) || try == 2 {
				return err
			}
		}
	}()
	return path, err
}

// save writes file, which load returned, back to the state and returns the
// path of the saved config file.
func (s *upState) save(file *config.ConfigFile) (string, error) {
	if err := file.Save(); err != nil {
		return "", fmt.Errorf("save the settings: %w", err)
	}
	if s.root == nil {
		return file.Path(), nil
	}
	data, err := os.ReadFile(file.Path())
	if err != nil {
		return "", fmt.Errorf("save the settings: %w", err)
	}
	if err := service.WriteFileIn(s.root, workerConfigName, string(data), config.FileMode, s.t.UID, s.t.GID, s.ch); err != nil {
		return "", fmt.Errorf("save the settings: %w", err)
	}
	return s.configPath(), nil
}

// give gives the state directory and everything in it to the target user.
func (s *upState) give() error {
	if s.root == nil {
		return nil
	}
	if err := service.ChownTree(s.root, s.t.UID, s.t.GID, s.ch); err != nil {
		return fmt.Errorf("give the state directory to %s: %w", s.t.User, err)
	}
	return nil
}

func (s *upState) scratch() (string, error) {
	if s.tmp == "" {
		d, err := os.MkdirTemp("", "minion-up-")
		if err != nil {
			return "", err
		}
		s.tmp = d
	}
	return s.tmp, nil
}

// nopChowner changes nothing.
type nopChowner struct{}

func (nopChowner) ChownDir(*os.File, int, int) error       { return nil }
func (nopChowner) Lchown(*os.Root, string, int, int) error { return nil }

// enrolledHubURL returns the Hub address that the enrollment of this Worker
// recorded (agent.EnrollmentHubFile), or "" when there is none. The file must
// be a regular file; it is opened without blocking and read up to a bound.
func (s *upState) enrolledHubURL() (string, error) {
	var f *os.File
	var err error
	if s.root != nil {
		f, err = s.root.OpenFile(agent.EnrollmentHubFile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	} else {
		f, err = os.OpenFile(filepath.Join(s.dir, agent.EnrollmentHubFile), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the enrolled Hub address: %w", err)
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil {
		return "", fmt.Errorf("read the enrolled Hub address: %w", err)
	} else if !info.Mode().IsRegular() {
		return "", fmt.Errorf("the Worker state file %s is not a regular file", filepath.Join(s.dir, agent.EnrollmentHubFile))
	}
	raw, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return "", fmt.Errorf("read the enrolled Hub address: %w", err)
	}
	return strings.TrimSpace(string(raw)), nil
}
