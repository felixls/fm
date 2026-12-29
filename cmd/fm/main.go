// Command fm is a terminal dual-pane file manager inspired by Norton Commander.
package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/felixls/fm/internal/ui"
)

var (
	errNotADirectory = errors.New("not a directory")
	errSSHfsMissing  = errors.New("sshfs is not installed")
	errSSHfsMount    = errors.New("sshfs mount failed")
)

// sshMount tracks a single sshfs mount so it can be cleaned up.
type sshMount struct {
	remotePath string // original "host:path" for display
	mountPoint string // local /tmp/fm-sshfs-* directory
}

// unmount tears down the sshfs mount. The mount point directory is only
// removed if the unmount verifiably succeeded, and only with os.Remove
// (never os.RemoveAll): recursive removal of a still-mounted FUSE mount
// propagates deletes to the remote filesystem and would destroy remote data.
func (m *sshMount) unmount() {
	out, err := exec.Command("fusermount", "-u", m.mountPoint).CombinedOutput() //nolint:gosec,noctx // mountPoint is SHA256-hash derived
	if err != nil {
		// Leave the mount (and its contents) untouched for manual recovery.
		fmt.Fprintf(os.Stderr, "fm: unmount of %s failed, mount left in place: %v %s\n",
			m.mountPoint, err, strings.TrimSpace(string(out)))
		return
	}
	// Unmount succeeded: the path is now a plain empty local directory.
	// os.Remove refuses to delete a non-empty directory, so it cannot
	// recurse into a mount even if the check above were ever bypassed.
	if err := os.Remove(m.mountPoint); err != nil && !os.IsNotExist(err) { //nolint:gosec // mountPoint is SHA256-hash derived
		fmt.Fprintf(os.Stderr, "fm: remove %s: %v\n", m.mountPoint, err)
	}
}

func main() {
	os.Exit(run())
}

func run() int {
	var mounts []sshMount

	defer func() {
		for i := range mounts {
			mounts[i].unmount()
		}
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "fm panicked: %v\n", r)
		}
	}()

	// Check for update subcommand before normal arg parsing.
	if len(os.Args) > 1 && (os.Args[1] == "update" || os.Args[1] == "--update") {
		return runUpdate()
	}

	var leftMount, rightMount *sshMount
	var leftPath, rightPath string
	var err error

	leftPath, leftMount, err = resolvePath(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "error resolving path: %v\n", err)
		return 1
	}
	if leftMount != nil {
		mounts = append(mounts, *leftMount)
	}
	rightPath = leftPath

	if len(os.Args) > 1 {
		leftPath, leftMount, err = resolvePath(os.Args[1])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		// Replace mount in slice if it changed (arg1 may override default ".")
		if leftMount != nil {
			if len(mounts) > 0 && mounts[len(mounts)-1].remotePath == leftMount.remotePath {
				mounts[len(mounts)-1] = *leftMount
			} else {
				mounts = append(mounts, *leftMount)
			}
		}
	}
	if len(os.Args) > 2 {
		rightPath, rightMount, err = resolvePath(os.Args[2])
		if err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		if rightMount != nil {
			mounts = append(mounts, *rightMount)
		}
	}

	app := ui.New(leftPath, rightPath)

	// Configure remote panes with display labels and navigation boundaries.
	if leftMount != nil {
		app.SetRemoteRoot(0, leftMount.remotePath, leftMount.mountPoint)
	}
	if rightMount != nil {
		app.SetRemoteRoot(1, rightMount.remotePath, rightMount.mountPoint)
	}

	p := tea.NewProgram(app, tea.WithAltScreen(), tea.WithMouseCellMotion())
	app.SetSend(p.Send)
	finalModel, err := p.Run()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error running TUI: %v\n", err)
		return 1
	}

	// If the user quit with alt+q, write the active directory to lastdir
	// so the shell wrapper can cd to it.
	if a, ok := finalModel.(*ui.App); ok && a.QuitWithCD() {
		writeLastDir(a.ActiveDir())
	}

	return 0
}

func writeLastDir(dir string) {
	home, err := os.UserConfigDir()
	if err != nil {
		return
	}
	path := filepath.Join(home, "fm", "lastdir")
	_ = os.MkdirAll(filepath.Dir(path), 0o755) //nolint:mnd // standard dir perms
	_ = os.WriteFile(path, []byte(dir), 0o644) //nolint:mnd,gosec // standard file perms
}

func runUpdate() int {
	fmt.Println("Updating fm to latest version...")

	cmd := exec.CommandContext(context.Background(), "go", "install", "github.com/felixls/fm/cmd/fm@latest")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "error updating fm: %v\n", err)
		return 1
	}

	fmt.Println("fm updated successfully")
	return 0
}

func resolvePath(p string) (string, *sshMount, error) {
	// Detect SSH-style path: "host:path" where host contains no "/"
	// and the ":" is not part of a Windows drive letter (e.g. "C:\").
	host, remotePath, isSSH := parseSSHPath(p)
	if isSSH {
		return mountSSH(host, remotePath)
	}

	abs, err := filepath.Abs(p)
	if err != nil {
		return "", nil, err
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs) //nolint:gosec // path is user-provided directory
	if err != nil {
		return "", nil, fmt.Errorf("cannot access %q: %w", abs, err)
	}
	if !info.IsDir() {
		return "", nil, fmt.Errorf("%q: %w", abs, errNotADirectory)
	}
	return abs, nil, nil
}

// parseSSHPath detects "host:path" SSH-style arguments.
// Returns (host, path, true) if the pattern matches, otherwise ("", "", false).
// It avoids matching Windows drive letters ("C:/...", "D:\...") and
// paths that start with "/" (absolute local paths).
func parseSSHPath(p string) (string, string, bool) {
	// Skip absolute paths and Windows drive letters.
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "~") {
		return "", "", false
	}
	if len(p) >= 2 && p[1] == ':' && p[0] >= 'a' && p[0] <= 'z' {
		return "", "", false // Windows drive (e.g. "C:/Users")
	}
	if len(p) >= 2 && p[1] == ':' && p[0] >= 'A' && p[0] <= 'Z' {
		return "", "", false
	}

	colonIdx := strings.Index(p, ":")
	if colonIdx < 0 {
		return "", "", false
	}

	host := p[:colonIdx]
	rpath := p[colonIdx+1:]

	// Host must not contain "/" (that would be a local path with a colon).
	if strings.Contains(host, "/") {
		return "", "", false
	}
	// Host must not be empty.
	if host == "" {
		return "", "", false
	}
	// Remote path must start with "/" (absolute remote path).
	if !strings.HasPrefix(rpath, "/") {
		return "", "", false
	}

	return host, rpath, true
}

// mountSSH mounts host:remotePath via sshfs and returns the local mount point
// along with a cleanup handle. If sshfs is not available, returns a clear error.
func mountSSH(host, remotePath string) (string, *sshMount, error) {
	remoteKey := host + remotePath
	mountPoint := fmt.Sprintf("/tmp/fm-sshfs-%x", sha256.Sum256([]byte(remoteKey)))

	// Check sshfs is available.
	if _, err := exec.LookPath("sshfs"); err != nil {
		return "", nil, fmt.Errorf("%w (required for %q)", errSSHfsMissing, host+":"+remotePath)
	}

	remoteStr := host + ":" + remotePath

	// Create mount point.
	if err := os.MkdirAll(mountPoint, 0o755); err != nil { //nolint:gosec // mountPoint is SHA256-hash derived
		return "", nil, fmt.Errorf("create mount point: %w", err)
	}

	// Mount via sshfs.
	cmd := exec.Command("sshfs", remoteStr, mountPoint) //nolint:gosec,noctx // host/path validated by parseSSHPath
	if output, err := cmd.CombinedOutput(); err != nil {
		// Mount never came up; best-effort removal of the empty mount point.
		// os.Remove (not RemoveAll) so a stale live mount can never be walked.
		_ = os.Remove(mountPoint) //nolint:gosec // mountPoint is SHA256-hash derived
		msg := strings.TrimSpace(string(output))
		if msg != "" {
			return "", nil, fmt.Errorf("%w (%q): %s", errSSHfsMount, remoteStr, msg)
		}
		return "", nil, fmt.Errorf("%w (%q): %w", errSSHfsMount, remoteStr, err)
	}

	// Verify the mount point is a directory.
	info, err := os.Stat(mountPoint) //nolint:gosec // mount point is generated internally
	if err != nil {
		m := &sshMount{remotePath: remoteStr, mountPoint: mountPoint}
		m.unmount()
		return "", nil, fmt.Errorf("stat mount point: %w", err)
	}
	if !info.IsDir() {
		m := &sshMount{remotePath: remoteStr, mountPoint: mountPoint}
		m.unmount()
		return "", nil, fmt.Errorf("%q: %w", remoteStr, errNotADirectory)
	}

	m := &sshMount{
		remotePath: remoteStr,
		mountPoint: mountPoint,
	}
	return mountPoint, m, nil
}
