package bridge

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/setup"
)

func SandboxExecutable() (string, error) {
	if env := os.Getenv("BROWSERCTL_CHROME"); env != "" {
		abs, _ := filepath.Abs(env)
		if isExecutable(abs) {
			return abs, nil
		}
		return "", contract.NewFailure("CHROME_NOT_FOUND", "BROWSERCTL_CHROME 指向的程序不可执行", "检查 BROWSERCTL_CHROME 路径")
	}
	mac := runtime.GOOS == "darwin"
	cache := os.Getenv("PLAYWRIGHT_BROWSERS_PATH")
	if cache == "" {
		if mac {
			cache = filepath.Join(setup.HomeDir(), "Library", "Caches", "ms-playwright")
		} else {
			cache = filepath.Join(setup.HomeDir(), ".cache", "ms-playwright")
		}
	}
	var builds []int
	if entries, err := os.ReadDir(cache); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "chromium-") {
				if n, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "chromium-")); err == nil {
					builds = append(builds, n)
				}
			}
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(builds)))
	bundle := "Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing"
	var paths []string
	for _, id := range builds {
		dir := filepath.Join(cache, "chromium-"+strconv.Itoa(id))
		if mac {
			arch := "x64"
			if runtime.GOARCH == "arm64" {
				arch = "arm64"
			}
			paths = append(paths, filepath.Join(dir, "chrome-mac-"+arch, bundle))
		} else {
			paths = append(paths, filepath.Join(dir, "chrome-linux64", "chrome"))
		}
	}
	if mac {
		paths = append(paths, filepath.Join("/Applications", bundle), "/Applications/Chromium.app/Contents/MacOS/Chromium")
	} else {
		paths = append(paths, "/usr/bin/chromium", "/usr/bin/chromium-browser")
	}
	for _, p := range paths {
		if isExecutable(p) {
			return p, nil
		}
	}
	return "", contract.NewFailure("CHROME_NOT_FOUND", "未找到 Chrome for Testing 或 Chromium", "使用 BROWSERCTL_CHROME 指定支持加载本地扩展的浏览器程序")
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && (st.Mode().Perm()&0o111) != 0
}

func sandboxMarker() string {
	return filepath.Join(setup.BaseDir(), "chrome.pid")
}

func readSandboxPID() int {
	b, err := os.ReadFile(sandboxMarker())
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func sandboxOwns(pid int, development bool) bool {
	if pid <= 1 {
		return false
	}
	ud, err := setup.UserDataDir()
	if err != nil {
		return false
	}
	out, err := exec.Command("/bin/ps", "-ww", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if err != nil {
		return false
	}
	s := string(out)
	if !strings.Contains(s, "--user-data-dir="+ud+" ") ||
		!strings.Contains(s, "--load-extension="+setup.ExtensionDir()+" ") ||
		!strings.Contains(s, "--headless=new") {
		return false
	}
	if development && !strings.Contains(s, "--remote-debugging-port=0 ") {
		return false
	}
	return true
}

func HasExtensionDebugging() bool {
	return setup.IsIsolated() && sandboxOwns(readSandboxPID(), true)
}

func stopSandboxPID(pid int) (map[string]any, error) {
	if !sandboxOwns(pid, false) {
		return map[string]any{"stopped": false}, nil
	}
	_ = syscall.Kill(pid, syscall.SIGTERM)
	deadline := time.Now().Add(6 * time.Second)
	for sandboxOwns(pid, false) {
		if time.Now().After(deadline) {
			return nil, contract.NewFailure("TIMEOUT", "独立浏览器仍在退出", "稍后检查 browserctl sandbox doctor")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if readSandboxPID() == pid {
		_ = os.Remove(sandboxMarker())
	}
	return map[string]any{"stopped": true}, nil
}

func Sandbox(action string, development bool) (map[string]any, error) {
	if !setup.IsIsolated() {
		return nil, contract.Usage("请指定 sandbox", "sandbox")
	}
	pid := readSandboxPID()
	if action == "stop" {
		return stopSandboxPID(pid)
	}
	running := sandboxOwns(pid, false)
	if running && development && !sandboxOwns(pid, true) {
		return nil, contract.NewFailure("BUSY", "当前独立浏览器未启用扩展开发", "收好任务后用 sandbox stop 和 sandbox start --extensions 重启")
	}
	var startedPID int
	if !running {
		bin, err := SandboxExecutable()
		if err != nil {
			return nil, err
		}
		if _, err := setup.Register(false); err != nil {
			return nil, err
		}
		if pid != 0 {
			_ = os.Remove(sandboxMarker())
		}
		ud, err := setup.UserDataDir()
		if err != nil {
			return nil, err
		}
		ext := setup.ExtensionDir()
		args := []string{
			"--user-data-dir=" + ud,
			"--headless=new",
			"--no-first-run",
			"--no-default-browser-check",
		}
		if development {
			args = append(args, "--remote-debugging-port=0")
		} else {
			args = append(args, "--disable-extensions-except="+ext)
		}
		args = append(args, "--load-extension="+ext, "--disable-background-networking", "about:blank")

		// Crucial for pi bash tool: detach completely with nil stdio so background Chrome never holds stdout/stderr open!
		cmd := exec.Command(bin, args...)
		cmd.Stdin = nil
		cmd.Stdout = nil
		cmd.Stderr = nil
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return nil, contract.NewFailure("LAUNCH_FAILED", "启动独立 Chrome 失败: "+err.Error(), "检查 BROWSERCTL_CHROME")
		}
		startedPID = cmd.Process.Pid
		_ = cmd.Process.Release()

		f, err := os.OpenFile(sandboxMarker(), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			_ = syscall.Kill(startedPID, syscall.SIGTERM)
			if os.IsExist(err) {
				return nil, contract.NewFailure("BUSY", "独立 Chrome 正在启动", "稍后执行 browserctl sandbox doctor")
			}
			return nil, err
		}
		_, _ = f.WriteString(strconv.Itoa(startedPID))
		_ = f.Close()
	}

	deadline := time.Now().Add(12 * time.Second)
	for time.Now().Before(deadline) {
		list, err := Peers("")
		if err == nil {
			for _, p := range list {
				if p.Mode == "sandbox" {
					return map[string]any{
						"started":            !running,
						"profile":            p.Profile,
						"browser":            p.Browser,
						"isolated":           true,
						"extensionDebugging": HasExtensionDebugging(),
					}, nil
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if startedPID != 0 {
		_, _ = stopSandboxPID(startedPID)
	}
	return nil, contract.NewFailure("BRIDGE_UNAVAILABLE", "独立 Chrome 未能连接本机程序", "检查 BROWSERCTL_CHROME 指向的程序是否支持加载扩展")
}
