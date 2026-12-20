package bridge

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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

func launchDesktopChrome() error {
	switch runtime.GOOS {
	case "darwin":
		// -g launches in background without stealing focus, -j hides app.
		cmd := exec.Command("/usr/bin/open", "-g", "-j", "-b", "com.google.Chrome")
		return cmd.Run()
	case "linux":
		bin := "/opt/google/chrome/chrome"
		if _, err := os.Stat(bin); err != nil {
			return contract.NewFailure("CHROME_NOT_FOUND", "未找到 /opt/google/chrome/chrome", "请先手动启动 Chrome")
		}
		cmd := exec.Command(bin, "--start-minimized")
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return cmd.Start()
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
	if !running {
		if err := launchDesktopChrome(); err != nil {
			return nil, contract.NewFailure("LAUNCH_FAILED", "启动日常 Chrome 失败: "+err.Error(), "请手动打开 Chrome 后重试", map[string]any{"dispatched": false})
		}
	} else {
		// Chrome is already running without a bridge; wait briefly for reconnect without relaunching.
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
	if running {
		return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "Chrome 正在运行但未连接 Browserctl 扩展",
			"用 browserctl doctor 检查连接。若扩展显示 OFF 请点击扩展图标恢复", map[string]any{"dispatched": false})
	}
	return nil, contract.NewFailure("TIMEOUT", "等待 Chrome 启动或连接超时，未发送操作",
		"用 browserctl doctor 检查连接。如果扩展显示 OFF，请本人恢复", map[string]any{"dispatched": false})
}
