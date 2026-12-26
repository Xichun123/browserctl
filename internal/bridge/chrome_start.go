package bridge

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
)

func chromeRunning() (bool, error) {
	switch runtime.GOOS {
	case "darwin":
		out, err := exec.Command("/bin/ps", "-axo", "command=").Output()
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "/Google Chrome.app/Contents/MacOS/Google Chrome") &&
				!strings.Contains(line, "--type=") {
				return true, nil
			}
		}
		return false, nil
	case "linux":
		out, err := exec.Command("/bin/ps", "-axo", "command=").Output()
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "/opt/google/chrome/chrome") && !strings.Contains(line, "--type=") {
				return true, nil
			}
		}
		return false, nil
	default:
		return false, contract.NewFailure("UNSUPPORTED_PLATFORM", "自动启动仅支持 macOS 和 Linux", "")
	}
}

func chromeUserDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Google", "Chrome")
	case "linux":
		return filepath.Join(home, ".config", "google-chrome")
	default:
		return ""
	}
}

func isSafeProfileDir(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsAny(name, "/\\\x00")
}

func hasBrowserctlExt(userDataDir, dir, extDir string) bool {
	if userDataDir == "" || !isSafeProfileDir(dir) {
		return false
	}
	needles := []string{"browserctl/extension", `"name":"Browserctl"`, `"Browserctl"`}
	if extDir != "" {
		needles = append(needles, filepath.Clean(extDir))
		if real, err := filepath.EvalSymlinks(extDir); err == nil && real != "" {
			needles = append(needles, filepath.Clean(real))
		}
	}
	for _, fn := range []string{"Secure Preferences", "Preferences"} {
		f, err := os.Open(filepath.Join(userDataDir, dir, fn))
		if err != nil {
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(f, 8*1024*1024))
		_ = f.Close()
		txt := string(raw)
		for _, needle := range needles {
			if needle != "" && strings.Contains(txt, needle) {
				return true
			}
		}
	}
	return false
}

// resolveChromeProfile inspects Chrome's Local State to find the profile directory with
// Browserctl installed (preferring last_used) and whether that profile currently has an active window.
func resolveChromeProfile(userDataDir, extDir string) (string, bool) {
	if userDataDir == "" {
		return "", true
	}
	raw, err := os.ReadFile(filepath.Join(userDataDir, "Local State"))
	if err != nil {
		return "", true
	}
	var ls struct {
		Profile struct {
			LastUsed           string         `json:"last_used"`
			LastActiveProfiles []string       `json:"last_active_profiles"`
			InfoCache          map[string]any `json:"info_cache"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(raw, &ls); err != nil {
		return "", true
	}

	chosen := ""
	if isSafeProfileDir(ls.Profile.LastUsed) && hasBrowserctlExt(userDataDir, ls.Profile.LastUsed, extDir) {
		chosen = ls.Profile.LastUsed
	}
	if chosen == "" && len(ls.Profile.InfoCache) > 0 {
		dirs := make([]string, 0, len(ls.Profile.InfoCache))
		for k := range ls.Profile.InfoCache {
			if isSafeProfileDir(k) {
				dirs = append(dirs, k)
			}
		}
		sort.Strings(dirs)
		for _, d := range dirs {
			if hasBrowserctlExt(userDataDir, d, extDir) {
				chosen = d
				break
			}
		}
	}
	if chosen == "" && isSafeProfileDir(ls.Profile.LastUsed) {
		chosen = ls.Profile.LastUsed
	}
	if chosen == "" {
		if _, ok := ls.Profile.InfoCache["Default"]; ok {
			chosen = "Default"
		}
	}
	active := false
	for _, a := range ls.Profile.LastActiveProfiles {
		if a == chosen {
			active = true
			break
		}
	}
	return chosen, active
}

func launchDesktopChrome(profileDir string, alreadyRunning bool) error {
	var chromeArgs []string
	if isSafeProfileDir(profileDir) {
		chromeArgs = append(chromeArgs, "--profile-directory="+profileDir)
	}
	chromeArgs = append(chromeArgs, "--no-startup-window")

	switch runtime.GOOS {
	case "darwin":
		if alreadyRunning {
			// macOS `open -b --args` ignores arguments when Chrome is already running (e.g. stuck on Profile Picker).
			// Invoking the Chrome binary directly with --no-startup-window sends a background ProcessSingleton wake
			// without stealing focus or opening a foreground window.
			bin := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
			if _, err := os.Stat(bin); err != nil {
				return contract.NewFailure("CHROME_NOT_FOUND", "未找到 Google Chrome", "请先手动打开 Chrome 后重试")
			}
			cmd := exec.Command(bin, chromeArgs...)
			cmd.Stdin = nil
			cmd.Stdout = nil
			cmd.Stderr = nil
			if err := cmd.Start(); err != nil {
				return err
			}
			go func() { _ = cmd.Wait() }()
			return nil
		}
		// -g launches in background without stealing focus, -j hides app.
		openArgs := append([]string{"-g", "-j", "-b", "com.google.Chrome", "--args"}, chromeArgs...)
		cmd := exec.Command("/usr/bin/open", openArgs...)
		return cmd.Run()
	case "linux":
		bin := "/opt/google/chrome/chrome"
		if _, err := os.Stat(bin); err != nil {
			return contract.NewFailure("CHROME_NOT_FOUND", "未找到 /opt/google/chrome/chrome", "请先手动启动 Chrome")
		}
		cmd := exec.Command(bin, chromeArgs...)
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		go func() { _ = cmd.Wait() }()
		return nil
	default:
		return contract.NewFailure("UNSUPPORTED_PLATFORM", "自动启动仅支持 macOS 和 Linux", "")
	}
}

func StartChrome(scope Scope, debug bool) ([]Peer, error) {
	if !setup.IsInstalled() {
		return []Peer{}, nil
	}
	timeoutSec := scope.Timeout
	if timeoutSec <= 0 {
		timeoutSec = 12
	}
	deadline := time.Now().Add(time.Duration(timeoutSec) * time.Second)

	if err := setup.PrivateDir(setup.RuntimeDir()); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(setup.RuntimeDir(), "startup.lock")
	if st, err := os.Lstat(lockPath); err == nil {
		if !st.Mode().IsRegular() {
			return nil, contract.NewFailure("UNSAFE_DIRECTORY", "启动锁文件不安全", "检查连接目录权限", map[string]any{"dispatched": false})
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(%d)", lockPath, max(1000, int(time.Until(deadline).Milliseconds())))
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return nil, contract.NewFailure("TIMEOUT", "等待 Chrome 启动锁超时，未发送操作", "用 browserctl doctor 检查连接", map[string]any{"dispatched": false})
	}
	_ = os.Chmod(lockPath, 0o600)
	defer func() { _, _ = db.Exec("ROLLBACK") }()

	// Re-check peers once lock acquired (another concurrent caller may have already started Chrome).
	if list, err := Peers(""); err == nil && len(list) > 0 {
		return list, nil
	}
	running, err := chromeRunning()
	if err != nil {
		return nil, contract.NewFailure("LAUNCH_CHECK_FAILED", "无法检查 Chrome 进程状态: "+err.Error(), "检查系统权限或手动启动 Chrome", map[string]any{"dispatched": false})
	}
	profileDir, profileActive := resolveChromeProfile(chromeUserDataDir(), setup.ExtensionDir())
	wokeProfile := false
	if !running {
		if err := launchDesktopChrome(profileDir, false); err != nil {
			return nil, contract.NewFailure("LAUNCH_FAILED", "启动日常 Chrome 失败: "+err.Error(), "请手动打开 Chrome 后重试，或对免登录公开网页改用 browserctl sandbox start", map[string]any{"dispatched": false})
		}
		wokeProfile = true
	} else if !profileActive && profileDir != "" {
		// Chrome process is alive but the target profile has no active window (e.g. stuck on "Who's using Chrome?"
		// after closing the last tab). Wake that profile silently in background without stealing focus.
		if err := launchDesktopChrome(profileDir, true); err == nil {
			wokeProfile = true
		}
	} else {
		// Chrome profile is already active without a bridge (e.g. extension paused OFF); wait briefly without relaunching.
		short := time.Now().Add(1500 * time.Millisecond)
		if short.Before(deadline) {
			deadline = short
		}
	}

	for time.Now().Before(deadline) {
		list, err := Peers("")
		if err != nil {
			return nil, err
		}
		if len(list) > 0 {
			if scope.Profile == "" {
				return list, nil
			}
			for _, p := range list {
				if p.Profile == scope.Profile || p.Label == scope.Profile {
					return list, nil
				}
			}
		}
		time.Sleep(120 * time.Millisecond)
	}
	if running && !wokeProfile {
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "Chrome 正在运行但未连接 Browserctl 扩展",
			"用 browserctl doctor 检查连接；若扩展显示 OFF 请点扩展图标并选择「恢复本地控制」；若仅访问免登录公开网页可改用 browserctl sandbox start", map[string]any{"dispatched": false})
	}
	return nil, contract.NewFailure("TIMEOUT", "等待 Chrome 启动或连接超时，未发送操作",
		"用 browserctl doctor 检查连接；若扩展显示 OFF 请本人点击恢复；免登录公开网页也可改用 browserctl sandbox start", map[string]any{"dispatched": false})
}
