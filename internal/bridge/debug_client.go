package bridge

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	_ "modernc.org/sqlite"

	"github.com/Xichun123/browserctl/internal/contract"
	"github.com/Xichun123/browserctl/internal/host"
	"github.com/Xichun123/browserctl/internal/setup"
)

func decodeDebugError(raw map[string]any) *contract.Failure {
	code, _ := raw["code"].(string)
	if code == "" {
		code = "DEBUG_HOST_FAILED"
	}
	msg, _ := raw["message"].(string)
	if msg == "" {
		msg = "调试连接进程未返回有效结果"
	}
	hint, _ := raw["hint"].(string)
	details := map[string]any{}
	for k, v := range raw {
		if k != "code" && k != "message" && k != "hint" {
			details[k] = v
		}
	}
	return contract.NewFailure(code, msg, hint, details)
}

func checkDebugSocket(path string) (bool, error) {
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if (st.Mode()&os.ModeSocket) == 0 || !ok || int(sys.Uid) != os.Getuid() {
		return false, contract.NewFailure("UNSAFE_DIRECTORY", "非预期的调试连接文件", "检查连接目录权限")
	}
	return true, nil
}

func launchDebugHost(sockPath string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if realExe, err := filepath.EvalSymlinks(exe); err == nil {
		exe = realExe
	}
	mode := "chrome"
	if setup.IsIsolated() {
		mode = "sandbox"
	}
	cmd := exec.Command(exe, "__debug-host")
	cmd.Dir = setup.RuntimeDir()
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Env = []string{
		"HOME=" + setup.HomeDir(),
		"XDG_CONFIG_HOME=" + os.Getenv("XDG_CONFIG_HOME"),
		"BROWSERCTL_MODE=" + mode,
		"BROWSERCTL_RUNTIME=" + setup.RuntimeDir(),
		"BROWSERCTL_SANDBOX_DIR=" + setup.BaseDir(),
		"BROWSERCTL_EXTENSION_DIR=" + setup.ExtensionDir(),
	}
	if err := cmd.Start(); err != nil {
		return contract.NewFailure("DEBUG_HOST_FAILED", "浏览器调试连接进程启动失败: "+err.Error(), "检查安装目录和本机连接目录权限")
	}
	_ = cmd.Process.Release()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if ok, _ := checkDebugSocket(sockPath); ok {
			if _, err := RPC(sockPath, map[string]any{"op": "status"}, 1, false, decodeDebugError); err == nil {
				return nil
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	return contract.NewFailure("DEBUG_HOST_FAILED", "浏览器调试连接进程启动超时", "检查安装目录和本机连接目录权限")
}

func startDebugHost(sockPath string) error {
	lockPath := filepath.Join(setup.RuntimeDir(), "debug.lock")
	if st, err := os.Lstat(lockPath); err == nil {
		sys, ok := st.Sys().(*syscall.Stat_t)
		if !st.Mode().IsRegular() || !ok || int(sys.Uid) != os.Getuid() {
			return contract.NewFailure("UNSAFE_DIRECTORY", "调试连接锁文件不安全", "")
		}
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)", lockPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	_ = os.Chmod(lockPath, 0o600)
	defer func() { _, _ = db.Exec("ROLLBACK") }()

	if ok, err := checkDebugSocket(sockPath); err != nil {
		return err
	} else if ok {
		if _, err := RPC(sockPath, map[string]any{"op": "status"}, 1, false, decodeDebugError); err == nil {
			return nil
		} else if f, ok := err.(*contract.Failure); ok && f.Details["reason"] == "ECONNREFUSED" {
			_ = os.Remove(sockPath)
		}
	}
	return launchDebugHost(sockPath)
}

func DebugConnection(op string, timeout int, request map[string]any) (map[string]any, error) {
	observe := op == "status" || op == "disconnect"
	startupTimeout := timeout
	if timeout <= 0 {
		if setup.IsIsolated() || observe {
			timeout = 10
		} else {
			timeout = 60
		}
	}
	offline := map[string]any{"connected": false, "state": "disconnected"}
	sockPath, err := host.DebugSocketPath()
	if err != nil {
		return nil, err
	}
	if observe {
		if _, err := os.Lstat(setup.RuntimeDir()); os.IsNotExist(err) {
			return offline, nil
		}
	}
	if err := setup.PrivateDir(setup.RuntimeDir()); err != nil {
		return nil, err
	}
	msg := map[string]any{
		"op":       op,
		"request":  request,
		"deadline": time.Now().Add(time.Duration(timeout) * time.Second).UnixMilli(),
	}
	send := func() (map[string]any, error) {
		raw, err := RPC(sockPath, msg, timeout+2, false, decodeDebugError)
		if err != nil {
			return nil, err
		}
		m, _ := raw.(map[string]any)
		return m, nil
	}

	handleErr := func(err error) error {
		f := contract.AsFailure(err)
		writing := false
		if op == "page" {
			writing, _ = request["writing"].(bool)
		} else if request != nil {
			dry, _ := request["dryRun"].(bool)
			sub, _ := request["operation"].(string)
			writing = !dry && sub != "list" && sub != "info" && sub != "settings"
		}
		if writing && (f.Code == "DISCONNECTED" || f.Code == "TIMEOUT" || f.Code == "BAD_FRAME" || f.Code == "BRIDGE_UNAVAILABLE") && f.Details["dispatched"] != false {
			f.Details["outcome"] = "unknown"
			f.Hint = "先核对操作结果和 debug status，勿自动重放"
			f.Next = &contract.NextAction{Op: "debug", Args: map[string]any{"sub": "status"}}
		}
		return f
	}

	if ok, err := checkDebugSocket(sockPath); err != nil {
		return nil, err
	} else if ok {
		res, err := send()
		if err == nil {
			return res, nil
		}
		f := contract.AsFailure(err)
		if f.Details["reason"] != "ECONNREFUSED" && f.Details["reason"] != "ENOENT" {
			return nil, handleErr(f)
		}
	}
	if observe {
		return offline, nil
	}
	if !setup.IsIsolated() && (op == "connect" || (op == "extensions" && request["dryRun"] != true)) {
		connected, err := AvailablePeers(Scope{Timeout: startupTimeout}, true, true)
		if err != nil {
			return nil, handleErr(err)
		}
		sub, _ := request["operation"].(string)
		if op == "extensions" && sub != "list" && sub != "info" && sub != "settings" && len(connected) > 1 {
			return nil, contract.NewFailure("AMBIGUOUS_PROFILE", "多个配置已连接，Chrome 调试接口不能锁定其中的一个",
				"改用带 --profile 的原生操作或独立浏览器", map[string]any{"dispatched": false})
		}
	}
	if setup.IsIsolated() && !HasExtensionDebugging() {
		return nil, host.DebugUnavailable()
	}
	if _, err := host.ReadDebugEndpoint(); err != nil {
		return nil, err
	}
	if err := startDebugHost(sockPath); err != nil {
		return nil, handleErr(err)
	}
	res, err := send()
	if err != nil {
		return nil, handleErr(err)
	}
	return res, nil
}
