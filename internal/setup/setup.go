package setup

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/Xichun123/browserctl/internal/contract"
)

const Product = "dev.browserctl.chrome"

type Config struct {
	Extension    string `json:"extension"`
	ExtensionID  string `json:"extensionId"`
	Origin       string `json:"-"`
	Sockets      string `json:"sockets"`
	Host         string `json:"host"`
	Registration string `json:"registration"`
}

func IsIsolated() bool {
	return os.Getenv("BROWSERCTL_MODE") == "sandbox"
}

func HomeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

func LocalBase() string {
	if d := os.Getenv("BROWSERCTL_DATA_DIR"); d != "" {
		if abs, err := filepath.Abs(d); err == nil {
			return abs
		}
		return d
	}
	return filepath.Join(HomeDir(), ".local", "share", "browserctl")
}

func BaseDir() string {
	if IsIsolated() {
		if d := os.Getenv("BROWSERCTL_SANDBOX_DIR"); d != "" {
			abs, err := filepath.Abs(d)
			if err == nil {
				return abs
			}
			return d
		}
		return filepath.Join(LocalBase(), "sandbox")
	}
	return LocalBase()
}

func RuntimeDir() string {
	if IsIsolated() {
		return filepath.Join(BaseDir(), "run")
	}
	if d := os.Getenv("BROWSERCTL_RUNTIME"); d != "" {
		abs, err := filepath.Abs(d)
		if err == nil {
			return abs
		}
		return d
	}
	return filepath.Join(BaseDir(), "run")
}

func UserDataDir() (string, error) {
	if IsIsolated() {
		return filepath.Join(BaseDir(), "chrome-data"), nil
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(HomeDir(), "Library", "Application Support", "Google", "Chrome"), nil
	case "linux":
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(HomeDir(), ".config")
		}
		return filepath.Join(cfg, "google-chrome"), nil
	default:
		return "", contract.NewFailure("UNSUPPORTED_PLATFORM", "当前支持 macOS 与 Linux 的 Google Chrome", "")
	}
}

// ExtensionDir locates the bundled Chrome extension directory next to the executable or repo.
func ExtensionDir() string {
	if env := os.Getenv("BROWSERCTL_EXTENSION_DIR"); env != "" {
		if abs, err := filepath.Abs(env); err == nil {
			return abs + string(filepath.Separator)
		}
	}
	if exe, err := os.Executable(); err == nil {
		if realExe, err := filepath.EvalSymlinks(exe); err == nil {
			exe = realExe
		}
		dir := filepath.Dir(exe)
		candidates := []string{
			filepath.Join(dir, "..", "extension"),
			filepath.Join(dir, "extension"),
			filepath.Join(dir, "..", "..", "extension"),
			filepath.Join(dir, "..", "share", "browserctl", "extension"),
			filepath.Join(LocalBase(), "extension"),
		}
		for _, c := range candidates {
			if st, err := os.Stat(filepath.Join(c, "manifest.json")); err == nil && !st.IsDir() {
				abs, _ := filepath.Abs(c)
				return abs + string(filepath.Separator)
			}
		}
	}
	if localExt := filepath.Join(LocalBase(), "extension"); true {
		if st, err := os.Stat(filepath.Join(localExt, "manifest.json")); err == nil && !st.IsDir() {
			return localExt + string(filepath.Separator)
		}
	}
	if wd, err := os.Getwd(); err == nil {
		c := filepath.Join(wd, "extension")
		if st, err := os.Stat(filepath.Join(c, "manifest.json")); err == nil && !st.IsDir() {
			return c + string(filepath.Separator)
		}
	}
	return filepath.Join(LocalBase(), "extension") + string(filepath.Separator)
}

func ExtensionID() (string, error) {
	extDir := ExtensionDir()
	raw, err := os.ReadFile(filepath.Join(extDir, "manifest.json"))
	if err != nil {
		return "", contract.NewFailure("IO_ERROR", "无法读取扩展 manifest.json", "检查 BROWSERCTL_EXTENSION_DIR 或安装目录")
	}
	var m struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(raw, &m); err != nil || m.Key == "" {
		return "", contract.NewFailure("IO_ERROR", "扩展 manifest.json 缺少 key", "")
	}
	der, err := base64.StdEncoding.DecodeString(m.Key)
	if err != nil {
		return "", contract.NewFailure("IO_ERROR", "扩展 key 解码失败", "")
	}
	sum := sha256.Sum256(der)
	hx := hex.EncodeToString(sum[:])[:32]
	var b strings.Builder
	b.Grow(32)
	for i := 0; i < 32; i++ {
		c := hx[i]
		var nib byte
		if c >= '0' && c <= '9' {
			nib = c - '0'
		} else {
			nib = c - 'a' + 10
		}
		b.WriteByte('a' + nib)
	}
	return b.String(), nil
}

func ExtensionOrigin() (string, error) {
	id, err := ExtensionID()
	if err != nil {
		return "", err
	}
	return "chrome-extension://" + id + "/", nil
}

func CheckPrivateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || !ok || int(st.Uid) != os.Getuid() || (info.Mode().Perm()&0o077) != 0 {
		return contract.NewFailure("UNSAFE_DIRECTORY", "连接目录必须由当前用户独占", "检查目录归属和权限", map[string]any{"path": path})
	}
	return nil
}

func PrivateDir(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return contract.NewFailure("IO_ERROR", "无法创建私有目录: "+err.Error(), "检查目录权限")
	}
	return CheckPrivateDir(path)
}

func CheckOwnedFile(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || int(st.Uid) != os.Getuid() {
		return nil, contract.NewFailure("UNSAFE_DIRECTORY", "路径不安全或不属于当前用户", "检查文件归属和权限", map[string]any{"path": path})
	}
	return info, nil
}

func Paths() (*Config, error) {
	ud, err := UserDataDir()
	if err != nil {
		return nil, err
	}
	id, err := ExtensionID()
	if err != nil {
		return nil, err
	}
	return &Config{
		Extension:    ExtensionDir(),
		ExtensionID:  id,
		Origin:       "chrome-extension://" + id + "/",
		Sockets:      RuntimeDir(),
		Host:         filepath.Join(BaseDir(), "browserctl-host"),
		Registration: filepath.Join(ud, "NativeMessagingHosts", Product+".json"),
	}, nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func selfExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if realExe, err := filepath.EvalSymlinks(exe); err == nil {
		exe = realExe
	}
	return exe, nil
}

func atomicPublish(file string, content []byte, mode os.FileMode) error {
	tmp := fmt.Sprintf("%s.%d.tmp", file, os.Getpid())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := f.Write(content); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, file)
}

func Register(dryRun bool) (map[string]any, error) {
	cfg, err := Paths()
	if err != nil {
		return nil, err
	}
	if len(cfg.Sockets)+22 > 102 {
		return nil, contract.NewFailure("PATH_TOO_LONG", "本机连接目录路径过长，请用更短的路径", "")
	}
	exe, err := selfExecutable()
	if err != nil {
		return nil, err
	}
	mode := "chrome"
	if IsIsolated() {
		mode = "sandbox"
	}
	sig := "#!/bin/sh\n# Managed by browserctl\n"
	launcher := sig + "exec " + shellQuote(exe) + " __host " + shellQuote(cfg.Sockets) + " " + shellQuote(mode) + " \"$@\"\n"
	descObj := map[string]any{
		"name":            Product,
		"description":     "Browserctl native host",
		"path":            cfg.Host,
		"type":            "stdio",
		"allowed_origins": []string{cfg.Origin},
	}
	descBytes, _ := json.MarshalIndent(descObj, "", "  ")
	descBytes = append(descBytes, '\n')
	desc := string(descBytes)

	prevHost, errH := os.ReadFile(cfg.Host)
	if errH != nil && !os.IsNotExist(errH) {
		return nil, errH
	}
	prevReg, errR := os.ReadFile(cfg.Registration)
	if errR != nil && !os.IsNotExist(errR) {
		return nil, errR
	}
	if errH == nil && !strings.HasPrefix(string(prevHost), sig) {
		return nil, contract.NewFailure("INSTALL_CONFLICT", "已有其他程序的同名本机程序，未覆盖", "检查本机注册路径", map[string]any{"host": cfg.Host})
	}
	if errR == nil && string(prevReg) != desc {
		// Allow updating if existing descriptor points to our own host & origin.
		var cur struct {
			Path           string   `json:"path"`
			AllowedOrigins []string `json:"allowed_origins"`
		}
		if json.Unmarshal(prevReg, &cur) != nil || cur.Path != cfg.Host {
			return nil, contract.NewFailure("INSTALL_CONFLICT", "已有其他程序的同名注册文件，未覆盖", "检查本机注册路径", map[string]any{"registration": cfg.Registration})
		}
	}
	if dryRun {
		return map[string]any{
			"extension":    cfg.Extension,
			"extensionId":  cfg.ExtensionID,
			"sockets":      cfg.Sockets,
			"host":         cfg.Host,
			"registration": cfg.Registration,
			"hostChanged":  errH != nil || string(prevHost) != launcher,
			"regChanged":   errR != nil || string(prevReg) != desc,
			"dispatched":   false,
			"outcome":      "preview",
			"unchecked":    []string{"Chrome extension load status requires running browserctl doctor"},
		}, nil
	}
	if err := PrivateDir(BaseDir()); err != nil {
		return nil, err
	}
	if err := PrivateDir(cfg.Sockets); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Registration), 0o700); err != nil {
		return nil, err
	}
	if errH != nil || string(prevHost) != launcher {
		if err := atomicPublish(cfg.Host, []byte(launcher), 0o700); err != nil {
			return nil, err
		}
	}
	if errR != nil || string(prevReg) != desc {
		if err := atomicPublish(cfg.Registration, descBytes, 0o600); err != nil {
			return nil, err
		}
	}
	return map[string]any{
		"extension":    cfg.Extension,
		"extensionId":  cfg.ExtensionID,
		"sockets":      cfg.Sockets,
		"host":         cfg.Host,
		"registration": cfg.Registration,
		"next_step":    "Chrome 打开 chrome://extensions，开启开发者模式，加载上面的 extension 目录。已加载时点一次重新加载。",
	}, nil
}

func IsInstalled() bool {
	cfg, err := Paths()
	if err != nil {
		return false
	}
	exe, err := selfExecutable()
	if err != nil {
		return false
	}
	launcher, err1 := os.ReadFile(cfg.Host)
	reg, err2 := os.ReadFile(cfg.Registration)
	if err1 != nil || err2 != nil {
		return false
	}
	var rec struct {
		Path           string   `json:"path"`
		AllowedOrigins []string `json:"allowed_origins"`
	}
	if json.Unmarshal(reg, &rec) != nil {
		return false
	}
	s := string(launcher)
	return rec.Path == cfg.Host &&
		len(rec.AllowedOrigins) == 1 && rec.AllowedOrigins[0] == cfg.Origin &&
		strings.Contains(s, shellQuote(exe)) &&
		strings.Contains(s, shellQuote(cfg.Sockets))
}
